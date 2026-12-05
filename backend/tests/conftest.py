"""
pytest 全局测试夹具：每个用例前后自动重置内存限流器，保证全量测试顺序无关且相互隔离。
"""

import pytest

from app.auth import ip_login_rate_limiter, login_rate_limiter, register_rate_limiter


@pytest.fixture(autouse=True)
def _reset_rate_limiters():
    """在每个测试函数前后清空登录与注册限流计数。"""
    login_rate_limiter.clear_all()
    ip_login_rate_limiter.clear_all()
    register_rate_limiter.clear_all()
    yield
    login_rate_limiter.clear_all()
    ip_login_rate_limiter.clear_all()
    register_rate_limiter.clear_all()
