"""
SmartGrader v2.3 第十三轮（修复循环复查）回归测试套件。
复查第九~十一轮修复引入的循环/重试逻辑，钉住两处收敛：
1. grading_engine 批改隔离循环：apply 失败逐份隔离 + 返回 0 + warning 留痕（不再静默吞掉）；
   apply 失败与 OCR 失败并存时，重抛首个 OCR 异常优先（保留 main 层 502 语义，不被 apply 掩盖）；
2. image_pipeline._atomic_replace：attempts 参数化，与 _read_bytes_retry 口径对齐
  （默认 6 轮、PermissionError 退避重试、末轮 raise）。
"""

import asyncio
import logging
import os
from pathlib import Path

import pytest
from sqlalchemy import create_engine
from sqlalchemy.orm import sessionmaker

import app.services.grading_engine as ge
from app.database import Base
from app.models import (
    Assignment,
    AssignmentQuestion,
    CapabilityTier,
    ReviewStatus,
    Submission,
)
from app.services.grading_engine import grade_assignment_concurrently
from app.services.image_pipeline import _atomic_replace
from app.services.paddleocr_vl_client import (
    DeploymentMode,
    PaddleOCRVLClient,
    PaddleOCRVLConfig,
)


def _make_db() -> sessionmaker:
    """创建内存 SQLite 测试会话工厂。"""
    engine = create_engine("sqlite:///:memory:", future=True)
    Base.metadata.create_all(bind=engine)
    return sessionmaker(bind=engine, autoflush=False, autocommit=False, expire_on_commit=False)


def _build_grading_fixture(db, n: int):
    """构造一份作业 + 一道 L1 题 + n 份待初评提交。"""
    a = Assignment(id=1, title="循环复查", course_name="c", total_score=100.0, roster_json=[])
    db.add(a)
    q = AssignmentQuestion(
        id=1,
        assignment_id=1,
        order_index=1,
        question_no="Q1",
        title="简答",
        capability_tier=CapabilityTier.L1_TEXT.value,
        max_score=20.0,
    )
    db.add(q)
    subs = []
    for i in range(n):
        s = Submission(
            id=i + 1,
            assignment_id=1,
            student_no=f"S{i + 1}",
            student_name=f"生{i + 1}",
            review_status=ReviewStatus.PENDING_OCR.value,
        )
        db.add(s)
        subs.append(s)
    db.commit()
    return q, subs


class _FailingOCRClient(PaddleOCRVLClient):
    """最小可控 Mock 客户端：指定学号的 OCR 失败，其余回罐头响应。"""

    def __init__(self, fail_nos: set[str]) -> None:
        super().__init__(PaddleOCRVLConfig(mode=DeploymentMode.MOCK))
        self.fail_nos = set(fail_nos)

    async def parse_image_bytes(self, image_bytes, options=None, *, hint_student_no=""):
        if hint_student_no in self.fail_nos:
            raise RuntimeError(f"{hint_student_no} OCR 炸了")
        return self._build_mock_response(hint_student_no=hint_student_no)


# ---------------------------------------------------------------------------
# 1. 批改隔离循环：apply 失败留痕 + 不掩盖 OCR 异常
# ---------------------------------------------------------------------------
def test_grade_apply_failures_return_zero_and_logged(monkeypatch, caplog):
    """全部 apply 失败：逐份隔离 + 返回 0 + warning 留痕（不再静默吞掉）。"""

    async def _boom(*args, **kwargs):
        raise RuntimeError("DB 炸了")

    monkeypatch.setattr(ge, "_apply_ocr_result_to_submission", _boom)
    Sess = _make_db()
    db = Sess()
    q, subs = _build_grading_fixture(db, 3)
    try:
        with caplog.at_level(logging.WARNING, logger="app.services.grading_engine"):
            count = asyncio.run(grade_assignment_concurrently(db, subs, [q]))
        assert count == 0
        assert any(
            "全部落库失败" in r.getMessage() for r in caplog.records
        ), "缺少全班 apply 失败的 warning 留痕"
        for s in subs:
            db.refresh(s)
            assert s.review_status == ReviewStatus.PENDING_OCR.value  # 全部保持待初评
    finally:
        db.close()


def test_grade_apply_failure_does_not_mask_ocr_error(monkeypatch):
    """apply 失败与 OCR 失败并存：重抛首个 OCR 异常优先（保留 502 语义，不被 apply 掩盖）。"""

    async def _boom(*args, **kwargs):
        raise RuntimeError("DB 炸了")

    monkeypatch.setattr(ge, "_apply_ocr_result_to_submission", _boom)
    Sess = _make_db()
    db = Sess()
    q, subs = _build_grading_fixture(db, 2)
    client = _FailingOCRClient(fail_nos={"S1"})
    try:
        with pytest.raises(RuntimeError) as ei:
            asyncio.run(grade_assignment_concurrently(db, subs, [q], ocr_client=client))
        assert "S1 OCR 炸了" in str(ei.value)  # 首个 OCR 异常优先，而非 apply 的 "DB 炸了"
    finally:
        db.close()


# ---------------------------------------------------------------------------
# 2. _atomic_replace attempts 参数化
# ---------------------------------------------------------------------------
def test_atomic_replace_retries_permission_error(monkeypatch, tmp_path: Path):
    """PermissionError 退避重试（前 2 次失败第 3 次成功）；attempts 轮全失败末轮 raise。"""
    src = tmp_path / "a.webp"
    src.write_bytes(b"x")
    real_replace = os.replace
    calls = {"n": 0}

    def flaky(s, d):
        calls["n"] += 1
        if calls["n"] < 3:
            raise PermissionError(13, "WinError 5")
        return real_replace(s, d)

    monkeypatch.setattr("app.services.image_pipeline.os.replace", flaky)
    dst = tmp_path / "b.webp"
    _atomic_replace(src, dst, attempts=6)
    assert calls["n"] == 3  # 第 3 次成功，未跑满
    assert dst.exists()

    # attempts=3 全失败 → 恰好 3 次后末轮 raise
    calls2 = {"n": 0}

    def always_fail(s, d):
        calls2["n"] += 1
        raise PermissionError(13, "WinError 5")

    monkeypatch.setattr("app.services.image_pipeline.os.replace", always_fail)
    with pytest.raises(PermissionError):
        _atomic_replace(src, tmp_path / "c.webp", attempts=3)
    assert calls2["n"] == 3