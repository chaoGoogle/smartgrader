"""
SmartGrader v2.2 FastAPI 请求与响应 Pydantic v2 模型定义（含教师注册/登录与强枚举校验）。
"""

from __future__ import annotations

from typing import Any, Optional
from pydantic import BaseModel, Field

from app.models import CapabilityTier


class RegisterRequest(BaseModel):
    """教师账号注册请求体（用户名 3~32 位字母数字下划线，密码至少 8 位）。"""

    username: str = Field(..., min_length=3, max_length=32, pattern=r"^[A-Za-z0-9_]+$")
    display_name: str = Field(..., min_length=1, max_length=100)
    password: str = Field(..., min_length=8, max_length=128)


class LoginRequest(BaseModel):
    """教师账号登录请求体。"""

    username: str = Field(..., min_length=1, max_length=64)
    password: str = Field(..., min_length=1, max_length=128)


class RosterStudent(BaseModel):
    """班级花名册单个学生条目。"""

    student_no: str = Field(..., min_length=1, max_length=64)
    student_name: str = Field(..., min_length=1, max_length=100)
    note: str = Field(default="", max_length=200)


class QuestionCreate(BaseModel):
    """新增或更新单题评价标准请求体（强校验 capability_tier 合法枚举）。"""

    order_index: int = Field(default=1, ge=1, le=200)
    question_no: str = Field(..., min_length=1, max_length=64)
    title: str = Field(..., min_length=1, max_length=200)
    capability_tier: CapabilityTier
    max_score: float = Field(..., gt=0, le=1000, allow_inf_nan=False)
    reference_image_id: Optional[int] = None
    diagram_as_scoring_point: bool = True
    verifier_plugin: Optional[str] = None
    verifier_params_json: dict[str, Any] = Field(default_factory=dict)
    checklist_items_json: list[dict[str, Any]] = Field(default_factory=list)
    rubric_flags_json: dict[str, Any] = Field(default_factory=dict)
    custom_prompt: str = Field(default="", max_length=4000)


class AssignmentCreate(BaseModel):
    """创建作业批改任务请求体。"""

    title: str = Field(..., min_length=1, max_length=200)
    course_name: str = Field(default="计算机组成原理 (408)", max_length=120)
    total_score: float = Field(default=100.0, gt=0, le=1000, allow_inf_nan=False)
    roster_json: list[RosterStudent] = Field(default_factory=list)


class SubmissionCreate(BaseModel):
    """创建或关联学生提交照片请求体。"""

    student_no: str = Field(..., min_length=1, max_length=64)
    student_name: str = Field(..., min_length=1, max_length=100)
    page_image_ids: list[int] = Field(default_factory=list)


class QuestionConfirmItem(BaseModel):
    """教师终审单题确认得分与 L3 清单勾选状态。"""

    question_id: int
    final_score: float = Field(..., ge=0, allow_inf_nan=False)
    checklist_state_json: Optional[list[dict[str, Any]]] = None
    feedback: Optional[str] = Field(default=None, max_length=2000)


class SubmissionConfirmRequest(BaseModel):
    """教师确认单份作业人工终审请求体。"""

    question_scores: list[QuestionConfirmItem]
    teacher_comment: str = Field(default="", max_length=2000)


class SettingsUpdateRequest(BaseModel):
    """设置页更新飞桨 PaddleOCR-VL 与大模型接口参数请求体（强制复核门禁不可修改）。"""

    paddleocr_vl_base_url: str
    paddleocr_vl_token: str = ""
    paddleocr_vl_mock_mode: bool = True
    paddleocr_vl_use_orientation: bool = True
    paddleocr_vl_use_unwarping: bool = True
    llm_api_base_url: str
    llm_api_key: str = ""
    llm_model_name: str
    llm_mock_mode: bool = True
    image_lossless_slim_enabled: bool = True
