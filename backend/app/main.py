"""
阅卷助手 SmartGrader v2.3 FastAPI 后端主入口（多教师 JWT 鉴权 + 全链路租户隔离 + 安全性能加固版）。
"""

from __future__ import annotations

from contextlib import asynccontextmanager
import hashlib
import math
import secrets
from datetime import datetime, timezone
from pathlib import Path
from typing import Any

from fastapi import Depends, FastAPI, File, Form, HTTPException, Query, Request, Response, UploadFile
from fastapi.middleware.cors import CORSMiddleware
from fastapi.exceptions import RequestValidationError
from fastapi.responses import FileResponse, JSONResponse
from fastapi.staticfiles import StaticFiles
from sqlalchemy import delete, func, select
from sqlalchemy.exc import IntegrityError
from sqlalchemy.orm import Session, selectinload

from app.auth import (
    SESSION_COOKIE_NAME,
    create_access_token,
    get_current_user,
    hash_password,
    ip_login_rate_limiter,
    login_rate_limiter,
    register_rate_limiter,
    require_admin_user,
    verify_password,
)
from app.config import settings
from app.database import get_db, init_db
from app.models import (
    Assignment,
    AssignmentQuestion,
    CapabilityTier,
    ImageAsset,
    ReviewStatus,
    Submission,
    SubmissionQuestionGrade,
    SystemSetting,
    TeacherUser,
)
from app.schemas import (
    AssignmentCreate,
    AssignmentUpdate,
    LoginRequest,
    QuestionCreate,
    RegisterRequest,
    SettingsUpdateRequest,
    SubmissionConfirmRequest,
    SubmissionCreate,
)
from app.security import (
    assert_safe_storage_path,
    is_masked_placeholder,
    mask_secret,
    read_validated_upload,
    validate_outbound_url,
)
from app.services.excel_exporter import ReviewGateLockedError, build_gradebook_xlsx
from app.services.grading_engine import (
    build_llm_client_from_settings,
    build_ocr_client_from_settings,
    grade_assignment_concurrently,
    reverse_engineer_rubric_from_tier,
)
from app.services.image_pipeline import ingest_image_async
from app.services.paddleocr_vl_client import PaddleOCRVLError
from app.verifiers.router import verifier_router


@asynccontextmanager
async def lifespan(_app: FastAPI):
    """应用生命周期管理：启动时初始化数据库与图像存储目录。"""
    init_db()
    yield


app = FastAPI(
    title="阅卷助手 SmartGrader API",
    version="2.3.0",
    description="面向《计算机组成原理》(408) 的 L1/L2/L3 分级手写批改、多教师隔离与 100% 强制人工复核工作台后端",
    lifespan=lifespan,
)

app.add_middleware(
    CORSMiddleware,
    allow_origins=settings.cors_origins_list,
    allow_credentials=False,
    allow_methods=["GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"],
    allow_headers=["Content-Type", "Authorization"],
)


def _sanitize_json_value(value: Any) -> Any:
    """递归清理非有限浮点与异常对象（如 ValueError），确保 422 响应恒定可 JSON 序列化。"""
    if value is None or isinstance(value, (bool, int, str)):
        return value
    if isinstance(value, float):
        return value if math.isfinite(value) else str(value)
    if isinstance(value, BaseException):
        return str(value)
    if isinstance(value, bytes):
        return value.decode("utf-8", errors="replace")
    if isinstance(value, dict):
        return {str(k): _sanitize_json_value(v) for k, v in value.items()}
    if isinstance(value, (list, tuple, set)):
        return [_sanitize_json_value(v) for v in value]
    return str(value)


@app.exception_handler(RequestValidationError)
async def handle_validation_error(_request: Request, exc: RequestValidationError) -> JSONResponse:
    """统一拦截请求参数校验失败并清理非法浮点输入，确保稳定返回 HTTP 422。"""
    return JSONResponse(status_code=422, content={"detail": _sanitize_json_value(exc.errors())})


@app.middleware("http")
async def add_security_headers(request: Request, call_next):
    """为所有响应注入标准安全响应头，防止 MIME 嗅探与点击劫持。"""
    response = await call_next(request)
    response.headers.setdefault("X-Content-Type-Options", "nosniff")
    response.headers.setdefault("X-Frame-Options", "DENY")
    response.headers.setdefault("Referrer-Policy", "strict-origin-when-cross-origin")
    if request.url.path.startswith("/api/"):
        response.headers.setdefault("Cache-Control", "no-store")
    return response


def _serialize_user(user: TeacherUser) -> dict[str, Any]:
    """序列化教师用户信息（严禁包含 password_hash）。"""
    return {
        "id": user.id,
        "username": user.username,
        "display_name": user.display_name,
        "role": user.role,
    }


def _set_session_cookie(response: Response, token: str) -> None:
    """下发 HttpOnly + SameSite=Lax 会话 Cookie，兼顾浏览器图片/下载鉴权与防 XSS/CSRF。"""
    response.set_cookie(
        key=SESSION_COOKIE_NAME,
        value=token,
        httponly=True,
        samesite="lax",
        secure=settings.cookie_secure,
        max_age=settings.jwt_expire_minutes * 60,
        path="/",
    )


def _load_runtime_settings(db: Session, *, include_secrets: bool = False) -> dict[str, Any]:
    """合并默认配置与持久化配置；对外响应默认脱敏密钥，且永久锁定强制人工复核门禁。"""
    defaults = {
        "paddleocr_vl_base_url": settings.paddleocr_vl_base_url,
        "paddleocr_vl_token": settings.paddleocr_vl_token,
        "paddleocr_vl_mock_mode": settings.paddleocr_vl_mock_mode,
        "paddleocr_vl_use_orientation": settings.paddleocr_vl_use_orientation,
        "paddleocr_vl_use_unwarping": settings.paddleocr_vl_use_unwarping,
        "llm_api_base_url": settings.llm_api_base_url,
        "llm_api_key": settings.llm_api_key,
        "llm_model_name": settings.llm_model_name,
        "llm_mock_mode": settings.llm_mock_mode,
        "image_lossless_slim_enabled": True,
    }
    row = db.get(SystemSetting, "engine_config")
    if row and isinstance(row.value_json, dict):
        defaults.update(row.value_json)

    raw_ocr_token = str(defaults.get("paddleocr_vl_token") or "")
    raw_llm_key = str(defaults.get("llm_api_key") or "")

    if not include_secrets:
        defaults["has_paddleocr_vl_token"] = bool(raw_ocr_token.strip())
        defaults["has_llm_api_key"] = bool(raw_llm_key.strip())
        defaults["paddleocr_vl_token"] = mask_secret(raw_ocr_token)
        defaults["llm_api_key"] = mask_secret(raw_llm_key)

    defaults["mandatory_human_review_locked"] = True
    defaults["verifier_plugins"] = verifier_router.list_plugins()
    return defaults


def _load_assignment_eager(db: Session, assignment_id: int) -> Assignment | None:
    """使用 selectinload 一次性预加载作业、题目、学生提交与单题成绩，彻底消除 N+1 查询。"""
    stmt = (
        select(Assignment)
        .where(Assignment.id == assignment_id)
        .options(
            selectinload(Assignment.questions),
            selectinload(Assignment.submissions)
            .selectinload(Submission.question_grades)
            .selectinload(SubmissionQuestionGrade.question),
        )
    )
    return db.execute(stmt).scalar_one_or_none()


def _require_owned_assignment(db: Session, assignment_id: int, current_user: TeacherUser) -> Assignment:
    """校验作业存在且归属当前教师（管理员可跨租户管理），越权直接返回 403。"""
    assignment = _load_assignment_eager(db, assignment_id)
    if assignment is None:
        raise HTTPException(status_code=404, detail="未找到指定作业任务")
    if current_user.role != "admin" and assignment.owner_id != current_user.id:
        raise HTTPException(status_code=403, detail="无权访问其他教师的作业任务")
    return assignment


def _require_owned_image(
    db: Session,
    asset_id: int,
    current_user: TeacherUser,
    *,
    not_found_status: int = 404,
) -> ImageAsset:
    """校验图片资产存在且当前教师拥有访问权（管理员可访问全部资产），严防跨租户 IDOR 越权。"""
    asset = db.get(ImageAsset, asset_id)
    if asset is None:
        raise HTTPException(status_code=not_found_status, detail=f"图片资产不存在：{asset_id}")
    if current_user.role != "admin" and current_user.id not in (asset.allowed_owner_ids_json or []):
        raise HTTPException(status_code=403, detail="无权访问其他教师上传的图片资产")
    return asset


def _serialize_assignment_summary(assignment: Assignment) -> dict[str, Any]:
    """将作业任务序列化为总览摘要结构。"""
    subs = assignment.submissions
    confirmed = sum(1 for s in subs if s.review_status == ReviewStatus.TEACHER_CONFIRMED.value)
    graded = sum(1 for s in subs if s.review_status != ReviewStatus.PENDING_OCR.value)
    roster_total = len(assignment.roster_json or []) or len(subs)
    return {
        "id": assignment.id,
        "owner_id": assignment.owner_id,
        "title": assignment.title,
        "course_name": assignment.course_name,
        "total_score": assignment.total_score,
        "question_count": len(assignment.questions),
        "roster_count": roster_total,
        "submitted_count": len(subs),
        "graded_count": graded,
        "confirmed_count": confirmed,
        "pending_review_count": max(0, len(subs) - confirmed),
        "can_publish_official": len(subs) > 0 and confirmed == len(subs),
        "created_at": assignment.created_at.isoformat() if assignment.created_at else None,
    }


def _serialize_question(q: AssignmentQuestion) -> dict[str, Any]:
    """序列化单题评价标准详情。"""
    return {
        "id": q.id,
        "assignment_id": q.assignment_id,
        "order_index": q.order_index,
        "question_no": q.question_no,
        "title": q.title,
        "capability_tier": q.capability_tier,
        "max_score": q.max_score,
        "reference_image_id": q.reference_image_id,
        "reference_image_url": f"/api/images/{q.reference_image_id}/preview" if q.reference_image_id else None,
        "diagram_as_scoring_point": q.diagram_as_scoring_point,
        "verifier_plugin": q.verifier_plugin,
        "verifier_params_json": q.verifier_params_json,
        "checklist_items_json": q.checklist_items_json,
        "rubric_flags_json": q.rubric_flags_json,
        "custom_prompt": q.custom_prompt,
    }


def _serialize_submission_detail(sub: Submission) -> dict[str, Any]:
    """序列化单份作业完整复核详情（含每题提取内容、L2 Diff 与 L3 清单）。"""
    page_urls = [
        {
            "asset_id": aid,
            "preview_url": f"/api/images/{aid}/preview",
            "archive_url": f"/api/images/{aid}/archive",
            "thumb_url": f"/api/images/{aid}/thumb",
        }
        for aid in (sub.page_image_ids_json or [])
    ]
    grades = []
    for g in sorted(sub.question_grades, key=lambda x: x.question.order_index if x.question else x.question_id):
        grades.append(
            {
                "id": g.id,
                "question_id": g.question_id,
                "question_no": g.question.question_no if g.question else "",
                "question_title": g.question.title if g.question else "",
                "capability_tier": g.question.capability_tier if g.question else "",
                "max_score": g.question.max_score if g.question else 0.0,
                "reference_image_url": (
                    f"/api/images/{g.question.reference_image_id}/preview"
                    if (g.question and g.question.reference_image_id)
                    else None
                ),
                "extracted_content_json": g.extracted_content_json,
                "verifier_diff_json": g.verifier_diff_json,
                "checklist_state_json": g.checklist_state_json,
                "cropped_diagram_url": f"/api/grades/{g.id}/cropped-diagram" if g.cropped_diagram_path else None,
                "ai_draft_score": g.ai_draft_score,
                "final_score": g.final_score if g.final_score is not None else g.ai_draft_score,
                "needs_attention": g.needs_attention,
                "attention_reason": g.attention_reason,
                "feedback": g.feedback,
                "teacher_adjusted": g.teacher_adjusted,
            }
        )
    return {
        "id": sub.id,
        "assignment_id": sub.assignment_id,
        "student_no": sub.student_no,
        "student_name": sub.student_name,
        "review_status": sub.review_status,
        "priority_score": sub.priority_score,
        "priority_tags": sub.priority_tags_json or [],
        "ai_draft_total": sub.ai_draft_total,
        "final_total": sub.final_total,
        "teacher_comment": sub.teacher_comment,
        "confirmed_at": sub.confirmed_at.isoformat() if sub.confirmed_at else None,
        "pages": page_urls,
        "question_grades": grades,
    }


# =============================================================================
# 健康检查与多教师身份认证路由
# =============================================================================


@app.get("/api/health")
def health_check() -> dict[str, Any]:
    """系统存活健康检查接口（公开）。"""
    return {
        "status": "ok",
        "version": "2.3.0",
        "mandatory_human_review_locked": settings.mandatory_human_review_locked,
    }


@app.post("/api/auth/register")
def register_teacher(
    payload: RegisterRequest,
    request: Request,
    response: Response,
    db: Session = Depends(get_db),
) -> dict[str, Any]:
    """注册教师账号：含按 IP 防刷限流，首位注册者自动成为管理员，后续注册者为教师角色。"""
    client_ip = request.client.host if request.client else "unknown"
    register_rate_limiter.check_allowed(client_ip)
    register_rate_limiter.record_failure(client_ip)
    uname = payload.username.strip().lower()
    exists = db.execute(select(TeacherUser).where(TeacherUser.username == uname)).scalar_one_or_none()
    if exists is not None:
        raise HTTPException(status_code=409, detail="该用户名已被注册")

    user_count = db.execute(select(func.count(TeacherUser.id))).scalar_one()
    role = "admin" if user_count == 0 else "teacher"

    user = TeacherUser(
        username=uname,
        display_name=payload.display_name.strip(),
        password_hash=hash_password(payload.password),
        role=role,
        is_active=True,
    )
    db.add(user)
    try:
        db.commit()
        db.refresh(user)
    except IntegrityError as exc:
        db.rollback()
        raise HTTPException(status_code=409, detail="该用户名已被注册") from exc

    # 并发注册竞态兜底：两个请求可能同时看到 user_count==0 而都成为管理员，
    # 保留最早注册者为管理员、其余降级为教师，确保令牌与响应携带最终角色
    if role == "admin":
        first_admin_id = db.execute(
            select(TeacherUser.id)
            .where(TeacherUser.role == "admin")
            .order_by(TeacherUser.id)
            .limit(1)
        ).scalar_one()
        if user.id != first_admin_id:
            user.role = "teacher"
            db.commit()
            db.refresh(user)

    token = create_access_token(user.id, user.username, user.role)
    _set_session_cookie(response, token)
    return {"access_token": token, "token_type": "bearer", "user": _serialize_user(user)}


@app.post("/api/auth/login")
def login_teacher(
    payload: LoginRequest,
    request: Request,
    response: Response,
    db: Session = Depends(get_db),
) -> dict[str, Any]:
    """教师账号登录（含防暴力破解滑动窗口限流），成功同时返回 Bearer 令牌与 HttpOnly Cookie。"""
    uname = payload.username.strip().lower()
    client_ip = request.client.host if request.client else "unknown"
    rate_key = f"{client_ip}:{uname}"
    ip_login_rate_limiter.check_allowed(client_ip)
    login_rate_limiter.check_allowed(rate_key)

    user = db.execute(select(TeacherUser).where(TeacherUser.username == uname)).scalar_one_or_none()
    password_ok = verify_password(payload.password, user.password_hash if user is not None else None)
    if user is None or not user.is_active or not password_ok:
        ip_login_rate_limiter.record_failure(client_ip)
        login_rate_limiter.record_failure(rate_key)
        raise HTTPException(status_code=401, detail="用户名或密码错误")

    login_rate_limiter.reset(rate_key)
    token = create_access_token(user.id, user.username, user.role)
    _set_session_cookie(response, token)
    return {"access_token": token, "token_type": "bearer", "user": _serialize_user(user)}


GUEST_USERNAME = "teacher"


@app.post("/api/auth/guest")
def guest_session(response: Response, db: Session = Depends(get_db)) -> dict[str, Any]:
    """幂等访客会话：默认教师账号不存在则当场创建，直接下发会话 Cookie。

    前端工作台免登录/注册直接进入；该账号仅承载租户归属与权限校验。
    并发创建时唯一约束兜底重查，保证多次调用返回同一用户。
    """
    user = db.execute(
        select(TeacherUser).where(TeacherUser.username == GUEST_USERNAME)
    ).scalar_one_or_none()
    if user is None:
        user = TeacherUser(
            username=GUEST_USERNAME,
            display_name="默认教师",
            password_hash=hash_password(secrets.token_hex(16)),
            role="admin",
            is_active=True,
        )
        db.add(user)
        try:
            db.commit()
            db.refresh(user)
        except IntegrityError:
            db.rollback()
            user = db.execute(
                select(TeacherUser).where(TeacherUser.username == GUEST_USERNAME)
            ).scalar_one()
    token = create_access_token(user.id, user.username, user.role)
    _set_session_cookie(response, token)
    return {"access_token": token, "token_type": "bearer", "user": _serialize_user(user)}


@app.get("/api/auth/me")
def get_current_teacher(current_user: TeacherUser = Depends(get_current_user)) -> dict[str, Any]:
    """查询当前已登录教师身份信息。"""
    return _serialize_user(current_user)


# =============================================================================
# 引擎配置路由（普通教师可读脱敏配置，仅管理员可修改或测试连接）
# =============================================================================


@app.get("/api/settings")
def get_system_settings(
    db: Session = Depends(get_db),
    _current_user: TeacherUser = Depends(get_current_user),
) -> dict[str, Any]:
    """读取当前 OCR 转写服务产线、大模型与图像瘦身配置（密钥字段已脱敏）。"""
    return _load_runtime_settings(db, include_secrets=False)


@app.put("/api/settings")
def update_system_settings(
    payload: SettingsUpdateRequest,
    db: Session = Depends(get_db),
    _admin: TeacherUser = Depends(require_admin_user),
) -> dict[str, Any]:
    """仅管理员可保存OCR产线与大模型接口配置（校验 SSRF、保护已有密钥且强制门禁不可关闭）。"""
    current_full = _load_runtime_settings(db, include_secrets=True)
    data = payload.model_dump()
    # 校验 SSRF 并把去空白后的规范地址写回 data：带首尾空格的 URL 若原样持久化，
    # httpx 解析时会抛出 InvalidURL，导致测连通与整班批改全部失败
    data["paddleocr_vl_base_url"] = validate_outbound_url(
        data["paddleocr_vl_base_url"], field_name="OCR 服务地址"
    )
    data["llm_api_base_url"] = validate_outbound_url(
        data["llm_api_base_url"], field_name="语义大模型接口地址"
    )
    if is_masked_placeholder(data.get("paddleocr_vl_token", "")):
        data["paddleocr_vl_token"] = current_full.get("paddleocr_vl_token", "")
    if is_masked_placeholder(data.get("llm_api_key", "")):
        data["llm_api_key"] = current_full.get("llm_api_key", "")

    row = db.get(SystemSetting, "engine_config")
    if row is None:
        row = SystemSetting(key="engine_config", value_json=data)
        db.add(row)
    else:
        row.value_json = data
    db.commit()
    return _load_runtime_settings(db, include_secrets=False)


@app.post("/api/settings/test-ocr")
async def test_ocr_connection(
    db: Session = Depends(get_db),
    _admin: TeacherUser = Depends(require_admin_user),
) -> dict[str, Any]:
    """仅管理员可测试当前配置的 OCR 转写服务 /layout-parsing 连通性。"""
    cfg = _load_runtime_settings(db, include_secrets=True)
    validate_outbound_url(str(cfg["paddleocr_vl_base_url"]), field_name="OCR 服务地址")
    client = build_ocr_client_from_settings(cfg)
    return await client.health_check()


@app.post("/api/settings/test-llm")
async def test_llm_connection(
    db: Session = Depends(get_db),
    _admin: TeacherUser = Depends(require_admin_user),
) -> dict[str, Any]:
    """仅管理员可测试当前配置的语义大模型（OpenAI 兼容 /chat/completions）连通性。"""
    cfg = _load_runtime_settings(db, include_secrets=True)
    validate_outbound_url(str(cfg["llm_api_base_url"]), field_name="语义大模型接口地址")
    client = build_llm_client_from_settings(cfg)
    return await client.health_check()


# =============================================================================
# 作业、逐题标准、图像入库、批改与全量人工复核路由（全部强鉴权 + 多教师租户隔离）
# =============================================================================


@app.get("/api/assignments")
def list_assignments(
    db: Session = Depends(get_db),
    current_user: TeacherUser = Depends(get_current_user),
) -> list[dict[str, Any]]:
    """查询当前教师名下的作业批改任务摘要列表（管理员可查看全部任务）。"""
    stmt = (
        select(Assignment)
        .options(selectinload(Assignment.questions), selectinload(Assignment.submissions))
        .order_by(Assignment.id.desc())
    )
    if current_user.role != "admin":
        stmt = stmt.where(Assignment.owner_id == current_user.id)
    rows = db.execute(stmt).scalars().all()
    return [_serialize_assignment_summary(a) for a in rows]


@app.post("/api/assignments")
def create_assignment(
    payload: AssignmentCreate,
    db: Session = Depends(get_db),
    current_user: TeacherUser = Depends(get_current_user),
) -> dict[str, Any]:
    """新建归属当前登录教师的作业批改任务。"""
    assignment = Assignment(
        owner_id=current_user.id,
        title=payload.title,
        course_name=payload.course_name,
        total_score=payload.total_score,
        roster_json=[r.model_dump() for r in payload.roster_json],
    )
    db.add(assignment)
    db.commit()
    loaded = _load_assignment_eager(db, assignment.id)
    assert loaded is not None
    return _serialize_assignment_summary(loaded)


@app.post("/api/assignments/seed-408-demo")
def seed_408_demo_assignment(
    db: Session = Depends(get_db),
    current_user: TeacherUser = Depends(get_current_user),
) -> dict[str, Any]:
    """一键生成归属当前教师的《计算机组成原理》(408) 示例任务骨架（题目+采分预置，无学生/提交）。"""
    assignment = Assignment(
        owner_id=current_user.id,
        title="计组期中手写大题（第 2–5 章）",
        course_name="计算机组成原理 (408)",
        total_score=100.0,
    )
    db.add(assignment)
    db.flush()

    presets = [
        (1, "第 1 题", "CISC 与 RISC 区别", CapabilityTier.L1_TEXT.value, 20.0),
        (2, "第 2 题（原18题）", "Cache 直接映射三格框与总容量", CapabilityTier.L1_DIAGRAM_CALC.value, 25.0),
        (3, "第 3 题（原码乘）", "原码一位乘双栏竖式", CapabilityTier.L2_BINARY_VERTICAL.value, 30.0),
        (4, "第 4 题（图 3.13）", "字位同时扩展及 CPU 连接图", CapabilityTier.L3_CIRCUIT_DRAWING.value, 25.0),
    ]
    for idx, qno, title, tier, score in presets:
        draft = reverse_engineer_rubric_from_tier(tier)
        q = AssignmentQuestion(
            assignment_id=assignment.id,
            order_index=idx,
            question_no=qno,
            title=title,
            capability_tier=tier,
            max_score=score,
            diagram_as_scoring_point=True,
            verifier_plugin=draft["verifier_plugin"],
            verifier_params_json=draft["verifier_params"],
            checklist_items_json=draft["checklist_items"],
        )
        db.add(q)
    db.commit()

    loaded = _load_assignment_eager(db, assignment.id)
    assert loaded is not None
    return _serialize_assignment_summary(loaded)


@app.patch("/api/assignments/{assignment_id}")
def update_assignment(
    assignment_id: int,
    payload: AssignmentUpdate,
    db: Session = Depends(get_db),
    current_user: TeacherUser = Depends(get_current_user),
) -> dict[str, Any]:
    """部分更新作业批改任务基础信息与花名册（校验归属权限）。"""
    assignment = _require_owned_assignment(db, assignment_id, current_user)
    if payload.title is not None:
        assignment.title = payload.title
    if payload.course_name is not None:
        assignment.course_name = payload.course_name
    if payload.total_score is not None:
        assignment.total_score = payload.total_score
    if payload.roster_json is not None:
        assignment.roster_json = [r.model_dump() for r in payload.roster_json]
    db.commit()
    loaded = _load_assignment_eager(db, assignment_id)
    assert loaded is not None
    return _serialize_assignment_summary(loaded)


@app.delete("/api/assignments/{assignment_id}")
def delete_assignment(
    assignment_id: int,
    db: Session = Depends(get_db),
    current_user: TeacherUser = Depends(get_current_user),
) -> dict[str, Any]:
    """删除作业批改任务并级联清理题目、提交与单题成绩（校验归属权限）。"""
    assignment = _require_owned_assignment(db, assignment_id, current_user)
    db.delete(assignment)
    db.commit()
    return {"ok": True, "deleted_id": assignment_id}


@app.get("/api/assignments/{assignment_id}")
def get_assignment_detail(
    assignment_id: int,
    db: Session = Depends(get_db),
    current_user: TeacherUser = Depends(get_current_user),
) -> dict[str, Any]:
    """获取作业详情、逐题评价标准列表及缺交名单（校验归属权限）。"""
    assignment = _require_owned_assignment(db, assignment_id, current_user)
    submitted_nos = {s.student_no for s in assignment.submissions}
    missing_students = [r for r in (assignment.roster_json or []) if r.get("student_no") not in submitted_nos]
    return {
        **_serialize_assignment_summary(assignment),
        "questions": [_serialize_question(q) for q in assignment.questions],
        "missing_students": missing_students,
    }


@app.post("/api/assignments/{assignment_id}/questions")
def add_question(
    assignment_id: int,
    payload: QuestionCreate,
    db: Session = Depends(get_db),
    current_user: TeacherUser = Depends(get_current_user),
) -> dict[str, Any]:
    """为当前教师名下作业添加一道独立评价标准的题目（校验标准图归属权限）。"""
    _require_owned_assignment(db, assignment_id, current_user)
    if payload.reference_image_id is not None:
        _require_owned_image(db, payload.reference_image_id, current_user, not_found_status=400)
    q_data = payload.model_dump()
    q_data["capability_tier"] = payload.capability_tier.value
    q = AssignmentQuestion(assignment_id=assignment_id, **q_data)
    db.add(q)
    db.commit()
    db.refresh(q)
    return _serialize_question(q)


@app.put("/api/questions/{question_id}")
def update_question(
    question_id: int,
    payload: QuestionCreate,
    db: Session = Depends(get_db),
    current_user: TeacherUser = Depends(get_current_user),
) -> dict[str, Any]:
    """更新单题的 L1/L2/L3 评价标准与采分清单（校验归属权限与标准图权限）。"""
    q = db.get(AssignmentQuestion, question_id)
    if q is None:
        raise HTTPException(status_code=404, detail="未找到指定题目")
    _require_owned_assignment(db, q.assignment_id, current_user)
    if payload.reference_image_id is not None:
        _require_owned_image(db, payload.reference_image_id, current_user, not_found_status=400)
    q_data = payload.model_dump()
    q_data["capability_tier"] = payload.capability_tier.value
    for k, v in q_data.items():
        setattr(q, k, v)
    db.commit()
    db.refresh(q)
    return _serialize_question(q)


@app.delete("/api/questions/{question_id}")
def delete_question(
    question_id: int,
    db: Session = Depends(get_db),
    current_user: TeacherUser = Depends(get_current_user),
) -> dict[str, Any]:
    """删除单题评价标准并级联清理关联的单题批改明细（校验归属权限）。"""
    q = db.get(AssignmentQuestion, question_id)
    if q is None:
        raise HTTPException(status_code=404, detail="未找到指定题目")
    _require_owned_assignment(db, q.assignment_id, current_user)
    db.execute(delete(SubmissionQuestionGrade).where(SubmissionQuestionGrade.question_id == question_id))
    db.delete(q)
    db.commit()
    return {"ok": True, "deleted_id": question_id}


@app.post("/api/questions/reverse-rubric")
async def reverse_rubric_from_image(
    capability_tier: str = Form(...),
    file: UploadFile = File(...),
    db: Session = Depends(get_db),
    current_user: TeacherUser = Depends(get_current_user),
) -> dict[str, Any]:
    """上传教材/PPT 标准参考图，由OCR解析并反推核查清单草案。"""
    if capability_tier not in {t.value for t in CapabilityTier}:
        raise HTTPException(status_code=400, detail=f"非法能力分级枚举：{capability_tier}")
    raw = await read_validated_upload(file, settings.max_upload_bytes)
    try:
        ingest = await ingest_image_async(
            db, raw, file.filename or "reference.webp", owner_id=current_user.id
        )
    except ValueError as exc:
        raise HTTPException(status_code=400, detail=str(exc)) from exc

    client = build_ocr_client_from_settings(_load_runtime_settings(db, include_secrets=True))
    try:
        ocr_res = await client.parse_image_file(ingest.asset.ocr_path)
    except PaddleOCRVLError as exc:
        raise HTTPException(status_code=502, detail=f"OCR 转写服务解析失败：{exc}") from exc
    text = ocr_res.pages[0].markdown_text if ocr_res.pages else ""
    draft = reverse_engineer_rubric_from_tier(capability_tier, ocr_text=text)
    return {
        "reference_image_id": ingest.asset.id,
        "reference_image_url": f"/api/images/{ingest.asset.id}/preview",
        "deduplicated": ingest.deduplicated,
        "saved_ratio": ingest.saved_ratio,
        **draft,
    }


@app.post("/api/images/upload")
async def upload_image_asset(
    file: UploadFile = File(...),
    db: Session = Depends(get_db),
    current_user: TeacherUser = Depends(get_current_user),
) -> dict[str, Any]:
    """上传学生手写照片：分块体积校验 + 魔数校验 + 线程安全 pyvips 四档派生与多租户安全秒传。"""
    raw = await read_validated_upload(file, settings.max_upload_bytes)
    try:
        res = await ingest_image_async(
            db, raw, file.filename or "homework.webp", owner_id=current_user.id
        )
    except ValueError as exc:
        raise HTTPException(status_code=400, detail=str(exc)) from exc
    return {
        "asset_id": res.asset.id,
        "sha256": res.asset.sha256,
        "deduplicated": res.deduplicated,
        "engine": res.engine,
        "width": res.asset.width,
        "height": res.asset.height,
        "original_size_bytes": res.asset.original_size_bytes,
        "archive_size_bytes": res.asset.archive_size_bytes,
        "saved_ratio": res.saved_ratio,
        "preview_url": f"/api/images/{res.asset.id}/preview",
        "archive_url": f"/api/images/{res.asset.id}/archive",
        "thumb_url": f"/api/images/{res.asset.id}/thumb",
    }


@app.get("/api/images/{asset_id}/{variant}")
def serve_image_variant(
    asset_id: int,
    variant: str,
    db: Session = Depends(get_db),
    current_user: TeacherUser = Depends(get_current_user),
) -> FileResponse:
    """分发已鉴权且归属当前教师的内容寻址派生图（防跨租户 IDOR + 路径穿越边界校验 + 私有强缓存）。"""
    asset = _require_owned_image(db, asset_id, current_user)
    path_map = {
        "archive": asset.archive_path,
        "ocr": asset.ocr_path,
        "preview": asset.preview_path,
        "thumb": asset.thumb_path,
    }
    if variant not in path_map:
        raise HTTPException(status_code=400, detail="不支持的图片档位（仅支持 archive/ocr/preview/thumb）")
    target = assert_safe_storage_path(Path(path_map[variant]), Path(settings.smartgrader_storage_dir))
    if not target.exists():
        raise HTTPException(status_code=404, detail="图片文件缺失")
    return FileResponse(
        path=target,
        media_type="image/webp",
        headers={"Cache-Control": "private, max-age=31536000, immutable"},
    )


@app.get("/api/grades/{grade_id}/cropped-diagram")
def serve_cropped_diagram(
    grade_id: int,
    request: Request,
    db: Session = Depends(get_db),
    current_user: TeacherUser = Depends(get_current_user),
) -> Response:
    """分发 L3 题自动裁切放大后的学生手绘电路图（校验归属权限与路径安全）。"""
    grade = db.get(SubmissionQuestionGrade, grade_id)
    if grade is None or not grade.cropped_diagram_path:
        raise HTTPException(status_code=404, detail="未找到裁切后的手绘图")
    sub = db.get(Submission, grade.submission_id)
    if sub is None:
        raise HTTPException(status_code=404, detail="关联提交记录不存在")
    _require_owned_assignment(db, sub.assignment_id, current_user)
    target = assert_safe_storage_path(Path(grade.cropped_diagram_path), Path(settings.smartgrader_storage_dir))
    if not target.exists():
        raise HTTPException(status_code=404, detail="裁切图文件缺失")

    # 裁切图路径在重评时按 (submission, question) 复用覆写：改用 ETag 协商缓存 + 304，
    # 杜绝旧 max-age 长缓存读到过期裁切图，命中时零正文传输（ETag 算法与 FileResponse 对齐）
    stat_result = target.stat()
    etag_base = str(stat_result.st_mtime) + "-" + str(stat_result.st_size)
    etag = f'"{hashlib.md5(etag_base.encode(), usedforsecurity=False).hexdigest()}"'
    cache_headers = {"Cache-Control": "private, max-age=0, must-revalidate", "ETag": etag}
    if request.headers.get("if-none-match") == etag:
        return Response(status_code=304, headers=cache_headers)
    return FileResponse(
        path=target,
        media_type="image/webp",
        headers=cache_headers,
    )


@app.post("/api/assignments/{assignment_id}/submissions")
def create_submission(
    assignment_id: int,
    payload: SubmissionCreate,
    db: Session = Depends(get_db),
    current_user: TeacherUser = Depends(get_current_user),
) -> dict[str, Any]:
    """为学生创建作业提交记录并绑定已上传的图像资产（校验作业归属与图片资产归属）。"""
    _require_owned_assignment(db, assignment_id, current_user)
    for aid in payload.page_image_ids:
        _require_owned_image(db, aid, current_user, not_found_status=400)
    existing = db.execute(
        select(Submission)
        .options(selectinload(Submission.question_grades))
        .where(
            Submission.assignment_id == assignment_id,
            Submission.student_no == payload.student_no,
        )
    ).scalar_one_or_none()
    if existing is not None:
        existing.student_name = payload.student_name
        existing.page_image_ids_json = payload.page_image_ids
        existing.review_status = ReviewStatus.PENDING_OCR.value
        existing.final_total = None
        existing.confirmed_at = None
        existing.teacher_comment = ""
        existing.ai_draft_total = 0.0
        existing.priority_score = 0.0
        existing.priority_tags_json = []
        for g in existing.question_grades:
            # AI 草案字段一并复位：学生重传照片后旧草案已不对应新图，
            # 与 final_* 复位对齐，待重新初评时由批改引擎整体重算
            g.final_score = None
            g.teacher_adjusted = False
            g.ai_draft_score = 0.0
            g.needs_attention = False
            g.attention_reason = ""
            g.feedback = ""
            g.checklist_state_json = []
            g.extracted_content_json = {}
            g.verifier_diff_json = {}
            g.cropped_diagram_path = None
        db.commit()
        db.refresh(existing)
        return _serialize_submission_detail(existing)

    sub = Submission(
        assignment_id=assignment_id,
        student_no=payload.student_no,
        student_name=payload.student_name,
        page_image_ids_json=payload.page_image_ids,
        review_status=ReviewStatus.PENDING_OCR.value,
    )
    db.add(sub)
    db.commit()
    db.refresh(sub)
    return _serialize_submission_detail(sub)


@app.delete("/api/submissions/{submission_id}")
def delete_submission(
    submission_id: int,
    db: Session = Depends(get_db),
    current_user: TeacherUser = Depends(get_current_user),
) -> dict[str, Any]:
    """删除学生单次作业提交记录并级联清理其单题批改明细（校验归属权限）。"""
    sub = db.get(Submission, submission_id)
    if sub is None:
        raise HTTPException(status_code=404, detail="未找到指定学生提交记录")
    _require_owned_assignment(db, sub.assignment_id, current_user)
    db.delete(sub)
    db.commit()
    return {"ok": True, "deleted_id": submission_id}


@app.post("/api/assignments/{assignment_id}/grade")
async def run_assignment_grading(
    assignment_id: int,
    db: Session = Depends(get_db),
    current_user: TeacherUser = Depends(get_current_user),
) -> dict[str, Any]:
    """触发整班作业的有界并发 L1/L2/L3 路由初评（所有结果仅生成 ai_draft 草案）。"""
    assignment = _require_owned_assignment(db, assignment_id, current_user)
    if not assignment.questions:
        raise HTTPException(status_code=400, detail="请先配置至少一道题目评价标准")

    runtime_cfg = _load_runtime_settings(db, include_secrets=True)
    try:
        processed = await grade_assignment_concurrently(
            db, assignment.submissions, assignment.questions, runtime_cfg=runtime_cfg
        )
    except PaddleOCRVLError as exc:
        raise HTTPException(status_code=502, detail=f"OCR 转写服务批改调用失败：{exc}") from exc

    refreshed = _load_assignment_eager(db, assignment_id)
    assert refreshed is not None
    return {
        "assignment_id": refreshed.id,
        "processed_count": processed,
        "summary": _serialize_assignment_summary(refreshed),
    }


@app.get("/api/assignments/{assignment_id}/review-queue")
def get_review_queue(
    assignment_id: int,
    db: Session = Depends(get_db),
    current_user: TeacherUser = Depends(get_current_user),
) -> dict[str, Any]:
    """获取全量人工复核队列（一次预加载杜绝 N+1 查询；校验归属权限）。"""
    assignment = _require_owned_assignment(db, assignment_id, current_user)

    def sort_key(s: Submission):
        """复核队列排序键：未终审优先、疑难高分优先、学号升序。"""
        is_confirmed = 1 if s.review_status == ReviewStatus.TEACHER_CONFIRMED.value else 0
        return (is_confirmed, -s.priority_score, s.student_no)

    ordered = sorted(assignment.submissions, key=sort_key)
    return {
        "summary": _serialize_assignment_summary(assignment),
        "items": [_serialize_submission_detail(s) for s in ordered],
    }


@app.post("/api/submissions/{submission_id}/confirm")
def confirm_submission_review(
    submission_id: int,
    payload: SubmissionConfirmRequest,
    db: Session = Depends(get_db),
    current_user: TeacherUser = Depends(get_current_user),
) -> dict[str, Any]:
    """教师确认单份作业终审（校验归属权限与分数区间 [0, max_score]）。"""
    stmt = (
        select(Submission)
        .where(Submission.id == submission_id)
        .options(selectinload(Submission.question_grades).selectinload(SubmissionQuestionGrade.question))
    )
    sub = db.execute(stmt).scalar_one_or_none()
    if sub is None:
        raise HTTPException(status_code=404, detail="未找到指定学生提交记录")
    _require_owned_assignment(db, sub.assignment_id, current_user)
    if sub.review_status == ReviewStatus.PENDING_OCR.value or not sub.question_grades:
        raise HTTPException(status_code=400, detail="该答卷尚未完成初评解析，请先执行初评后再人工终审")

    grade_map = {g.question_id: g for g in sub.question_grades}
    for item in payload.question_scores:
        grade = grade_map.get(item.question_id)
        if grade is None:
            continue
        max_s = grade.question.max_score if grade.question else 100.0
        if not math.isfinite(item.final_score) or item.final_score < 0 or item.final_score > max_s:
            raise HTTPException(
                status_code=400,
                detail=f"题目 {grade.question.question_no if grade.question else grade.question_id} 终审得分 {item.final_score} 超出合法区间 [0, {max_s}]",
            )
        # 终审分与 AI 草案一致时应复位 teacher_adjusted（此前只置 True 不复位，
        # 教师再次终审把分数改回草案值后会残留"已调整"标记）
        grade.teacher_adjusted = abs(item.final_score - grade.ai_draft_score) > 1e-6
        grade.final_score = item.final_score
        if item.checklist_state_json is not None:
            grade.checklist_state_json = item.checklist_state_json
        if item.feedback is not None:
            grade.feedback = item.feedback

    for g in sub.question_grades:
        if g.final_score is None:
            g.final_score = g.ai_draft_score
    final_total = sum((g.final_score or 0.0) for g in sub.question_grades)
    sub.final_total = round(final_total, 1)
    sub.teacher_comment = payload.teacher_comment
    sub.review_status = ReviewStatus.TEACHER_CONFIRMED.value
    sub.confirmed_at = datetime.now(timezone.utc)
    db.commit()
    db.refresh(sub)
    return _serialize_submission_detail(sub)


@app.get("/api/assignments/{assignment_id}/analytics")
def get_assignment_analytics(
    assignment_id: int,
    db: Session = Depends(get_db),
    current_user: TeacherUser = Depends(get_current_user),
) -> dict[str, Any]:
    """生成学情诊断数据及正式签发门禁状态（校验归属权限）。"""
    assignment = _require_owned_assignment(db, assignment_id, current_user)

    summary = _serialize_assignment_summary(assignment)
    confirmed_subs = [s for s in assignment.submissions if s.review_status == ReviewStatus.TEACHER_CONFIRMED.value]
    avg_confirmed = (
        round(sum((s.final_total or 0.0) for s in confirmed_subs) / len(confirmed_subs), 1)
        if confirmed_subs
        else 0.0
    )

    question_stats = []
    for q in assignment.questions:
        scores = []
        for s in assignment.submissions:
            for g in s.question_grades:
                if g.question_id == q.id:
                    scores.append(g.final_score if g.final_score is not None else g.ai_draft_score)
        avg = sum(scores) / len(scores) if scores else 0.0
        rate = round((avg / q.max_score) * 100.0, 1) if q.max_score > 0 else 0.0
        question_stats.append(
            {
                "question_id": q.id,
                "question_no": q.question_no,
                "title": q.title,
                "capability_tier": q.capability_tier,
                "max_score": q.max_score,
                "avg_score": round(avg, 1),
                "score_rate_pct": rate,
                "advice": "重点板书" if rate < 70 else ("易错辨析" if rate < 85 else "掌握良好"),
            }
        )

    return {
        "summary": summary,
        "confirmed_avg_score": avg_confirmed,
        "question_stats": question_stats,
        "student_rows": [
            {
                "submission_id": s.id,
                "student_no": s.student_no,
                "student_name": s.student_name,
                "ai_draft_total": s.ai_draft_total,
                "final_total": s.final_total,
                "review_status": s.review_status,
            }
            for s in sorted(assignment.submissions, key=lambda x: x.student_no)
        ],
    }


@app.get("/api/assignments/{assignment_id}/export")
def export_gradebook(
    assignment_id: int,
    official: bool = Query(default=True, description="True 为正式签发（强制 100% 终审门禁）；False 为草案预览"),
    db: Session = Depends(get_db),
    current_user: TeacherUser = Depends(get_current_user),
) -> Response:
    """导出双 Sheet Excel 成绩单（校验归属权限 + 正式签发强制 100% 人工终审门禁）。"""
    assignment = _require_owned_assignment(db, assignment_id, current_user)
    try:
        xlsx_bytes = build_gradebook_xlsx(assignment, official=official)
    except ReviewGateLockedError as exc:
        raise HTTPException(status_code=409, detail=str(exc)) from exc

    suffix = "official" if official else "draft_preview"
    filename = f"smartgrader_assignment_{assignment_id}_{suffix}.xlsx"
    return Response(
        content=xlsx_bytes,
        media_type="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
        headers={"Content-Disposition": f'attachment; filename="{filename}"'},
    )


_FRONTEND_DIST = Path(__file__).resolve().parents[2] / "frontend" / "dist"
if _FRONTEND_DIST.is_dir():
    app.mount("/", StaticFiles(directory=_FRONTEND_DIST, html=True), name="frontend")
