"""
SmartGrader v2.3 教师账号认证、PBKDF2-SHA256 密码哈希、HS256 JWT 与暴力破解限流模块。
采用纯 Python 标准库密码学原语实现，零第三方过期加密库 CVE 风险：
- 密码哈希：PBKDF2-HMAC-SHA256（600,000 次迭代 + 128-bit 随机盐 + 常量时间比对）；
- JWT 签发与验签：严格校验 HS256 算法（杜绝 alg:none 绕过）、签名与过期时间；
- 双通道鉴权：同时支持 Authorization: Bearer <token> 与 HttpOnly/SameSite=Lax Cookie；
- 登录防爆破：按用户名与客户端标识执行滑动窗口限流（60 秒内失败 10 次返回 429，且带容量上限防内存膨胀）。
"""

from __future__ import annotations

import base64
import hashlib
import hmac
import json
import secrets
import time
from collections import defaultdict, deque
from typing import Any

from fastapi import Depends, HTTPException, Request
from sqlalchemy.orm import Session

from app.config import settings
from app.database import get_db
from app.models import TeacherUser

PBKDF2_ITERATIONS = 600_000
SESSION_COOKIE_NAME = "smartgrader_session"


class LoginRateLimiter:
    """登录失败滑动窗口限流器，防范密码暴力破解与键表内存膨胀。"""

    def __init__(self, max_failures: int = 10, window_seconds: int = 60, max_tracked_keys: int = 10_000) -> None:
        """初始化限流窗口参数与最大跟踪键数。"""
        self.max_failures = max_failures
        self.window_seconds = window_seconds
        self.max_tracked_keys = max_tracked_keys
        self._records: dict[str, deque[float]] = defaultdict(deque)

    def _prune(self, key: str, now: float) -> deque[float]:
        """清理过期失败记录并返回当前窗口队列。"""
        q = self._records[key]
        cutoff = now - self.window_seconds
        while q and q[0] < cutoff:
            q.popleft()
        return q

    def _evict_stale_if_needed(self, now: float) -> None:
        """当键表超过上限时回收过期记录，防止高基数攻击导致内存膨胀。"""
        if len(self._records) <= self.max_tracked_keys:
            return
        cutoff = now - self.window_seconds
        stale_keys = [k for k, q in self._records.items() if not q or q[-1] < cutoff]
        for k in stale_keys:
            self._records.pop(k, None)

    def check_allowed(self, key: str) -> None:
        """若窗口内失败次数已达上限，立即抛出 HTTP 429。"""
        now = time.monotonic()
        if len(self._prune(key, now)) >= self.max_failures:
            raise HTTPException(
                status_code=429,
                detail="登录尝试过于频繁，请 1 分钟后再试",
            )

    def record_failure(self, key: str) -> None:
        """记录一次登录失败时间点。"""
        now = time.monotonic()
        self._evict_stale_if_needed(now)
        self._prune(key, now).append(now)

    def reset(self, key: str) -> None:
        """登录成功后清除失败计数。"""
        self._records.pop(key, None)

    def clear_all(self) -> None:
        """清空全部限流计数（用于测试隔离）。"""
        self._records.clear()


login_rate_limiter = LoginRateLimiter(max_failures=10, window_seconds=60)
ip_login_rate_limiter = LoginRateLimiter(max_failures=30, window_seconds=60)
register_rate_limiter = LoginRateLimiter(max_failures=15, window_seconds=60)


def _b64url_encode(data: bytes) -> str:
    """执行无填充 Base64URL 编码。"""
    return base64.urlsafe_b64encode(data).rstrip(b"=").decode("ascii")


def _b64url_decode(raw: str) -> bytes:
    """执行无填充 Base64URL 解码。"""
    pad = "=" * ((4 - len(raw) % 4) % 4)
    return base64.urlsafe_b64decode(raw + pad)


def hash_password(plain_password: str) -> str:
    """使用 PBKDF2-HMAC-SHA256 与随机盐生成安全密码哈希。"""
    salt = secrets.token_bytes(16)
    dk = hashlib.pbkdf2_hmac("sha256", plain_password.encode("utf-8"), salt, PBKDF2_ITERATIONS)
    return f"pbkdf2_sha256${PBKDF2_ITERATIONS}${salt.hex()}${dk.hex()}"


def verify_password(plain_password: str, stored_hash: str | None) -> bool:
    """使用常量时间比对验证明文密码；用户不存在时仍执行同等 PBKDF2 迭代以消除计时枚举侧信道。"""
    if not stored_hash:
        hashlib.pbkdf2_hmac("sha256", plain_password.encode("utf-8"), b"smartgrader_salt", PBKDF2_ITERATIONS)
        return False
    try:
        algo, iter_str, salt_hex, dk_hex = stored_hash.split("$", 3)
        if algo != "pbkdf2_sha256":
            return False
        iterations = int(iter_str)
        salt = bytes.fromhex(salt_hex)
        expected = bytes.fromhex(dk_hex)
    except Exception:
        return False
    actual = hashlib.pbkdf2_hmac("sha256", plain_password.encode("utf-8"), salt, iterations)
    return hmac.compare_digest(actual, expected)


def create_access_token(
    user_id: int,
    username: str,
    role: str,
    *,
    expires_minutes: int | None = None,
) -> str:
    """签发标准 HS256 JWT 访问令牌。"""
    now = int(time.time())
    ttl = (expires_minutes if expires_minutes is not None else settings.jwt_expire_minutes) * 60
    header = {"alg": "HS256", "typ": "JWT"}
    payload = {
        "sub": str(user_id),
        "username": username,
        "role": role,
        "iat": now,
        "exp": now + ttl,
        "jti": secrets.token_hex(12),
    }
    header_b64 = _b64url_encode(json.dumps(header, separators=(",", ":")).encode("utf-8"))
    payload_b64 = _b64url_encode(json.dumps(payload, separators=(",", ":")).encode("utf-8"))
    signing_input = f"{header_b64}.{payload_b64}".encode("ascii")
    sig = hmac.new(settings.effective_jwt_secret.encode("utf-8"), signing_input, hashlib.sha256).digest()
    return f"{header_b64}.{payload_b64}.{_b64url_encode(sig)}"


def decode_access_token(token: str) -> dict[str, Any]:
    """严格验签并解析 HS256 JWT（拒绝 alg:none、非法签名与过期令牌）。"""
    parts = token.split(".")
    if len(parts) != 3:
        raise HTTPException(status_code=401, detail="无效的身份令牌格式")
    header_b64, payload_b64, sig_b64 = parts
    try:
        header = json.loads(_b64url_decode(header_b64).decode("utf-8"))
        if header.get("alg") != "HS256":
            raise HTTPException(status_code=401, detail="不支持的令牌签名算法")
        signing_input = f"{header_b64}.{payload_b64}".encode("ascii")
        expected_sig = hmac.new(
            settings.effective_jwt_secret.encode("utf-8"), signing_input, hashlib.sha256
        ).digest()
        actual_sig = _b64url_decode(sig_b64)
        if not hmac.compare_digest(expected_sig, actual_sig):
            raise HTTPException(status_code=401, detail="身份令牌签名校验失败")
        payload = json.loads(_b64url_decode(payload_b64).decode("utf-8"))
    except HTTPException:
        raise
    except Exception as exc:
        raise HTTPException(status_code=401, detail="身份令牌解析失败") from exc

    exp = payload.get("exp")
    if type(exp) is not int or exp < int(time.time()):
        raise HTTPException(status_code=401, detail="登录状态已过期，请重新登录")
    return payload


def extract_token_from_request(request: Request) -> str | None:
    """优先从 Authorization: Bearer 请求头提取令牌，其次从 HttpOnly 会话 Cookie 提取。"""
    auth_header = request.headers.get("Authorization", "")
    if auth_header.lower().startswith("bearer "):
        tok = auth_header[7:].strip()
        if tok:
            return tok
    cookie_tok = request.cookies.get(SESSION_COOKIE_NAME)
    return cookie_tok.strip() if cookie_tok else None


def get_current_user(request: Request, db: Session = Depends(get_db)) -> TeacherUser:
    """FastAPI 鉴权依赖：校验当前登录教师身份并返回 ORM 用户对象。"""
    token = extract_token_from_request(request)
    if not token:
        raise HTTPException(status_code=401, detail="请先登录教师账号")
    payload = decode_access_token(token)
    try:
        user_id = int(payload["sub"])
    except Exception as exc:
        raise HTTPException(status_code=401, detail="令牌用户标识无效") from exc

    user = db.get(TeacherUser, user_id)
    if user is None or not user.is_active:
        raise HTTPException(status_code=401, detail="账号不存在或已被禁用")
    return user


def require_admin_user(current_user: TeacherUser = Depends(get_current_user)) -> TeacherUser:
    """FastAPI 管理员权限依赖：限制全局引擎与密钥配置仅管理员可修改。"""
    if current_user.role != "admin":
        raise HTTPException(status_code=403, detail="仅系统管理员可修改全局OCR与大模型引擎配置")
    return current_user
