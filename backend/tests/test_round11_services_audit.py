"""
SmartGrader v2.3 第十一轮 services 层收尾扫描回归测试套件（services-audit）。
钉住第十轮 L1 等比缩放的舍入守卫缺陷：封顶 min 必须置于 round 之后，
否则 max_score 百分位进位时（如 999.99）四舍五入会反超满分（1000.0 > 999.99），
导致 AI 草案分越过题目满分、与前端「score 输入 max 钳制」及验算器封顶口径不一致。
"""

from app.models import AssignmentQuestion, CapabilityTier
from app.services.grading_engine import _grade_l1_text


def _l1(max_score: float) -> AssignmentQuestion:
    """构造指定满分的 L1 简答题评价标准。"""
    return AssignmentQuestion(
        id=1,
        assignment_id=1,
        order_index=1,
        question_no="Q1",
        title="简答",
        capability_tier=CapabilityTier.L1_TEXT.value,
        max_score=max_score,
    )


# 命中全部 4 维 / 恰漏「寄存器」一维（触发 17/20 从宽）
FULL4 = "CISC 变长 RISC 定长 微程序 硬布线 Load Store 寄存器"
THREE = "CISC 变长 RISC 定长 微程序 硬布线 Load Store"


def test_l1_rounding_caps_after_round_not_before():
    """验证 4/4 命中得分严格 ≤ max_score：999.99 分题不得因百分位进位反超为 1000.0。"""
    # 百分位进位边界：round(999.99,1)=1000.0 须被 min 封顶回 999.99（修复前得 1000.0）
    s = _grade_l1_text(_l1(999.99), FULL4)["score"]
    assert s <= 999.99, f"舍入反超满分：{s} > 999.99"
    assert s == 999.99
    # le=1000 上界满分不受影响
    assert _grade_l1_text(_l1(1000.0), FULL4)["score"] == 1000.0
    # 常规口径零回归：20 分题 4/4→20、3/4→17（17/20 从宽）
    assert _grade_l1_text(_l1(20.0), FULL4)["score"] == 20.0
    assert _grade_l1_text(_l1(20.0), THREE)["score"] == 17.0


def test_l1_extreme_max_score_within_schema_bounds():
    """验证 schema 边界（gt=0, le=1000）内极小/极大满分的得分均落在 [0, max_score]。"""
    for ms in (0.001, 0.5, 1.0, 33.33, 999.99, 1000.0):
        s4 = _grade_l1_text(_l1(ms), FULL4)["score"]
        s3 = _grade_l1_text(_l1(ms), THREE)["score"]
        assert 0.0 <= s4 <= ms, f"max={ms} 4/4 越界：{s4}"
        assert 0.0 <= s3 <= ms, f"max={ms} 3/4 越界：{s3}"
