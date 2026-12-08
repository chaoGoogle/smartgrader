"""
SmartGrader v2.3 第十轮 API/数据层审计回归测试套件（api-audit 负责范围）。
逐项验证第十轮"只报不修"清单中已收敛修复的 6 个点：
1. 秒传授权 `_grant_asset_owner` 并发丢更新：两会话各自持旧读快照追加授权，最终列表须含全部教师；
2. 学生重提交后 AI 草案字段（ai_draft_total 与 grades 的草案/清单/裁切等）彻底复位，不再残留旧图草案；
3. 并发注册竞态：两请求同时见 user_count==0 时保留最早管理员、其余降级，全库恒为单管理员；
4. 裁切图协商缓存：max-age=0 + ETag + If-None-Match 命中 304，杜绝 24h 旧裁切图；
5. config 边长/质量/像素 ge/le 约束：负值/零值/越界在启动期即 ValidationError；
6. seed-408-demo 题号序列化为字符串（绕过 schema 的 cosmetic 规范化）。
"""

import threading
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

import pytest
from fastapi.testclient import TestClient
from pydantic import ValidationError
from sqlalchemy import select
from sqlalchemy.orm import sessionmaker

from app.auth import login_rate_limiter
from app.config import Settings, settings
from app.database import Base, build_engine, get_db
from app.main import app
from conftest import seed_shell_submissions
from app.models import ImageAsset, SubmissionQuestionGrade, TeacherUser
from app.services.image_pipeline import _grant_asset_owner


def _make_image_asset_row(sha: str, owners: list[int]) -> ImageAsset:
    """构造一条字段完整的图像资产行（供授权并发测试使用）。"""
    return ImageAsset(
        sha256=sha,
        original_filename="x.webp",
        original_size_bytes=100,
        archive_size_bytes=50,
        width=10,
        height=10,
        archive_path="a.webp",
        ocr_path="o.webp",
        preview_path="p.webp",
        thumb_path="t.webp",
        allowed_owner_ids_json=owners,
    )


def _setup_round10(tmp_path: Path, monkeypatch, db_name: str = "r10_test.db"):
    """构造独立 SQLite 测试库、存储目录与已登录管理员客户端（仿既有测试风格）。"""
    login_rate_limiter.clear_all()
    monkeypatch.setattr(settings, "smartgrader_storage_dir", str(tmp_path / "storage"))
    eng = build_engine(f"sqlite:///{tmp_path / db_name}")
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
        json={"username": "admin_r10", "display_name": "十轮审计管理员", "password": "Password123!"},
    )
    assert reg.status_code == 200
    return client, Sess


# =============================================================================
# ① 秒传授权并发丢更新
# =============================================================================


def test_grant_asset_owner_no_lost_update(tmp_path: Path):
    """两会话各持旧读快照追加授权：最终授权列表须包含全部教师（不再 last-writer-wins 丢授权）。"""
    eng = build_engine(f"sqlite:///{tmp_path / 'r10_grant.db'}")
    Base.metadata.create_all(bind=eng)
    Sess = sessionmaker(bind=eng, autoflush=False, autocommit=False, expire_on_commit=False)
    db1, db2 = Sess(), Sess()
    try:
        asset = _make_image_asset_row("c" * 64, [1])
        db1.add(asset)
        db1.commit()
        db1.refresh(asset)
        aid = asset.id

        # 两个会话各自加载同一资产（都读到陈旧 owners=[1]）
        a1 = db1.get(ImageAsset, aid)
        a2 = db2.get(ImageAsset, aid)
        assert a1.allowed_owner_ids_json == [1]
        assert a2.allowed_owner_ids_json == [1]

        # 先后为教师 2、教师 3 追加授权
        _grant_asset_owner(db1, a1, 2)
        _grant_asset_owner(db2, a2, 3)

        db3 = Sess()
        try:
            final = db3.execute(
                select(ImageAsset).where(ImageAsset.id == aid)
            ).scalar_one().allowed_owner_ids_json
            assert set(final) >= {1, 2, 3}, f"授权丢失：{final}"
        finally:
            db3.close()
    finally:
        db1.close()
        db2.close()
        eng.dispose()


# =============================================================================
# ② 重提交草案字段复位
# =============================================================================


def test_resubmit_clears_stale_ai_draft_fields(tmp_path: Path, monkeypatch):
    """学生重传照片后，ai_draft_total 与 grades 草案/清单/裁切字段全部复位，不再残留旧图草案。"""
    client, Sess = _setup_round10(tmp_path, monkeypatch)
    try:
        seed = client.post("/api/assignments/seed-408-demo").json()
        aid = seed["id"]
        seed_shell_submissions(client, aid)
        sub = client.get(f"/api/assignments/{aid}/review-queue").json()["items"][0]
        # 初评后应存在非空草案字段
        assert sub["ai_draft_total"] > 0.0
        assert sub["question_grades"][0]["feedback"] != ""

        # 直接给首条 grade 写入裁切图路径，验证该字段也被复位
        db = Sess()
        try:
            crop_file = tmp_path / "storage" / "crops" / "seed_crop.webp"
            crop_file.parent.mkdir(parents=True, exist_ok=True)
            crop_file.write_bytes(b"RIFF0000WEBP0000")
            first_grade = db.execute(
                select(SubmissionQuestionGrade)
                .where(SubmissionQuestionGrade.submission_id == sub["id"])
            ).scalars().first()
            first_grade.cropped_diagram_path = str(crop_file)
            db.commit()
        finally:
            db.close()

        resub = client.post(
            f"/api/assignments/{aid}/submissions",
            json={"student_no": sub["student_no"], "student_name": sub["student_name"], "page_image_ids": []},
        ).json()
        assert resub["review_status"] == "pending_ocr"
        assert resub["ai_draft_total"] == 0.0
        assert resub["final_total"] is None
        for g in resub["question_grades"]:
            assert g["ai_draft_score"] == 0.0
            assert g["needs_attention"] is False
            assert g["attention_reason"] == ""
            assert g["feedback"] == ""
            assert g["checklist_state_json"] == []
            assert g["extracted_content_json"] == {}
            assert g["verifier_diff_json"] == {}
            assert g["cropped_diagram_url"] is None
    finally:
        app.dependency_overrides.clear()


# =============================================================================
# ③ 并发注册竞态单管理员
# =============================================================================


def test_concurrent_register_yields_single_admin(tmp_path: Path, monkeypatch):
    """两请求并发注册同时见 user_count==0：保留最早管理员、其余降级，全库恒为单管理员。"""
    monkeypatch.setattr(settings, "smartgrader_storage_dir", str(tmp_path / "storage"))
    eng = build_engine(f"sqlite:///{tmp_path / 'r10_reg.db'}")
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
        c1, c2 = TestClient(app), TestClient(app)
        barrier = threading.Barrier(2)

        def _reg(cli, uname: str):
            barrier.wait()
            return cli.post(
                "/api/auth/register",
                json={"username": uname, "display_name": uname, "password": "Password123!"},
            )

        with ThreadPoolExecutor(max_workers=2) as pool:
            f1 = pool.submit(_reg, c1, "race_u1")
            f2 = pool.submit(_reg, c2, "race_u2")
            r1, r2 = f1.result(), f2.result()

        assert r1.status_code == 200 and r2.status_code == 200
        roles = {r1.json()["user"]["role"], r2.json()["user"]["role"]}
        assert roles == {"admin", "teacher"}, f"并发注册角色异常：{roles}"

        db = Sess()
        try:
            admins = db.execute(
                select(TeacherUser).where(TeacherUser.role == "admin")
            ).scalars().all()
            assert len(admins) == 1, f"管理员不唯一：{[a.id for a in admins]}"
        finally:
            db.close()
    finally:
        app.dependency_overrides.clear()


# =============================================================================
# ④ 裁切图 ETag/304 协商缓存
# =============================================================================


def test_cropped_diagram_etag_304_revalidation(tmp_path: Path, monkeypatch):
    """裁切图改用 max-age=0 + ETag 协商缓存：If-None-Match 命中返回 304，杜绝 24h 旧裁切图。"""
    client, Sess = _setup_round10(tmp_path, monkeypatch, db_name="r10_crop.db")
    try:
        seed = client.post("/api/assignments/seed-408-demo").json()
        aid = seed["id"]
        seed_shell_submissions(client, aid)
        queue = client.get(f"/api/assignments/{aid}/review-queue").json()
        grade_id = queue["items"][0]["question_grades"][0]["id"]

        # 写入真实裁切图文件并挂载到该 grade
        crop_file = tmp_path / "storage" / "crops" / "crop.webp"
        crop_file.parent.mkdir(parents=True, exist_ok=True)
        crop_file.write_bytes(b"RIFF0000WEBP0000")
        db = Sess()
        try:
            grade = db.get(SubmissionQuestionGrade, grade_id)
            grade.cropped_diagram_path = str(crop_file)
            db.commit()
        finally:
            db.close()

        r1 = client.get(f"/api/grades/{grade_id}/cropped-diagram")
        assert r1.status_code == 200
        cc = r1.headers.get("cache-control", "")
        assert "max-age=0" in cc and "must-revalidate" in cc
        assert "max-age=86400" not in cc
        etag = r1.headers.get("etag")
        assert etag

        # ETag 命中 → 304 零正文
        r2 = client.get(f"/api/grades/{grade_id}/cropped-diagram", headers={"If-None-Match": etag})
        assert r2.status_code == 304
        assert r2.content == b""
    finally:
        app.dependency_overrides.clear()


# =============================================================================
# ⑤ config 边长/质量/像素约束
# =============================================================================


def test_config_edge_and_quality_constraints_fail_fast():
    """边长/质量/像素的负值、零值与越界在 Settings 实例化期即 ValidationError（快于上传 400）。"""
    with pytest.raises(ValidationError):
        Settings(image_archive_max_edge=0)
    with pytest.raises(ValidationError):
        Settings(image_ocr_max_edge=-1)
    with pytest.raises(ValidationError):
        Settings(image_preview_max_edge=-5)
    with pytest.raises(ValidationError):
        Settings(image_thumb_max_edge=0)
    with pytest.raises(ValidationError):
        Settings(max_image_pixels=0)
    with pytest.raises(ValidationError):
        Settings(image_webp_quality=0)
    with pytest.raises(ValidationError):
        Settings(image_webp_quality=101)

    # 合法边界值正常通过
    ok = Settings(image_archive_max_edge=16, image_webp_quality=100, max_image_pixels=1)
    assert ok.image_archive_max_edge == 16
    assert ok.image_webp_quality == 100
    assert ok.max_image_pixels == 1


# =============================================================================
# ⑥ seed 题号字符串化
# =============================================================================


def test_seed_question_no_serialized_as_string(tmp_path: Path, monkeypatch):
    """seed-408-demo 题号（第 N 题）绕过 schema 直插 ORM，序列化后必须是字符串题号而非 int。"""
    client, _ = _setup_round10(tmp_path, monkeypatch, db_name="r10_seed.db")
    try:
        seed = client.post("/api/assignments/seed-408-demo").json()
        aid = seed["id"]
        detail = client.get(f"/api/assignments/{aid}").json()
        qnos = [q["question_no"] for q in detail["questions"]]
        assert qnos == ["第 1 题", "第 2 题（原18题）", "第 3 题（原码乘）", "第 4 题（图 3.13）"]
        assert all(isinstance(x, str) for x in qnos)
        # order_index 才是 int（逐题序号），与题号字符串互不串位
        order_indexes = [q["order_index"] for q in detail["questions"]]
        assert order_indexes == [1, 2, 3, 4]
    finally:
        app.dependency_overrides.clear()