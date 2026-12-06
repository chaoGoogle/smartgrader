"""
大图视觉无损瘦身、SHA-256 去重秒传与 ROI 高清裁切单元测试。
"""

import io
from pathlib import Path

from PIL import Image, ImageDraw
from sqlalchemy import create_engine
from sqlalchemy.orm import sessionmaker

from app.database import Base
from app.services.image_pipeline import (
    _save_variant_pyvips,
    crop_roi_from_archive,
    ingest_image,
)


def _make_db():
    """创建内存 SQLite 测试会话。"""
    engine = create_engine("sqlite:///:memory:", future=True)
    Base.metadata.create_all(bind=engine)
    return sessionmaker(bind=engine, autoflush=False, autocommit=False)()


def _make_sample_image_bytes(width: int, height: int, fmt: str = "PNG") -> bytes:
    """生成模拟手写线条的测试图像字节流。"""
    im = Image.new("RGB", (width, height), (252, 250, 245))
    draw = ImageDraw.Draw(im)
    # 绘制模拟手写笔迹与电路边框
    draw.rectangle([80, 80, width - 80, height - 80], outline=(30, 58, 138), width=4)
    for y in range(200, height - 200, 120):
        draw.line([(120, y), (width - 120, y)], fill=(30, 58, 138), width=3)
    buf = io.BytesIO()
    im.save(buf, format=fmt)
    return buf.getvalue()


def test_large_image_slimmed_and_derived_into_four_tiers(tmp_path: Path):
    """验证 4000x3000 大图经无损瘦身后长边封顶 2560px 且生成四档 WebP。"""
    db = _make_db()
    try:
        raw = _make_sample_image_bytes(4000, 3000, fmt="BMP")
        res = ingest_image(db, raw, "exam_4000x3000.bmp", storage_dir=tmp_path)

        assert res.deduplicated is False
        # engine 标签必须反映真正解码归档底图的引擎：pyvips 不识别 BMP 时降级 Pillow，不得误报 pyvips
        try:
            _save_variant_pyvips(raw, 320, 90, tmp_path / "engine_probe.webp")
            can_pyvips_load_bmp = True
        except Exception:
            can_pyvips_load_bmp = False
        assert res.engine == ("pyvips" if can_pyvips_load_bmp else "pillow")
        assert res.asset.width == 2560
        assert res.asset.height == 1920
        assert res.saved_ratio > 0.90

        # 验证四档派生图均存在且分辨率符合配置上限
        with Image.open(res.asset.ocr_path) as ocr_im:
            assert max(ocr_im.width, ocr_im.height) == 2048
        with Image.open(res.asset.preview_path) as prev_im:
            assert max(prev_im.width, prev_im.height) == 1280
        with Image.open(res.asset.thumb_path) as thumb_im:
            assert max(thumb_im.width, thumb_im.height) == 320
    finally:
        db.close()


def test_small_image_not_upscaled_and_sha256_dedup_hits(tmp_path: Path):
    """验证 ≤2560px 图像不被放大，且重复上传触发 SHA-256 秒传去重。"""
    db = _make_db()
    try:
        raw = _make_sample_image_bytes(1600, 1200, fmt="PNG")
        first = ingest_image(db, raw, "page1.png", storage_dir=tmp_path)
        second = ingest_image(db, raw, "page1_dup.png", storage_dir=tmp_path)

        assert first.asset.width == 1600
        assert first.asset.height == 1200
        assert second.deduplicated is True
        assert second.asset.id == first.asset.id
    finally:
        db.close()


def test_roi_crop_maps_ocr_bbox_back_to_archive_resolution(tmp_path: Path):
    """验证从 OCR 坐标框映射回归档高清底图并准确裁切 ROI 区域。"""
    db = _make_db()
    try:
        raw = _make_sample_image_bytes(3200, 2400, fmt="PNG")
        res = ingest_image(db, raw, "circuit.png", storage_dir=tmp_path)
        # 归档图应为 2560x1920；假设 OCR 图为 1280x960（比例 2x）
        dest = tmp_path / "roi_circuit.webp"
        crop_roi_from_archive(
            res.asset.archive_path,
            bbox=[100.0, 100.0, 500.0, 400.0],
            dest_path=dest,
            padding_px=0,
            source_width=1280,
            source_height=960,
        )
        assert dest.exists()
        with Image.open(dest) as cropped:
            assert cropped.width == 800
            assert cropped.height == 600
    finally:
        db.close()
