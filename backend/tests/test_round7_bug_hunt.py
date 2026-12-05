"""
SmartGrader v2.2 第七轮深度安全与逻辑缺陷回归测试套件。
逐项验证：
1. SSRF 混淆 IP 全拦截：八进制 IP、十六进制分段 IP、3 段简写 IP、尾部点元数据域名与 URL 内嵌凭据均返回 400；
2. Excel 公式注入穿透拦截：前导换行（\n=SUM）、前导空格（  =CMD）、空格+制表符（ \t+1）全部加单引号中和；
3. 未经初评的 pending_ocr 答卷严禁直接调用 /confirm 确认终审（返回 400，杜绝跳过批改直接签发）；
4. 纯空白字符串注册姓名/作业标题/学号返回 422，超大 page_image_ids 列表返回 422；
5. 飞桨服务调用异常（PaddleOCRVLError）在批改接口优雅返回 HTTP 502（不暴露 500 堆栈）。
"""

from pathlib import Path

from fastapi.testclient import TestClient
from sqlalchemy.orm import sessionmaker

from app.auth import login_rate_limiter
from app.config import settings
from app.database import Base, build_engine, get_db
from app.main import app
from app.security import sanitize_excel_cell
from app.services.paddleocr_vl_client import PaddleOCRVLAuthError


def _setup_round7_client(tmp_path: Path, monkeypatch) -> TestClient:
    """构造独立测试库与已登录管理员客户端。"""
    login_rate_limiter.clear_all()
    monkeypatch.setattr(settings, "smartgrader_storage_dir", str(tmp_path / "storage"))
    eng = build_engine(f"sqlite:///{tmp_path / 'r7_test.db'}")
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
        json={"username": "admin_r7", "display_name": "七轮测试管理员", "password": "Password123!"},
    )
    assert reg.status_code == 200
    return client


def test_ssrf_octal_hex_shorthand_trailing_dot_and_userinfo_blocked(tmp_path: Path, monkeypatch):
    """验证八进制/十六进制分段/简写 IP、尾部点元数据域名及内嵌凭据 URL 全部被 SSRF 拦截。"""
    client = _setup_round7_client(tmp_path, monkeypatch)
    try:
        for evil_url in [
            "http://metadata.google.internal./latest/meta-data/",
            "http://0251.0376.0251.0376/latest/meta-data/",
            "http://0xa9.0xfe.0xa9.0xfe/latest/meta-data/",
            "http://169.254.43518/latest/meta-data/",
            "http://0177.0.0.1/",
            "http://user:pass@localhost:8080/",
        ]:
            resp = client.put(
                "/api/settings",
                json={
                    "paddleocr_vl_base_url": evil_url,
                    "llm_api_base_url": "https://api.deepseek.com/v1",
                    "llm_model_name": "deepseek-reasoner",
                },
            )
            assert resp.status_code == 400, f"SSRF 绕过未拦截：{evil_url} -> {resp.status_code}"

        # 合法标准局域网与域名仍正常放行
        ok = client.put(
            "/api/settings",
            json={
                "paddleocr_vl_base_url": "http://127.0.0.1:8080",
                "llm_api_base_url": "https://api.deepseek.com/v1",
                "llm_model_name": "deepseek-reasoner",
            },
        )
        assert ok.status_code == 200
    finally:
        login_rate_limiter.clear_all()
        app.dependency_overrides.clear()


def test_excel_formula_leading_whitespace_and_newline_neutralized():
    """验证带前导换行、前导空格或制表符的公式载荷全部被单引号安全中和。"""
    for payload in ["\n=SUM(1,1)", "  =CMD|' /C calc'!A0", " \t+1+1", "\r\n@SUM(A1:A2)", "   -2+3"]:
        out = sanitize_excel_cell(payload)
        assert out.startswith("'"), f"公式载荷未被中和：{payload!r} -> {out!r}"
    assert sanitize_excel_cell("张小明") == "张小明"
    assert sanitize_excel_cell(" 正常带空格姓名") == " 正常带空格姓名"


def test_ungraded_confirm_blocked_whitespace_rejected_and_ocr_error_502(tmp_path: Path, monkeypatch):
    """验证未初评提交不可直接终审、纯空白与超长列表返回 422、飞桨错误映射为 HTTP 502。"""
    client = _setup_round7_client(tmp_path, monkeypatch)
    try:
        # 1. 纯空白字段与超长 page_image_ids 被 422 拒绝
        assert client.post(
            "/api/auth/register",
            json={"username": "blank_user", "display_name": "   ", "password": "Password123!"},
        ).status_code == 422
        assert client.post("/api/assignments", json={"title": "   ", "total_score": 100}).status_code == 422

        a = client.post("/api/assignments", json={"title": "门禁测试作业", "total_score": 100}).json()
        aid = a["id"]
        client.post(
            f"/api/assignments/{aid}/questions",
            json={"order_index": 1, "question_no": "Q1", "title": "简答", "capability_tier": "L1_TEXT", "max_score": 100},
        )
        assert client.post(
            f"/api/assignments/{aid}/submissions",
            json={"student_no": "202601", "student_name": "   ", "page_image_ids": []},
        ).status_code == 422
        assert client.post(
            f"/api/assignments/{aid}/submissions",
            json={"student_no": "202601", "student_name": "张小明", "page_image_ids": list(range(25))},
        ).status_code == 422

        # 2. 创建未初评（pending_ocr）提交，尝试跳过初评直接终审必须返回 400
        sub = client.post(
            f"/api/assignments/{aid}/submissions",
            json={"student_no": "202601", "student_name": "张小明", "page_image_ids": []},
        ).json()
        bypass_confirm = client.post(
            f"/api/submissions/{sub['id']}/confirm",
            json={"question_scores": [], "teacher_comment": "跳过初评强行确认"},
        )
        assert bypass_confirm.status_code == 400

        # 3. 模拟飞桨鉴权异常（403），批改接口必须优雅返回 HTTP 502 而非 500
        async def _boom(*_args, **_kwargs):
            raise PaddleOCRVLAuthError("Token 无效", http_status=403)

        monkeypatch.setattr("app.main.grade_assignment_concurrently", _boom)
        bad_ocr = client.post(f"/api/assignments/{aid}/grade")
        assert bad_ocr.status_code == 502
        assert "Token" in bad_ocr.json()["detail"]
    finally:
        login_rate_limiter.clear_all()
        app.dependency_overrides.clear()
