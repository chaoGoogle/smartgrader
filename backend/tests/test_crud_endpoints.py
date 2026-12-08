"""
CRUD 端点（PATCH/DELETE 作业、DELETE 题目、DELETE 提交）与 custom_prompt 透传回归测试。
"""

import asyncio
from pathlib import Path
from typing import Any

from fastapi.testclient import TestClient
from sqlalchemy import select
from sqlalchemy.orm import sessionmaker

from app.config import settings
from app.database import Base, build_engine, get_db
from app.main import app
from app.models import (
    AssignmentQuestion,
    CapabilityTier,
    Submission,
    SubmissionQuestionGrade,
)
from app.services.grading_engine import _refine_l1_text_with_llm
from app.services.llm_client import LLMClient, LLMConfig, LLMDeploymentMode
from conftest import seed_shell_submissions


def _setup_crud_env(tmp_path: Path, monkeypatch):
    """构建独立数据库与存储目录，并返回 Session 工厂。"""
    db_file = tmp_path / "crud_test.db"
    storage_dir = tmp_path / "storage"
    storage_dir.mkdir(parents=True, exist_ok=True)
    monkeypatch.setattr(settings, "smartgrader_storage_dir", str(storage_dir))
    monkeypatch.setattr(settings, "paddleocr_vl_mock_mode", True)

    engine = build_engine(f"sqlite:///{db_file.as_posix()}")
    Base.metadata.create_all(bind=engine)
    TestingSession = sessionmaker(bind=engine, autoflush=False, autocommit=False, expire_on_commit=False)

    def _override_get_db():
        db = TestingSession()
        try:
            yield db
        finally:
            db.close()

    app.dependency_overrides[get_db] = _override_get_db
    return TestingSession


def test_crud_patch_delete_and_tenant_isolation(tmp_path: Path, monkeypatch):
    """验证 PATCH 作业、DELETE 题目/提交/作业级联清理，以及跨教师 403 与不存在资源 404。"""
    TestingSession = _setup_crud_env(tmp_path, monkeypatch)
    try:
        admin_client = TestClient(app)
        teacher_a = TestClient(app)
        teacher_b = TestClient(app)

        assert admin_client.post(
            "/api/auth/register",
            json={"username": "crud_admin", "display_name": "管理员", "password": "Password123"},
        ).status_code == 200
        assert teacher_a.post(
            "/api/auth/register",
            json={"username": "crud_teacher_a", "display_name": "张老师", "password": "Password123"},
        ).status_code == 200
        assert teacher_b.post(
            "/api/auth/register",
            json={"username": "crud_teacher_b", "display_name": "李老师", "password": "Password123"},
        ).status_code == 200

        # 教师 A 创建示例任务并补两份初评提交
        seed = teacher_a.post("/api/assignments/seed-408-demo").json()
        aid = seed["id"]
        seed_shell_submissions(teacher_a, aid)

        detail = teacher_a.get(f"/api/assignments/{aid}").json()
        qid = detail["questions"][0]["id"]
        queue = teacher_a.get(f"/api/assignments/{aid}/review-queue").json()
        sub_id = queue["items"][0]["id"]

        # 1. 403 跨租户隔离校验（教师 B 均不可改/删教师 A 的资源）
        assert teacher_b.patch(f"/api/assignments/{aid}", json={"title": "越权修改"}).status_code == 403
        assert teacher_b.delete(f"/api/questions/{qid}").status_code == 403
        assert teacher_b.delete(f"/api/submissions/{sub_id}").status_code == 403
        assert teacher_b.delete(f"/api/assignments/{aid}").status_code == 403

        # 2. 404 不存在资源校验
        assert teacher_a.patch("/api/assignments/999999", json={"title": "不存在"}).status_code == 404
        assert teacher_a.delete("/api/assignments/999999").status_code == 404
        assert teacher_a.delete("/api/questions/999999").status_code == 404
        assert teacher_a.delete("/api/submissions/999999").status_code == 404

        # 3. PATCH /api/assignments/{id} 部分更新与空白拦截
        assert teacher_a.patch(f"/api/assignments/{aid}", json={"title": "   "}).status_code == 422
        patched = teacher_a.patch(
            f"/api/assignments/{aid}",
            json={
                "title": "计组期末复习大题",
                "course_name": "计算机组成原理 (强化班)",
                "total_score": 120.0,
                "roster_json": [
                    {"student_no": "202601", "student_name": "张小明"},
                    {"student_no": "202629", "student_name": "王雨桐"},
                    {"student_no": "202630", "student_name": "陈思远"},
                ],
            },
        )
        assert patched.status_code == 200
        body = patched.json()
        assert body["title"] == "计组期末复习大题"
        assert body["course_name"] == "计算机组成原理 (强化班)"
        assert body["total_score"] == 120.0
        assert body["roster_count"] == 3

        # 4. DELETE /api/questions/{id} 删除题目并级联清理单题成绩
        del_q = teacher_a.delete(f"/api/questions/{qid}")
        assert del_q.status_code == 200
        assert del_q.json() == {"ok": True, "deleted_id": qid}
        assert len(teacher_a.get(f"/api/assignments/{aid}").json()["questions"]) == 3
        db = TestingSession()
        try:
            rem_q_grades = db.execute(
                select(SubmissionQuestionGrade).where(SubmissionQuestionGrade.question_id == qid)
            ).scalars().all()
            assert rem_q_grades == []
        finally:
            db.close()

        # 5. DELETE /api/submissions/{id} 删除提交并级联清理其成绩
        del_sub = teacher_a.delete(f"/api/submissions/{sub_id}")
        assert del_sub.status_code == 200
        assert del_sub.json() == {"ok": True, "deleted_id": sub_id}
        assert len(teacher_a.get(f"/api/assignments/{aid}/review-queue").json()["items"]) == 1
        db = TestingSession()
        try:
            rem_sub_grades = db.execute(
                select(SubmissionQuestionGrade).where(SubmissionQuestionGrade.submission_id == sub_id)
            ).scalars().all()
            assert rem_sub_grades == []
        finally:
            db.close()

        # 6. DELETE /api/assignments/{id} 删除作业并级联清理全部题目/提交/成绩
        del_a = teacher_a.delete(f"/api/assignments/{aid}")
        assert del_a.status_code == 200
        assert del_a.json() == {"ok": True, "deleted_id": aid}
        assert teacher_a.get(f"/api/assignments/{aid}").status_code == 404
        db = TestingSession()
        try:
            assert db.execute(select(AssignmentQuestion).where(AssignmentQuestion.assignment_id == aid)).scalars().all() == []
            assert db.execute(select(Submission).where(Submission.assignment_id == aid)).scalars().all() == []
            assert db.execute(select(SubmissionQuestionGrade)).scalars().all() == []
        finally:
            db.close()
    finally:
        app.dependency_overrides.clear()


def test_l1_refine_forwards_question_custom_prompt():
    """验证非空 question.custom_prompt 会被附加进 _refine_l1_text_with_llm 的用户提示词。"""
    captured: dict[str, str] = {}

    class _StubLLMClient(LLMClient):
        async def chat_json(self, system_prompt: str, user_prompt: str) -> dict[str, Any]:
            captured["system"] = system_prompt
            captured["user"] = user_prompt
            return {
                "score": 18.0,
                "feedback": "符合补充要求",
                "matched_dimensions": ["指令长度"],
                "missed_dimensions": [],
                "uncertain": False,
            }

    client = _StubLLMClient(
        LLMConfig(mode=LLMDeploymentMode.LOCAL, base_url="http://localhost:1234/v1", model_name="stub")
    )
    q = AssignmentQuestion(
        assignment_id=1,
        order_index=1,
        question_no="第 1 题",
        title="CISC 与 RISC 区别",
        capability_tier=CapabilityTier.L1_TEXT.value,
        max_score=20.0,
        checklist_items_json=[{"label": "指令长度"}],
        custom_prompt="重点核查是否提到流水线友好性",
    )
    baseline = {"score": 15.0, "needs_attention": False, "attention_reason": "", "feedback": "base", "diff": {}}
    res = asyncio.run(_refine_l1_text_with_llm(client, q, "RISC 采用定长指令，利于流水线执行。", baseline))
    assert "重点核查是否提到流水线友好性" in captured["user"]
    assert res["score"] == 18.0
