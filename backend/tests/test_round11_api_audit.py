"""
SmartGrader v2.3 第十一轮 API/数据层收尾扫描回归测试套件（api-audit 负责范围）。
验证项（第九/十轮修复的新鲜眼睛回归 + 快速路径补强）：
1. `_grant_asset_owner` 已授权快速路径：内存授权列表含本人（重传自己的图）时直接返回、
   不额外开事务，且与新所有者的"重读+有界重试"慢路径正确共存，多教师授权仍完全收敛；
2. 端到端：管理员首传 → 重传同图（快速路径秒传）→ 教师 B 上传同图（慢路径授权），
   三次命中同一资产、各自预览均可访问，快速路径不破坏跨租户收敛。
"""

import io
from pathlib import Path

from fastapi.testclient import TestClient
from PIL import Image, ImageDraw
from sqlalchemy import select
from sqlalchemy.orm import sessionmaker

from app.auth import login_rate_limiter
from app.config import settings
from app.database import Base, build_engine, get_db
from app.main import app
from app.models import ImageAsset
from app.services.image_pipeline import _grant_asset_owner


def _make_png() -> bytes:
    """生成测试用 PNG 字节流。"""
    im = Image.new("RGB", (320, 240), (240, 245, 250))
    ImageDraw.Draw(im).rectangle([10, 10, 310, 230], outline=(30, 64, 175), width=3)
    buf = io.BytesIO()
    im.save(buf, format="PNG")
    return buf.getvalue()


def _setup_round11(tmp_path: Path, monkeypatch, db_name: str = "r11_test.db"):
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
        json={"username": "admin_r11", "display_name": "十一轮管理员", "password": "Password123!"},
    )
    assert reg.status_code == 200
    return client, Sess, eng


def test_grant_fast_path_and_slow_path_converge(tmp_path: Path, monkeypatch):
    """已授权快速路径（内存列表含本人）与新所有者慢路径共存，多教师授权完全收敛。"""
    client, Sess, eng = _setup_round11(tmp_path, monkeypatch)
    try:
        db = Sess()
        try:
            asset = ImageAsset(
                sha256="d" * 64,
                original_filename="x.webp",
                original_size_bytes=100,
                archive_size_bytes=50,
                width=10,
                height=10,
                archive_path="a",
                ocr_path="o",
                preview_path="p",
                thumb_path="t",
                allowed_owner_ids_json=[1],
            )
            db.add(asset)
            db.commit()
            db.refresh(asset)
            aid = asset.id
        finally:
            db.close()

        # 快速路径：教师 1 已在授权列表 → 直接返回，列表保持 [1] 不变
        db1 = Sess()
        a1 = db1.get(ImageAsset, aid)
        _grant_asset_owner(db1, a1, 1)
        assert a1.allowed_owner_ids_json == [1]
        db1.close()

        # 慢路径：教师 2 为新所有者 → 重读 + 追加 → 收敛含 {1,2}
        db2 = Sess()
        a2 = db2.get(ImageAsset, aid)
        _grant_asset_owner(db2, a2, 2)
        db2.close()

        db3 = Sess()
        try:
            final = (
                db3.execute(select(ImageAsset).where(ImageAsset.id == aid))
                .scalar_one()
                .allowed_owner_ids_json
            )
            assert set(final) >= {1, 2}, f"授权未收敛：{final}"
        finally:
            db3.close()
    finally:
        app.dependency_overrides.clear()
        eng.dispose()


def test_reupload_dedup_fast_path_and_multi_teacher_access(tmp_path: Path, monkeypatch):
    """端到端：管理员首传→重传同图（快速路径）→教师 B 上传同图（慢路径授权），同一资产且均可访问。"""
    client, Sess, eng = _setup_round11(tmp_path, monkeypatch, db_name="r11_e2e.db")
    try:
        png = _make_png()
        up1 = client.post("/api/images/upload", files={"file": ("a.png", png, "image/png")}).json()
        assert up1["deduplicated"] is False

        # 管理员重传同图 → 快速路径秒传（命中同一资产）
        up2 = client.post("/api/images/upload", files={"file": ("a2.png", png, "image/png")}).json()
        assert up2["deduplicated"] is True
        assert up2["asset_id"] == up1["asset_id"]

        # 教师 B 上传同图 → 慢路径授权（命中同一资产并获得访问权）
        tb = TestClient(app)
        rb = tb.post(
            "/api/auth/register",
            json={"username": "r11_teacher_b", "display_name": "B老师", "password": "Password123!"},
        )
        assert rb.status_code == 200
        up3 = tb.post("/api/images/upload", files={"file": ("a3.png", png, "image/png")}).json()
        assert up3["deduplicated"] is True
        assert up3["asset_id"] == up1["asset_id"]

        # 管理员与教师 B 均可访问同一资产
        assert client.get(f"/api/images/{up1['asset_id']}/preview").status_code == 200
        assert tb.get(f"/api/images/{up1['asset_id']}/preview").status_code == 200
    finally:
        app.dependency_overrides.clear()
        eng.dispose()