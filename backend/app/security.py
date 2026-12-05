"""
SmartGrader v2.2 安全防护核心模块。
集中提供：
1. API 密钥脱敏与掩码识别（防止 GET /api/settings 明文回传密钥）；
2. 出站 URL SSRF 防护（禁止非 http/https 协议与云厂商元数据地址）；
3. 上传文件分块限流读取与图像魔数校验（防大文件 OOM 与伪造后缀文件）；
4. 存储目录路径穿越校验；
5. Excel 单元格防公式注入转义。
"""

from __future__ import annotations

import ipaddress
from pathlib import Path
from typing import Any
from urllib.parse import urlparse

from fastapi import HTTPException, UploadFile

# 允许的常见图像文件魔数头（含 JPEG/PNG/WebP/BMP/GIF/TIFF/HEIF）
_BLOCKED_METADATA_HOSTS = {
    "169.254.169.254",
    "100.100.100.200",
    "metadata.google.internal",
    "metadata",
    "fd00:ec2::254",
}

_FORMULA_PREFIXES = ("=", "+", "-", "@", "\t", "\r")


def mask_secret(secret: str) -> str:
    """将 API 密钥脱敏为掩码字符串，仅保留末 4 位用于核对。"""
    s = (secret or "").strip()
    if not s:
        return ""
    if len(s) <= 6:
        return "******"
    return f"****{s[-4:]}"


def is_masked_placeholder(value: str) -> bool:
    """判断前端提交的密钥是否为未修改的掩码占位符。"""
    v = (value or "").strip()
    return v == "" or v.startswith("****")


def validate_outbound_url(raw_url: str, *, field_name: str = "URL") -> str:
    """
    校验出站服务地址合法性，防范 SSRF 攻击：
    - 仅允许 http / https 协议；
    - 禁止指向云元数据地址（如 169.254.169.254、100.100.100.200）及链路本地网段；
    - 放行本机 localhost/127.0.0.1 与校内局域网私有飞桨容器地址。
    """
    url = (raw_url or "").strip()
    parsed = urlparse(url)
    if parsed.scheme not in ("http", "https") or not parsed.hostname:
        raise HTTPException(status_code=400, detail=f"{field_name} 仅支持合法的 http/https 地址")

    host = parsed.hostname.lower().strip("[]")
    if host in _BLOCKED_METADATA_HOSTS:
        raise HTTPException(status_code=400, detail=f"{field_name} 禁止指向云元数据地址")

    try:
        ip = ipaddress.ip_address(host)
        if ip.is_link_local or ip.is_multicast or ip.is_unspecified:
            raise HTTPException(status_code=400, detail=f"{field_name} 禁止指向链路本地或保留网段地址")
    except ValueError:
        # 域名形式已通过黑名单校验
        pass

    return url


def is_valid_image_magic(head: bytes) -> bool:
    """校验文件头魔数字节，确保上传内容确为合法图像格式。"""
    if len(head) < 12:
        return False
    # JPEG
    if head.startswith(b"\xff\xd8\xff"):
        return True
    # PNG
    if head.startswith(b"\x89PNG\r\n\x1a\n"):
        return True
    # WebP (RIFF....WEBP)
    if head[:4] == b"RIFF" and head[8:12] == b"WEBP":
        return True
    # BMP
    if head.startswith(b"BM"):
        return True
    # GIF
    if head.startswith((b"GIF87a", b"GIF89a")):
        return True
    # TIFF
    if head.startswith((b"II*\x00", b"MM\x00*")):
        return True
    # HEIF / HEIC / AVIF (ISO Base Media ftyp box)
    if head[4:8] == b"ftyp":
        return True
    return False


async def read_validated_upload(file: UploadFile, max_bytes: int) -> bytes:
    """
    分块读取上传文件并执行大小与魔数双校验：
    - 超过 max_bytes 立即中断读取并抛出 HTTP 413，防止超大文件撑爆内存；
    - 魔数不符合常见图像格式则抛出 HTTP 400。
    """
    chunks: list[bytes] = []
    total = 0
    chunk_size = 256 * 1024
    while True:
        chunk = await file.read(chunk_size)
        if not chunk:
            break
        total += len(chunk)
        if total > max_bytes:
            raise HTTPException(
                status_code=413,
                detail=f"单张图片体积超出上限（最大允许 {max_bytes // (1024 * 1024)} MB）",
            )
        chunks.append(chunk)

    raw = b"".join(chunks)
    if not raw:
        raise HTTPException(status_code=400, detail="上传图片内容为空")
    if not is_valid_image_magic(raw[:16]):
        raise HTTPException(status_code=400, detail="文件头校验失败：仅支持 JPEG/PNG/WebP/BMP/GIF/TIFF/HEIC 图像")
    return raw


def assert_safe_storage_path(target: Path, storage_root: Path) -> Path:
    """校验待读取文件严格位于存储根目录内，防止路径穿越读取任意系统文件。"""
    resolved_root = storage_root.resolve()
    resolved_target = target.resolve()
    if not resolved_target.is_relative_to(resolved_root):
        raise HTTPException(status_code=403, detail="非法文件路径访问")
    return resolved_target


def sanitize_excel_cell(value: Any) -> Any:
    """防止 Excel/CSV 公式注入：对以 =/+/-/@ 等危险字符开头的文本加单引号转义。"""
    if isinstance(value, str) and value and value[0] in _FORMULA_PREFIXES:
        return "'" + value
    return value
