"""
大图视觉无损瘦身、SHA-256 内容去重秒传与三档按需派生流水线（PRD v2.2 第 7.3 节）。

安全与并发加固：
- 防解压炸弹：限制单图最大像素为 settings.max_image_pixels（默认 40MP）；
- 多租户图片归属隔离：记录上传教师 ID 列表（allowed_owner_ids_json），秒传复用磁盘文件同时隔离未上传该图的租户访问；
- 线程安全分离：CPU 密集型的 pyvips 四档编码在独立线程池执行（不接触 SQLAlchemy Session），
  数据库查重与写库严格留在请求主线程执行，杜绝并发上传跨线程 Session 竞争。
"""

from __future__ import annotations

import asyncio
import hashlib
import io
import os
import time
import uuid
from dataclasses import dataclass
from pathlib import Path
from typing import Optional

from PIL import Image, ImageOps
from sqlalchemy import select, text
from sqlalchemy.exc import IntegrityError
from sqlalchemy.orm import Session

from app.config import settings
from app.models import ImageAsset

# 严格限制 Pillow 解码像素上限，防止恶意构造的图像解压炸弹导致 OOM
Image.MAX_IMAGE_PIXELS = settings.max_image_pixels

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


@dataclass(slots=True)
class EncodedVariants:
    """纯 CPU/磁盘四档编码结果（线程安全，不持有任何数据库会话）。"""

    width: int
    height: int
    archive_size: int
    archive_path: str
    ocr_path: str
    preview_path: str
    thumb_path: str
    engine: str


def compute_sha256(raw_bytes: bytes) -> str:
    """计算图像字节流的小写 SHA-256 哈希，用于内容寻址去重与秒传。"""
    return hashlib.sha256(raw_bytes).hexdigest()


def _grant_asset_owner(db: Session, asset: ImageAsset, owner_id: int | None) -> None:
    """在秒传命中时为当前上传教师追加图片资产访问授权（防跨租户 IDOR）。"""
    if owner_id is None:
        return
    # 已授权快速路径：授权列表只增不减，内存值含本人即可信，
    # 免去 BEGIN IMMEDIATE/refresh/commit 的额外事务开销（教师重传自己的图走此路）
    if owner_id in (asset.allowed_owner_ids_json or []):
        return
    # 先结束秒传命中 SELECT 的陈旧读事务：WAL 快照隔离可能把读快照定格在并发提交之前，
    # 直接拿旧列表追加会 last-writer-wins 丢掉其他教师的授权；
    # 新事务内重读再追加，SQLite 下用 BEGIN IMMEDIATE 持写锁使读-改-写完全收敛，
    # 若仍被并发提交覆盖则下一轮有界重试补写。
    db.commit()
    for _attempt in range(3):
        if db.get_bind().dialect.name == "sqlite":
            db.execute(text("BEGIN IMMEDIATE"))
        db.refresh(asset)
        owners = list(asset.allowed_owner_ids_json or [])
        if owner_id in owners:
            # 命中即返回：须提交释放 BEGIN IMMEDIATE 持有的写锁，否则阻塞后续会话
            db.commit()
            return
        owners.append(owner_id)
        asset.allowed_owner_ids_json = owners
        db.commit()
    db.refresh(asset)


def _read_bytes_retry(path: Path, attempts: int = 8) -> bytes:
    """读取派生图字节；Windows 下文件处于 replace 删除挂起态（Errno 13）时短暂退避重试。"""
    for attempt in range(attempts):
        try:
            return path.read_bytes()
        except PermissionError:
            if attempt == attempts - 1:
                raise
            time.sleep(0.003 * (attempt + 1))
    raise RuntimeError("unreachable")


def _atomic_replace(tmp_path: Path, dest_path: Path, attempts: int = 6) -> None:
    """os.replace 原子落盘；Windows 下目标文件被并发读句柄占用（WinError 5）时短暂退避重试。"""
    for attempt in range(attempts):
        try:
            os.replace(tmp_path, dest_path)
            return
        except PermissionError:
            if attempt == attempts - 1:
                raise
            time.sleep(0.004 * (attempt + 1))


def _save_variant_pyvips(
    src_bytes: bytes,
    max_edge: int,
    quality: int,
    dest_path: Path,
) -> tuple[int, int]:
    """使用 pyvips 流式旋正、像素安全校验、等比限宽并输出高质 WebP（不放大原图）。"""
    img = pyvips.Image.new_from_buffer(src_bytes, "")
    if img.width * img.height > settings.max_image_pixels:
        raise ValueError(f"图像总像素 {img.width}x{img.height} 超出安全上限")
    img = img.autorot()
    long_edge = max(img.width, img.height)
    if long_edge > max_edge:
        scale = max_edge / float(long_edge)
        img = img.resize(scale, kernel="lanczos3")
    dest_path.parent.mkdir(parents=True, exist_ok=True)
    # 同 sha 并发上传会写同一目录：先写唯一临时文件再原子 replace，杜绝 read_bytes 读到半截 WebP
    tmp_path = dest_path.with_name(f"{dest_path.stem}.{uuid.uuid4().hex}.webp")
    try:
        img.write_to_file(f"{tmp_path}[Q={quality},effort=3,strip=true]")
        _atomic_replace(tmp_path, dest_path)
    except Exception:
        tmp_path.unlink(missing_ok=True)
        raise
    return int(img.width), int(img.height)


def _save_variant_pillow(
    src_bytes: bytes,
    max_edge: int,
    quality: int,
    dest_path: Path,
) -> tuple[int, int]:
    """Pillow 兜底实现：EXIF 旋正、Lanczos 缩放并保存视觉无损 WebP。"""
    with Image.open(io.BytesIO(src_bytes)) as raw_im:
        if raw_im.width * raw_im.height > settings.max_image_pixels:
            raise ValueError(f"图像总像素 {raw_im.width}x{raw_im.height} 超出安全上限")
        im = ImageOps.exif_transpose(raw_im)
        if im.mode not in ("RGB", "RGBA"):
            im = im.convert("RGB")
        long_edge = max(im.width, im.height)
        if long_edge > max_edge:
            scale = max_edge / float(long_edge)
            new_size = (max(1, round(im.width * scale)), max(1, round(im.height * scale)))
            im = im.resize(new_size, Image.Resampling.LANCZOS)
        dest_path.parent.mkdir(parents=True, exist_ok=True)
        tmp_path = dest_path.with_name(f"{dest_path.stem}.{uuid.uuid4().hex}.webp")
        try:
            im.save(tmp_path, format="WEBP", quality=quality, method=3)
            _atomic_replace(tmp_path, dest_path)
        except Exception:
            tmp_path.unlink(missing_ok=True)
            raise
        return int(im.width), int(im.height)


def _save_variant_auto(
    src_bytes: bytes,
    max_edge: int,
    quality: int,
    dest_path: Path,
) -> tuple[int, int, str]:
    """pyvips 优先；libvips 不识别的格式（如 BMP，缺 ImageMagick 时）逐图降级 Pillow 兜底。

    返回 (宽, 高, 实际编码引擎名)——引擎名必须反映真正完成解码的引擎，
    否则 BMP 降级 Pillow 时资产元数据会误报 "pyvips"。
    """
    if HAS_PYVIPS:
        try:
            w, h = _save_variant_pyvips(src_bytes, max_edge, quality, dest_path)
            return w, h, "pyvips"
        except pyvips.error.Error:
            pass
    w, h = _save_variant_pillow(src_bytes, max_edge, quality, dest_path)
    return w, h, "pillow"


def encode_four_variants(raw_bytes: bytes, sha: str, storage_root: Path) -> EncodedVariants:
    """
    纯 CPU 与磁盘图像四档派生函数（完全线程安全，可在 asyncio.to_thread 中并发执行）。
    遇到损坏或截断图像时抛出清晰 ValueError（映射 HTTP 400）。
    """
    asset_dir = storage_root / "assets" / sha[:2] / sha
    archive_path = asset_dir / "archive.webp"
    ocr_path = asset_dir / "ocr.webp"
    preview_path = asset_dir / "preview.webp"
    thumb_path = asset_dir / "thumb.webp"

    save_fn = _save_variant_auto

    try:
        # 引擎名取自真正解码归档底图的那一次调用（pyvips 不识别格式降级 Pillow 时不再误报）
        width, height, engine_name = save_fn(
            raw_bytes, settings.image_archive_max_edge, settings.image_webp_quality, archive_path
        )
        archive_bytes = _read_bytes_retry(archive_path)
        save_fn(archive_bytes, settings.image_ocr_max_edge, 90, ocr_path)
        save_fn(archive_bytes, settings.image_preview_max_edge, 86, preview_path)
        save_fn(archive_bytes, settings.image_thumb_max_edge, 82, thumb_path)
    except ValueError:
        raise
    except Exception as exc:
        raise ValueError(f"图片文件已损坏或无法正常解码：{exc}") from exc

    return EncodedVariants(
        width=width,
        height=height,
        archive_size=archive_path.stat().st_size,
        archive_path=str(archive_path),
        ocr_path=str(ocr_path),
        preview_path=str(preview_path),
        thumb_path=str(thumb_path),
        engine=engine_name,
    )


def _commit_encoded_asset(
    db: Session,
    sha: str,
    raw_size: int,
    original_filename: str,
    encoded: EncodedVariants,
    owner_id: int | None = None,
) -> ImageIngestResult:
    """在请求主线程将编码后的四档图元数据写入数据库，并发重复提交时自动回查复用并补充授权。"""
    asset = ImageAsset(
        sha256=sha,
        original_filename=Path(original_filename).name[:255] or "upload.webp",
        original_size_bytes=raw_size,
        archive_size_bytes=encoded.archive_size,
        width=encoded.width,
        height=encoded.height,
        archive_path=encoded.archive_path,
        ocr_path=encoded.ocr_path,
        preview_path=encoded.preview_path,
        thumb_path=encoded.thumb_path,
        allowed_owner_ids_json=[owner_id] if owner_id is not None else [],
    )
    db.add(asset)
    try:
        db.commit()
        db.refresh(asset)
    except IntegrityError:
        db.rollback()
        existing = db.execute(select(ImageAsset).where(ImageAsset.sha256 == sha)).scalar_one()
        _grant_asset_owner(db, existing, owner_id)
        saved = 1.0 - (existing.archive_size_bytes / max(1, existing.original_size_bytes))
        return ImageIngestResult(
            asset=existing,
            deduplicated=True,
            engine="dedup_cache",
            saved_ratio=round(max(0.0, saved), 4),
        )

    saved_ratio = round(max(0.0, 1.0 - (encoded.archive_size / max(1, raw_size))), 4)
    return ImageIngestResult(
        asset=asset,
        deduplicated=False,
        engine=encoded.engine,
        saved_ratio=saved_ratio,
    )


def ingest_image(
    db: Session,
    raw_bytes: bytes,
    original_filename: str,
    storage_dir: Optional[Path] = None,
    *,
    owner_id: int | None = None,
) -> ImageIngestResult:
    """同步版入库接口（供单元测试与脚本调用）。"""
    sha = compute_sha256(raw_bytes)
    existing = db.execute(select(ImageAsset).where(ImageAsset.sha256 == sha)).scalar_one_or_none()
    if existing is not None:
        _grant_asset_owner(db, existing, owner_id)
        saved = 1.0 - (existing.archive_size_bytes / max(1, existing.original_size_bytes))
        return ImageIngestResult(
            asset=existing,
            deduplicated=True,
            engine="dedup_cache",
            saved_ratio=round(max(0.0, saved), 4),
        )

    root = (storage_dir or Path(settings.smartgrader_storage_dir)).resolve()
    encoded = encode_four_variants(raw_bytes, sha, root)
    return _commit_encoded_asset(db, sha, len(raw_bytes), original_filename, encoded, owner_id=owner_id)


async def ingest_image_async(
    db: Session,
    raw_bytes: bytes,
    original_filename: str,
    storage_dir: Optional[Path] = None,
    *,
    owner_id: int | None = None,
) -> ImageIngestResult:
    """异步非阻塞入库接口：仅将纯 CPU 图像编码放入线程池，DB 读写严格留在请求主线程。"""
    sha = compute_sha256(raw_bytes)
    existing = db.execute(select(ImageAsset).where(ImageAsset.sha256 == sha)).scalar_one_or_none()
    if existing is not None:
        _grant_asset_owner(db, existing, owner_id)
        saved = 1.0 - (existing.archive_size_bytes / max(1, existing.original_size_bytes))
        return ImageIngestResult(
            asset=existing,
            deduplicated=True,
            engine="dedup_cache",
            saved_ratio=round(max(0.0, saved), 4),
        )

    root = (storage_dir or Path(settings.smartgrader_storage_dir)).resolve()
    encoded = await asyncio.to_thread(encode_four_variants, raw_bytes, sha, root)
    return _commit_encoded_asset(db, sha, len(raw_bytes), original_filename, encoded, owner_id=owner_id)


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
    优先使用 pyvips 流式裁切与快速 WebP 编码，大幅降低多学生批改耗时。
    """
    src = Path(archive_path)
    dest = Path(dest_path)
    dest.parent.mkdir(parents=True, exist_ok=True)

    if HAS_PYVIPS:
        im = pyvips.Image.new_from_file(str(src), access="sequential")
        aw, ah = int(im.width), int(im.height)
        sx = (aw / float(source_width)) if source_width and source_width > 0 else 1.0
        sy = (ah / float(source_height)) if source_height and source_height > 0 else 1.0

        x1 = max(0, int(round(bbox[0] * sx)) - padding_px)
        y1 = max(0, int(round(bbox[1] * sy)) - padding_px)
        x2 = min(aw, int(round(bbox[2] * sx)) + padding_px)
        y2 = min(ah, int(round(bbox[3] * sy)) + padding_px)
        if x2 <= x1 or y2 <= y1:
            x1, y1, x2, y2 = 0, 0, aw, ah

        cropped = im.crop(x1, y1, x2 - x1, y2 - y1)
        # 与四档派生图同一不变量：先写唯一 tmp 再 os.replace 原子落盘，
        # 杜绝重评覆写时复核台 FileResponse 读到半截 WebP。
        tmp_path = dest.with_name(f"{dest.stem}.{uuid.uuid4().hex}.webp")
        try:
            cropped.write_to_file(f"{tmp_path}[Q=92,effort=2,strip=true]")
            _atomic_replace(tmp_path, dest)
        except Exception:
            tmp_path.unlink(missing_ok=True)
            raise
        return dest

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
        tmp_path = dest.with_name(f"{dest.stem}.{uuid.uuid4().hex}.webp")
        try:
            cropped.save(tmp_path, format="WEBP", quality=92, method=3)
            _atomic_replace(tmp_path, dest)
        except Exception:
            tmp_path.unlink(missing_ok=True)
            raise
    return dest
