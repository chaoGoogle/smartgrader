"""
OCR 转写服务（v1.6 / v1.8）服务化 HTTP API 异步客户端。

严格遵循OCR接口规范：
- 官方文档：https://www.paddleocr.ai/main/en/version3.x/pipeline_usage/PaddleOCR-VL.html
- AI Studio 托管文档：https://ai.baidu.com/ai-doc/AISTUDIO/Tmx6zw0xv
- 端点：POST /layout-parsing
- 鉴权：自建服务默认无鉴权；托管服务接口必须使用 `Authorization: token <TOKEN>`
- 重试边界：403/413/422/429 立即失败；500/502/503/504 与网络超时执行指数退避重试
"""

from __future__ import annotations

import asyncio
import base64
import io
import random
import uuid
from dataclasses import dataclass, field
from enum import Enum
from pathlib import Path
from typing import Any, Optional

import httpx
from PIL import Image, ImageOps
from pydantic import BaseModel, Field

from app.services.image_pipeline import _read_bytes_retry

# 本地 OpenAI 兼容多模态模型（如 LM Studio mmpro / deepseek-ocr-2）逐行纯文本/Markdown OCR 提示词
OPENAI_VISION_SYSTEM_PROMPT = (
    "你是一个高精度的中文手写与印刷体 OCR 转写引擎。"
    "请严格逐行识别图片中的全部文字、题号、公式、竖式二进制数字和标点。"
    "只输出纯文本或简洁 Markdown，一行一行按原文版面顺序输出，不要添加任何开场白、总结、解释或点评。"
    "若图片包含手绘电路图或示意图，在对应位置用简短单行标注图中的文字标签与连接关系。"
)
OPENAI_VISION_USER_PROMPT = (
    "请对这张图片进行完整 OCR 识别，严格按纯文本或 Markdown 格式逐行输出结果（一行一行清晰呈现），"
    "不要遗漏任何数字、符号或手写内容，不要输出多余说明。"
)


class DeploymentMode(str, Enum):
    """OCR 转写服务接入模式。"""

    SELF_HOSTED = "self_hosted"
    AI_STUDIO = "ai_studio"
    OPENAI_VISION = "openai_vision"
    MOCK = "mock"


class FileType(int, Enum):
    """官方 fileType 枚举：0=PDF，1=图像。"""

    PDF = 0
    IMAGE = 1


def _safe_int(value: Any, default: int) -> int:
    """防御性转 int：None / 非数值回落默认值，避免单个脏字段炸整页解析（500 → 502 优雅降级）。"""
    if value is None:
        return default
    try:
        return int(value)
    except (TypeError, ValueError):
        return default


def _safe_float(value: Any, default: float) -> float:
    """防御性转 float：None / 非数值回落默认值。"""
    if value is None:
        return default
    try:
        return float(value)
    except (TypeError, ValueError):
        return default


def _as_dict(value: Any) -> dict[str, Any]:
    """取值并强制为 dict：None / 非对象回落空字典，防脏类型字段炸整页解析。"""
    return value if isinstance(value, dict) else {}


class PaddleOCRVLError(Exception):
    """OCR 客户端基础异常。"""

    def __init__(
        self,
        message: str,
        *,
        http_status: Optional[int] = None,
        error_code: Optional[int] = None,
        log_id: Optional[str] = None,
    ) -> None:
        """初始化OCR接口异常并记录 HTTP 状态码、错误码与日志 ID。"""
        super().__init__(message)
        self.http_status = http_status
        self.error_code = error_code
        self.log_id = log_id


class PaddleOCRVLAuthError(PaddleOCRVLError):
    """403：Token 错误或与服务地址不匹配（不可重试）。"""


class PaddleOCRVLPayloadTooLargeError(PaddleOCRVLError):
    """413：请求体过大（不可重试）。"""


class PaddleOCRVLValidationError(PaddleOCRVLError):
    """422：请求参数不合法（不可重试）。"""


class PaddleOCRVLQuotaExceededError(PaddleOCRVLError):
    """429：超出单日配额或触发限流（不可重试）。"""


class PaddleOCRVLServerError(PaddleOCRVLError):
    """5xx：服务端异常或网关超时（支持退避重试）。"""


class ParsingBlock(BaseModel):
    """官方 prunedResult.parsing_res_list 单块结构。"""

    block_label: str = Field(..., description="版面块类别（text/formula/table/image/doc_title等）")
    block_content: str = Field(default="", description="该块识别出的文字或公式内容")
    block_bbox: list[float] = Field(default_factory=list, description="像素边界框 [x1, y1, x2, y2]")
    block_id: int = Field(default=0, description="版面区域索引")
    block_order: Optional[int] = Field(default=None, description="阅读顺序编号")


class LayoutParsingPage(BaseModel):
    """单页版面解析结构化结果。"""

    width: int = Field(default=0, description="页面像素宽")
    height: int = Field(default=0, description="页面像素高")
    angle: int = Field(default=0, description="文档方向分类检出旋转角度")
    parsing_res_list: list[ParsingBlock] = Field(default_factory=list, description="按阅读顺序排列的解析块")
    markdown_text: str = Field(default="", description="完整 Markdown 文本")
    raw_pruned_result: dict[str, Any] = Field(default_factory=dict, description="原始 prunedResult 字典")


class LayoutParsingResponse(BaseModel):
    """POST /layout-parsing 标准化解析结果。"""

    log_id: str = Field(..., description="官方请求 UUID")
    error_code: int = Field(default=0, description="错误码，0 表示成功")
    error_msg: str = Field(default="Success", description="错误说明")
    pages: list[LayoutParsingPage] = Field(default_factory=list, description="逐页解析结果")
    data_info: dict[str, Any] = Field(default_factory=dict, description="输入文件元信息")


@dataclass(slots=True)
class LayoutParsingOptions:
    """POST /layout-parsing 可选请求字段（仅序列化非 None 项，兼容 v1.6 与 v1.8）。"""

    use_doc_orientation_classify: Optional[bool] = True
    use_doc_unwarping: Optional[bool] = True
    use_layout_detection: Optional[bool] = True
    use_chart_recognition: Optional[bool] = False
    use_ocr_for_image_block: Optional[bool] = None
    layout_threshold: Optional[float] = None
    min_pixels: Optional[int] = None
    max_pixels: Optional[int] = None
    prettify_markdown: Optional[bool] = True
    return_markdown_images: Optional[bool] = False
    visualize: Optional[bool] = False

    def to_payload(self) -> dict[str, Any]:
        """转换为OCR官方驼峰命名 JSON 字典并过滤 None 字段。"""
        raw = {
            "useDocOrientationClassify": self.use_doc_orientation_classify,
            "useDocUnwarping": self.use_doc_unwarping,
            "useLayoutDetection": self.use_layout_detection,
            "useChartRecognition": self.use_chart_recognition,
            "useOcrForImageBlock": self.use_ocr_for_image_block,
            "layoutThreshold": self.layout_threshold,
            "minPixels": self.min_pixels,
            "maxPixels": self.max_pixels,
            "prettifyMarkdown": self.prettify_markdown,
            "returnMarkdownImages": self.return_markdown_images,
            "visualize": self.visualize,
        }
        return {k: v for k, v in raw.items() if v is not None}


@dataclass(slots=True)
class PaddleOCRVLConfig:
    """OCR 客户端连接与重试配置。"""

    mode: DeploymentMode = DeploymentMode.SELF_HOSTED
    base_url: str = "http://localhost:8080"
    api_token: str = ""
    model_name: str = "mmpro"
    max_image_side: int = 1536
    max_tokens: int = 2048
    timeout_seconds: float = 120.0
    max_retries: int = 2
    retry_backoff_base: float = 0.5
    extra_headers: dict[str, str] = field(default_factory=dict)

    def endpoint_url(self) -> str:
        """构造规范化的 OCR 请求完整地址（支持 /layout-parsing 与 OpenAI /chat/completions）。"""
        # strip 防御：历史配置行可能持久化了带首尾空格的地址，httpx 会解析出 %20 前缀
        base = self.base_url.strip().rstrip("/")
        if self.mode == DeploymentMode.OPENAI_VISION:
            if base.endswith("/chat/completions"):
                return base
            return f"{base}/chat/completions"
        if base.endswith("/layout-parsing"):
            return base
        return f"{base}/layout-parsing"

    def models_url(self) -> str:
        """构造 OpenAI 兼容 /models 探测地址。"""
        base = self.base_url.strip().rstrip("/")
        if base.endswith("/chat/completions"):
            base = base[: -len("/chat/completions")]
        return f"{base}/models"

    def build_headers(self) -> dict[str, str]:
        """构造符合接口规范的请求头（AI Studio 强制小写 token 前缀，OpenAI 兼容 Bearer）。"""
        headers = {"Content-Type": "application/json", **self.extra_headers}
        if self.mode == DeploymentMode.OPENAI_VISION:
            if self.api_token.strip():
                headers["Authorization"] = f"Bearer {self.api_token.strip()}"
            return headers
        if self.mode == DeploymentMode.AI_STUDIO:
            token = self.api_token.strip()
            if not token:
                raise PaddleOCRVLAuthError("AI_STUDIO 模式必须配置有效的 api_token", http_status=403)
            headers["Authorization"] = f"token {token}"
        elif self.api_token.strip():
            # 自建服务若通过反向代理配置了 token，也按官方格式透传
            headers["Authorization"] = f"token {self.api_token.strip()}"
        return headers


class PaddleOCRVLClient:
    """OCR 转写服务 API 异步客户端。"""

    def __init__(
        self,
        config: PaddleOCRVLConfig,
        http_client: Optional[httpx.AsyncClient] = None,
    ) -> None:
        """初始化客户端，支持注入自定义 httpx.AsyncClient 或通过 async with 复用持久连接池。"""
        self.config = config
        self._external_client = http_client
        self._managed_client: Optional[httpx.AsyncClient] = None

    async def __aenter__(self) -> "PaddleOCRVLClient":
        """进入异步上下文时初始化持久连接池，批量批改时复用 TCP/TLS 连接。"""
        if self._external_client is None and self.config.mode != DeploymentMode.MOCK:
            limits = httpx.Limits(max_connections=20, max_keepalive_connections=10)
            timeout = httpx.Timeout(self.config.timeout_seconds, connect=10.0)
            self._managed_client = httpx.AsyncClient(timeout=timeout, limits=limits, follow_redirects=False)
        return self

    async def __aexit__(self, *_args: object) -> None:
        """退出异步上下文时优雅关闭内部连接池。"""
        if self._managed_client is not None:
            await self._managed_client.aclose()
            self._managed_client = None

    async def parse_image_bytes(
        self,
        image_bytes: bytes,
        options: Optional[LayoutParsingOptions] = None,
        *,
        hint_student_no: str = "",
    ) -> LayoutParsingResponse:
        """将内存图像字节编码后调用 OCR 接口（支持 Mock / OpenAI VLM / /layout-parsing）。"""
        if self.config.mode == DeploymentMode.MOCK:
            return self._build_mock_response(hint_student_no=hint_student_no)
        if self.config.mode == DeploymentMode.OPENAI_VISION:
            return await self._post_openai_vision_ocr(image_bytes)

        encoded = base64.b64encode(image_bytes).decode("ascii")
        payload: dict[str, Any] = {
            "file": encoded,
            "fileType": FileType.IMAGE.value,
            **(options or LayoutParsingOptions()).to_payload(),
        }
        return await self._post_layout_parsing(payload)

    def _prepare_vision_jpeg_b64(self, image_bytes: bytes) -> tuple[str, int, int]:
        """防 OOM 预处理：EXIF 旋正并缩放长边至 max_image_side 以下，转 JPEG Q88。"""
        try:
            with Image.open(io.BytesIO(image_bytes)) as raw:
                img = ImageOps.exif_transpose(raw).convert("RGB")
                w, h = img.size
                long_edge = max(w, h)
                if long_edge > self.config.max_image_side:
                    scale = self.config.max_image_side / long_edge
                    img = img.resize(
                        (max(1, int(round(w * scale))), max(1, int(round(h * scale)))),
                        Image.Resampling.LANCZOS,
                    )
                buf = io.BytesIO()
                img.save(buf, format="JPEG", quality=88, optimize=True)
                return base64.b64encode(buf.getvalue()).decode("ascii"), img.width, img.height
        except Exception:
            # 非图像桩字节（如单测 fake bytes）直接透传 base64
            return base64.b64encode(image_bytes).decode("ascii"), 0, 0

    async def _post_openai_vision_ocr(self, image_bytes: bytes) -> LayoutParsingResponse:
        """单图无历史上下文调用 OpenAI 兼容多模态模型，输出纯文本/Markdown 逐行 OCR。"""
        b64, width, height = self._prepare_vision_jpeg_b64(image_bytes)
        url = self.config.endpoint_url()
        headers = self.config.build_headers()
        payload: dict[str, Any] = {
            "model": self.config.model_name or "mmpro",
            "temperature": 0.0,
            "max_tokens": self.config.max_tokens,
            "messages": [
                {"role": "system", "content": OPENAI_VISION_SYSTEM_PROMPT},
                {
                    "role": "user",
                    "content": [
                        {"type": "text", "text": OPENAI_VISION_USER_PROMPT},
                        {"type": "image_url", "image_url": {"url": f"data:image/jpeg;base64,{b64}"}},
                    ],
                },
            ],
        }
        active_client = self._external_client or self._managed_client
        try:
            if active_client is not None:
                response = await active_client.post(url, json=payload, headers=headers)
            else:
                timeout = httpx.Timeout(self.config.timeout_seconds, connect=10.0)
                async with httpx.AsyncClient(timeout=timeout, follow_redirects=False) as client:
                    response = await client.post(url, json=payload, headers=headers)
        except (httpx.TimeoutException, httpx.TransportError) as exc:
            raise PaddleOCRVLServerError(f"调用本地多模态 OCR 网络/超时异常: {exc}") from exc

        if response.status_code != 200:
            self._raise_for_status(response.status_code, response.text[:300], None)

        try:
            data = response.json()
        except ValueError as exc:
            raise PaddleOCRVLError(f"本地多模态 OCR 返回非 JSON：{response.text[:120]}") from exc

        choices = data.get("choices") or []
        raw_text = ""
        if choices and isinstance(choices[0], dict):
            msg = choices[0].get("message") or {}
            raw_text = str(msg.get("content") or "").strip()

        lines = [ln.strip() for ln in raw_text.splitlines() if ln.strip()]
        blocks = [
            ParsingBlock(block_label="text", block_content=ln, block_id=idx, block_order=idx)
            for idx, ln in enumerate(lines)
        ]
        page = LayoutParsingPage(
            width=width,
            height=height,
            markdown_text="\n".join(lines),
            parsing_res_list=blocks,
        )
        return LayoutParsingResponse(
            log_id=str(data.get("id") or f"vlm-{uuid.uuid4().hex[:10]}"),
            error_code=0,
            error_msg="Success",
            pages=[page],
        )

    async def parse_image_file(
        self,
        image_path: str | Path,
        options: Optional[LayoutParsingOptions] = None,
        *,
        hint_student_no: str = "",
    ) -> LayoutParsingResponse:
        """读取本地图片文件并调用 OCR 解析接口。"""
        # 复用派生图读取重试：同 sha 并发上传 os.replace 派生图时 Windows 瞬时 Errno 13 / WinError 5
        raw_bytes = _read_bytes_retry(Path(image_path))
        return await self.parse_image_bytes(raw_bytes, options=options, hint_student_no=hint_student_no)

    async def health_check(self) -> dict[str, Any]:
        """探测OCR服务地址连通性（Mock 模式下直接返回就绪状态）。"""
        if self.config.mode == DeploymentMode.MOCK:
            return {
                "ok": True,
                "mode": self.config.mode.value,
                "endpoint": self.config.endpoint_url(),
                "detail": "当前为离线 Mock 模式，可直接演示与测试完整 L1/L2/L3 流程",
            }

        url = self.config.models_url() if self.config.mode == DeploymentMode.OPENAI_VISION else self.config.endpoint_url()
        try:
            async with httpx.AsyncClient(timeout=8.0, follow_redirects=False) as client:
                if self.config.mode == DeploymentMode.OPENAI_VISION:
                    resp = await client.get(url, headers=self.config.build_headers())
                else:
                    # 仅探测基础路径或 OPTIONS，不上传空文档消耗配额
                    resp = await client.options(url, headers=self.config.build_headers())
                return {
                    "ok": resp.status_code < 500,
                    "mode": self.config.mode.value,
                    "endpoint": url,
                    "status_code": resp.status_code,
                    "detail": "OCR 转写服务网络可达",
                }
        except Exception as exc:
            return {
                "ok": False,
                "mode": self.config.mode.value,
                "endpoint": url,
                "detail": f"无法连接OCR服务：{exc}",
            }

    async def _post_layout_parsing(self, payload: dict[str, Any]) -> LayoutParsingResponse:
        """发送 POST /layout-parsing 请求，按官方错误码执行精准失败与指数退避重试。"""
        url = self.config.endpoint_url()
        headers = self.config.build_headers()

        last_exc: Optional[Exception] = None
        for attempt in range(self.config.max_retries + 1):
            try:
                active_client = self._external_client or self._managed_client
                if active_client is not None:
                    response = await active_client.post(url, json=payload, headers=headers)
                else:
                    timeout = httpx.Timeout(self.config.timeout_seconds, connect=10.0)
                    async with httpx.AsyncClient(timeout=timeout, follow_redirects=False) as client:
                        response = await client.post(url, json=payload, headers=headers)

                if response.status_code == 200:
                    try:
                        data = response.json()
                    except ValueError as exc:  # JSONDecodeError 为 ValueError 子类：网关返回 HTML 错误页等
                        raise PaddleOCRVLError(
                            f"OCR返回非 JSON 响应体：{response.text[:120]}",
                            http_status=200,
                            error_code=200,
                        ) from exc
                    data = _as_dict(data)
                    error_code = _safe_int(data.get("errorCode"), 0)
                    if error_code != 0:
                        self._raise_for_status(
                            error_code,
                            str(data.get("errorMsg", "OCR 返回业务错误")),
                            data.get("logId"),
                        )
                    return self._parse_official_response(data)

                # 解析非 200 响应体中的 logId 与 errorMsg
                error_msg = response.text[:300]
                log_id = None
                try:
                    err_json = response.json()
                    error_msg = str(err_json.get("errorMsg", error_msg))
                    log_id = err_json.get("logId")
                except Exception:
                    pass

                if response.status_code in (403, 413, 422, 429):
                    self._raise_for_status(response.status_code, error_msg, log_id)

                if response.status_code in (500, 502, 503, 504):
                    last_exc = PaddleOCRVLServerError(
                        f"OCR服务端错误 ({response.status_code}): {error_msg}",
                        http_status=response.status_code,
                        error_code=response.status_code,
                        log_id=log_id,
                    )
                    if attempt < self.config.max_retries:
                        await self._sleep_backoff(attempt)
                        continue
                    raise last_exc

                raise PaddleOCRVLError(
                    f"未预期的 HTTP 状态码 ({response.status_code}): {error_msg}",
                    http_status=response.status_code,
                    error_code=response.status_code,
                    log_id=log_id,
                )
            except (PaddleOCRVLAuthError, PaddleOCRVLPayloadTooLargeError, PaddleOCRVLValidationError, PaddleOCRVLQuotaExceededError):
                raise
            except (httpx.TimeoutException, httpx.TransportError) as exc:
                last_exc = PaddleOCRVLServerError(f"调用OCR服务网络/超时异常: {exc}")
                if attempt < self.config.max_retries:
                    await self._sleep_backoff(attempt)
                    continue
                raise last_exc from exc

        raise last_exc or PaddleOCRVLError("调用 OCR 转写服务失败")

    async def _sleep_backoff(self, attempt: int) -> None:
        """执行带轻微抖动的指数退避等待。"""
        delay = self.config.retry_backoff_base * (2 ** attempt)
        jitter = delay * random.uniform(0.0, 0.2)
        await asyncio.sleep(delay + jitter)

    @staticmethod
    def _raise_for_status(status_code: int, error_msg: str, log_id: Optional[str]) -> None:
        """根据OCR官方错误码抛出对应的强类型异常。"""
        kwargs = {"http_status": status_code, "error_code": status_code, "log_id": log_id}
        if status_code == 403:
            raise PaddleOCRVLAuthError(f"鉴权失败 (403): {error_msg}", **kwargs)
        if status_code == 413:
            raise PaddleOCRVLPayloadTooLargeError(f"文件体积超限 (413): {error_msg}", **kwargs)
        if status_code == 422:
            raise PaddleOCRVLValidationError(f"请求参数无效 (422): {error_msg}", **kwargs)
        if status_code == 429:
            raise PaddleOCRVLQuotaExceededError(f"超出配额/限流 (429): {error_msg}", **kwargs)
        raise PaddleOCRVLServerError(f"服务端异常 ({status_code}): {error_msg}", **kwargs)

    @staticmethod
    def _parse_official_response(data: dict[str, Any]) -> LayoutParsingResponse:
        """将官方 JSON 响应反序列化为强类型 LayoutParsingResponse（脏字段逐个兜底，不整页崩溃）。"""
        result_obj = _as_dict(data.get("result"))
        raw_pages = result_obj.get("layoutParsingResults") or []
        pages: list[LayoutParsingPage] = []

        for page_item in raw_pages:
            page_item = _as_dict(page_item)
            pruned = _as_dict(page_item.get("prunedResult"))
            preproc = _as_dict(pruned.get("doc_preprocessor_res"))
            blocks: list[ParsingBlock] = []
            for raw_block in pruned.get("parsing_res_list") or []:
                raw_block = _as_dict(raw_block)
                block_order = raw_block.get("block_order")
                blocks.append(
                    ParsingBlock(
                        block_label=str(raw_block.get("block_label", "text")),
                        block_content=str(raw_block.get("block_content", "")),
                        block_bbox=[_safe_float(x, 0.0) for x in (raw_block.get("block_bbox") or [])],
                        block_id=_safe_int(raw_block.get("block_id"), len(blocks)),
                        block_order=None if block_order is None else _safe_int(block_order, 0),
                    )
                )

            markdown_obj = _as_dict(page_item.get("markdown"))
            pages.append(
                LayoutParsingPage(
                    width=_safe_int(pruned.get("width"), 0),
                    height=_safe_int(pruned.get("height"), 0),
                    angle=_safe_int(preproc.get("angle"), 0),
                    parsing_res_list=blocks,
                    markdown_text=str(markdown_obj.get("text", "")),
                    raw_pruned_result=pruned,
                )
            )

        return LayoutParsingResponse(
            log_id=str(data.get("logId", "")),
            error_code=_safe_int(data.get("errorCode"), 0),
            error_msg=str(data.get("errorMsg", "Success")),
            pages=pages,
            data_info=_as_dict(result_obj.get("dataInfo")),
        )

    @staticmethod
    def _build_mock_response(hint_student_no: str = "") -> LayoutParsingResponse:
        """构造严格符合官方字段结构的 408 计组离线仿真响应，便于无 GPU 环境联调。"""
        # 针对不同学号返回差异化真实计组手写样本（对齐原型张小明/王雨桐/李思远/周明轩）
        if hint_student_no.endswith("29"):
            q1_text = "1. Cache 替换算法包括 LRU、FIFO 和随机替换，回写法需要脏位维护主存一致性。"
            circuit_text = "4. 手绘 4 片 16K×4 位芯片连接图，未完整画出 8 片分组。"
        else:
            q1_text = (
                "1. CISC 指令复杂且字长变长，RISC 指令精简定长；"
                "CISC 以微程序控制器为主，RISC 以硬步线控制器为主；"
                "RISC 仅通过 Load/Store 指令访问主存。"
            )
            circuit_text = "4. 图 3.13 字位同时扩展：8 片 16K×4 位 RAM 芯片分 4 组，2/4 译码器接 A15、A14，A0~A13、D0~D7 标注完整。"

        raw_mock = {
            "logId": str(uuid.uuid4()),
            "errorCode": 0,
            "errorMsg": "Success",
            "result": {
                "layoutParsingResults": [
                    {
                        "prunedResult": {
                            "width": 1600,
                            "height": 2200,
                            "doc_preprocessor_res": {"angle": 0},
                            "parsing_res_list": [
                                {
                                    "block_label": "text",
                                    "block_content": q1_text,
                                    "block_bbox": [80.0, 120.0, 1500.0, 320.0],
                                    "block_id": 0,
                                    "block_order": 1,
                                },
                                {
                                    "block_label": "table",
                                    "block_content": (
                                        "2. Cache 直接映射地址结构框：主存字块标记 18位 | Cache字块标记 10位 | 字块内地址 4位。"
                                        "标记项=18+1+1=20位，标记阵列=20K位，存储容量=128K位，总容量=148K位。"
                                    ),
                                    "block_bbox": [80.0, 360.0, 1500.0, 620.0],
                                    "block_id": 1,
                                    "block_order": 2,
                                },
                                {
                                    "block_label": "formula",
                                    "block_content": (
                                        "3. 原码一位乘 X=+0.1101, Y=+0.1011\n"
                                        "第1轮: y=1 +X 001101 -> 右移 000110 | 1101 | 1(丢)\n"
                                        "第2轮: y=1 +X 010011 -> 右移 001001 | 1110 | 1(丢)\n"
                                        "第3轮: y=0 +0 001011 -> 右移 000101 | 1111 | 0(丢)\n"
                                        "第4轮: y=1 +X 010010 -> 右移 001001 | 0111 | 1(丢)\n"
                                        "符号位 = X0 ⊕ Y0 = 0 ⊕ 0 = 0；X·Y = +0.10010111"
                                    ),
                                    "block_bbox": [80.0, 660.0, 1500.0, 1340.0],
                                    "block_id": 2,
                                    "block_order": 3,
                                },
                                {
                                    "block_label": "image",
                                    "block_content": circuit_text,
                                    "block_bbox": [100.0, 1380.0, 1480.0, 2080.0],
                                    "block_id": 3,
                                    "block_order": 4,
                                },
                            ],
                        },
                        "markdown": {
                            "text": f"{q1_text}\n\n{circuit_text}",
                            "images": None,
                        },
                    }
                ],
                "dataInfo": {"type": "image", "width": 1600, "height": 2200},
            },
        }
        return PaddleOCRVLClient._parse_official_response(raw_mock)
