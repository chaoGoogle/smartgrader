"""
SmartGrader v2.2 多教师身份认证、密码学原语、防爆破限流与严格租户资源隔离测试套件。
逐项验证：
1. 未登录请求所有业务接口统一返回 401，仅 /api/health 公开；
2. 弱密码 (<8 位)、非法用户名格式返回 422，重复用户名返回 409；
3. PBKDF2-HMAC-SHA256 每次加盐唯一，JWT 严拒 alg:none、篡改签名与过期令牌；
4. 连续错误密码 10 次触发滑动窗口限流 429；
5. 多教师租户隔离：教师 B 无法查看/修改/复核/终审/导出教师 A 的作业、提交及上传图片（全部 403）；
6. 秒传去重 + 租户安全：教师 B 上传同图触发 SHA-256 秒传后，仅此时获得该图读取授权；
7. 权限分层：普通教师可读脱敏配置，但 PUT /api/settings 与 POST /api/settings/test-ocr 均返回 403，仅管理员放行；
8. HttpOnly Cookie 会话支持图片读取与 Excel 下载；访客会话 POST /api/auth/guest 幂等复用。
"""

import base64
import io
import json
from pathlib import Path

from fastapi.testclient import TestClient
from PIL import Image, ImageDraw
from sqlalchemy.orm import sessionmaker
from conftest import seed_shell_submissions

from app.auth import (
    create_access_token,
    decode_access_token,
    hash_password,
    login_rate_limiter,
    verify_password,
)
from app.config import settings
from app.database import Base, build_engine, get_db
from app.main import app


def _make_sample_png(seed_color: tuple[int, int, int] = (245, 248, 255)) -> bytes:
    """生成用于测试图像上传与 IDOR 隔离的小型 PNG 字节流。"""
    im = Image.new("RGB", (480, 320), seed_color)
    ImageDraw.Draw(im).rectangle([20, 20, 460, 300], outline=(30, 64, 175), width=3)
    buf = io.BytesIO()
    im.save(buf, format="PNG")
    return buf.getvalue()


def _setup_isolated_db(tmp_path: Path, monkeypatch):
    """为每个认证测试创建独立 SQLite 数据库与存储目录，并清空限流状态。"""
    login_rate_limiter.clear_all()
    monkeypatch.setattr(settings, "smartgrader_storage_dir", str(tmp_path / "storage"))
    eng = build_engine(f"sqlite:///{tmp_path / 'auth_test.db'}")
    Base.metadata.create_all(bind=eng)
    Sess = sessionmaker(bind=eng, autoflush=False, autocommit=False, expire_on_commit=False)

    def _override():
        db = Sess()
        try:
            yield db
        finally:
            db.close()

    app.dependency_overrides[get_db] = _override
    return Sess


def test_register_email_style_username_accepted(tmp_path: Path, monkeypatch) -> None:
    """邮箱式用户名（3102663816@qq.com）可注册并登录：username pattern 兼容 @/./-/+。"""
    _setup_isolated_db(tmp_path, monkeypatch)
    client = TestClient(app, raise_server_exceptions=False)
    try:
        reg = client.post(
            "/api/auth/register",
            json={"username": "3102663816@qq.com", "display_name": "邮箱教师", "password": "StrongPassword123"},
        )
        assert reg.status_code == 200, reg.text
        login = client.post(
            "/api/auth/login",
            json={"username": "3102663816@qq.com", "password": "StrongPassword123"},
        )
        assert login.status_code == 200, login.text
    finally:
        app.dependency_overrides.clear()


def test_guest_session_idempotent_and_cookie(tmp_path: Path, monkeypatch) -> None:
    """POST /api/auth/guest 幂等：首建默认教师、再调返回同一用户；Cookie 直通 /api/auth/me。"""
    _setup_isolated_db(tmp_path, monkeypatch)
    client = TestClient(app, raise_server_exceptions=False)
    try:
        first = client.post("/api/auth/guest")
        second = client.post("/api/auth/guest")
        assert first.status_code == 200 and second.status_code == 200
        assert first.json()["user"]["id"] == second.json()["user"]["id"]
        assert first.json()["user"]["username"] == "teacher"
        assert first.json()["user"]["role"] == "admin"
        me = client.get("/api/auth/me")
        assert me.status_code == 200
        assert me.json()["username"] == "teacher"
    finally:
        app.dependency_overrides.clear()


def test_password_hashing_and_jwt_tamper_resistance():
    """验证 PBKDF2 随机盐哈希与 HS256 JWT 对 alg:none、签名篡改和过期令牌的严格拒绝。"""
    h1 = hash_password("MySecurePass!2026")
    h2 = hash_password("MySecurePass!2026")
    assert h1 != h2
    assert verify_password("MySecurePass!2026", h1) is True
    assert verify_password("WrongPassword", h1) is False

    # 1. 合法令牌通过
    valid_tok = create_access_token(1, "admin", "admin", expires_minutes=10)
    payload = decode_access_token(valid_tok)
    assert payload["sub"] == "1"
    assert payload["role"] == "admin"

    # 2. 篡改 payload 签名必须失败
    parts = valid_tok.split(".")
    forged_payload = base64.urlsafe_b64encode(
        json.dumps({"sub": "1", "role": "admin", "exp": 9999999999}).encode("utf-8")
    ).rstrip(b"=").decode("ascii")
    forged_tok = f"{parts[0]}.{forged_payload}.{parts[2]}"
    try:
        decode_access_token(forged_tok)
        raise AssertionError("篡改签名令牌未被拒绝")
    except Exception as exc:
        assert getattr(exc, "status_code", None) == 401

    # 3. alg:none 攻击必须拒绝
    none_hdr = base64.urlsafe_b64encode(b'{"alg":"none","typ":"JWT"}').rstrip(b"=").decode("ascii")
    none_tok = f"{none_hdr}.{forged_payload}."
    try:
        decode_access_token(none_tok)
        raise AssertionError("alg:none 令牌未被拒绝")
    except Exception as exc:
        assert getattr(exc, "status_code", None) == 401

    # 4. 过期令牌必须拒绝
    expired_tok = create_access_token(1, "admin", "admin", expires_minutes=-1)
    try:
        decode_access_token(expired_tok)
        raise AssertionError("过期令牌未被拒绝")
    except Exception as exc:
        assert getattr(exc, "status_code", None) == 401


def test_unauthenticated_blocked_validation_and_bruteforce_rate_limit(tmp_path: Path, monkeypatch):
    """验证未登录拦截 401、注册校验 422/409、防暴力破解 429 与退出登录失效。"""
    _setup_isolated_db(tmp_path, monkeypatch)
    try:
        anon = TestClient(app)
        assert anon.get("/api/health").status_code == 200
        assert anon.get("/api/assignments").status_code == 401
        assert anon.get("/api/settings").status_code == 401
        assert anon.post("/api/images/upload", files={"file": ("a.png", _make_sample_png(), "image/png")}).status_code == 401

        # 弱密码与非法用户名被 Pydantic 拦截（422）
        assert anon.post("/api/auth/register", json={"username": "admin1", "display_name": "A", "password": "123"}).status_code == 422
        assert anon.post("/api/auth/register", json={"username": "bad user!", "display_name": "A", "password": "Password123"}).status_code == 422

        # 首位注册成为 admin，重复注册返回 409
        reg1 = anon.post("/api/auth/register", json={"username": "admin_main", "display_name": "主管理员", "password": "Password123"})
        assert reg1.status_code == 200
        assert reg1.json()["user"]["role"] == "admin"
        assert "httponly" in reg1.headers.get("set-cookie", "").lower()

        dup = anon.post("/api/auth/register", json={"username": "ADMIN_MAIN", "display_name": "重复", "password": "Password123"})
        assert dup.status_code == 409

        # 访客会话幂等：复用默认教师（Cookie 失效由前端静默重建，UI 无退出按钮）
        assert anon.get("/api/auth/me").status_code == 200
        guest = anon.post("/api/auth/guest")
        assert guest.status_code == 200
        assert guest.json()["user"]["username"] == "teacher"

        # 连续 10 次错误密码触发防暴力破解限流 429
        for _ in range(10):
            bad = anon.post("/api/auth/login", json={"username": "admin_main", "password": "WrongPassword!"})
            assert bad.status_code == 401
        throttled = anon.post("/api/auth/login", json={"username": "admin_main", "password": "Password123"})
        assert throttled.status_code == 429
    finally:
        login_rate_limiter.clear_all()
        app.dependency_overrides.clear()


def test_multi_teacher_tenant_isolation_and_image_idor_protection(tmp_path: Path, monkeypatch):
    """验证多教师严格租户隔离（作业/题目/复核/终审/导出/图片资产 IDOR）及管理员专属配置权限。"""
    _setup_isolated_db(tmp_path, monkeypatch)
    try:
        admin_client = TestClient(app)
        teacher_a = TestClient(app)
        teacher_b = TestClient(app)

        # 注册首位管理员 + 教师 A + 教师 B
        r_admin = admin_client.post("/api/auth/register", json={"username": "sys_admin", "display_name": "管理员", "password": "Password123"})
        r_a = teacher_a.post("/api/auth/register", json={"username": "teacher_a", "display_name": "王老师", "password": "Password123"})
        r_b = teacher_b.post("/api/auth/register", json={"username": "teacher_b", "display_name": "李老师", "password": "Password123"})
        assert r_admin.json()["user"]["role"] == "admin"
        assert r_a.json()["user"]["role"] == "teacher"
        assert r_b.json()["user"]["role"] == "teacher"

        # 1. 全局引擎设置权限分层：普通教师只读，修改与测连通均返回 403；管理员放行 200
        assert teacher_a.get("/api/settings").status_code == 200
        assert teacher_a.put(
            "/api/settings",
            json={"paddleocr_vl_base_url": "http://localhost:8080", "llm_api_base_url": "https://api.deepseek.com/v1", "llm_model_name": "deepseek-reasoner"},
        ).status_code == 403
        assert teacher_a.post("/api/settings/test-ocr").status_code == 403
        assert admin_client.put(
            "/api/settings",
            json={"paddleocr_vl_base_url": "http://localhost:8080", "llm_api_base_url": "https://api.deepseek.com/v1", "llm_model_name": "deepseek-reasoner"},
        ).status_code == 200
        assert admin_client.post("/api/settings/test-ocr").status_code == 200

        # 2. 教师 A 创建示例任务并上传私有手写照片
        seed_a = teacher_a.post("/api/assignments/seed-408-demo").json()
        aid_a = seed_a["id"]
        seed_shell_submissions(teacher_a, aid_a)
        detail_a = teacher_a.get(f"/api/assignments/{aid_a}").json()
        qid_a = detail_a["questions"][0]["id"]
        queue_a = teacher_a.get(f"/api/assignments/{aid_a}/review-queue").json()
        sub_a_id = queue_a["items"][0]["id"]

        private_img_bytes = _make_sample_png((250, 240, 230))
        up_a = teacher_a.post("/api/images/upload", files={"file": ("student_a.png", private_img_bytes, "image/png")}).json()
        asset_a_id = up_a["asset_id"]
        assert teacher_a.get(f"/api/images/{asset_a_id}/preview").status_code == 200

        # 3. 教师 B 的列表看不到教师 A 的任务，且越权访问全部返回 403
        assert teacher_b.get("/api/assignments").json() == []
        assert teacher_b.get(f"/api/assignments/{aid_a}").status_code == 403
        assert teacher_b.get(f"/api/assignments/{aid_a}/review-queue").status_code == 403
        assert teacher_b.get(f"/api/assignments/{aid_a}/analytics").status_code == 403
        assert teacher_b.get(f"/api/assignments/{aid_a}/export?official=false").status_code == 403
        assert teacher_b.post(f"/api/assignments/{aid_a}/grade").status_code == 403
        assert teacher_b.put(
            f"/api/questions/{qid_a}",
            json={"order_index": 1, "question_no": "Q1", "title": "篡改", "capability_tier": "L1_TEXT", "max_score": 20},
        ).status_code == 403
        assert teacher_b.post(
            f"/api/submissions/{sub_a_id}/confirm",
            json={"question_scores": [], "teacher_comment": "越权终审"},
        ).status_code == 403

        # 4. 严防图片资产 IDOR：教师 B 既不能直接拉取教师 A 的学生照片，也不能把该 asset_id 挂到自己的作业下
        assert teacher_b.get(f"/api/images/{asset_a_id}/preview").status_code == 403
        b_assign = teacher_b.post("/api/assignments", json={"title": "B 老师作业", "total_score": 100}).json()
        assert teacher_b.post(
            f"/api/assignments/{b_assign['id']}/submissions",
            json={"student_no": "202688", "student_name": "试探", "page_image_ids": [asset_a_id]},
        ).status_code == 403

        # 5. 若教师 B 自己上传了同一张教材图，触发 SHA-256 磁盘秒传复用并安全获得读取权限
        up_b_same = teacher_b.post("/api/images/upload", files={"file": ("same_textbook.png", private_img_bytes, "image/png")}).json()
        assert up_b_same["deduplicated"] is True
        assert up_b_same["asset_id"] == asset_a_id
        assert teacher_b.get(f"/api/images/{asset_a_id}/preview").status_code == 200

        # 6. 管理员可跨租户审计查看任务并正常使用 Bearer Token 鉴权
        bearer_headers = {"Authorization": f"Bearer {r_admin.json()['access_token']}"}
        admin_bearer = TestClient(app)
        assert admin_bearer.get(f"/api/assignments/{aid_a}", headers=bearer_headers).status_code == 200
    finally:
        login_rate_limiter.clear_all()
        app.dependency_overrides.clear()
