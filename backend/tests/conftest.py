"""
pytest 全局测试夹具：每个用例前后自动重置内存限流器，保证全量测试顺序无关且相互隔离。
"""

import pytest

from app.auth import ip_login_rate_limiter, login_rate_limiter, register_rate_limiter
from app.config import settings


@pytest.fixture(autouse=True)
def _pin_llm_mock_mode(monkeypatch):
    """全用例默认钉死语义大模型 Mock：套件离线且顺序无关（实接路径由 test_llm_client 注入客户端覆盖）。"""
    monkeypatch.setattr(settings, "llm_mock_mode", True)


def seed_shell_submissions(client, aid: int, names=(("202601", "张小明"), ("202629", "王雨桐"))) -> None:
    """空壳示例任务补提交并初评：复刻旧 seed 的两份假学生提交，供复核/终审类用例使用。"""
    for sno, sname in names:
        client.post(f"/api/assignments/{aid}/submissions", json={"student_no": sno, "student_name": sname})
    client.post(f"/api/assignments/{aid}/grade")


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
