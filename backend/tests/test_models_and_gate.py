"""
SmartGrader 核心数据模型与强制复核门禁基础测试。
验证 SQLAlchemy 模型创建、一题一标持久化及系统永久锁定 100% 强制复核约束。
"""

from sqlalchemy import create_engine
from sqlalchemy.orm import sessionmaker

from app.config import settings
from app.database import Base
from app.models import (
    Assignment,
    AssignmentQuestion,
    CapabilityTier,
    ReviewStatus,
    Submission,
    SubmissionQuestionGrade,
)


def _create_test_session():
    """创建内存 SQLite 测试会话。"""
    engine = create_engine("sqlite:///:memory:", future=True)
    Base.metadata.create_all(bind=engine)
    return sessionmaker(bind=engine, autoflush=False, autocommit=False)()


def test_mandatory_human_review_is_locked():
    """验证系统强制人工复核门禁永久锁定为 True。"""
    assert settings.mandatory_human_review_locked is True


def test_assignment_and_question_models_persist():
    """验证作业、逐题 L1/L2/L3 标准及学生复核状态机可正确持久化。"""
    db = _create_test_session()
    try:
        assignment = Assignment(
            title="计组期中手写大题（第 2–5 章）",
            course_name="计算机组成原理 (408)",
            total_score=100.0,
            roster_json=[{"student_no": "202601", "student_name": "张小明"}],
        )
        db.add(assignment)
        db.flush()

        q = AssignmentQuestion(
            assignment_id=assignment.id,
            order_index=1,
            question_no="第 3 题（原码乘）",
            title="原码一位乘双栏竖式",
            capability_tier=CapabilityTier.L2_BINARY_VERTICAL.value,
            max_score=30.0,
            verifier_plugin="sign_mag_mul",
            verifier_params_json={"x": "+0.1101", "y": "+0.1011"},
        )
        db.add(q)
        db.flush()

        sub = Submission(
            assignment_id=assignment.id,
            student_no="202601",
            student_name="张小明",
            review_status=ReviewStatus.AI_DRAFT.value,
            ai_draft_total=79.0,
        )
        db.add(sub)
        db.flush()

        grade = SubmissionQuestionGrade(
            submission_id=sub.id,
            question_id=q.id,
            ai_draft_score=22.0,
            needs_attention=True,
            attention_reason="第 3 轮加法错 1 位",
        )
        db.add(grade)
        db.commit()

        loaded = db.get(Submission, sub.id)
        assert loaded is not None
        assert loaded.review_status == ReviewStatus.AI_DRAFT.value
        assert loaded.final_total is None
        assert len(loaded.question_grades) == 1
        assert loaded.question_grades[0].ai_draft_score == 22.0
    finally:
        db.close()
