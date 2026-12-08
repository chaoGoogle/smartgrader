"""
百度飞桨 PaddleOCR-VL 官方 API 客户端单元测试。
覆盖：自建部署请求体、AI Studio token 鉴权头、官方 JSON 解析、403/422 立即失败、503 指数重试及 Mock 模式。
"""

import asyncio
import json

import httpx
import pytest

from app.services.paddleocr_vl_client import (
    DeploymentMode,
    LayoutParsingOptions,
    PaddleOCRVLAuthError,
    PaddleOCRVLClient,
    PaddleOCRVLConfig,
    PaddleOCRVLValidationError,
)


def _sample_official_json() -> dict:
    """构造严格遵循官方文档的 POST /layout-parsing 响应样例。"""
    return {
        "logId": "7f3c8e2a-4b91-4d5e-9c12-1a2b3c4d5e6f",
        "errorCode": 0,
        "errorMsg": "Success",
        "result": {
            "layoutParsingResults": [
                {
                    "prunedResult": {
                        "width": 1520,
                        "height": 1380,
                        "doc_preprocessor_res": {"angle": 90},
                        "parsing_res_list": [
                            {
                                "block_label": "text",
                                "block_content": "主存字块标记 18位 | Cache字块标记 10位 | 字块内地址 4位",
                                "block_bbox": [100.0, 200.0, 900.0, 280.0],
                                "block_id": 0,
                                "block_order": 1,
                            },
                            {
                                "block_label": "image",
                                "block_content": "图 3.13 字位同时扩展连接图",
                                "block_bbox": [100.0, 320.0, 1200.0, 1100.0],
                                "block_id": 1,
                                "block_order": 2,
                            },
                        ],
                    },
                    "markdown": {"text": "# 18题解析\n总容量 148K 位", "images": None},
                }
            ],
            "dataInfo": {"type": "image", "width": 1520, "height": 1380},
        },
    }


def test_ai_studio_request_headers_and_official_response_parsing():
    """验证 AI Studio 模式携带小写 token 鉴权头并正确解析官方 JSON 结构。"""
    captured: dict = {}

    def handler(request: httpx.Request) -> httpx.Response:
        captured["url"] = str(request.url)
        captured["auth"] = request.headers.get("Authorization")
        captured["body"] = json.loads(request.content.decode("utf-8"))
        return httpx.Response(200, json=_sample_official_json())

    async def _run():
        transport = httpx.MockTransport(handler)
        async with httpx.AsyncClient(transport=transport) as http_client:
            client = PaddleOCRVLClient(
                PaddleOCRVLConfig(
                    mode=DeploymentMode.AI_STUDIO,
                    base_url="https://demo.aistudio-app.com",
                    api_token="secret_aistudio_tok",
                ),
                http_client=http_client,
            )
            opts = LayoutParsingOptions(
                use_doc_orientation_classify=True,
                use_doc_unwarping=True,
                max_pixels=2048 * 2048,
                visualize=False,
            )
            return await client.parse_image_bytes(b"fake-webp-bytes", options=opts)

    res = asyncio.run(_run())
    assert captured["url"] == "https://demo.aistudio-app.com/layout-parsing"
    assert captured["auth"] == "token secret_aistudio_tok"
    assert captured["body"]["fileType"] == 1
    assert captured["body"]["useDocOrientationClassify"] is True
    assert captured["body"]["useDocUnwarping"] is True
    assert captured["body"]["visualize"] is False
    assert res.log_id == "7f3c8e2a-4b91-4d5e-9c12-1a2b3c4d5e6f"
    assert len(res.pages) == 1
    assert res.pages[0].angle == 90
    assert len(res.pages[0].parsing_res_list) == 2
    assert res.pages[0].parsing_res_list[0].block_label == "text"
    assert res.pages[0].parsing_res_list[1].block_bbox == [100.0, 320.0, 1200.0, 1100.0]


def test_503_retries_then_succeeds():
    """验证 503 服务端拥堵错误会触发退避重试并在恢复后成功返回。"""
    attempts = {"count": 0}

    def handler(request: httpx.Request) -> httpx.Response:
        attempts["count"] += 1
        if attempts["count"] == 1:
            return httpx.Response(503, json={"logId": "err-1", "errorCode": 503, "errorMsg": "Busy"})
        return httpx.Response(200, json=_sample_official_json())

    async def _run():
        transport = httpx.MockTransport(handler)
        async with httpx.AsyncClient(transport=transport) as http_client:
            client = PaddleOCRVLClient(
                PaddleOCRVLConfig(
                    mode=DeploymentMode.SELF_HOSTED,
                    base_url="http://localhost:8080",
                    max_retries=2,
                    retry_backoff_base=0.01,
                ),
                http_client=http_client,
            )
            return await client.parse_image_bytes(b"img")

    res = asyncio.run(_run())
    assert attempts["count"] == 2
    assert res.error_code == 0


def test_403_and_422_fail_fast_without_retry():
    """验证 403 鉴权错误与 422 参数错误不会无意义重试，直接抛出强类型异常。"""
    for status_code, exc_cls in [(403, PaddleOCRVLAuthError), (422, PaddleOCRVLValidationError)]:
        calls = {"count": 0}

        def handler(request: httpx.Request, code=status_code) -> httpx.Response:
            calls["count"] += 1
            return httpx.Response(code, json={"logId": "bad", "errorCode": code, "errorMsg": "Invalid"})

        async def _run():
            transport = httpx.MockTransport(handler)
            async with httpx.AsyncClient(transport=transport) as http_client:
                client = PaddleOCRVLClient(
                    PaddleOCRVLConfig(
                        mode=DeploymentMode.SELF_HOSTED,
                        base_url="http://localhost:8080",
                        max_retries=3,
                        retry_backoff_base=0.01,
                    ),
                    http_client=http_client,
                )
                return await client.parse_image_bytes(b"img")

        with pytest.raises(exc_cls):
            asyncio.run(_run())
        assert calls["count"] == 1


def test_openai_vision_mode_resizes_and_parses_line_by_line():
    """验证 OpenAI 兼容多模态 OCR 模式：单图无历史上下文、带纯文本/Markdown 逐行提示词、按行拆分解析块。"""
    captured: dict = {}

    def handler(request: httpx.Request) -> httpx.Response:
        captured["url"] = str(request.url)
        captured["body"] = json.loads(request.content.decode("utf-8"))
        return httpx.Response(
            200,
            json={
                "id": "chatcmpl-ocr-1",
                "choices": [{"message": {"content": "3.17 [x·y]原 = 1.10001111\nX·Y = -0.10001111"}}],
            },
        )

    async def _run():
        transport = httpx.MockTransport(handler)
        async with httpx.AsyncClient(transport=transport) as http_client:
            client = PaddleOCRVLClient(
                PaddleOCRVLConfig(
                    mode=DeploymentMode.OPENAI_VISION,
                    base_url="http://localhost:1234/v1",
                    model_name="mmpro",
                ),
                http_client=http_client,
            )
            return await client.parse_image_bytes(b"fake-jpg")

    res = asyncio.run(_run())
    assert captured["url"] == "http://localhost:1234/v1/chat/completions"
    assert captured["body"]["model"] == "mmpro"
    assert captured["body"]["temperature"] == 0.0
    assert len(captured["body"]["messages"]) == 2
    assert "Markdown" in captured["body"]["messages"][0]["content"]
    assert res.pages[0].markdown_text == "3.17 [x·y]原 = 1.10001111\nX·Y = -0.10001111"
    assert [b.block_content for b in res.pages[0].parsing_res_list] == [
        "3.17 [x·y]原 = 1.10001111",
        "X·Y = -0.10001111",
    ]



def test_mock_mode_returns_408_structured_blocks():
    """验证离线 Mock 模式返回标准 4 块 408 计组解析结构。"""
    client = PaddleOCRVLClient(PaddleOCRVLConfig(mode=DeploymentMode.MOCK))
    res = asyncio.run(client.parse_image_bytes(b"mock", hint_student_no="202601"))
    assert res.error_code == 0
    assert len(res.pages) == 1
    assert len(res.pages[0].parsing_res_list) == 4
    assert "原码一位乘" in res.pages[0].parsing_res_list[2].block_content
