"""
SmartGrader v2.2 第八轮深度边界与安全回归测试套件。
逐项验证：
1. Cache 验算器拒绝非 2 的幂块大小/行数及负数 Tag 位宽，防止产生非法负数标准位宽；
2. 学生手写总容量无法解析（如 '???invalid'）时，Cache 验算器优雅扣分并保留其余三格图框与标记项部分分（不整题 0 分崩溃）；
3. L3 题本地底图丢失时优雅降级且初评草案分严格封顶于 question.max_score；
4. 按 IP 维度的防撞库限流（轮换不同用户名连续失败 30 次触发 429）与防批量恶意注册限流（同 IP 15 次触发 429）。
"""

from pathlib import Path

from fastapi.testclient import TestClient
from sqlalchemy.orm import sessionmaker

from app.auth import ip_login_rate_limiter, login_rate_limiter, register_rate_limiter
from app.config import settings
from app.database import Base, build_engine, get_db
from app.main import app
from app.models import AssignmentQuestion, CapabilityTier, ImageAsset
from app.services.grading_engine import _grade_l3_circuit_drawing
from app.verifiers.router import verifier_router


def _clear_all_limiters() -> None:
    """清理全局限流器状态以保证测试用例互相隔离。"""
    login_rate_limiter.clear_all()
    ip_login_rate_limiter.clear_all()
    register_rate_limiter.clear_all()


def test_cache_verifier_geometry_validation_and_garbled_capacity_partial_credit():
    """验证 Cache 验算器拦截非法几何参数，并在总容量表达式乱码时保留图框与位宽部分分。"""
    for bad_params in [
        {"main_mem_addr_bits": 10, "word_size_bits": 32, "words_per_block": 4, "cache_data_words": 4096},
        {"main_mem_addr_bits": 32, "word_size_bits": 32, "words_per_block": 3, "cache_data_words": 4096},
        {"main_mem_addr_bits": 32, "word_size_bits": 32, "words_per_block": 0, "cache_data_words": 4096},
    ]:
        try:
            verifier_router.verify("cache_direct_map", bad_params)
            raise AssertionError(f"非法 Cache 参数未被拒绝：{bad_params}")
        except ValueError:
            pass

    # 学生图框、位宽、标记项全对，唯独总容量手写乱码 -> 仅扣总容量 6 分，保留 19/25 部分分
    report = verifier_router.verify(
        "cache_direct_map",
        {
            "main_mem_addr_bits": 32,
            "word_size_bits": 32,
            "words_per_block": 4,
            "cache_data_words": 4096,
            "write_back": True,
            "max_score": 25.0,
            "student_boxes": [
                {"label": "主存字块标记", "bits": 18},
                {"label": "Cache字块标记", "bits": 10},
                {"label": "字块内地址", "bits": 4},
            ],
            "student_tag_entry_bits": 20,
            "student_total_capacity": "148K?位",
        },
    )
    assert report.passed is False
    assert report.suggested_score == 19.0
    assert any(c.field_name == "total_capacity" and "无法自动解析" in c.message for c in report.checks)


def test_l3_missing_disk_image_graceful_and_score_capped_at_max(tmp_path: Path):
    """验证 L3 题底图文件缺失不崩溃，且自定义清单总分超过满分时初评分严格封顶于 max_score。"""
    q = AssignmentQuestion(
        id=1,
        assignment_id=1,
        order_index=4,
        question_no="Q4",
        title="电路图",
        capability_tier=CapabilityTier.L3_CIRCUIT_DRAWING.value,
        max_score=8.0,
        checklist_items_json=[
            {"id": "c1", "label": "芯片", "desc": "", "points": 6, "mode": "ai_precheck"},
            {"id": "c2", "label": "译码器", "desc": "", "points": 6, "mode": "ai_precheck"},
        ],
    )
    missing_asset = ImageAsset(
        sha256="b" * 64,
        original_filename="gone.webp",
        original_size_bytes=100,
        archive_size_bytes=50,
        width=100,
        height=100,
        archive_path=str(tmp_path / "missing_archive.webp"),
        ocr_path=str(tmp_path / "missing_ocr.webp"),
        preview_path=str(tmp_path / "missing_preview.webp"),
        thumb_path=str(tmp_path / "missing_thumb.webp"),
    )
    res = _grade_l3_circuit_drawing(
        q,
        "8片 16K×4 芯片与 2/4 译码器",
        missing_asset,
        [10.0, 10.0, 80.0, 80.0],
        (100, 100),
        tmp_path,
        submission_id=1,
    )
    assert res["score"] == 8.0
    assert res["cropped_diagram_path"] is None


def test_credential_stuffing_ip_limit_and_register_spam_limit(tmp_path: Path, monkeypatch):
    """验证轮换用户名撞库在同 IP 第 31 次触发 429，且恶意刷注册在第 16 次触发 429。"""
    _clear_all_limiters()
    monkeypatch.setattr(settings, "smartgrader_storage_dir", str(tmp_path / "storage"))
    eng = build_engine(f"sqlite:///{tmp_path / 'r8_limit.db'}")
    Base.metadata.create_all(bind=eng)
    Sess = sessionmaker(bind=eng, autoflush=False, autocommit=False, expire_on_commit=False)

    def _override():
        db = Sess()
        try:
            yield db
        finally:
            db.close()

    app.dependency_overrides[get_db] = _override
    try:
        client = TestClient(app)
        # 降低测试内迭代次数仅用于验证限流计数逻辑（不改变生产默认 600,000）
        monkeypatch.setattr("app.auth.PBKDF2_ITERATIONS", 1000)

        # 1. 同 IP 轮换 30 个不同用户名失败登录，第 31 次必须触发 IP 级防撞库 429
        for i in range(30):
            r = client.post("/api/auth/login", json={"username": f"probe_user_{i}", "password": "WrongPassword!"})
            assert r.status_code == 401
        blocked_stuffing = client.post("/api/auth/login", json={"username": "probe_user_999", "password": "WrongPassword!"})
        assert blocked_stuffing.status_code == 429

        # 2. 同 IP 连续刷注册 15 次后，第 16 次必须触发防刷注册 429
        for i in range(15):
            rr = client.post(
                "/api/auth/register",
                json={"username": f"spam_teacher_{i}", "display_name": f"刷号{i}", "password": "Password123!"},
            )
            assert rr.status_code == 200
        blocked_reg = client.post(
            "/api/auth/register",
            json={"username": "spam_teacher_16", "display_name": "刷号16", "password": "Password123!"},
        )
        assert blocked_reg.status_code == 429
    finally:
        _clear_all_limiters()
        app.dependency_overrides.clear()
