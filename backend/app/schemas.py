"""
SmartGrader v2.2 FastAPI 请求与响应 Pydantic v2 模型定义。
"""

from __future__ import annotations

from typing import Any, Optional
from pydantic import BaseModel, Field


class RosterStudent(BaseModel):
    """班级花名册单个学生条目。"""

    student_no: str
    student_name: str
    note: str = ""


class QuestionCreate(BaseModel):
    """新增或更新单题评价标准请求体。"""

    order_index: int = 1
    question_no: str
    title: str
    capability_tier: str
    max_score: float = Field(..., gt=0)
    reference_image_id: Optional[int] = None
    diagram_as_scoring_point: bool = True
    verifier_plugin: Optional[str] = None
    verifier_params_json: dict[str, Any] = Field(default_factory=dict)
    checklist_items_json: list[dict[str, Any]] = Field(default_factory=list)
    rubric_flags_json: dict[str, Any] = Field(default_factory=dict)
    custom_prompt: str = ""


class AssignmentCreate(BaseModel):
    """创建作业批改任务请求体。"""

    title: str = Field(..., min_length=1, max_length=200)
    course_name: str = Field(default="计算机组成原理 (408)")
    total_score: float = Field(default=100.0, gt=0)
    roster_json: list[RosterStudent] = Field(default_factory=list)


class SubmissionCreate(BaseModel):
    """创建或关联学生提交照片请求体。"""

    student_no: str
    student_name: str
    page_image_ids: list[int] = Field(default_factory=list)


class QuestionConfirmItem(BaseModel):
    """教师终审单题确认得分与 L3 清单勾选状态。"""

    question_id: int
    final_score: float = Field(..., ge=0)
    checklist_state_json: Optional[list[dict[str, Any]]] = None
    feedback: Optional[str] = None


class SubmissionConfirmRequest(BaseModel):
    """教师确认单份作业人工终审请求体。"""

    question_scores: list[QuestionConfirmItem]
    teacher_comment: str = ""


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
