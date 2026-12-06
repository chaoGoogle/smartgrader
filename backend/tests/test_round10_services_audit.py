"""
SmartGrader v2.2 第十轮 services 层「只报不修」收敛回归测试套件（services-audit）。
逐项验证第十轮调查结论：
1. `_grade_l1_text` 对比维度矩阵由固定 5 分/维改为按题目 max_score 等比均分
   （20 分题仍 5 分/维、满分拿满；3/4 命中按 17/20 比例从宽；舍入到 1 位小数守卫）；
2. excel_exporter 草案均分排除「未初评/缺分」提交（单元格 0 占位但不计分母，对齐 analytics）；
3. `_run_one_ocr` / `grade_submission_pipeline` 缺图不再发 b"mock" 垃圾字节：
   真实模式抛清晰 PaddleOCRVLError（按份隔离），Mock 模式回罐头响应；
4. 多页设计结论：只批首页（前端复核台同样只渲染 pages[0]），
   题目↔block 按 idx 映射、块不足回落 full_text 不越界。
"""

import asyncio
import io
from pathlib import Path

import httpx
import pytest
from openpyxl import load_workbook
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
from app.services.excel_exporter import build_gradebook_xlsx
from app.services.grading_engine import (
    _apply_ocr_result_to_submission,
    _grade_l1_text,
    grade_assignment_concurrently,
)
from app.services.paddleocr_vl_client import (
    DeploymentMode,
    LayoutParsingPage,
    LayoutParsingResponse,
    PaddleOCRVLError,
    PaddleOCRVLClient,
    PaddleOCRVLConfig,
    ParsingBlock,
)


def _make_db() -> sessionmaker:
    """创建内存 SQLite 测试会话工厂。"""
    engine = create_engine("sqlite:///:memory:", future=True)
    Base.metadata.create_all(bind=engine)
    return sessionmaker(bind=engine, autoflush=False, autocommit=False, expire_on_commit=False)


def _l1_question(qid: int, max_score: float) -> AssignmentQuestion:
    """构造一道 L1 简答题评价标准。"""
    return AssignmentQuestion(
        id=qid,
        assignment_id=1,
        order_index=qid,
        question_no=f"Q{qid}",
        title="简答",
        capability_tier=CapabilityTier.L1_TEXT.value,
        max_score=max_score,
    )


def _build_grading_fixture(db, n: int):
    """构造一份作业 + 一道 L1 题 + n 份无图待初评提交。"""
    a = Assignment(id=1, title="R10 测", course_name="c", total_score=100.0, roster_json=[])
    db.add(a)
    q = _l1_question(1, 20.0)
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


# ---------------------------------------------------------------------------
# 1. L1 维度矩阵按 max_score 等比缩放
# ---------------------------------------------------------------------------
def test_l1_text_scales_dimensions_to_max_score():
    """验证维度采分随 max_score 等比缩放：满分拿满、3/4 命中按 17/20 从宽、舍入守卫。"""
    full4 = "CISC 变长 RISC 定长 微程序 硬布线 Load Store 寄存器"  # 命中全部 4 维
    three = "CISC 变长 RISC 定长 微程序 硬布线 Load Store"  # 恰漏「寄存器」一维

    # 20 分题：与修复前口径完全一致（5 分/维、3/4 → 17）
    assert _grade_l1_text(_l1_question(1, 20.0), full4)["score"] == 20.0
    assert _grade_l1_text(_l1_question(1, 20.0), three)["score"] == 17.0
    # 40 分题：满分应拿满 40（修复前被固定矩阵封顶 20）
    assert _grade_l1_text(_l1_question(1, 40.0), full4)["score"] == 40.0
    # 3/4 命中按 17/20 比例从宽：40 × 0.85 = 34
    assert _grade_l1_text(_l1_question(1, 40.0), three)["score"] == 34.0
    # 10 分题：满分 10、3/4 → 8.5（舍入到 1 位小数）
    assert _grade_l1_text(_l1_question(1, 10.0), full4)["score"] == 10.0
    assert _grade_l1_text(_l1_question(1, 10.0), three)["score"] == 8.5
    # 25 分题：满分 25、3/4 → round(25×0.85, 1) = 21.2
    assert _grade_l1_text(_l1_question(1, 25.0), full4)["score"] == 25.0
    assert _grade_l1_text(_l1_question(1, 25.0), three)["score"] == 21.2


# ---------------------------------------------------------------------------
# 2. excel 草案均分排除未初评提交
# ---------------------------------------------------------------------------
def test_excel_draft_average_excludes_ungraded_submissions():
    """验证 pending_ocr（无 grades）提交不计入班级均分分母，仅已出分提交参与平均。"""
    q1 = AssignmentQuestion(
        id=1, assignment_id=1, order_index=1, question_no="Q1", title="简答",
        capability_tier=CapabilityTier.L1_TEXT.value, max_score=10.0,
    )
    g1 = SubmissionQuestionGrade(id=1, submission_id=1, question_id=1, ai_draft_score=8.0, final_score=8.0)
    sub1 = Submission(
        id=1, assignment_id=1, student_no="S1", student_name="甲",
        review_status=ReviewStatus.TEACHER_CONFIRMED.value,
        ai_draft_total=8.0, final_total=8.0, teacher_comment="", question_grades=[g1],
    )
    sub2 = Submission(
        id=2, assignment_id=1, student_no="S2", student_name="乙",
        review_status=ReviewStatus.PENDING_OCR.value,
        ai_draft_total=0.0, final_total=None, teacher_comment="", question_grades=[],
    )
    a = Assignment(
        id=1, title="t", course_name="c", total_score=100.0,
        roster_json=[], questions=[q1], submissions=[sub1, sub2],
    )
    xlsx = build_gradebook_xlsx(a, official=False)
    wb = load_workbook(io.BytesIO(xlsx))
    ws = wb["学情与讲评提纲"]
    # 行 2 = Q1 数据行；列 4 = 班级平均分 → 仅 S1 的 8.0 计入（排除 S2 的 0）
    assert ws.cell(row=2, column=4).value == 8.0


# ---------------------------------------------------------------------------
# 3. 缺图不再发 b"mock" 垃圾字节
# ---------------------------------------------------------------------------
def test_no_image_real_mode_raises_without_http():
    """验证真实模式下无页图抛清晰 PaddleOCRVLError，且不向服务端发送任何请求（无垃圾字节）。"""
    calls = {"n": 0}

    def handler(request: httpx.Request) -> httpx.Response:
        calls["n"] += 1
        return httpx.Response(200, json={"logId": "L", "errorCode": 0})

    Sess = _make_db()
    db = Sess()
    q, subs = _build_grading_fixture(db, 2)  # 两份均无页图
    try:
        transport = httpx.MockTransport(handler)

        async def _run():
            async with httpx.AsyncClient(transport=transport) as hc:
                client = PaddleOCRVLClient(
                    PaddleOCRVLConfig(
                        mode=DeploymentMode.SELF_HOSTED,
                        base_url="http://x:8080",
                        retry_backoff_base=0.001,
                    ),
                    http_client=hc,
                )
                return await grade_assignment_concurrently(db, subs, [q], ocr_client=client)

        with pytest.raises(PaddleOCRVLError) as ei:
            asyncio.run(_run())
        assert "无可扫描页图" in str(ei.value)
        assert calls["n"] == 0  # 缺图在客户端侧即抛错，零 HTTP 往返
    finally:
        db.close()


def test_no_image_mock_mode_graded_with_canned_response():
    """验证 Mock 模式下无页图回罐头响应正常出分（保留离线联调能力）。"""
    Sess = _make_db()
    db = Sess()
    q, subs = _build_grading_fixture(db, 2)
    client = PaddleOCRVLClient(PaddleOCRVLConfig(mode=DeploymentMode.MOCK))
    try:
        count = asyncio.run(grade_assignment_concurrently(db, subs, [q], ocr_client=client))
        assert count == 2
        for s in subs:
            db.refresh(s)
        assert all(s.review_status == ReviewStatus.AI_DRAFT.value for s in subs)
    finally:
        db.close()


# ---------------------------------------------------------------------------
# 4. 多页设计结论：只批首页 + idx 回落不崩
# ---------------------------------------------------------------------------
def test_apply_ocr_uses_first_page_only_with_idx_fallback(tmp_path: Path, monkeypatch):
    """验证多页响应仅首页 pages[0] 参与批改，块数不足时题目回落 full_text 不越界。"""
    monkeypatch.setattr(settings, "smartgrader_storage_dir", str(tmp_path / "storage"))
    Sess = _make_db()
    db = Sess()
    a = Assignment(id=1, title="多页", course_name="c", total_score=100.0, roster_json=[])
    db.add(a)
    q1 = _l1_question(1, 20.0)
    q2 = _l1_question(2, 20.0)
    db.add(q1)
    db.add(q2)
    sub = Submission(id=1, assignment_id=1, student_no="S1", student_name="甲",
                     review_status=ReviewStatus.PENDING_OCR.value)
    db.add(sub)
    db.commit()

    # 两页响应：page0 一块 PAGE0-CISC，page1 一块 PAGE1-RISC（第二页应被忽略）
    resp = LayoutParsingResponse(
        log_id="L",
        pages=[
            LayoutParsingPage(width=100, height=100, parsing_res_list=[
                ParsingBlock(block_label="text", block_content="PAGE0-CISC"),
            ]),
            LayoutParsingPage(width=100, height=100, parsing_res_list=[
                ParsingBlock(block_label="text", block_content="PAGE1-RISC"),
            ]),
        ],
    )
    try:
        asyncio.run(_apply_ocr_result_to_submission(db, sub, [q1, q2], None, resp))
        grade_map = {g.question_id: g for g in sub.question_grades}
        # Q1 用首页块 0；Q2 块不足（idx 越界）回落 full_text（= 首页块内容），均非 PAGE1
        assert grade_map[1].extracted_content_json["ocr_text"] == "PAGE0-CISC"
        assert grade_map[2].extracted_content_json["ocr_text"] == "PAGE0-CISC"
    finally:
        db.close()
