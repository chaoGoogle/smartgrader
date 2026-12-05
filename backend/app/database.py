"""
数据库引擎与会话管理模块。
默认使用 SQLite 零运维启动，支持通过配置无缝切换至 PostgreSQL。
"""

from collections.abc import Generator
from sqlalchemy import create_engine
from sqlalchemy.orm import DeclarativeBase, Session, sessionmaker

from app.config import settings


class Base(DeclarativeBase):
    """SQLAlchemy 2.0 声明式 ORM 基类。"""


def build_engine(database_url: str | None = None):
    """根据连接串构造 SQLAlchemy 引擎，自动处理 SQLite 线程参数。"""
    url = database_url or settings.smartgrader_database_url
    connect_args = {"check_same_thread": False} if url.startswith("sqlite") else {}
    return create_engine(url, connect_args=connect_args, future=True)


engine = build_engine()
SessionLocal = sessionmaker(bind=engine, autoflush=False, autocommit=False, expire_on_commit=False)


def init_db() -> None:
    """初始化数据库表结构并确保存储目录就绪。"""
    settings.ensure_directories()
    # 延迟导入模型以确保所有 ORM 表均已注册到 Base.metadata
    from app import models  # noqa: F401

    Base.metadata.create_all(bind=engine)


def get_db() -> Generator[Session, None, None]:
    """FastAPI 依赖注入函数：为每次请求提供独立数据库会话并在结束时关闭。"""
    db = SessionLocal()
    try:
        yield db
    finally:
        db.close()
