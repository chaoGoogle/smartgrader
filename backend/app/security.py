"""
SmartGrader v2.3 安全防护核心模块（第七轮对抗性加固版）。
集中提供：
1. API 密钥脱敏与精确掩码识别；
2. 出站 URL 深度 SSRF 防护（拦截八进制/十六进制/整数/简写混淆 IP、IPv4-mapped IPv6、尾部点域名、URL 凭据混淆与云元数据地址）；
3. 上传文件分块限流读取与图像魔数校验；
4. 存储目录路径穿越校验；
5. Excel 单元格防公式注入转义（含前导空白与换行符穿透防护）。
"""

from __future__ import annotations

import ipaddress
import re
from pathlib import Path
from typing import Any
from urllib.parse import urlparse

from fastapi import HTTPException, UploadFile

_BLOCKED_METADATA_HOSTS = {
    "169.254.169.254",
    "100.100.100.200",
    "metadata.google.internal",
    "metadata",
    "fd00:ec2::254",
}

_FORMULA_CHARS = ("=", "+", "-", "@")
_NUMERIC_LABEL_RE = re.compile(r"^(?:0x[0-9a-f]+|0[0-7]*|[1-9]\d*)$")


def mask_secret(secret: str) -> str:
    """将 API 密钥脱敏为掩码字符串，仅保留末 4 位用于核对。"""
    s = (secret or "").strip()
    if not s:
        return ""
    if len(s) <= 6:
        return "******"
    return f"****{s[-4:]}"


def is_masked_placeholder(value: str) -> bool:
    """精确判断前端提交的密钥是否为空或系统生成的掩码占位符（避免误吞真实新密钥）。"""
    v = (value or "").strip()
    return v == "" or bool(re.fullmatch(r"\*{4,}.{0,4}", v))


def _check_ip_safety(ip: ipaddress.IPv4Address | ipaddress.IPv6Address, field_name: str) -> None:
    """校验 IP 地址（含解包 IPv4-mapped IPv6）是否命中云元数据或非法保留网段。"""
    if isinstance(ip, ipaddress.IPv6Address) and ip.ipv4_mapped is not None:
        ip = ip.ipv4_mapped

    if str(ip) in _BLOCKED_METADATA_HOSTS:
        raise HTTPException(status_code=400, detail=f"{field_name} 禁止指向云元数据或未指定地址")
    if ip.is_link_local or ip.is_multicast or ip.is_unspecified:
        raise HTTPException(status_code=400, detail=f"{field_name} 禁止指向链路本地或保留网段地址")
    if isinstance(ip, ipaddress.IPv4Address) and ip == ipaddress.IPv4Address("100.100.100.200"):
        raise HTTPException(status_code=400, detail=f"{field_name} 禁止指向云元数据地址")


def _reject_obfuscated_ipv4_host(host: str, field_name: str) -> None:
    """拦截八进制（0251.0376...）、十六进制（0xa9...）、整数与简写（169.254.43518）混淆 IPv4。"""
    parts = host.split(".")
    if 1 <= len(parts) <= 4 and all(_NUMERIC_LABEL_RE.fullmatch(part) for part in parts):
        is_obfuscated = (
            len(parts) != 4
            or any(part.startswith("0x") for part in parts)
            or any(len(part) > 1 and part.startswith("0") for part in parts)
        )
        if is_obfuscated:
            raise HTTPException(
                status_code=400,
                detail=f"{field_name} 禁止使用八进制、十六进制、整数或简写混淆 IP 格式",
            )


def validate_outbound_url(raw_url: str, *, field_name: str = "URL") -> str:
    """
    校验出站服务地址合法性，防范各类 SSRF 绕过：
    - 仅允许 http / https 协议，禁止内嵌 userinfo（user:pass@host）；
    - 去除域名尾部点后校验云元数据黑名单；
    - 拦截八进制/十六进制/整数/简写混淆 IP 与 IPv4-mapped IPv6（::ffff:169.254.169.254）；
    - 放行本机 localhost/127.0.0.1 与校内局域网私有OCR容器地址。
    """
    url = (raw_url or "").strip()
    parsed = urlparse(url)
    if parsed.scheme not in ("http", "https") or not parsed.hostname:
        raise HTTPException(status_code=400, detail=f"{field_name} 仅支持合法的 http/https 地址")
    if parsed.username is not None or parsed.password is not None:
        raise HTTPException(status_code=400, detail=f"{field_name} 禁止在 URL 中内嵌用户名或密码凭据")

    host = parsed.hostname.lower().strip("[]").rstrip(".")
    if not host or host in _BLOCKED_METADATA_HOSTS or host.endswith(".metadata.google.internal"):
        raise HTTPException(status_code=400, detail=f"{field_name} 禁止指向云元数据地址")

    _reject_obfuscated_ipv4_host(host, field_name)

    try:
        ip = ipaddress.ip_address(host)
        _check_ip_safety(ip, field_name)
    except ValueError:
        pass

    return url


def is_valid_image_magic(head: bytes) -> bool:
    """校验文件头魔数字节，确保上传内容确为合法图像格式。"""
    if len(head) < 12:
        return False
    if head.startswith(b"\xff\xd8\xff"):
        return True
    if head.startswith(b"\x89PNG\r\n\x1a\n"):
        return True
    if head[:4] == b"RIFF" and head[8:12] == b"WEBP":
        return True
    if head.startswith(b"BM"):
        return True
    if head.startswith((b"GIF87a", b"GIF89a")):
        return True
    if head.startswith((b"II*\x00", b"MM\x00*")):
        return True
    if head[4:8] == b"ftyp":
        return True
    return False


async def read_validated_upload(file: UploadFile, max_bytes: int) -> bytes:
    """分块读取上传文件并执行大小上限与图像魔数双校验。"""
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
    """防止 Excel/CSV 公式注入：拦截直接或经前导空格/制表/换行修饰的 =/+/-/@ 公式载荷。"""
    if isinstance(value, str) and value:
        stripped = value.lstrip(" \t\r\n")
        if value[0] in ("\t", "\r", "\n") or (stripped and stripped[0] in _FORMULA_CHARS):
            return "'" + value
    return value
