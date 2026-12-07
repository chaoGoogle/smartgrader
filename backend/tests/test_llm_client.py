"""
语义大模型客户端与 L1 精修降级回归测试（全离线：Mock 模式 / httpx.MockTransport，CI 无需 LM Studio）。
逐项验证：
1. MOCK 模式客户端零网络：health_check 与 chat_json 均返回罐头结果；
2. build_llm_client_from_settings 跟随运行时配置覆盖（Mock 开关、地址、模型键、密钥）；
3. LOCAL 模式经 httpx.MockTransport 解析 ```json 围栏输出；HTTP 5xx、响应缺结构与无 JSON 内容均抛 LLMError；
4. _refine_l1_text_with_llm：Mock 原样返回基准；实接分数封顶满分并写入 diff.llm；解析失败降级基准并置顶复核；
5. POST /api/settings/test-llm 管理员探测端点返回 Mock 健康状态。
"""

from __future__ import annotations

import asyncio
from pathlib import Path

import httpx
from fastapi.testclient import TestClient
from sqlalchemy.orm import sessionmaker

from app.config import settings
from app.database import Base, build_engine, get_db
from app.main import app
from app.models import AssignmentQuestion
from app.services.grading_engine import _grade_l1_text, _refine_l1_text_with_llm
from app.services.llm_client import (
    LLMClient,
    LLMConfig,
    LLMError,
    LLMDeploymentMode,
    build_llm_client_from_settings,
)


def _make_question() -> AssignmentQuestion:
    """构造内存 L1 简答题实例（不落库，仅供精修函数取标题/满分/维度）。"""
    return AssignmentQuestion(
        order_index=1,
        question_no="Q1",
        title="CISC 与 RISC 对比简答题",
        capability_tier="l1_text",
        max_score=20.0,
        checklist_items_json=[
            {"id": "t1", "label": "指令复杂度与字长", "desc": "CISC 复杂变长 vs RISC 精简定长", "points": 5, "mode": "l1_semantic"},
        ],
    )


def _mock_client() -> LLMClient:
    return LLMClient(LLMConfig(mode=LLMDeploymentMode.MOCK, base_url="http://localhost:1234/v1"))


def _live_client(handler) -> LLMClient:
    """LOCAL 模式客户端，注入 MockTransport（零网络复用连接）。"""
    return LLMClient(
        LLMConfig(mode=LLMDeploymentMode.LOCAL, base_url="http://localhost:1234/v1", model_name="mmpro"),
        http_client=httpx.AsyncClient(transport=httpx.MockTransport(handler)),
    )


def _chat_body(content: str) -> dict:
    return {"choices": [{"message": {"content": content}}]}


def test_mock_client_zero_network() -> None:
    """Mock 客户端：health_check 与 chat_json 不发请求、返回罐头结果。"""

    async def _run():
        client = _mock_client()
        return await client.health_check(), await client.chat_json("sys", "user")

    health, chat = asyncio.run(_run())
    assert health["ok"] is True and health["mode"] == "mock"
    assert "Mock" in chat["feedback"]


def test_build_llm_client_from_settings_overrides() -> None:
    """运行时配置覆盖 env 默认：Mock 开关、地址、模型键与密钥全部生效。"""
    default_client = build_llm_client_from_settings()
    assert default_client.config.mode == LLMDeploymentMode.MOCK

    live = build_llm_client_from_settings(
        {
            "llm_mock_mode": False,
            "llm_api_base_url": "http://localhost:1234/v1",
            "llm_api_key": "sk-local",
            "llm_model_name": "mmpro",
        }
    )
    assert live.config.mode == LLMDeploymentMode.LOCAL
    assert live.config.model_name == "mmpro"
    assert live.config.api_key == "sk-local"
    assert live.config.endpoint_url() == "http://localhost:1234/v1/chat/completions"
    assert live.config.build_headers()["Authorization"] == "Bearer sk-local"


def test_chat_json_parses_fenced_json() -> None:
    """LOCAL 模式：```json 围栏包裹的输出仍能解析出首个 JSON 对象。"""

    async def _run():
        def handler(request: httpx.Request) -> httpx.Response:
            assert request.url.path == "/v1/chat/completions"
            return httpx.Response(200, json=_chat_body(' ```json\n{"score": 17.5, "feedback": "ok", "uncertain": false}\n``` '))

        return await _live_client(handler).chat_json("sys", "user")

    data = asyncio.run(_run())
    assert data["score"] == 17.5


def test_chat_json_error_paths_raise_llm_error() -> None:
    """HTTP 500、choices 缺失结构与无 JSON 内容均抛 LLMError。"""

    async def _run():
        results = []
        cases = [
            (500, {"detail": "boom"}),
            (200, {"choices": []}),
            (200, _chat_body("一段没有 JSON 的纯文本")),
        ]
        for status, body in cases:
            def handler(request: httpx.Request, _s=status, _b=body) -> httpx.Response:
                return httpx.Response(_s, json=_b)

            try:
                await _live_client(handler).chat_json("sys", "user")
                results.append(False)
            except LLMError:
                results.append(True)
        return results

    assert asyncio.run(_run()) == [True, True, True]


def test_refine_mock_passthrough() -> None:
    """Mock 客户端：精修结果与基准完全一致（零网络）。"""
    question = _make_question()
    baseline = _grade_l1_text(question, "CISC 变长复杂 vs RISC 定长精简")
    refined = asyncio.run(
        _refine_l1_text_with_llm(_mock_client(), question, "text", baseline)
    )
    assert refined is baseline


def test_refine_live_clamp_and_diff() -> None:
    """实接：越界分数封顶满分，diff.llm 记录模型键与基准分。"""
    question = _make_question()
    baseline = _grade_l1_text(question, "CISC 变长 vs RISC 定长")

    async def _run():
        def handler(request: httpx.Request) -> httpx.Response:
            return httpx.Response(
                200,
                json=_chat_body(
                    '{"score": 999, "feedback": "语义命中", "matched_dimensions": ["指令复杂度与字长"], '
                    '"missed_dimensions": [], "uncertain": false}'
                ),
            )

        return await _refine_l1_text_with_llm(_live_client(handler), question, "text", baseline)

    refined = asyncio.run(_run())
    assert refined["score"] == 20.0
    assert refined["diff"]["llm"]["model"] == "mmpro"
    assert refined["diff"]["llm"]["baseline_score"] == baseline["score"]


def test_refine_live_degrade_on_bad_json() -> None:
    """模型输出不可解析：降级保留基准分、置顶复核并说明原因。"""
    question = _make_question()
    baseline = _grade_l1_text(question, "CISC 变长 vs RISC 定长")

    async def _run():
        def handler(request: httpx.Request) -> httpx.Response:
            return httpx.Response(200, json=_chat_body("我觉得这份答案写得挺好的。"))

        return await _refine_l1_text_with_llm(_live_client(handler), question, "text", baseline)

    refined = asyncio.run(_run())
    assert refined["score"] == baseline["score"]
    assert refined["needs_attention"] is True
    assert "LLM 语义精修不可用" in refined["feedback"]


def test_test_llm_endpoint_reports_mock_health(tmp_path: Path, monkeypatch) -> None:
    """POST /api/settings/test-llm：管理员探测在 Mock 模式下返回健康状态。"""
    monkeypatch.setattr(settings, "smartgrader_storage_dir", str(tmp_path / "storage"))
    eng = build_engine(f"sqlite:///{tmp_path / 'llm.db'}")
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
    try:
        reg = client.post(
            "/api/auth/register",
            json={"username": "admin_llm", "display_name": "LLM 测试管理员", "password": "StrongPassword123"},
        )
        assert reg.status_code == 200
        resp = client.post("/api/settings/test-llm")
        assert resp.status_code == 200
        assert resp.json()["ok"] is True
    finally:
        app.dependency_overrides.clear()
