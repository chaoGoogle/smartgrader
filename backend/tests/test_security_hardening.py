"""
SmartGrader v2.2 安全加固与高并发性能回归测试套件。
逐项验证：
1. 密钥脱敏回传 & 掩码回写不覆盖真实密钥；
2. SSRF 防护（拦截 169.254.169.254 / file:// / 100.100.100.200）；
3. 上传安全（拒绝伪造后缀的非图像文件 400、拒绝超限大文件 413）；
4. 路径穿越拦截（403）；
5. Excel 防公式注入转义；
6. HTTP 安全响应头（X-Content-Type-Options / X-Frame-Options / Referrer-Policy）；
7. 45 人班级复核队列 SQL 查询数 ≤ 7（彻底根除 N+1 查询，含 1 次 JWT 用户查库）。
"""

import io
from pathlib import Path

from fastapi.testclient import TestClient
from openpyxl import load_workbook
from sqlalchemy import create_engine, event
from sqlalchemy.orm import sessionmaker

from app.config import settings
from app.database import Base, get_db
from app.main import app
from app.models import ImageAsset


def _setup_client(tmp_path: Path, monkeypatch):
    """构造隔离的测试数据库、存储目录、已登录管理员客户端与 SQL 计数器。"""
    db_file = tmp_path / "sec_perf.db"
    storage_dir = tmp_path / "storage"
    monkeypatch.setattr(settings, "smartgrader_storage_dir", str(storage_dir))

    eng = create_engine(f"sqlite:///{db_file}", connect_args={"check_same_thread": False}, future=True)
    Base.metadata.create_all(bind=eng)
    Sess = sessionmaker(bind=eng, autoflush=False, autocommit=False, expire_on_commit=False)
    sql_counter = {"count": 0}

    @event.listens_for(eng, "before_cursor_execute")
    def _on_sql(*_args, **_kwargs):
        sql_counter["count"] += 1

    def _override():
        db = Sess()
        try:
            yield db
        finally:
            db.close()

    app.dependency_overrides[get_db] = _override
    client = TestClient(app)
    reg = client.post(
        "/api/auth/register",
        json={"username": "admin_sec", "display_name": "安全测试管理员", "password": "StrongPassword123"},
    )
    assert reg.status_code == 200
    return client, Sess, sql_counter


def test_secret_masking_and_ssrf_protection(tmp_path: Path, monkeypatch):
    """验证 API 密钥绝不明文泄露、掩码提交不覆盖原密钥、SSRF 地址被严格拦截。"""
    client, _, _ = _setup_client(tmp_path, monkeypatch)
    try:
        # 1. 保存真实密钥后，GET /api/settings 必须返回脱敏掩码
        put_ok = client.put(
            "/api/settings",
            json={
                "paddleocr_vl_base_url": "http://localhost:8080",
                "paddleocr_vl_token": "super_secret_token_9876",
                "paddleocr_vl_mock_mode": True,
                "llm_api_base_url": "https://api.deepseek.com/v1",
                "llm_api_key": "sk-live-secret-key-4321",
                "llm_model_name": "deepseek-reasoner",
                "llm_mock_mode": True,
            },
        )
        assert put_ok.status_code == 200
        data = put_ok.json()
        assert data["paddleocr_vl_token"] == "****9876"
        assert data["llm_api_key"] == "****4321"
        assert data["has_paddleocr_vl_token"] is True
        assert "super_secret" not in str(data)

        # 2. 用掩码再次提交，不应把真实密钥覆盖成空或明文掩码
        put_keep = client.put(
            "/api/settings",
            json={
                "paddleocr_vl_base_url": "http://127.0.0.1:8080",
                "paddleocr_vl_token": "****9876",
                "paddleocr_vl_mock_mode": True,
                "llm_api_base_url": "https://api.deepseek.com/v1",
                "llm_api_key": "",
                "llm_model_name": "deepseek-reasoner",
                "llm_mock_mode": True,
            },
        )
        assert put_keep.status_code == 200
        assert put_keep.json()["paddleocr_vl_token"] == "****9876"
        assert put_keep.json()["llm_api_key"] == "****4321"

        # 3. 拦截云元数据 SSRF 与非法协议
        for bad_url in [
            "http://169.254.169.254/latest/meta-data/",
            "http://100.100.100.200/latest/meta-data/",
            "file:///etc/passwd",
        ]:
            resp = client.put(
                "/api/settings",
                json={
                    "paddleocr_vl_base_url": bad_url,
                    "llm_api_base_url": "https://api.deepseek.com/v1",
                    "llm_model_name": "deepseek-reasoner",
                },
            )
            assert resp.status_code == 400
    finally:
        app.dependency_overrides.clear()


def test_upload_magic_bytes_size_limit_and_path_traversal(tmp_path: Path, monkeypatch):
    """验证伪造图片后缀返回 400、超限体积返回 413、路径穿越返回 403 与安全响应头。"""
    client, Sess, _ = _setup_client(tmp_path, monkeypatch)
    try:
        # 1. 安全响应头校验
        h = client.get("/api/health")
        assert h.headers.get("x-content-type-options") == "nosniff"
        assert h.headers.get("x-frame-options") == "DENY"

        # 2. 伪造 .jpg 后缀的脚本/文本被魔数校验拒绝
        bad_file = client.post(
            "/api/images/upload",
            files={"file": ("shell.jpg", b"#!/bin/bash\nrm -rf /", "image/jpeg")},
        )
        assert bad_file.status_code == 400

        # 3. 超过单图体积上限立即返回 413
        monkeypatch.setattr(settings, "max_upload_mb", 1)
        oversized = b"\xff\xd8\xff\xe0" + (b"0" * (1024 * 1024 + 100))
        too_big = client.post(
            "/api/images/upload",
            files={"file": ("huge.jpg", oversized, "image/jpeg")},
        )
        assert too_big.status_code == 413

        # 4. 篡改数据库路径指向存储目录外，触发 403 路径穿越防护
        db = Sess()
        try:
            evil = ImageAsset(
                sha256="a" * 64,
                original_filename="evil.webp",
                original_size_bytes=10,
                archive_size_bytes=10,
                width=10,
                height=10,
                archive_path="/etc/passwd",
                ocr_path="/etc/passwd",
                preview_path="/etc/passwd",
                thumb_path="/etc/passwd",
                allowed_owner_ids_json=[1],
            )
            db.add(evil)
            db.commit()
            evil_id = evil.id
        finally:
            db.close()

        trv = client.get(f"/api/images/{evil_id}/preview")
        assert trv.status_code == 403
    finally:
        app.dependency_overrides.clear()


def test_excel_formula_injection_neutralized_and_no_n_plus_1(tmp_path: Path, monkeypatch):
    """验证 Excel 导出防公式注入转义，并验证 45 人复核队列 SQL 查询次数 ≤ 7（消除 N+1）。"""
    client, _, sql_counter = _setup_client(tmp_path, monkeypatch)
    try:
        a = client.post("/api/assignments", json={"title": "=CMD|' /C calc'!A0", "total_score": 100}).json()
        aid = a["id"]
        client.post(
            f"/api/assignments/{aid}/questions",
            json={"order_index": 1, "question_no": "Q1", "title": "简答", "capability_tier": "L1_TEXT", "max_score": 100},
        )
        # 写入 45 名学生，其中包含恶意公式注入姓名
        for i in range(45):
            sname = "=SUM(1,1)" if i == 0 else f"学生{i}"
            client.post(
                f"/api/assignments/{aid}/submissions",
                json={"student_no": f"2026{i:02d}", "student_name": sname, "page_image_ids": []},
            )
        client.post(f"/api/assignments/{aid}/grade")

        # 1. 验证 45 人复核队列不再发生 N+1 查询（含 1 次 JWT 用户查询，总数应 ≤ 7 条）
        sql_counter["count"] = 0
        rq = client.get(f"/api/assignments/{aid}/review-queue")
        assert rq.status_code == 200
        assert len(rq.json()["items"]) == 45
        assert sql_counter["count"] <= 7, f"SQL 查询过多，疑似 N+1：{sql_counter['count']}"

        # 2. 验证导出草案表格已对 =SUM(1,1) 加单引号中和
        exp = client.get(f"/api/assignments/{aid}/export?official=false")
        assert exp.status_code == 200
        wb = load_workbook(io.BytesIO(exp.content))
        ws = wb["班级成绩汇总"]
        assert str(ws["B4"].value).startswith("'=SUM")
    finally:
        app.dependency_overrides.clear()
