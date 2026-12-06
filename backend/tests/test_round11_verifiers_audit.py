"""
SmartGrader 第十一轮(验算器组)回归测试套件。
收敛「只报不修」清单剩余 4 项:
1. restoring_div:DivStepInput.remainder 接入核对(填了才判,补码契约见字段描述);
2. booth_mul:after_step_q 接入逐轮核对(标准/连带双路径,与原码乘丢失位同模式);
3. base.normalize_bits:点号容错契约钉死(记号噪声等价,错位由位宽校验兜底);
4. cache_direct_map:student_address 派生校验(越界 + Tag/行索引/块内偏移真值分解)。
"""

import pytest

from app.verifiers.base import FieldStatus, normalize_bits
from app.verifiers.router import verifier_router


# ------------------------------------------------- 项 1:除法余数接入核对
def test_restoring_div_remainder_backfill_passes_and_wrong_detected():
    """PPT 真题 +0.1011 ÷ +0.1101:余数补码串填对满分,填错判独立错误。"""
    # 真值推演:scale=4,第 0 轮余数 = 11-13 = -2 → 补码 '11110';
    # 各轮恢复余数后 = 9/5/10/7 → '01001'/'00101'/'01010'/'00111'
    good_steps = [
        {"step": 0, "quotient_bit": "0", "remainder": "11110"},
        {"step": 1, "quotient_bit": "1", "remainder": "01001"},
        {"step": 2, "quotient_bit": "1", "remainder": "00101"},
        {"step": 3, "quotient_bit": "0", "remainder": "01010"},
        {"step": 4, "quotient_bit": "1", "remainder": "00111"},
    ]
    report = verifier_router.verify(
        "restoring_div",
        {"x": "+0.1011", "y": "+0.1101", "mode": "restoring", "steps": good_steps},
    )
    assert report.passed is True
    assert report.suggested_score == 25.0
    assert all(d.expected_remainder for d in report.step_diffs)

    # 第 2 轮余数填错(商位仍对)→ 独立错误,评语点名余数,扣 4 分
    bad_steps = [dict(s) for s in good_steps]
    bad_steps[2]["remainder"] = "00100"
    bad = verifier_router.verify(
        "restoring_div",
        {"x": "+0.1011", "y": "+0.1101", "mode": "restoring", "steps": bad_steps},
    )
    assert bad.passed is False
    assert bad.step_diffs[2].status == FieldStatus.INDEPENDENT_ERROR
    assert "余数" in bad.step_diffs[2].note
    assert bad.suggested_score == 21.0


def test_restoring_div_non_restoring_negative_remainder_and_omitted():
    """加减交替法余数可为负(不恢复);余数不填时维持旧行为(只核商位)。"""
    # 非恢复法第 3 轮余数 = -3(不恢复)→ 补码 '11101'(恢复余数法该轮为 '01010')
    nr_steps = [
        {"step": 0, "quotient_bit": "0", "remainder": "11110"},
        {"step": 1, "quotient_bit": "1", "remainder": "01001"},
        {"step": 2, "quotient_bit": "1", "remainder": "00101"},
        {"step": 3, "quotient_bit": "0", "remainder": "11101"},
        {"step": 4, "quotient_bit": "1", "remainder": "00111"},
    ]
    report = verifier_router.verify(
        "restoring_div",
        {"x": "+0.1011", "y": "+0.1101", "mode": "non_restoring", "steps": nr_steps},
    )
    assert report.passed is True
    assert report.step_diffs[3].expected_remainder == "11101"

    # 余数全部不填 → 与第九轮行为一致(商位全对仍满分)
    q_only = [{"step": s["step"], "quotient_bit": s["quotient_bit"]} for s in nr_steps]
    legacy = verifier_router.verify(
        "restoring_div",
        {"x": "+0.1011", "y": "+0.1101", "mode": "non_restoring", "steps": q_only},
    )
    assert legacy.passed is True


# ------------------------------------------------- 项 2:Booth 右栏核对
def test_booth_after_step_q_backfill_and_wrong_detected():
    """Booth 真题 -0.1101 × +0.1011:Q 栏填对满分;P 对 Q 错判独立错误。"""
    probe = verifier_router.verify("booth_mul", {"x": "-0.1101", "y": "+0.1011", "steps": []})
    good_steps = [
        {"step": d.step, "after_step_p": d.expected_p, "after_step_q": d.expected_q}
        for d in probe.step_diffs
    ]
    exact = verifier_router.verify(
        "booth_mul", {"x": "-0.1101", "y": "+0.1011", "steps": good_steps}
    )
    assert exact.passed is True
    assert exact.suggested_score == 30.0

    # 第 2 步 P 填对、Q 翻末位 → 独立错误,评语点名右栏低位,扣 5 分
    bad_steps = [dict(s) for s in good_steps]
    bad_steps[1]["after_step_q"] = (
        "0" if bad_steps[1]["after_step_q"][-1] == "1" else "1"
    ) + bad_steps[1]["after_step_q"][:-1]
    bad = verifier_router.verify("booth_mul", {"x": "-0.1101", "y": "+0.1011", "steps": bad_steps})
    assert bad.passed is False
    assert bad.step_diffs[1].status == FieldStatus.INDEPENDENT_ERROR
    assert "右栏低位" in bad.step_diffs[1].note
    assert bad.suggested_score == 25.0


def test_booth_q_carry_over_exemption_path():
    """第 1 步 Q 填错判错;第 2 步按连带值(错 Q 推演)填 P/Q → 连带免扣。"""
    # x=+0.1100(+12/16), y=+0.1000(+8/16):第 1 步标准 Q='00100'
    # 第 1 步学生 Q 填 '01101'(P 仍对)→ 该轮独立错误;
    # 第 2 步连带路径:co_q='01101' → 判定 10 → -[X]补='110100' →
    #   co_sum='110100' → co_next_p='111010'、co_next_q='0'+'0110'='00110'
    #   (标准路径为 P='000000'、Q='00010';连带 Q='00110' 与标准不同,可锐化验证)
    # 学生第 2 步按连带值填 P='111010'、Q='00110' → CARRY_OVER_EXEMPT
    report = verifier_router.verify(
        "booth_mul",
        {
            "x": "+0.1100",
            "y": "+0.1000",
            "steps": [
                {"step": 1, "after_step_p": "000000", "after_step_q": "01101"},
                {"step": 2, "after_step_p": "111010", "after_step_q": "00110"},
            ],
        },
    )
    assert report.step_diffs[0].status == FieldStatus.INDEPENDENT_ERROR
    assert report.step_diffs[1].status == FieldStatus.CARRY_OVER_EXEMPT
    assert report.total_carry_over_exemptions == 1


# --------------------------------------------- 项 3:normalize_bits 契约钉死
def test_normalize_bits_noise_equivalence_and_misalignment_caught():
    """点号/逗号/下划线 = 记号噪声;位宽错位仍被 diff/位宽校验抓住,不被掩盖。"""
    assert normalize_bits("0.1101") == "01101"  # 点号是噪声(容错契约)
    assert normalize_bits("1_0_1_1") == "1011"
    assert normalize_bits("1,011") == "1011"
    # 错位不会被掩盖:5 位点串 vs 6 位标准 → diff_bits 报长度差
    from app.verifiers.base import diff_bits

    d = diff_bits("001101", "0.1101")
    assert not d.is_exact_match
    # 学生 P 栏带点写 5 位(真错位)→ 原码乘第 1 轮判错
    report = verifier_router.verify(
        "sign_mag_mul",
        {
            "x": "+0.1101",
            "y": "+0.1011",
            "steps": [
                {
                    "step": 1,
                    "operation": "+X",
                    "shifted_partial_product": "1.00110",
                    "shifted_multiplier_low": "1101",
                }
            ],
        },
    )
    assert report.step_diffs[0].status == FieldStatus.INDEPENDENT_ERROR
    # 商的小数点写法(+0.1101 vs 0.1101)在最终商核对中等价
    q_report = verifier_router.verify(
        "restoring_div",
        {"x": "+0.1011", "y": "+0.1101", "final_quotient": "0.1101"},
    )
    assert q_report.passed is True


# --------------------------------------------- 项 4:cache 地址派生校验
def test_cache_address_decomposition_in_bounds():
    """地址 5(默认几何):分解 Tag=0/行索引=0/块内偏移=5,不扣分。"""
    report = verifier_router.verify(
        "cache_direct_map",
        {
            "diagram_as_scoring_point": False,
            "student_tag_bits": 18,
            "student_index_bits": 10,
            "student_offset_bits": 4,
            "student_tag_entry_bits": 20,
            "student_total_capacity": "148K位",
            "student_address": 5,
        },
    )
    addr_check = next(c for c in report.checks if c.field_name == "address_decomposition")
    assert addr_check.status == FieldStatus.EXACT_MATCH
    assert "块内偏移=5" in addr_check.message
    assert report.passed is True
    assert report.suggested_score == 25.0


def test_cache_address_out_of_bounds_and_none():
    """地址 ≥ 2^32 或为负 → 越界独立错误扣 4 分;未提供 → 不产生地址核对项。"""
    base = {
        "diagram_as_scoring_point": False,
        "student_tag_bits": 18,
        "student_index_bits": 10,
        "student_offset_bits": 4,
        "student_tag_entry_bits": 20,
        "student_total_capacity": "148K位",
    }
    for bad_addr in (4294967296, -1):  # 2^32 越界 / 负地址
        report = verifier_router.verify(
            "cache_direct_map", {**base, "student_address": bad_addr}
        )
        addr_check = next(c for c in report.checks if c.field_name == "address_decomposition")
        assert addr_check.status == FieldStatus.INDEPENDENT_ERROR
        assert "越界" in addr_check.message
        assert report.suggested_score == 21.0

    none_report = verifier_router.verify("cache_direct_map", dict(base))
    assert all(c.field_name != "address_decomposition" for c in none_report.checks)
    assert none_report.passed is True


if __name__ == "__main__":
    pytest.main([__file__, "-q"])