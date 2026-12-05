"""
SmartGrader v2.2 端到端 API 业务流程集成测试。
验证：注册管理员登录 -> 创建任务 -> 逐题标准(L1/L2/L3) -> 大图无损瘦身上传与秒传 -> 飞桨路由初评
-> 疑难优先复核队列 -> 100% 强制人工复核门禁(409 拦截) -> 教师终审解锁正式双 Sheet Excel 签发。
"""

import io
from pathlib import Path

from fastapi.testclient import TestClient
from openpyxl import load_workbook
from PIL import Image, ImageDraw
from sqlalchemy import create_engine
from sqlalchemy.orm import sessionmaker

from app.config import settings
from app.database import Base, get_db
from app.main import app


def _make_png_bytes(width: int = 2800, height: int = 2000) -> bytes:
    """生成模拟学生手写作答高清 PNG 字节。"""
    im = Image.new("RGB", (width, height), (255, 253, 247))
    draw = ImageDraw.Draw(im)
    draw.rectangle([100, 100, width - 100, height - 100], outline=(30, 58, 138), width=4)
    buf = io.BytesIO()
    im.save(buf, format="PNG")
    return buf.getvalue()


def test_end_to_end_grading_and_mandatory_human_review_gate(tmp_path: Path, monkeypatch):
    """完整端到端流程测试：确保鉴权生效且未完成全量人工终审前严禁签发正式成绩单。"""
    db_file = tmp_path / "test_e2e.db"
    storage_dir = tmp_path / "storage"
    monkeypatch.setattr(settings, "smartgrader_storage_dir", str(storage_dir))

    engine = create_engine(f"sqlite:///{db_file}", connect_args={"check_same_thread": False}, future=True)
    Base.metadata.create_all(bind=engine)
    TestingSessionLocal = sessionmaker(bind=engine, autoflush=False, autocommit=False, expire_on_commit=False)

    def override_get_db():
        db = TestingSessionLocal()
        try:
            yield db
        finally:
            db.close()

    app.dependency_overrides[get_db] = override_get_db
    try:
        client = TestClient(app)

        # 0. 注册首位教师管理员账号（自动写入 HttpOnly 会话 Cookie）
        reg = client.post(
            "/api/auth/register",
            json={"username": "admin_e2e", "display_name": "张教授", "password": "StrongPassword123"},
        )
        assert reg.status_code == 200
        assert reg.json()["user"]["role"] == "admin"

        # 1. 健康检查与设置接口校验强制门禁锁定
        assert client.get("/api/health").json()["mandatory_human_review_locked"] is True
        cfg = client.get("/api/settings").json()
        assert cfg["mandatory_human_review_locked"] is True
        assert len(cfg["verifier_plugins"]) == 4

        # 2. 创建作业任务并配置 L1/L2/L3 四道题目
        a_resp = client.post(
            "/api/assignments",
            json={
                "title": "计组期中手写大题（第 2–5 章）",
                "course_name": "计算机组成原理 (408)",
                "total_score": 100.0,
                "roster_json": [
                    {"student_no": "202601", "student_name": "张小明"},
                    {"student_no": "202629", "student_name": "王雨桐"},
                    {"student_no": "202619", "student_name": "刘宇航"},
                ],
            },
        )
        assert a_resp.status_code == 200
        aid = a_resp.json()["id"]

        # 上传标准图自动反推 L3 核查清单
        raw_img = _make_png_bytes()
        rev = client.post(
            "/api/questions/reverse-rubric",
            data={"capability_tier": "L3_CIRCUIT_DRAWING"},
            files={"file": ("fig3_13.png", raw_img, "image/png")},
        )
        assert rev.status_code == 200
        rev_data = rev.json()
        assert len(rev_data["checklist_items"]) == 5

        q_specs = [
            {"order_index": 1, "question_no": "第1题", "title": "CISC vs RISC", "capability_tier": "L1_TEXT", "max_score": 20},
            {"order_index": 2, "question_no": "第2题", "title": "Cache 直接映射", "capability_tier": "L1_DIAGRAM_CALC", "max_score": 25, "verifier_plugin": "cache_direct_map"},
            {"order_index": 3, "question_no": "第3题", "title": "原码一位乘", "capability_tier": "L2_BINARY_VERTICAL", "max_score": 30, "verifier_plugin": "sign_mag_mul", "verifier_params_json": {"x": "+0.1101", "y": "+0.1011"}},
            {"order_index": 4, "question_no": "第4题", "title": "图 3.13 字位扩展", "capability_tier": "L3_CIRCUIT_DRAWING", "max_score": 25, "reference_image_id": rev_data["reference_image_id"], "checklist_items_json": rev_data["checklist_items"]},
        ]
        for spec in q_specs:
            assert client.post(f"/api/assignments/{aid}/questions", json=spec).status_code == 200

        # 3. 上传学生照片并验证 SHA-256 秒传去重与不可变强缓存响应头
        up1 = client.post("/api/images/upload", files={"file": ("zxm.png", raw_img, "image/png")}).json()
        assert up1["deduplicated"] is True  # 已与标准图同字节触发秒传
        assert up1["width"] == 2560
        img_resp = client.get(up1["preview_url"])
        assert img_resp.status_code == 200
        assert "immutable" in img_resp.headers.get("cache-control", "")

        # 关联两名学生并触发 L1/L2/L3 路由初评
        client.post(f"/api/assignments/{aid}/submissions", json={"student_no": "202601", "student_name": "张小明", "page_image_ids": [up1["asset_id"]]})
        client.post(f"/api/assignments/{aid}/submissions", json={"student_no": "202629", "student_name": "王雨桐", "page_image_ids": [up1["asset_id"]]})

        grade_resp = client.post(f"/api/assignments/{aid}/grade")
        assert grade_resp.status_code == 200
        assert grade_resp.json()["processed_count"] == 2

        # 4. 校验未人工复核前：正式签发被 409 严格拦截，草案预览允许导出
        blocked = client.get(f"/api/assignments/{aid}/export?official=true")
        assert blocked.status_code == 409
        draft_export = client.get(f"/api/assignments/{aid}/export?official=false")
        assert draft_export.status_code == 200

        # 5. 获取疑难置顶复核队列并逐份完成教师终审
        queue = client.get(f"/api/assignments/{aid}/review-queue").json()
        assert len(queue["items"]) == 2
        assert queue["summary"]["can_publish_official"] is False

        for item in queue["items"]:
            scores = []
            for g in item["question_grades"]:
                final_s = 20.0 if g["capability_tier"] == "L3_CIRCUIT_DRAWING" else g["ai_draft_score"]
                scores.append({"question_id": g["question_id"], "final_score": final_s})
            conf = client.post(
                f"/api/submissions/{item['id']}/confirm",
                json={"question_scores": scores, "teacher_comment": "已人工核对确认"},
            )
            assert conf.status_code == 200
            assert conf.json()["review_status"] == "teacher_confirmed"

        # 6. 全量终审完成后，正式双 Sheet Excel 成绩单自动解锁！
        official_resp = client.get(f"/api/assignments/{aid}/export?official=true")
        assert official_resp.status_code == 200
        wb = load_workbook(io.BytesIO(official_resp.content))
        assert wb.sheetnames == ["班级成绩汇总", "学情与讲评提纲"]
        assert "正式签发成绩单" in str(wb["班级成绩汇总"]["A1"].value)

        # 7. 验证缺交名单（202619 刘宇航）与学情统计
        detail = client.get(f"/api/assignments/{aid}").json()
        assert len(detail["missing_students"]) == 1
        assert detail["missing_students"][0]["student_no"] == "202619"
        analytics = client.get(f"/api/assignments/{aid}/analytics").json()
        assert analytics["summary"]["can_publish_official"] is True
        assert len(analytics["question_stats"]) == 4
    finally:
        app.dependency_overrides.clear()
