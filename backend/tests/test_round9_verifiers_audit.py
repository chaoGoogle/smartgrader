"""
SmartGrader 第九轮(验算器组)深度审计回归测试套件。
逐项验证 verifiers 层暴力对照挖出的真 bug 修复:
1. restoring_div:被除数/除数小数位宽不等时,|X|<|Y| 判断与商截断必须按公共刻度进行
   (旧版按各自位宽的整数刻度比较,位宽差导致误拒/商偏移);
2. 三个乘/除法器:整数部分非 0 的入参必须报错降级(旧版静默丢弃整数位,按纯小数错算);
3. sign_mag_mul:学生抄写的加后部分积与丢失位必须参与核对(docstring 承诺"丢失位核对");
4. cache_direct_map:极小容量 K位 标签不得整除截断误导;标记项未给出应判 MISSING;
5. router:未注册插件 ID 的 KeyError 降级路径与插件清单一致性。
"""

import pytest

from app.verifiers.base import FieldStatus, format_capacity_label, parse_pure_fraction
from app.verifiers.router import verifier_router


# ------------------------------------------------------------------ 公共工具
def test_parse_pure_fraction_and_kbits_label_helpers():
    """base 新增工具:纯小数解析拒绝整数位;K位标签仅整除时使用 K位。"""
    assert parse_pure_fraction("-0.1101") == (1, "1101")
    assert parse_pure_fraction("＋0.0110") == (0, "0110")  # 全角加号归一化
    with pytest.raises(ValueError):
        parse_pure_fraction("1.101")  # 整数部分非 0
    assert format_capacity_label(151552) == "148K位"  # 整除 1024
    assert format_capacity_label(17) == "17位"  # 不整除回退原始位数,不截断成 0K位


# --------------------------------------------- bug① 除法位宽不一致的公共刻度
def test_restoring_div_mixed_widths_common_scale():
    """x/y 小数位宽不等:|X|<|Y| 按真值判断,商按公共刻度截断(旧版整数刻度误拒)。"""
    # 旧版:abs_x=1 vs abs_y=1 → 误判 |X|>=|Y| 拒绝;真值 |X|=1/16 < |Y|=1/2 应通过
    report = verifier_router.verify(
        "restoring_div", {"x": "+0.0001", "y": "+0.1", "mode": "restoring", "steps": []}
    )
    # 商 = 截断((1/16)/(1/2), 4 位) = 截断(1/8, 4 位) = 2 = 0010
    assert report.expected_quotient == "+0.0010"

    # 非恢复余数法必须给出同一商
    report_nr = verifier_router.verify(
        "restoring_div", {"x": "+0.0001", "y": "+0.1", "mode": "non_restoring", "steps": []}
    )
    assert report_nr.expected_quotient == report.expected_quotient == "+0.0010"

    # |X|=3/8 > |Y|=4/16=1/4:真值溢出,旧版(abs 3<4)误放行为通过
    with pytest.raises(ValueError):
        verifier_router.verify(
            "restoring_div", {"x": "+0.011", "y": "+0.0100", "steps": []}
        )
    # |X|=3/8 < |Y|=1/2:公共刻度 3 < 4,商 = 截断(3/4, 3 位) = 6 = 110
    ok = verifier_router.verify("restoring_div", {"x": "+0.011", "y": "+0.1", "steps": []})
    assert ok.expected_quotient == "+0.110"


# ------------------------------------------------- bug② 整数部分非 0 的降级
def test_multiplicative_verifiers_reject_nonzero_integer_part():
    """原码乘 / Booth 乘 / 原码除:整数部分非 0 必须报错(旧版静默按纯小数错算)。"""
    for plugin, payload in [
        ("sign_mag_mul", {"x": "1.101", "y": "+0.1011", "steps": []}),
        ("booth_mul", {"x": "-1.101", "y": "+0.1011", "steps": []}),
        ("restoring_div", {"x": "1.101", "y": "+0.1101", "steps": []}),
    ]:
        with pytest.raises(ValueError):
            verifier_router.verify(plugin, payload)
    # 负号在整数部分同样拒绝(−1.101 的 xi="1")
    with pytest.raises(ValueError):
        verifier_router.verify("booth_mul", {"x": "-1.101", "y": "+0.1011", "steps": []})


# ------------------------------------------- bug③ 加后部分积/丢失位参与核对
def test_sign_mag_aux_sum_and_dropped_bit_checked():
    """PPT 真题:加后部分积/丢失位填错必须判独立错误;填对仍满分。"""
    base_steps = {
        1: {"operation": "+X", "shifted_partial_product": "000110", "shifted_multiplier_low": "1101"},
        2: {"operation": "+X", "shifted_partial_product": "001001", "shifted_multiplier_low": "1110"},
        3: {"operation": "+0", "shifted_partial_product": "000100", "shifted_multiplier_low": "1111"},
        4: {"operation": "+X", "shifted_partial_product": "001000", "shifted_multiplier_low": "1111"},
    }

    def run(extra):
        steps = [
            {"step": k, **base_steps[k], **extra.get(k, {})}
            for k in sorted(base_steps)
        ]
        return verifier_router.verify(
            "sign_mag_mul",
            {
                "x": "+0.1101",
                "y": "+0.1011",
                "steps": steps,
                "final_sign_bit": "0",
                "final_product": "+0.10001111",
            },
        )

    # 标准加后部分积与丢失位(第 1 轮 sum=001101、丢失位=1)填对 → 满分
    good = run({1: {"sum_after_add": "001101", "dropped_bit": "1"}})
    assert good.passed is True
    assert good.step_diffs[0].status == FieldStatus.EXACT_MATCH

    # 加后部分积填错(111111 ≠ 001101)→ 第 1 轮独立错误,评语点名加后部分积/丢失位
    bad_sum = run({1: {"sum_after_add": "111111", "dropped_bit": "1"}})
    assert bad_sum.passed is False
    assert bad_sum.step_diffs[0].status == FieldStatus.INDEPENDENT_ERROR
    assert "加后部分积/丢失位" in bad_sum.step_diffs[0].note

    # 丢失位填错(0 ≠ 1)→ 同样判错(P/Q 全对也救不回来)
    bad_drop = run({1: {"sum_after_add": "001101", "dropped_bit": "0"}})
    assert bad_drop.step_diffs[0].status == FieldStatus.INDEPENDENT_ERROR


def test_sign_mag_aux_fields_follow_carry_over_path():
    """连带容错路径下,加后部分积/丢失位按连带标准核对,免扣不被误伤。"""
    # 第 3 轮 P 填错 1 位;第 4 轮按第 3 轮错值连带推演(标准 P 001000 / 连带 P 001001),
    # 同时第 4 轮 sum/丢失位按连带路径标准(co_sum=010010、co_q 末位 1)填写 → 第 4 轮连带免扣
    report = verifier_router.verify(
        "sign_mag_mul",
        {
            "x": "+0.1101",
            "y": "+0.1011",
            "steps": [
                {"step": 1, "operation": "+X", "shifted_partial_product": "000110", "shifted_multiplier_low": "1101"},
                {"step": 2, "operation": "+X", "shifted_partial_product": "001001", "shifted_multiplier_low": "1110"},
                {
                    "step": 3,
                    "operation": "+0",
                    "sum_after_add": "001001",
                    "shifted_partial_product": "000101",
                    "shifted_multiplier_low": "1111",
                    "dropped_bit": "0",
                },
                {
                    "step": 4,
                    "operation": "+X",
                    "sum_after_add": "010010",
                    "shifted_partial_product": "001001",
                    "shifted_multiplier_low": "0111",
                    "dropped_bit": "1",
                },
            ],
            "final_sign_bit": "0",
            "final_product": "+0.10010111",
        },
    )
    assert report.step_diffs[2].status == FieldStatus.INDEPENDENT_ERROR
    assert report.step_diffs[3].status == FieldStatus.CARRY_OVER_EXEMPT
    assert report.total_carry_over_exemptions == 1
    assert report.suggested_score == 22.0


# ------------------------------------------------------ 乘除边界值显式回归
def test_booth_extreme_multiplicand_and_all_ones_multiplier():
    """Booth 边界:全 1 乘数(-15/16)、双负乘积、零乘数都必须与补码真值一致。"""
    # +0.1111 × -0.1111 = -225/256 → 9 位补码 1.00011111
    r = verifier_router.verify("booth_mul", {"x": "+0.1111", "y": "-0.1111", "steps": []})
    assert r.expected_product_twos == "1.00011111"
    # -0.1111 × -0.1111 = +225/256 → 0.11100001
    r2 = verifier_router.verify("booth_mul", {"x": "-0.1111", "y": "-0.1111", "steps": []})
    assert r2.expected_product_twos == "0.11100001"
    # 零乘数:乘积全 0
    r3 = verifier_router.verify("booth_mul", {"x": "-0.1101", "y": "+0.0000", "steps": []})
    assert r3.expected_product_twos == "0.00000000"


def test_sign_mag_zero_and_mixed_sign_products():
    """原码乘边界:零被乘数、混合符号乘积的符号位异或必须严格正确。"""
    r = verifier_router.verify("sign_mag_mul", {"x": "+0.0000", "y": "-0.1011", "steps": []})
    assert r.expected_sign_bit == "1"
    assert r.expected_product == "-0.00000000"
    r2 = verifier_router.verify("sign_mag_mul", {"x": "-0.1101", "y": "+0.1011", "steps": []})
    assert r2.expected_product == "-0.10001111"  # 13/16 × 11/16 = 143/256


# ------------------------------------------------- bug④ cache 标签与 MISSING
def test_cache_tiny_total_label_not_truncated():
    """极小 Cache(17 位)总容量标签不得整除截断成 '0K位'。"""
    report = verifier_router.verify(
        "cache_direct_map",
        {
            "main_mem_addr_bits": 8,
            "word_size_bits": 8,
            "words_per_block": 1,
            "cache_data_words": 1,
            "write_back": False,
            "diagram_as_scoring_point": False,
        },
    )
    # 数据 1×8=8 位 + 标记项 (8+1+0)×1=9 位 = 17 位
    assert report.expected_total_bits == 17
    assert report.expected_total_kbits_label == "17位"


def test_cache_missing_tag_entry_is_missing_status():
    """标记项位宽未给出:判 MISSING(而非误报 '位宽错误'),仍扣 6 分。"""
    report = verifier_router.verify(
        "cache_direct_map",
        {
            "student_boxes": [
                {"label": "主存字块标记", "bits": 18},
                {"label": "Cache字块标记", "bits": 10},
                {"label": "字块内地址", "bits": 4},
            ],
            "student_tag_entry_bits": None,
            "student_total_capacity": "148K位",
        },
    )
    entry_check = next(c for c in report.checks if c.field_name == "tag_entry_bits")
    assert entry_check.status == FieldStatus.MISSING
    assert entry_check.deducted is True
    assert report.suggested_score == 19.0  # 25 - 6(标记项缺失)


# ------------------------------------------------------- bug⑤ router 降级
def test_router_unknown_plugin_keyerror_and_registry_consistency():
    """未注册/None 插件 ID 抛 KeyError 供上层降级;插件清单恒为 4 个。"""
    with pytest.raises(KeyError):
        verifier_router.verify("not_a_plugin", {})
    with pytest.raises(KeyError):
        verifier_router.verify(None, {})  # type: ignore[arg-type]
    plugins = verifier_router.list_plugins()
    assert {p["plugin_id"] for p in plugins} == {
        "sign_mag_mul",
        "booth_mul",
        "restoring_div",
        "cache_direct_map",
    }
    assert all(p["enabled"] is True for p in plugins)