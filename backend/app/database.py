"""
数据库引擎与会话管理模块。
默认使用 SQLite 零运维启动，自动开启 WAL 模式、busy_timeout 与外键约束保障并发读写稳定；
支持通过配置无缝切换至 PostgreSQL。
"""

from collections.abc import Generator
from sqlalchemy import create_engine, event
from sqlalchemy.orm import DeclarativeBase, Session, sessionmaker

from app.config import settings


class Base(DeclarativeBase):
    """SQLAlchemy 2.0 声明式 ORM 基类。"""


def build_engine(database_url: str | None = None):
    """根据连接串构造 SQLAlchemy 引擎，并为 SQLite 自动启用 WAL 与并发锁超时优化。"""
    url = database_url or settings.smartgrader_database_url
    is_sqlite = url.startswith("sqlite")
    connect_args = {"check_same_thread": False, "timeout": 15} if is_sqlite else {}
    eng = create_engine(url, connect_args=connect_args, future=True)

    if is_sqlite:
        @event.listens_for(eng, "connect")
        def _set_sqlite_pragmas(dbapi_conn, _connection_record) -> None:
            """启用 SQLite WAL 日志、外键约束及 5 秒忙等待，防止高并发上传锁库。"""
            cursor = dbapi_conn.cursor()
            cursor.execute("PRAGMA journal_mode=WAL;")
            cursor.execute("PRAGMA synchronous=NORMAL;")
            cursor.execute("PRAGMA busy_timeout=5000;")
            cursor.execute("PRAGMA foreign_keys=ON;")
            cursor.close()

    return eng


engine = build_engine()
SessionLocal = sessionmaker(bind=engine, autoflush=False, autocommit=False, expire_on_commit=False)


def init_db() -> None:
    """初始化数据库表结构并确保存储目录就绪。"""
    settings.ensure_directories()
    from app import models  # noqa: F401

    Base.metadata.create_all(bind=engine)


def get_db() -> Generator[Session, None, None]:
    """FastAPI 依赖注入函数：为每次请求提供独立数据库会话并在结束时关闭。"""
    db = SessionLocal()
    try:
        yield db
    finally:
        db.close()
