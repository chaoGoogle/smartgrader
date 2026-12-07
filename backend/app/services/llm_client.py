"""
L1 语义判分大模型客户端（OpenAI 兼容协议，默认本地 LM Studio `http://localhost:1234/v1`）。

设计镜像 PaddleOCR-VL 客户端：
- MOCK 模式零网络返回罐头结果，单测与 CI 离线可跑；
- LOCAL 模式走 OpenAI 兼容 /chat/completions（LM Studio / vLLM / Ollama / DeepSeek 皆适用）；
- 支持注入外部 httpx.AsyncClient（httpx.MockTransport 测试复用连接）；
- 每请求独立建连（localhost 场景），整班并发下天然安全，无需上下文连接池管理。
"""

from __future__ import annotations

import json
import re
from dataclasses import dataclass
from enum import Enum
from typing import Any, Optional

import httpx

from app.config import settings


class LLMDeploymentMode(Enum):
    """语义大模型部署模式：离线 Mock 或 OpenAI 兼容实接。"""

    MOCK = "mock"
    LOCAL = "local"


@dataclass(slots=True)
class LLMConfig:
    """语义大模型客户端运行配置。"""

    mode: LLMDeploymentMode
    base_url: str
    api_key: str = ""
    model_name: str = "mmpro"
    timeout_seconds: float = 120.0
    temperature: float = 0.0

    def endpoint_url(self) -> str:
        """构造规范的 POST /chat/completions 接口地址。"""
        base = self.base_url.strip().rstrip("/")
        if base.endswith("/chat/completions"):
            return base
        return f"{base}/chat/completions"

    def models_url(self) -> str:
        """构造规范的 GET /models 接口地址（连通性探测用）。"""
        return f"{self.base_url.strip().rstrip('/')}/models"

    def build_headers(self) -> dict[str, str]:
        """构造请求头：api_key 非空才发 Bearer（LM Studio 可留空）。"""
        headers = {"Content-Type": "application/json"}
        if self.api_key.strip():
            headers["Authorization"] = f"Bearer {self.api_key.strip()}"
        return headers


class LLMError(Exception):
    """语义大模型接口异常（传输失败、HTTP 错误码、响应结构异常、JSON 不可解析）。"""

    def __init__(self, message: str, *, http_status: Optional[int] = None) -> None:
        """初始化接口异常并记录 HTTP 状态码（如有）。"""
        super().__init__(message)
        self.http_status = http_status


def _extract_json_object(content: str) -> dict[str, Any]:
    """从模型输出中提取首个 JSON 对象（兼容 ```json 代码围栏与前后散文）。"""
    text = (content or "").strip()
    fenced = re.search(r"```(?:json)?\s*(\{.*?\})\s*```", text, re.S)
    if fenced:
        text = fenced.group(1)
    start, end = text.find("{"), text.rfind("}")
    if start == -1 or end <= start:
        raise LLMError(f"模型输出不含 JSON 对象：{content[:120]}")
    try:
        parsed = json.loads(text[start : end + 1])
    except json.JSONDecodeError as exc:
        raise LLMError(f"模型输出 JSON 解析失败：{exc}") from exc
    if not isinstance(parsed, dict):
        raise LLMError("模型输出 JSON 非对象")
    return parsed


class LLMClient:
    """OpenAI 兼容语义大模型异步客户端（每请求独立连接，整班并发下安全）。"""

    def __init__(
        self,
        config: LLMConfig,
        http_client: Optional[httpx.AsyncClient] = None,
    ) -> None:
        """初始化客户端，支持注入自定义 httpx.AsyncClient（测试复用连接）。"""
        self.config = config
        self._external_client = http_client

    def _client(self) -> httpx.AsyncClient:
        """返回外部注入客户端，或按请求新建客户端。"""
        if self._external_client is not None:
            return self._external_client
        return httpx.AsyncClient(
            timeout=httpx.Timeout(self.config.timeout_seconds, connect=10.0),
            follow_redirects=False,
        )

    async def health_check(self) -> dict[str, Any]:
        """探测 /models 连通性；Mock 模式直接返回罐头状态。"""
        if self.config.mode == LLMDeploymentMode.MOCK:
            return {
                "ok": True,
                "mode": self.config.mode.value,
                "endpoint": self.config.models_url(),
                "models": [],
                "detail": "当前为离线 Mock 模式，语义精修不发真实请求",
            }
        url = self.config.models_url()
        try:
            async with self._client() as client:
                resp = await client.get(url, headers=self.config.build_headers())
            models: list[str] = []
            if resp.status_code == 200:
                data = resp.json().get("data", [])
                models = [str(item.get("id", "")) for item in data if isinstance(item, dict)]
            return {
                "ok": resp.status_code < 500,
                "mode": self.config.mode.value,
                "endpoint": url,
                "status_code": resp.status_code,
                "models": models,
                "detail": "语义大模型服务可达" if resp.status_code < 500 else "服务返回错误码",
            }
        except Exception as exc:
            return {
                "ok": False,
                "mode": self.config.mode.value,
                "endpoint": url,
                "detail": f"无法连接语义大模型服务：{exc}",
            }

    async def chat_json(self, system: str, user: str) -> dict[str, Any]:
        """单轮聊天补全并解析 JSON 对象；Mock 模式返回罐头精修结果。"""
        if self.config.mode == LLMDeploymentMode.MOCK:
            return {
                "score": None,
                "feedback": "Mock 模式：语义精修未执行，保留基准关键词矩阵结果。",
                "matched_dimensions": [],
                "missed_dimensions": [],
                "uncertain": False,
            }
        payload = {
            "model": self.config.model_name,
            "messages": [
                {"role": "system", "content": system},
                {"role": "user", "content": user},
            ],
            "temperature": self.config.temperature,
            "stream": False,
        }
        try:
            async with self._client() as client:
                resp = await client.post(
                    self.config.endpoint_url(), json=payload, headers=self.config.build_headers()
                )
        except httpx.HTTPError as exc:
            raise LLMError(f"语义大模型请求失败：{exc}") from exc
        if resp.status_code >= 400:
            raise LLMError(
                f"语义大模型返回 {resp.status_code}：{resp.text[:200]}",
                http_status=resp.status_code,
            )
        try:
            body = resp.json()
            content = body["choices"][0]["message"]["content"]
        except (KeyError, IndexError, TypeError, ValueError) as exc:
            raise LLMError(f"语义大模型响应结构异常：{exc}") from exc
        return _extract_json_object(str(content))


def build_llm_client_from_settings(runtime_cfg: dict[str, Any] | None = None) -> LLMClient:
    """根据当前系统配置构造语义大模型客户端（运行时配置优先于 env 默认）。"""
    cfg = runtime_cfg or {}
    mock_mode = bool(cfg.get("llm_mock_mode", settings.llm_mock_mode))
    base_url = str(cfg.get("llm_api_base_url", settings.llm_api_base_url))
    api_key = str(cfg.get("llm_api_key", settings.llm_api_key))
    model_name = str(cfg.get("llm_model_name", settings.llm_model_name))
    mode = LLMDeploymentMode.MOCK if mock_mode else LLMDeploymentMode.LOCAL
    return LLMClient(
        LLMConfig(
            mode=mode,
            base_url=base_url,
            api_key=api_key,
            model_name=model_name,
            timeout_seconds=settings.llm_timeout_seconds,
        )
    )
