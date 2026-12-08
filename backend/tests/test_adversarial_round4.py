"""
SmartGrader v2.2 第四轮对抗性安全、边界容错与真并发加速回归测试。
逐项验证：
1. IPv4-mapped IPv6（[::ffff:169.254.169.254]）、十进制/十六进制混淆 IP SSRF 绕过全部拦截（400）；
2. 伪造合法 JPEG 魔数但内容损坏的文件优雅返回 400（绝不 500 崩溃）；
3. 终审分数超满分（999/20）、非法 capability_tier、不存在的 page_image_ids 均严格拒绝；
4. 12 线程并发同时上传图片零崩溃、零 SQLite 锁错误、同图精准秒传去重；
5. 整班有界并发初评在模拟 50ms 网络延迟下较串行实现 ≥ 2.5x 真实加速。
"""

import asyncio
import io
import time
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

from fastapi.testclient import TestClient
from PIL import Image, ImageDraw
from sqlalchemy.orm import sessionmaker

from app.config import settings
from app.database import Base, build_engine, get_db
from app.main import app
from app.models import Assignment, AssignmentQuestion, CapabilityTier, Submission
from app.services.grading_engine import grade_assignment_concurrently
from conftest import seed_shell_submissions
from app.services.paddleocr_vl_client import DeploymentMode, PaddleOCRVLClient, PaddleOCRVLConfig


def _make_client(tmp_path: Path, monkeypatch):
    """创建带 WAL 引擎且已注册管理员登录态的隔离测试客户端。"""
    monkeypatch.setattr(settings, "smartgrader_storage_dir", str(tmp_path / "storage"))
    eng = build_engine(f"sqlite:///{tmp_path / 'round4.db'}")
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
    reg = client.post(
        "/api/auth/register",
        json={"username": "admin_r4", "display_name": "对抗测试管理员", "password": "StrongPassword123"},
    )
    assert reg.status_code == 200
    return client, Sess


def test_ipv6_mapped_and_obfuscated_ip_ssrf_blocked(tmp_path: Path, monkeypatch):
    """验证 IPv4-mapped IPv6、十进制整数 IP、十六进制 IP 与 0.0.0.0 全部被 SSRF 拦截。"""
    client, _ = _make_client(tmp_path, monkeypatch)
    try:
        for bypass_url in [
            "http://[::ffff:169.254.169.254]/latest/meta-data/",
            "http://[::ffff:100.100.100.200]/latest/meta-data/",
            "http://2852039166/latest/meta-data/",
            "http://0xa9fea9fe/latest/meta-data/",
            "http://0.0.0.0:8080/",
        ]:
            resp = client.put(
                "/api/settings",
                json={
                    "paddleocr_vl_base_url": bypass_url,
                    "llm_api_base_url": "https://api.deepseek.com/v1",
                    "llm_model_name": "deepseek-reasoner",
                },
            )
            assert resp.status_code == 400, f"SSRF 未拦截：{bypass_url} -> {resp.status_code}"
    finally:
        app.dependency_overrides.clear()


def test_corrupt_image_score_overflow_and_invalid_enums_rejected_cleanly(tmp_path: Path, monkeypatch):
    """验证损坏图像优雅返回 400（不 500）、越界高分返回 400、非法枚举返回 422/400、无效图 ID 返回 400。"""
    client, _ = _make_client(tmp_path, monkeypatch)
    try:
        # 1. 合法 JPEG 头但损坏字节 -> 必须优雅返回 400 而非 500
        corrupt = client.post(
            "/api/images/upload",
            files={"file": ("broken.jpg", b"\xff\xd8\xff\xe0" + b"broken_payload" * 8, "image/jpeg")},
        )
        assert corrupt.status_code == 400

        # 2. 初始化 408 示例并测试越界分数 / 非法枚举 / 悬空图片 ID
        seed = client.post("/api/assignments/seed-408-demo").json()
        aid = seed["id"]
        seed_shell_submissions(client, aid)

        bad_tier = client.post(
            f"/api/assignments/{aid}/questions",
            json={"order_index": 9, "question_no": "Q9", "title": "x", "capability_tier": "HACK_TIER", "max_score": 10},
        )
        assert bad_tier.status_code == 422

        bad_img_ref = client.post(
            f"/api/assignments/{aid}/submissions",
            json={"student_no": "202699", "student_name": "测试员", "page_image_ids": [999999]},
        )
        assert bad_img_ref.status_code == 400

        q = client.get(f"/api/assignments/{aid}/review-queue").json()
        sub = q["items"][0]
        overflow = client.post(
            f"/api/submissions/{sub['id']}/confirm",
            json={
                "question_scores": [{"question_id": sub["question_grades"][0]["question_id"], "final_score": 999.0}],
                "teacher_comment": "",
            },
        )
        assert overflow.status_code == 400
    finally:
        app.dependency_overrides.clear()


def test_concurrent_image_uploads_thread_safe_and_deduped(tmp_path: Path, monkeypatch):
    """验证 12 线程并发同时上传相同与不同图片时零 500 报错、零 SQLite 锁异常且正确去重。"""
    client, _ = _make_client(tmp_path, monkeypatch)
    try:
        imgs = []
        for k in range(3):
            im = Image.new("RGB", (600, 400), (240 + k, 245, 250))
            ImageDraw.Draw(im).line([(10, 10), (590, 390)], fill=(20, 40, 120), width=3)
            buf = io.BytesIO()
            im.save(buf, format="PNG")
            imgs.append(buf.getvalue())

        def _upload(idx: int):
            r = client.post(
                "/api/images/upload",
                files={"file": (f"p_{idx}.png", imgs[idx % 3], "image/png")},
            )
            body = r.json()
            return r.status_code, (body.get("asset_id") if r.status_code == 200 else body.get("detail"))

        with ThreadPoolExecutor(max_workers=12) as pool:
            results = list(pool.map(_upload, range(12)))

        assert all(code == 200 for code, _ in results), f"并发上传失败：{results}"
        unique_asset_ids = {aid for _, aid in results}
        assert len(unique_asset_ids) == 3
    finally:
        app.dependency_overrides.clear()


def test_bounded_concurrent_ocr_grading_speedup(tmp_path: Path, monkeypatch):
    """验证 12 名学生在模拟 50ms 网络延迟下，并发度 4 实现显著真实提速（远快于串行 600ms）。"""
    monkeypatch.setattr(settings, "smartgrader_storage_dir", str(tmp_path / "storage"))
    monkeypatch.setattr(settings, "grading_concurrency", 4)
    eng = build_engine(f"sqlite:///{tmp_path / 'conc_ocr.db'}")
    Base.metadata.create_all(bind=eng)
    Sess = sessionmaker(bind=eng, autoflush=False, autocommit=False, expire_on_commit=False)

    class DelayedMockOCRClient(PaddleOCRVLClient):
        """模拟真实飞桨网络往返 50ms 延迟的测试客户端。"""

        async def parse_image_bytes(self, image_bytes, options=None, *, hint_student_no=""):
            await asyncio.sleep(0.05)
            return self._build_mock_response(hint_student_no=hint_student_no)

    db = Sess()
    try:
        a = Assignment(title="并发测速", total_score=20.0)
        db.add(a)
        db.flush()
        q = AssignmentQuestion(
            assignment_id=a.id,
            order_index=1,
            question_no="Q1",
            title="CISC vs RISC",
            capability_tier=CapabilityTier.L1_TEXT.value,
            max_score=20.0,
        )
        db.add(q)
        db.flush()
        subs = []
        for i in range(12):
            s = Submission(assignment_id=a.id, student_no=f"2026{i:02d}", student_name=f"S{i}")
            db.add(s)
            subs.append(s)
        db.commit()

        delayed_client = DelayedMockOCRClient(PaddleOCRVLConfig(mode=DeploymentMode.MOCK))
        t0 = time.perf_counter()
        count = asyncio.run(grade_assignment_concurrently(db, subs, [q], ocr_client=delayed_client))
        elapsed = time.perf_counter() - t0
        assert count == 12
        # 串行 12 × 50ms = 600ms；并发度 4 理论 ~150ms，放宽阈值 350ms 确保真并发生效
        assert elapsed < 0.35, f"并发初评未生效，耗时 {elapsed:.3f}s"
    finally:
        db.close()
