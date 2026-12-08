"""
SmartGrader v2.3 核心 ORM 数据模型定义（支持多教师账号与租户级资源归属隔离）。
"""

from datetime import datetime, timezone
from enum import Enum
from typing import Any

from sqlalchemy import (
    JSON,
    Boolean,
    DateTime,
    Float,
    ForeignKey,
    Integer,
    String,
    Text,
    UniqueConstraint,
)
from sqlalchemy.orm import Mapped, mapped_column, relationship

from app.database import Base


def utc_now() -> datetime:
    """返回带时区的当前 UTC 时间。"""
    return datetime.now(timezone.utc)


class CapabilityTier(str, Enum):
    """题目能力分级枚举，与 PRD v2.2 诚实边界保持一致。"""

    L1_TEXT = "L1_TEXT"
    L1_DIAGRAM_CALC = "L1_DIAGRAM_CALC"
    L2_BINARY_VERTICAL = "L2_BINARY_VERTICAL"
    L3_CIRCUIT_DRAWING = "L3_CIRCUIT_DRAWING"


class ReviewStatus(str, Enum):
    """作业人工复核状态机枚举：严禁跳过 teacher_confirmed 直接签发。"""

    PENDING_OCR = "pending_ocr"
    AI_DRAFT = "ai_draft"
    TEACHER_CONFIRMED = "teacher_confirmed"


class TeacherUser(Base):
    """教师账号表（首位注册用户自动成为管理员，后续用户为普通教师角色）。"""

    __tablename__ = "teacher_users"

    id: Mapped[int] = mapped_column(Integer, primary_key=True, autoincrement=True)
    username: Mapped[str] = mapped_column(String(64), unique=True, index=True, nullable=False)
    display_name: Mapped[str] = mapped_column(String(100), nullable=False)
    password_hash: Mapped[str] = mapped_column(String(255), nullable=False)
    role: Mapped[str] = mapped_column(String(20), default="teacher", nullable=False)
    is_active: Mapped[bool] = mapped_column(Boolean, default=True, nullable=False)
    created_at: Mapped[datetime] = mapped_column(DateTime(timezone=True), default=utc_now)


class Assignment(Base):
    """作业批改任务表（按 owner_id 实施多教师数据隔离）。"""

    __tablename__ = "assignments"

    id: Mapped[int] = mapped_column(Integer, primary_key=True, autoincrement=True)
    owner_id: Mapped[int | None] = mapped_column(ForeignKey("teacher_users.id"), nullable=True, index=True)
    title: Mapped[str] = mapped_column(String(200), nullable=False)
    course_name: Mapped[str] = mapped_column(String(120), default="计算机组成原理 (408)")
    total_score: Mapped[float] = mapped_column(Float, default=100.0)
    roster_json: Mapped[list[dict[str, Any]]] = mapped_column(JSON, default=list)
    created_at: Mapped[datetime] = mapped_column(DateTime(timezone=True), default=utc_now)

    questions: Mapped[list["AssignmentQuestion"]] = relationship(
        back_populates="assignment",
        cascade="all, delete-orphan",
        order_by="AssignmentQuestion.order_index",
    )
    submissions: Mapped[list["Submission"]] = relationship(
        back_populates="assignment",
        cascade="all, delete-orphan",
    )


class AssignmentQuestion(Base):
    """逐题评价标准表（一题一标，支持标准参考图 + AI 反推文字核查清单）。"""

    __tablename__ = "assignment_questions"

    id: Mapped[int] = mapped_column(Integer, primary_key=True, autoincrement=True)
    assignment_id: Mapped[int] = mapped_column(ForeignKey("assignments.id", ondelete="CASCADE"), index=True)
    order_index: Mapped[int] = mapped_column(Integer, default=1)
    question_no: Mapped[str] = mapped_column(String(64), nullable=False)
    title: Mapped[str] = mapped_column(String(200), nullable=False)
    capability_tier: Mapped[str] = mapped_column(String(40), nullable=False, default=CapabilityTier.L1_TEXT.value)
    max_score: Mapped[float] = mapped_column(Float, nullable=False, default=20.0)
    reference_image_id: Mapped[int | None] = mapped_column(ForeignKey("image_assets.id"), nullable=True)
    diagram_as_scoring_point: Mapped[bool] = mapped_column(Boolean, default=True)
    verifier_plugin: Mapped[str | None] = mapped_column(String(64), nullable=True)
    verifier_params_json: Mapped[dict[str, Any]] = mapped_column(JSON, default=dict)
    checklist_items_json: Mapped[list[dict[str, Any]]] = mapped_column(JSON, default=list)
    rubric_flags_json: Mapped[dict[str, Any]] = mapped_column(JSON, default=dict)
    custom_prompt: Mapped[str] = mapped_column(Text, default="")

    assignment: Mapped["Assignment"] = relationship(back_populates="questions")
    reference_image: Mapped["ImageAsset | None"] = relationship(foreign_keys=[reference_image_id])


class ImageAsset(Base):
    """图像资产表：按 SHA-256 去重秒传，记录多档派生图路径、体积压缩比及授权教师列表（防 IDOR）。"""

    __tablename__ = "image_assets"

    id: Mapped[int] = mapped_column(Integer, primary_key=True, autoincrement=True)
    sha256: Mapped[str] = mapped_column(String(64), unique=True, index=True, nullable=False)
    original_filename: Mapped[str] = mapped_column(String(255), nullable=False)
    original_size_bytes: Mapped[int] = mapped_column(Integer, nullable=False)
    archive_size_bytes: Mapped[int] = mapped_column(Integer, nullable=False)
    width: Mapped[int] = mapped_column(Integer, nullable=False)
    height: Mapped[int] = mapped_column(Integer, nullable=False)
    archive_path: Mapped[str] = mapped_column(String(500), nullable=False)
    ocr_path: Mapped[str] = mapped_column(String(500), nullable=False)
    preview_path: Mapped[str] = mapped_column(String(500), nullable=False)
    thumb_path: Mapped[str] = mapped_column(String(500), nullable=False)
    allowed_owner_ids_json: Mapped[list[int]] = mapped_column(JSON, default=list)
    created_at: Mapped[datetime] = mapped_column(DateTime(timezone=True), default=utc_now)


class Submission(Base):
    """学生单次作业提交记录表，强制维护人工复核终审门禁状态。"""

    __tablename__ = "submissions"
    __table_args__ = (UniqueConstraint("assignment_id", "student_no", name="uq_assignment_student"),)

    id: Mapped[int] = mapped_column(Integer, primary_key=True, autoincrement=True)
    assignment_id: Mapped[int] = mapped_column(ForeignKey("assignments.id", ondelete="CASCADE"), index=True)
    student_no: Mapped[str] = mapped_column(String(64), nullable=False)
    student_name: Mapped[str] = mapped_column(String(100), nullable=False)
    page_image_ids_json: Mapped[list[int]] = mapped_column(JSON, default=list)
    review_status: Mapped[str] = mapped_column(String(32), default=ReviewStatus.PENDING_OCR.value, index=True)
    priority_score: Mapped[float] = mapped_column(Float, default=0.0)
    priority_tags_json: Mapped[list[str]] = mapped_column(JSON, default=list)
    ai_draft_total: Mapped[float] = mapped_column(Float, default=0.0)
    final_total: Mapped[float | None] = mapped_column(Float, nullable=True)
    teacher_comment: Mapped[str] = mapped_column(Text, default="")
    confirmed_at: Mapped[datetime | None] = mapped_column(DateTime(timezone=True), nullable=True)
    created_at: Mapped[datetime] = mapped_column(DateTime(timezone=True), default=utc_now)

    assignment: Mapped["Assignment"] = relationship(back_populates="submissions")
    question_grades: Mapped[list["SubmissionQuestionGrade"]] = relationship(
        back_populates="submission",
        cascade="all, delete-orphan",
    )


class SubmissionQuestionGrade(Base):
    """单题批改明细与教师复核留痕表。"""

    __tablename__ = "submission_question_grades"
    __table_args__ = (UniqueConstraint("submission_id", "question_id", name="uq_submission_question"),)

    id: Mapped[int] = mapped_column(Integer, primary_key=True, autoincrement=True)
    submission_id: Mapped[int] = mapped_column(ForeignKey("submissions.id", ondelete="CASCADE"), index=True)
    question_id: Mapped[int] = mapped_column(ForeignKey("assignment_questions.id", ondelete="CASCADE"), index=True)
    extracted_content_json: Mapped[dict[str, Any]] = mapped_column(JSON, default=dict)
    verifier_diff_json: Mapped[dict[str, Any]] = mapped_column(JSON, default=dict)
    checklist_state_json: Mapped[list[dict[str, Any]]] = mapped_column(JSON, default=list)
    cropped_diagram_path: Mapped[str | None] = mapped_column(String(500), nullable=True)
    ai_draft_score: Mapped[float] = mapped_column(Float, default=0.0)
    final_score: Mapped[float | None] = mapped_column(Float, nullable=True)
    needs_attention: Mapped[bool] = mapped_column(Boolean, default=False)
    attention_reason: Mapped[str] = mapped_column(String(255), default="")
    feedback: Mapped[str] = mapped_column(Text, default="")
    teacher_adjusted: Mapped[bool] = mapped_column(Boolean, default=False)

    submission: Mapped["Submission"] = relationship(back_populates="question_grades")
    question: Mapped["AssignmentQuestion"] = relationship()


class SystemSetting(Base):
    """系统运行时持久化配置表（供设置页动态修改OCR接口、模型与瘦身参数）。"""

    __tablename__ = "system_settings"

    key: Mapped[str] = mapped_column(String(100), primary_key=True)
    value_json: Mapped[dict[str, Any]] = mapped_column(JSON, default=dict)
    updated_at: Mapped[datetime] = mapped_column(DateTime(timezone=True), default=utc_now, onupdate=utc_now)
