"""
成绩单与学情讲评提纲双 Sheet Excel 签发服务（含 100% 强制人工复核硬门禁）。
"""

from __future__ import annotations

import io
from openpyxl import Workbook
from openpyxl.styles import Alignment, Font, PatternFill

from app.models import Assignment, ReviewStatus


class ReviewGateLockedError(Exception):
    """当仍存在未完成教师人工终审的作业时，阻断正式成绩签发。"""


def build_gradebook_xlsx(assignment: Assignment, *, official: bool = True) -> bytes:
    """
    生成双 Sheet Excel 成绩单（Sheet1：班级成绩汇总与留痕，Sheet2：高频失分与课堂讲评提纲）。
    当 official=True 时严格检查 100% 强制人工复核门禁；存在任何待审作业直接抛出 ReviewGateLockedError。
    """
    submissions = list(assignment.submissions)
    unconfirmed = [s for s in submissions if s.review_status != ReviewStatus.TEACHER_CONFIRMED.value]
    if official and (len(submissions) == 0 or len(unconfirmed) > 0):
        raise ReviewGateLockedError(
            f"正式成绩签发门禁已锁定：尚余 {len(unconfirmed)} 份作业未完成教师人工终审（总提交 {len(submissions)} 份）。"
        )

    wb = Workbook()
    ws_scores = wb.active
    ws_scores.title = "班级成绩汇总"

    header_fill = PatternFill(start_color="1D4ED8", end_color="1D4ED8", fill_type="solid")
    header_font = Font(color="FFFFFF", bold=True)

    title_prefix = "【正式签发成绩单】" if official else "【草案预览 - 尚未完成全量人工终审】"
    ws_scores.append([f"{title_prefix} {assignment.title}（{assignment.course_name}）"])
    ws_scores.append([])

    questions = sorted(assignment.questions, key=lambda q: q.order_index)
    headers = ["学号", "姓名"] + [f"{q.question_no} ({q.max_score:g}分)" for q in questions] + [
        "AI初评草案",
        "教师终审总分",
        "复核状态",
        "教师评语",
    ]
    ws_scores.append(headers)
    for col_idx in range(1, len(headers) + 1):
        cell = ws_scores.cell(row=3, column=col_idx)
        cell.fill = header_fill
        cell.font = header_font
        cell.alignment = Alignment(horizontal="center")

    # 统计每道题得分率用于 Sheet2
    q_sum_map = {q.id: 0.0 for q in questions}
    q_cnt_map = {q.id: 0 for q in questions}

    for sub in sorted(submissions, key=lambda s: s.student_no):
        grade_map = {g.question_id: g for g in sub.question_grades}
        row = [sub.student_no, sub.student_name]
        for q in questions:
            g = grade_map.get(q.id)
            score_val = (
                g.final_score
                if (g and g.final_score is not None)
                else (g.ai_draft_score if g else 0.0)
            )
            row.append(round(score_val, 1))
            q_sum_map[q.id] += score_val
            q_cnt_map[q.id] += 1

        status_label = "已人工终审" if sub.review_status == ReviewStatus.TEACHER_CONFIRMED.value else "待人工复核(草案)"
        row.extend(
            [
                round(sub.ai_draft_total, 1),
                round(sub.final_total, 1) if sub.final_total is not None else "待终审",
                status_label,
                sub.teacher_comment or "",
            ]
        )
        ws_scores.append(row)

    # Sheet 2：高频失分与课堂讲评提纲
    ws_diag = wb.create_sheet(title="学情与讲评提纲")
    diag_headers = ["题号", "题目与能力分级", "满分", "班级平均分", "平均得分率", "课堂讲评建议"]
    ws_diag.append(diag_headers)
    for col_idx in range(1, len(diag_headers) + 1):
        cell = ws_diag.cell(row=1, column=col_idx)
        cell.fill = header_fill
        cell.font = header_font

    for q in questions:
        cnt = max(1, q_cnt_map[q.id])
        avg = q_sum_map[q.id] / cnt
        rate = (avg / q.max_score) * 100.0 if q.max_score > 0 else 0.0
        advice = "重点板书精讲" if rate < 70 else ("易错点辨析" if rate < 85 else "掌握良好")
        ws_diag.append(
            [
                q.question_no,
                f"{q.title} [{q.capability_tier}]",
                q.max_score,
                round(avg, 2),
                f"{rate:.1f}%",
                advice,
            ]
        )

    buf = io.BytesIO()
    wb.save(buf)
    return buf.getvalue()
