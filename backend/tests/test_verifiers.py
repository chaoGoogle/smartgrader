"""
408 四大确定性验算引擎全量单元测试套件。
严格对齐真实教材/PPT 考题（原码一位乘 PPT、Booth 补码乘、原码恢复余数/加减交替除、原 18 题 Cache 直接映射）。
"""

from app.verifiers.base import FieldStatus
from app.verifiers.router import verifier_router


def test_sign_mag_mul_exact_ppt_solution_passes():
    """验证教材 PPT 真题 X=+0.1101, Y=+0.1011 全部 4 轮满分通过。"""
    report = verifier_router.verify(
        "sign_mag_mul",
        {
            "x": "+0.1101",
            "y": "+0.1011",
            "steps": [
                {"step": 1, "operation": "+X", "shifted_partial_product": "000110", "shifted_multiplier_low": "1101"},
                {"step": 2, "operation": "+X", "shifted_partial_product": "001001", "shifted_multiplier_low": "1110"},
                {"step": 3, "operation": "+0", "shifted_partial_product": "000100", "shifted_multiplier_low": "1111"},
                {"step": 4, "operation": "+X", "shifted_partial_product": "001000", "shifted_multiplier_low": "1111"},
            ],
            "final_sign_bit": "0",
            "final_product": "+0.10001111",
        },
    )
    assert report.passed is True
    assert report.suggested_score == 30.0
    assert report.expected_product == "+0.10001111"


def test_sign_mag_mul_round3_bit_error_and_round4_carry_over_exemption():
    """验证第 3 轮错 1 位精准标红索引 5，第 4 轮按连带值算对触发连带免扣（得 22/30）。"""
    report = verifier_router.verify(
        "sign_mag_mul",
        {
            "x": "+0.1101",
            "y": "+0.1011",
            "steps": [
                {"step": 1, "operation": "+X", "shifted_partial_product": "000110", "shifted_multiplier_low": "1101"},
                {"step": 2, "operation": "+X", "shifted_partial_product": "001001", "shifted_multiplier_low": "1110"},
                {"step": 3, "operation": "+0", "shifted_partial_product": "000101", "shifted_multiplier_low": "1111"},
                {"step": 4, "operation": "+X", "shifted_partial_product": "001001", "shifted_multiplier_low": "0111"},
            ],
            "final_sign_bit": "0",
            "final_product": "+0.10010111",
        },
    )
    assert report.passed is False
    assert report.step_diffs[2].status == FieldStatus.INDEPENDENT_ERROR
    assert report.step_diffs[2].mismatch_indices == [5]
    assert report.step_diffs[3].status == FieldStatus.CARRY_OVER_EXEMPT
    assert report.total_carry_over_exemptions == 1
    assert report.suggested_score == 22.0


def test_booth_mul_exact_and_final_no_shift():
    """验证补码一位乘 Booth 算法（-0.1101 × +0.1011）末步不移位精确核验。"""
    # 先跑空 steps 获取标准序列，再完整回填校验精确通过与最终乘积数学值
    probe = verifier_router.verify("booth_mul", {"x": "-0.1101", "y": "+0.1011", "steps": []})
    # -13/16 * 11/16 = -143/256; 256 - 143 = 113 = 0b01110001 -> 补码 1.01110001
    assert probe.expected_product_twos == "1.01110001"

    steps = [{"step": s.step, "after_step_p": s.expected_p, "after_step_q": s.expected_q} for s in probe.step_diffs]
    exact = verifier_router.verify("booth_mul", {"x": "-0.1101", "y": "+0.1011", "steps": steps})
    assert exact.passed is True
    assert exact.suggested_score == 30.0
    assert exact.step_diffs[-1].is_final_step is True


def test_restoring_and_non_restoring_division_match():
    """验证原码恢复余数法与加减交替法对 +0.1011 ÷ +0.1101 输出一致精确商。"""
    r1 = verifier_router.verify("restoring_div", {"x": "+0.1011", "y": "+0.1101", "mode": "restoring"})
    r2 = verifier_router.verify("restoring_div", {"x": "+0.1011", "y": "+0.1101", "mode": "non_restoring"})
    assert r1.expected_quotient == r2.expected_quotient == "+0.1101"
    assert r1.passed is True


def test_cache_direct_map_q18_exact_and_dirty_bit_carry_over():
    """验证原 18 题 Cache 直接映射满分（支持 18.5KB 等价）与漏加脏位 19位/147K位 连带容错。"""
    exact = verifier_router.verify(
        "cache_direct_map",
        {
            "student_boxes": [
                {"label": "主存字块标记", "bits": 18},
                {"label": "Cache字块标记", "bits": 10},
                {"label": "字块内地址", "bits": 4},
            ],
            "student_tag_entry_bits": 20,
            "student_total_capacity": "18.5KB",
        },
    )
    assert exact.passed is True
    assert exact.expected_total_kbits_label == "148K位"
    assert exact.suggested_score == 25.0

    # 漏加回写脏位场景：每行算 19 位、总容量算 147K 位 -> 触发连带容错保留步骤分
    missed_dirty = verifier_router.verify(
        "cache_direct_map",
        {
            "student_boxes": [
                {"label": "Tag", "bits": 18},
                {"label": "Index", "bits": 10},
                {"label": "Offset", "bits": 4},
            ],
            "student_tag_entry_bits": 19,
            "student_total_capacity": "147K位",
        },
    )
    assert missed_dirty.passed is False
    assert missed_dirty.total_carry_over_exemptions == 1
    assert missed_dirty.suggested_score == 19.0
    assert len(verifier_router.list_plugins()) == 4
