"""
SmartGrader v2.3 第九轮 API/数据层审计回归测试套件（api-audit 负责范围）。
逐项验证本轮确认的真 bug 修复与边界：
1. L3 题 checklist points 为非法值（字符串/None/列表/NaN）时，整班批改逐项降级为默认 5 分而非 500 崩溃；
2. 终审把分数改回 AI 草案分时 teacher_adjusted 标记必须复位为 False（此前只置 True 不复位）；
3. 设置页 URL 带首尾空白时，SSRF 校验通过后持久化去空白规范值（否则 httpx 解析出 %20 前缀抛 InvalidURL）；
4. config.ensure_directories 兼容 sqlite+pysqlite:/// 连接串，同样创建数据库父目录；
5. 限流器窗口滑动：滑出窗口的旧失败被剔除不再计数，clear_all 后计数归零重起；
6. 被禁用教师：既有 Cookie 的 /api/auth/me 与重新登录均 401；
7. 422 清洗器对 NaN/Inf/bytes/异常/集合的净化与正常值透传；
8. 终审请求含未知 question_id 时静默跳过，其余题目照常按 AI 草案分固化；
9. 图片未知 variant 返回 400、畸形 JSON 请求体返回 422（不 500）；
10. verify_password 畸形哈希返回 False；mask_secret 与掩码占位符识别双向闭环。
"""

import io
from pathlib import Path

import pytest
from fastapi import HTTPException
from fastapi.testclient import TestClient
from PIL import Image, ImageDraw
from sqlalchemy import select
from sqlalchemy.orm import sessionmaker
from conftest import seed_shell_submissions

from app.auth import login_rate_limiter, verify_password
from app.config import settings
from app.database import Base, build_engine, get_db
from app.main import _sanitize_json_value, app
from app.models import SystemSetting, TeacherUser
from app.security import is_masked_placeholder, mask_secret
from app.services.paddleocr_vl_client import DeploymentMode, PaddleOCRVLConfig


def _make_sample_png() -> bytes:
    """生成用于图片上传测试的小型 PNG 字节流。"""
    im = Image.new("RGB", (480, 320), (245, 248, 255))
    ImageDraw.Draw(im).rectangle([20, 20, 460, 300], outline=(30, 64, 175), width=3)
    buf = io.BytesIO()
    im.save(buf, format="PNG")
    return buf.getvalue()


def _setup_round9_client(tmp_path: Path, monkeypatch, username: str = "admin_r9"):
    """构造独立 SQLite 测试库、存储目录与已登录管理员客户端（仿既有测试风格）。"""
    login_rate_limiter.clear_all()
    monkeypatch.setattr(settings, "smartgrader_storage_dir", str(tmp_path / "storage"))
    eng = build_engine(f"sqlite:///{tmp_path / 'r9_test.db'}")
    Base.metadata.create_all(bind=eng)
    Sess = sessionmaker(bind=eng, autoflush=False, autocommit=False, expire_on_commit=False)

    def _override():
        db = Sess()
        try:
            yield db
        finally:
            db.close()

    app.dependency_overrides[get_db] = _override
    client = TestClient(app, raise_server_exceptions=False)
    reg = client.post(
        "/api/auth/register",
        json={"username": username, "display_name": "九轮审计管理员", "password": "Password123!"},
    )
    assert reg.status_code == 200
    return client, Sess


# =============================================================================
# Bug① L3 清单 points 非法值降级（原 500 崩溃）
# =============================================================================


def test_l3_invalid_checklist_points_graceful_degradation(tmp_path: Path, monkeypatch):
    """L3 题 checklist points 为字符串/None/列表时，批改流水线逐项降级为默认 5 分而非 500。"""
    client, _ = _setup_round9_client(tmp_path, monkeypatch)
    try:
        a = client.post("/api/assignments", json={"title": "L3 points 容错", "total_score": 25}).json()
        aid = a["id"]
        r = client.post(
            f"/api/assignments/{aid}/questions",
            json={
                "order_index": 1,
                "question_no": "Q1",
                "title": "电路图",
                "capability_tier": "L3_CIRCUIT_DRAWING",
                "max_score": 25,
                "checklist_items_json": [
                    {"id": "c1", "label": "芯片", "points": "abc", "mode": "ai_precheck"},
                    {"id": "c2", "label": "译码器", "points": None},
                    {"id": "c3", "label": "连线", "points": [1]},
                ],
            },
        )
        assert r.status_code == 200, r.text
        client.post(
            f"/api/assignments/{aid}/submissions",
            json={"student_no": "202601", "student_name": "张小明", "page_image_ids": []},
        )
        gr = client.post(f"/api/assignments/{aid}/grade")
        assert gr.status_code == 200, gr.text
        assert gr.json()["processed_count"] == 1

        rq = client.get(f"/api/assignments/{aid}/review-queue").json()
        items = rq["items"][0]["question_grades"][0]["checklist_state_json"]
        # 三项非法 points 全部降级为默认 5 分，整题不崩溃
        assert [it["points"] for it in items] == [5.0, 5.0, 5.0]
    finally:
        app.dependency_overrides.clear()


# =============================================================================
# Bug② teacher_adjusted 复位语义
# =============================================================================


def test_teacher_adjusted_flag_reset_when_reconfirmed_with_draft_score(tmp_path: Path, monkeypatch):
    """终审改分置位 teacher_adjusted 后，再次终审改回 AI 草案分必须复位为 False。"""
    client, _ = _setup_round9_client(tmp_path, monkeypatch)
    try:
        seed = client.post("/api/assignments/seed-408-demo").json()
        aid = seed["id"]
        seed_shell_submissions(client, aid)
        sub = client.get(f"/api/assignments/{aid}/review-queue").json()["items"][0]
        g0 = sub["question_grades"][0]
        qid, draft = g0["question_id"], g0["ai_draft_score"]

        # 第一次终审：比草案高 1 分 -> 标记教师已调整
        conf1 = client.post(
            f"/api/submissions/{sub['id']}/confirm",
            json={"question_scores": [{"question_id": qid, "final_score": draft + 1.0}]},
        )
        assert conf1.status_code == 200
        assert conf1.json()["question_grades"][0]["teacher_adjusted"] is True

        # 第二次终审：改回 AI 草案分 -> 标记应复位（回归此前只置 True 的缺陷）
        conf2 = client.post(
            f"/api/submissions/{sub['id']}/confirm",
            json={"question_scores": [{"question_id": qid, "final_score": draft}]},
        )
        assert conf2.status_code == 200
        assert conf2.json()["question_grades"][0]["teacher_adjusted"] is False
        assert conf2.json()["question_grades"][0]["final_score"] == draft
    finally:
        app.dependency_overrides.clear()


# =============================================================================
# Bug③ 设置 URL 去空白规范化
# =============================================================================


def test_settings_url_whitespace_normalized_on_persist(tmp_path: Path, monkeypatch):
    """设置页 URL 带首尾空白时持久化必须存去空白规范值，且 SSRF 校验语义不变。"""
    client, Sess = _setup_round9_client(tmp_path, monkeypatch)
    try:
        put = client.put(
            "/api/settings",
            json={
                "paddleocr_vl_base_url": "  http://localhost:8080  ",
                "llm_api_base_url": " https://api.deepseek.com/v1 ",
                "llm_model_name": "deepseek-reasoner",
            },
        )
        assert put.status_code == 200, put.text
        assert put.json()["paddleocr_vl_base_url"] == "http://localhost:8080"
        assert put.json()["llm_api_base_url"] == "https://api.deepseek.com/v1"

        # 持久化行同样必须是规范化值（供后续 OCR 客户端 httpx 解析）
        db = Sess()
        try:
            row = db.get(SystemSetting, "engine_config")
            assert row is not None
            assert row.value_json["paddleocr_vl_base_url"] == "http://localhost:8080"
        finally:
            db.close()

        # 非法 URL 仍须 400（校验语义不因规范化改变）
        bad = client.put(
            "/api/settings",
            json={
                "paddleocr_vl_base_url": "file:///etc/passwd",
                "llm_api_base_url": "https://api.deepseek.com/v1",
                "llm_model_name": "deepseek-reasoner",
            },
        )
        assert bad.status_code == 400
    finally:
        app.dependency_overrides.clear()


def test_endpoint_url_strips_whitespace_base_url():
    """endpoint_url 须剥除 base_url 首尾空白，杜绝 httpx 解析出 %20 前缀抛 InvalidURL。"""
    cfg = PaddleOCRVLConfig(mode=DeploymentMode.SELF_HOSTED, base_url=" http://localhost:8080 ")
    assert cfg.endpoint_url() == "http://localhost:8080/layout-parsing"


# =============================================================================
# Bug④ ensure_directories 兼容 pysqlite 驱动前缀
# =============================================================================


def test_ensure_directories_supports_pysqlite_driver_url(tmp_path: Path, monkeypatch):
    """ensure_directories 对 sqlite+pysqlite:/// 连接串同样创建数据库父目录（旧实现漏建）。"""
    nested = tmp_path / "nested" / "deep"
    monkeypatch.setattr(settings, "smartgrader_storage_dir", str(tmp_path / "storage"))
    monkeypatch.setattr(
        settings, "smartgrader_database_url", f"sqlite+pysqlite:///{nested / 'r9.db'}"
    )
    settings.ensure_directories()
    assert nested.is_dir()


# =============================================================================
# 限流器窗口滑动边界
# =============================================================================


def test_rate_limiter_window_sliding_and_clear_resets_counts(monkeypatch):
    """滑出窗口的旧失败被剔除不再计数；clear_all 后计数归零重起。"""
    from app.auth import LoginRateLimiter

    limiter = LoginRateLimiter(max_failures=3, window_seconds=10)
    fake_now = [0.0]
    monkeypatch.setattr("app.auth.time.monotonic", lambda: fake_now[0])

    for _ in range(3):
        limiter.record_failure("ip1")
    # 窗口内累计 3 次失败 -> 第 4 次检查触发 429
    with pytest.raises(HTTPException) as ei:
        limiter.check_allowed("ip1")
    assert ei.value.status_code == 429

    # 滑出窗口：3 条旧失败全部被剔除 -> 放行
    fake_now[0] = 10.5
    limiter.check_allowed("ip1")

    # 新窗口内再累计 3 次失败 -> 再次 429
    for _ in range(3):
        limiter.record_failure("ip1")
    with pytest.raises(HTTPException):
        limiter.check_allowed("ip1")

    # clear_all 后计数归零 -> 放行
    limiter.clear_all()
    limiter.check_allowed("ip1")


# =============================================================================
# 禁用教师鉴权
# =============================================================================


def test_deactivated_teacher_blocked_from_api(tmp_path: Path, monkeypatch):
    """被禁用教师：既有 Cookie 的 /api/auth/me 与重新登录均返回 401。"""
    client, Sess = _setup_round9_client(tmp_path, monkeypatch, username="r9_admin")
    try:
        teacher = TestClient(app)
        reg_t = teacher.post(
            "/api/auth/register",
            json={"username": "r9_teacher", "display_name": "王老师", "password": "Password123!"},
        )
        assert reg_t.status_code == 200
        assert reg_t.json()["user"]["role"] == "teacher"
        assert teacher.get("/api/auth/me").status_code == 200

        # 数据库层禁用该教师
        db = Sess()
        try:
            user = db.execute(
                select(TeacherUser).where(TeacherUser.username == "r9_teacher")
            ).scalar_one()
            user.is_active = False
            db.commit()
        finally:
            db.close()

        assert teacher.get("/api/auth/me").status_code == 401
        assert (
            teacher.post(
                "/api/auth/login",
                json={"username": "r9_teacher", "password": "Password123!"},
            ).status_code
            == 401
        )
    finally:
        app.dependency_overrides.clear()


# =============================================================================
# 422 清洗器净化单元验证
# =============================================================================


def test_sanitize_json_value_cleans_nasty_inputs():
    """422 清洗器须把 NaN/Inf/bytes/异常/集合转为可序列化值，正常值原样透传。"""
    assert _sanitize_json_value(float("nan")) == "nan"
    assert _sanitize_json_value(float("inf")) == "inf"
    assert _sanitize_json_value(float("-inf")) == "-inf"
    assert _sanitize_json_value(b"\xff\xfe") == b"\xff\xfe".decode("utf-8", errors="replace")
    assert _sanitize_json_value(ValueError("boom")) == "boom"
    assert _sanitize_json_value({"k": float("nan"), "n": 1}) == {"k": "nan", "n": 1}
    assert _sanitize_json_value((1, float("nan"))) == [1, "nan"]
    assert sorted(_sanitize_json_value({2, 1})) == [1, 2]
    assert _sanitize_json_value(True) is True
    assert _sanitize_json_value(None) is None
    assert _sanitize_json_value("ok") == "ok"


# =============================================================================
# 终审未知 question_id 边界
# =============================================================================


def test_confirm_unknown_question_id_skipped_cleanly(tmp_path: Path, monkeypatch):
    """终审请求含未知 question_id 时静默跳过，其余题目照常按 AI 草案分固化。"""
    client, _ = _setup_round9_client(tmp_path, monkeypatch)
    try:
        seed = client.post("/api/assignments/seed-408-demo").json()
        aid = seed["id"]
        seed_shell_submissions(client, aid)
        sub = client.get(f"/api/assignments/{aid}/review-queue").json()["items"][0]
        drafts = {g["question_id"]: g["ai_draft_score"] for g in sub["question_grades"]}
        expect_total = round(sum(drafts.values()), 1)

        conf = client.post(
            f"/api/submissions/{sub['id']}/confirm",
            json={"question_scores": [{"question_id": 999999, "final_score": 50.0}]},
        )
        assert conf.status_code == 200, conf.text
        body = conf.json()
        assert body["review_status"] == "teacher_confirmed"
        assert body["final_total"] == expect_total
        for g in body["question_grades"]:
            assert g["final_score"] == drafts[g["question_id"]]
            assert g["teacher_adjusted"] is False
    finally:
        app.dependency_overrides.clear()


# =============================================================================
# 路由边界：未知 variant / 畸形 JSON 体
# =============================================================================


def test_image_variant_unknown_returns_400(tmp_path: Path, monkeypatch):
    """serve_image_variant 未知 variant 返回 400，已知 preview 档正常 200。"""
    client, _ = _setup_round9_client(tmp_path, monkeypatch)
    try:
        up = client.post(
            "/api/images/upload",
            files={"file": ("s.png", _make_sample_png(), "image/png")},
        ).json()
        assert client.get(f"/api/images/{up['asset_id']}/preview").status_code == 200
        assert client.get(f"/api/images/{up['asset_id']}/bogus").status_code == 400
    finally:
        app.dependency_overrides.clear()


def test_malformed_json_body_returns_422(tmp_path: Path, monkeypatch):
    """畸形 JSON 请求体经 422 清洗器返回 422（detail 为列表），绝不 500。"""
    client, _ = _setup_round9_client(tmp_path, monkeypatch)
    try:
        resp = client.post(
            "/api/assignments",
            content=b'{"title": ',
            headers={"Content-Type": "application/json"},
        )
        assert resp.status_code == 422
        assert isinstance(resp.json()["detail"], list)
    finally:
        app.dependency_overrides.clear()


# =============================================================================
# 密码哈希与掩码单元边界
# =============================================================================


def test_verify_password_malformed_hash_returns_false():
    """畸形/非 pbkdf2 密码哈希一律返回 False 且不抛异常。"""
    assert verify_password("x", "garbage") is False
    assert verify_password("x", "pbkdf2_sha256$notanint$salt$dk") is False
    assert verify_password("x", "md5$salt$dk") is False
    assert verify_password("x", "") is False
    assert verify_password("x", None) is False


def test_mask_secret_and_placeholder_roundtrip():
    """mask_secret 仅保留末 4 位，is_masked_placeholder 识别全部掩码形态防误吞真实新密钥。"""
    assert mask_secret("") == ""
    assert mask_secret("abcdef") == "******"
    assert mask_secret("abcdefg") == "****defg"
    assert is_masked_placeholder("****defg") is True
    assert is_masked_placeholder("****") is True
    assert is_masked_placeholder("") is True
    assert is_masked_placeholder("sk-live-secret-4321") is False