"""
阅卷助手 SmartGrader 后端全局配置模块。
统一管理数据库路径、本地图像存储目录、JWT 鉴权密钥、飞桨 PaddleOCR-VL 官方接口参数、
安全防护阈值、并发度控制及 100% 强制人工复核硬约束（系统锁定不可关闭）。
"""

import secrets
from pathlib import Path
from pydantic import Field
from pydantic_settings import BaseSettings, SettingsConfigDict

# 进程级随机兜底密钥（未在环境变量显式配置 JWT 密钥时使用，避免硬编码弱默认密钥）
_EPHEMERAL_JWT_SECRET = secrets.token_urlsafe(48)


class Settings(BaseSettings):
    """系统运行配置类，优先从环境变量或 .env 文件加载。"""

    model_config = SettingsConfigDict(
        env_file=".env",
        env_file_encoding="utf-8",
        extra="ignore",
    )

    # 数据库与本地存储配置
    smartgrader_database_url: str = Field(
        default="sqlite:///./data/smartgrader.db",
        description="SQLAlchemy 数据库连接串",
    )
    smartgrader_storage_dir: str = Field(
        default="./data/storage",
        description="作业原图、标准图与派生图存储根目录",
    )

    # 身份认证与安全配置
    jwt_secret_key: str = Field(
        default="",
        description="HS256 JWT 签名密钥（生产环境建议设置至少 32 位随机强密钥）",
    )
    jwt_expire_minutes: int = Field(default=480, ge=5, le=10080, description="登录令牌有效期（分钟）")
    cookie_secure: bool = Field(default=False, description="HTTPS 公网部署时设为 True 开启 Secure Cookie")
    cors_allow_origins: str = Field(
        default="http://localhost:5173,http://127.0.0.1:5173,http://localhost:8000,http://127.0.0.1:8000",
        description="逗号分隔的允许跨域来源白名单",
    )
    max_upload_mb: int = Field(default=25, ge=1, le=100, description="单张上传图片体积上限（MB）")
    max_image_pixels: int = Field(default=40_000_000, ge=1, description="单图最大像素上限（防解压炸弹）")
    grading_concurrency: int = Field(default=4, ge=1, le=16, description="整班并发初评最大并发数")

    # 飞桨 PaddleOCR-VL 官方服务配置（POST /layout-parsing）
    paddleocr_vl_base_url: str = Field(
        default="http://localhost:8080",
        description="飞桨 PaddleOCR-VL 服务基础地址（自建容器或 AI Studio 托管）",
    )
    paddleocr_vl_token: str = Field(
        default="",
        description="百度 AI Studio 鉴权 Token（自建本地服务可留空）",
    )
    paddleocr_vl_mock_mode: bool = Field(
        default=True,
        description="是否启用离线 Mock 模式（未启动 GPU 服务时用于演示与测试）",
    )
    paddleocr_vl_use_orientation: bool = Field(
        default=True,
        description="是否开启文档方向分类自动旋正（useDocOrientationClassify）",
    )
    paddleocr_vl_use_unwarping: bool = Field(
        default=True,
        description="是否开启曲面/折痕展平矫正（useDocUnwarping）",
    )
    paddleocr_vl_timeout_seconds: float = Field(
        default=120.0,
        description="调用飞桨 OCR 接口超时秒数",
    )

    # L1 语义初评大模型配置（OpenAI 协议兼容）
    llm_api_base_url: str = Field(
        default="http://localhost:1234/v1",
        description="OpenAI 协议兼容接口地址（默认本地 LM Studio；亦支持 DeepSeek / Qwen / vLLM / Ollama）",
    )
    llm_api_key: str = Field(
        default="",
        description="语义大模型 API Key",
    )
    llm_model_name: str = Field(
        default="mmpro",
        description="L1 简答题初评与标准图反推模型名（LM Studio 模型键）",
    )
    llm_mock_mode: bool = Field(
        default=True,
        description="是否启用语义判分离线 Mock 模式",
    )
    llm_timeout_seconds: float = Field(
        default=120.0,
        description="语义大模型调用超时秒数",
    )

    # 大图视觉无损瘦身与三档派生参数（ge/le 约束让负值/零值/越界在启动期即失败，快于上传期 400）
    image_archive_max_edge: int = Field(default=2560, ge=16, description="归档底图长边上限")
    image_ocr_max_edge: int = Field(default=2048, ge=16, description="OCR 推理图长边上限")
    image_preview_max_edge: int = Field(default=1280, ge=16, description="复核台预览图长边上限")
    image_thumb_max_edge: int = Field(default=320, ge=16, description="列表缩略图长边上限")
    image_webp_quality: int = Field(default=92, ge=1, le=100, description="归档 WebP 视觉无损质量")

    @property
    def effective_jwt_secret(self) -> str:
        """返回生效的 JWT 密钥（未显式配置时使用进程随机密钥，杜绝弱默认密码）。"""
        return self.jwt_secret_key.strip() or _EPHEMERAL_JWT_SECRET

    @property
    def cors_origins_list(self) -> list[str]:
        """解析允许的跨域白名单列表。"""
        return [item.strip() for item in self.cors_allow_origins.split(",") if item.strip()]

    @property
    def max_upload_bytes(self) -> int:
        """返回单图上传字节上限。"""
        return self.max_upload_mb * 1024 * 1024

    @property
    def mandatory_human_review_locked(self) -> bool:
        """强制全量人工复核门禁：系统永久锁定为 True，禁止跳过复核。"""
        return True

    def ensure_directories(self) -> Path:
        """确保本地存储与数据库父目录存在并返回存储根路径。"""
        storage = Path(self.smartgrader_storage_dir).resolve()
        storage.mkdir(parents=True, exist_ok=True)
        url = self.smartgrader_database_url
        if url.startswith("sqlite"):
            # 兼容 sqlite:/// 与 sqlite+pysqlite:/// 两种连接串写法，均剥出库文件路径；
            # 旧实现只认 sqlite:/// 前缀，pysqlite 显式写法会漏建数据库父目录导致 create_engine 失败
            db_rel = (
                url[len("sqlite+pysqlite:///"):]
                if url.startswith("sqlite+pysqlite:///")
                else url[len("sqlite:///"):]
            )
            if db_rel and db_rel != ":memory:":
                Path(db_rel).resolve().parent.mkdir(parents=True, exist_ok=True)
        return storage


settings = Settings()
