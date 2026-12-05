"""
大图视觉无损瘦身、SHA-256 内容去重秒传与三档按需派生流水线（PRD v2.2 第 7.3 节）。

优先采用底层基于 libvips 的 pyvips 流式处理（内存占用极低、支持自动 EXIF 旋正与高质 WebP），
在无 libvips 的环境下自动平滑回退至 Pillow。
派生档位：
- archive.webp : 长边 ≤ 2560px，WebP Q92（永久底图、放大镜、局部 ROI 重裁）
- ocr.webp     : 长边 ≤ 2048px，WebP Q90（匹配 PaddleOCR-VL 最佳分辨率甜点区）
- preview.webp : 长边 ≤ 1280px，WebP Q86（复核台首屏与切卷 30ms 秒开）
- thumb.webp   : 长边 ≤ 320px，WebP Q82（任务与待审队列缩略图）
"""

from __future__ import annotations

import hashlib
import io
from dataclasses import dataclass
from pathlib import Path
from typing import Optional

from PIL import Image, ImageOps
from sqlalchemy import select
from sqlalchemy.orm import Session

from app.config import settings
from app.models import ImageAsset

try:
    import pyvips  # type: ignore

    HAS_PYVIPS = True
except Exception:
    pyvips = None
    HAS_PYVIPS = False


@dataclass(slots=True)
class ImageIngestResult:
    """单张图片入库与派生结果摘要。"""

    asset: ImageAsset
    deduplicated: bool
    engine: str
    saved_ratio: float


def compute_sha256(raw_bytes: bytes) -> str:
    """计算图像字节流的小写 SHA-256 哈希，用于内容寻址去重与秒传。"""
    return hashlib.sha256(raw_bytes).hexdigest()


def _save_variant_pyvips(
    src_bytes: bytes,
    max_edge: int,
    quality: int,
    dest_path: Path,
) -> tuple[int, int]:
    """使用 pyvips 流式旋正、等比限宽并输出高质 WebP（不放大原图）。"""
    img = pyvips.Image.new_from_buffer(src_bytes, "")
    # 自动按 EXIF 方向旋正并剥离冗余方向标签
    img = img.autorot()
    long_edge = max(img.width, img.height)
    if long_edge > max_edge:
        scale = max_edge / float(long_edge)
        img = img.resize(scale, kernel="lanczos3")
    dest_path.parent.mkdir(parents=True, exist_ok=True)
    # effort=4 兼顾压缩率与吞吐，strip=True 剥离无用 EXIF 缩略图与冗余元信息
    img.write_to_file(f"{dest_path}[Q={quality},effort=4,strip=true]")
    return int(img.width), int(img.height)


def _save_variant_pillow(
    src_bytes: bytes,
    max_edge: int,
    quality: int,
    dest_path: Path,
) -> tuple[int, int]:
    """Pillow 兜底实现：EXIF 旋正、Lanczos 缩放并保存视觉无损 WebP。"""
    with Image.open(io.BytesIO(src_bytes)) as raw_im:
        im = ImageOps.exif_transpose(raw_im)
        if im.mode not in ("RGB", "RGBA"):
            im = im.convert("RGB")
        long_edge = max(im.width, im.height)
        if long_edge > max_edge:
            scale = max_edge / float(long_edge)
            new_size = (max(1, round(im.width * scale)), max(1, round(im.height * scale)))
            im = im.resize(new_size, Image.Resampling.LANCZOS)
        dest_path.parent.mkdir(parents=True, exist_ok=True)
        im.save(dest_path, format="WEBP", quality=quality, method=4)
        return int(im.width), int(im.height)


def ingest_image(
    db: Session,
    raw_bytes: bytes,
    original_filename: str,
    storage_dir: Optional[Path] = None,
) -> ImageIngestResult:
    """
    接收上传图片字节流：
    1. 先查 SHA-256 哈希，命中则直接秒传复用已有资产；
    2. 未命中则派生 archive/ocr/preview/thumb 四档 WebP 并落库。
    """
    sha = compute_sha256(raw_bytes)
    existing = db.execute(select(ImageAsset).where(ImageAsset.sha256 == sha)).scalar_one_or_none()
    if existing is not None:
        saved = 1.0 - (existing.archive_size_bytes / max(1, existing.original_size_bytes))
        return ImageIngestResult(
            asset=existing,
            deduplicated=True,
            engine="dedup_cache",
            saved_ratio=round(max(0.0, saved), 4),
        )

    root = (storage_dir or Path(settings.smartgrader_storage_dir)).resolve()
    asset_dir = root / "assets" / sha[:2] / sha
    archive_path = asset_dir / "archive.webp"
    ocr_path = asset_dir / "ocr.webp"
    preview_path = asset_dir / "preview.webp"
    thumb_path = asset_dir / "thumb.webp"

    save_fn = _save_variant_pyvips if HAS_PYVIPS else _save_variant_pillow
    engine_name = "pyvips" if HAS_PYVIPS else "pillow"

    width, height = save_fn(raw_bytes, settings.image_archive_max_edge, settings.image_webp_quality, archive_path)
    # 后续小档直接基于已旋正的 archive.webp 派生，避免重复解码超大原图
    archive_bytes = archive_path.read_bytes()
    save_fn(archive_bytes, settings.image_ocr_max_edge, 90, ocr_path)
    save_fn(archive_bytes, settings.image_preview_max_edge, 86, preview_path)
    save_fn(archive_bytes, settings.image_thumb_max_edge, 82, thumb_path)

    archive_size = archive_path.stat().st_size
    asset = ImageAsset(
        sha256=sha,
        original_filename=Path(original_filename).name[:255] or "upload.webp",
        original_size_bytes=len(raw_bytes),
        archive_size_bytes=archive_size,
        width=width,
        height=height,
        archive_path=str(archive_path),
        ocr_path=str(ocr_path),
        preview_path=str(preview_path),
        thumb_path=str(thumb_path),
    )
    db.add(asset)
    db.commit()
    db.refresh(asset)

    saved_ratio = round(max(0.0, 1.0 - (archive_size / max(1, len(raw_bytes)))), 4)
    return ImageIngestResult(
        asset=asset,
        deduplicated=False,
        engine=engine_name,
        saved_ratio=saved_ratio,
    )


def crop_roi_from_archive(
    archive_path: str | Path,
    bbox: list[float],
    dest_path: str | Path,
    *,
    padding_px: int = 16,
    source_width: Optional[int] = None,
    source_height: Optional[int] = None,
) -> Path:
    """
    从永久归档高清底图（archive.webp）按坐标框精准裁切局部 ROI（用于 L3 手绘电路图放大或 L2 模糊行重识别）。
    若传入的 bbox 源自缩小的 OCR 图，可通过 source_width/source_height 自动按比例映射回归档高清坐标。
    """
    src = Path(archive_path)
    dest = Path(dest_path)
    dest.parent.mkdir(parents=True, exist_ok=True)

    with Image.open(src) as im:
        aw, ah = im.width, im.height
        sx = (aw / float(source_width)) if source_width and source_width > 0 else 1.0
        sy = (ah / float(source_height)) if source_height and source_height > 0 else 1.0

        x1 = max(0, int(round(bbox[0] * sx)) - padding_px)
        y1 = max(0, int(round(bbox[1] * sy)) - padding_px)
        x2 = min(aw, int(round(bbox[2] * sx)) + padding_px)
        y2 = min(ah, int(round(bbox[3] * sy)) + padding_px)
        if x2 <= x1 or y2 <= y1:
            x1, y1, x2, y2 = 0, 0, aw, ah

        cropped = im.crop((x1, y1, x2, y2))
        cropped.save(dest, format="WEBP", quality=92, method=4)
    return dest
