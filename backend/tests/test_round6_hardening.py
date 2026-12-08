"""
SmartGrader v2.2 第六轮深度对抗回归测试套件。
逐项验证：
1. JSON 中恶意 NaN / Infinity 得分被严格拦截返回 422（杜绝绕过范围校验导致 500 崩溃）；
2. 登录不存在账号与存在账号耗时均衡（消除 30x 计时枚举侧信道）；
3. 学生终审后重新提交作业彻底清空历史 final_total / confirmed_at / teacher_comment；
4. 敏感 API 响应默认携带 Cache-Control: no-store，图片派生仍保留 immutable 强缓存；
5. 408 验算器兼容 Unicode 负号（−/－）与 64 位安全上限，单题配置错误时整班批改优雅降级不 500。
"""

import time
from pathlib import Path

from fastapi.testclient import TestClient
from sqlalchemy.orm import sessionmaker

from app.auth import login_rate_limiter
from app.config import settings
from app.database import Base, build_engine, get_db
from app.main import app
from app.verifiers.base import parse_signed_fraction
from conftest import seed_shell_submissions


def _setup_round6_client(tmp_path: Path, monkeypatch) -> TestClient:
    """构造独立数据库与已登录管理员测试客户端。"""
    login_rate_limiter.clear_all()
    monkeypatch.setattr(settings, "smartgrader_storage_dir", str(tmp_path / "storage"))
    eng = build_engine(f"sqlite:///{tmp_path / 'r6_test.db'}")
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
        json={"username": "admin_r6", "display_name": "六轮测试管理员", "password": "Password123!"},
    )
    assert reg.status_code == 200
    return client


def test_nan_inf_rejected_and_resubmit_clears_stale_confirmation(tmp_path: Path, monkeypatch):
    """验证 NaN/Infinity 得分返回 422 且终审后重交作业彻底清除残留终审总分与时间。"""
    client = _setup_round6_client(tmp_path, monkeypatch)
    try:
        # 1. 敏感 API 必须带 Cache-Control: no-store
        assert client.get("/api/auth/me").headers.get("cache-control") == "no-store"
        assert client.get("/api/settings").headers.get("cache-control") == "no-store"

        # 2. 初始化示例并完成单份终审
        seed = client.post("/api/assignments/seed-408-demo").json()
        aid = seed["id"]
        seed_shell_submissions(client, aid)
        q = client.get(f"/api/assignments/{aid}/review-queue").json()
        sub = q["items"][0]
        qid = sub["question_grades"][0]["question_id"]

        # 恶意 NaN 与 Infinity 必须返回 422（绝不 500 崩溃）
        for bad_val in ("NaN", "Infinity", "-Infinity"):
            resp = client.post(
                f"/api/submissions/{sub['id']}/confirm",
                content=f'{{"question_scores":[{{"question_id":{qid},"final_score":{bad_val}}}],"teacher_comment":""}}',
                headers={"Content-Type": "application/json"},
            )
            assert resp.status_code == 422, f"{bad_val} 未被 422 拦截：{resp.status_code}"

        # 正常终审（不传全部题目时自动将 AI 草案固化为 final_score）
        conf = client.post(
            f"/api/submissions/{sub['id']}/confirm",
            json={"question_scores": [], "teacher_comment": "初审确认"},
        )
        assert conf.status_code == 200
        assert conf.json()["final_total"] is not None
        assert conf.json()["confirmed_at"] is not None

        # 3. 同一学生重新提交答卷后，必须清空终审状态、总分、时间与评语
        resub = client.post(
            f"/api/assignments/{aid}/submissions",
            json={"student_no": sub["student_no"], "student_name": sub["student_name"], "page_image_ids": []},
        )
        assert resub.status_code == 200
        rd = resub.json()
        assert rd["review_status"] == "pending_ocr"
        assert rd["final_total"] is None
        assert rd["confirmed_at"] is None
        assert rd["teacher_comment"] == ""
    finally:
        login_rate_limiter.clear_all()
        app.dependency_overrides.clear()


def test_login_timing_equalization_against_user_enumeration(tmp_path: Path, monkeypatch):
    """验证不存在用户名与存在用户名密码错误时的响应耗时接近（杜绝计时枚举）。"""
    _setup_round6_client(tmp_path, monkeypatch)
    try:
        anon = TestClient(app)
        t0 = time.perf_counter()
        r_missing = anon.post("/api/auth/login", json={"username": "no_such_teacher", "password": "WrongPassword!"})
        dt_missing = time.perf_counter() - t0

        t0 = time.perf_counter()
        r_exists = anon.post("/api/auth/login", json={"username": "admin_r6", "password": "WrongPassword!"})
        dt_exists = time.perf_counter() - t0

        assert r_missing.status_code == 401
        assert r_exists.status_code == 401
        ratio = max(dt_missing, dt_exists) / max(1e-6, min(dt_missing, dt_exists))
        assert ratio < 2.5, f"登录计时差异过大（ratio={ratio:.2f}x），疑似存在账号枚举侧信道"
    finally:
        login_rate_limiter.clear_all()
        app.dependency_overrides.clear()


def test_unicode_minus_bit_limit_and_graceful_verifier_fallback(tmp_path: Path, monkeypatch):
    """验证 Unicode 负号兼容、64 位上限防护以及错误题参下整班批改优雅降级（不 500）。"""
    # 1. Unicode 数学负号与全角符号自动归一化
    assert parse_signed_fraction("−0.1101") == (1, "0", "1101")
    assert parse_signed_fraction("－0.1010") == (1, "0", "1010")
    assert parse_signed_fraction("＋0.0110") == (0, "0", "0110")

    # 2. 超 64 位恶意超长二进制串被拒绝
    try:
        parse_signed_fraction("+0." + "1" * 80)
        raise AssertionError("超长位宽未被拒绝")
    except ValueError:
        pass

    # 3. 题目配置了非法验算参数时，整班批改优雅转人工复核而非 500 崩溃
    client = _setup_round6_client(tmp_path, monkeypatch)
    try:
        a = client.post("/api/assignments", json={"title": "异常参数容错测试", "total_score": 30}).json()
        aid = a["id"]
        client.post(
            f"/api/assignments/{aid}/questions",
            json={
                "order_index": 1,
                "question_no": "Q1",
                "title": "错误配置的原码乘",
                "capability_tier": "L2_BINARY_VERTICAL",
                "max_score": 30,
                "verifier_plugin": "sign_mag_mul",
                "verifier_params_json": {"x": "NOT_BINARY", "y": "BAD"},
            },
        )
        client.post(
            f"/api/assignments/{aid}/submissions",
            json={"student_no": "202601", "student_name": "张小明", "page_image_ids": []},
        )
        gr = client.post(f"/api/assignments/{aid}/grade")
        assert gr.status_code == 200
        assert gr.json()["processed_count"] == 1
        rq = client.get(f"/api/assignments/{aid}/review-queue").json()
        g0 = rq["items"][0]["question_grades"][0]
        assert g0["needs_attention"] is True
        assert "异常" in g0["feedback"]
    finally:
        login_rate_limiter.clear_all()
        app.dependency_overrides.clear()
