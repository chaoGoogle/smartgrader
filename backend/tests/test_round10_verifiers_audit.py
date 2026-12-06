"""
SmartGrader 第十轮(验算器组)回归测试套件。
验证「只报不修」清单中两项便宜修复:
1. format_capacity_label:总容量恰被 1024 的整数次幂整除时进位为 G/M/K位
   (1M位 不再标成 1024K位),不整除仍回退原始位数防截断;
2. cache_direct_map:student_tag_entry_bits 负/零视同未给出(MISSING),
   负值不再经 `or` 漏进连带容量推演。
"""

import pytest

from app.verifiers.base import FieldStatus, format_capacity_label
from app.verifiers.router import verifier_router


# ------------------------------------------------------- 标签进位(纯工具)
def test_capacity_label_m_g_carry_exact_division():
    """恰整除才进位:1M位/1G位/2M位 地道显示;1536 位这类不整除值回退原始位数。"""
    assert format_capacity_label(1048576) == "1M位"  # 1024K位 → 1M位(反例)
    assert format_capacity_label(2097152) == "2M位"
    assert format_capacity_label(1073741824) == "1G位"
    assert format_capacity_label(1024) == "1K位"
    assert format_capacity_label(151552) == "148K位"  # 默认 18 题总容量不变
    assert format_capacity_label(1536) == "1536位"  # 不整除 K → 原始位数
    assert format_capacity_label(1572864) == "1536K位"  # 整除 K 不整除 M → 留在 K位


# ------------------------------------------------- 报告级 M位 标签与等价容量
def test_cache_report_m_bit_label_and_capacity_equivalence():
    """总容量恰为 1M 位的几何:标签必须是 '1M位',且 '1M位'/'1024K位' 写法均满分等价。"""
    # 几何:字长 8 位、每块 1 字(块 1B → 偏移 0 位)、1024 行(索引 10 位)、
    # 主存地址 1024 位 → 标记 1014 位;回写 → 每行标记项 1014+1+1 = 1016 位;
    # 总容量 = 1024×8 + 1024×1016 = 8192 + 1040384 = 1048576 = 1M 位
    geo = {
        "main_mem_addr_bits": 1024,
        "word_size_bits": 8,
        "words_per_block": 1,
        "cache_data_words": 1024,
        "write_back": True,
        "diagram_as_scoring_point": False,
    }
    report = verifier_router.verify("cache_direct_map", geo)
    assert report.expected_total_bits == 1048576
    assert report.expected_total_kbits_label == "1M位"  # 旧版为 '1024K位'

    for cap in ("1M位", "1024K位", "1048576"):
        perfect = verifier_router.verify(
            "cache_direct_map",
            {
                **geo,
                # offset 为 0 位无法过 CacheBoxItem(ge=1),走纯文字位宽字段
                "student_tag_bits": 1014,
                "student_index_bits": 10,
                "student_offset_bits": 0,
                "student_tag_entry_bits": 1016,
                "student_total_capacity": cap,
            },
        )
        assert perfect.passed is True, f"容量写法 {cap} 未满分"
        assert perfect.suggested_score == 25.0


# ------------------------------------------- 负/零标记项位宽视同未给出
@pytest.mark.parametrize("bad_entry", [-3, 0, -1024])
def test_cache_negative_or_zero_entry_treated_as_missing(bad_entry):
    """标记项位宽为负/零:判 MISSING(未给出)而非 '位宽错误',扣 6 分保留其余部分分。"""
    report = verifier_router.verify(
        "cache_direct_map",
        {
            "student_boxes": [
                {"label": "主存字块标记", "bits": 18},
                {"label": "Cache字块标记", "bits": 10},
                {"label": "字块内地址", "bits": 4},
            ],
            "student_tag_bits": 18,
            "student_index_bits": 10,
            "student_offset_bits": 4,
            "student_tag_entry_bits": bad_entry,
            "student_total_capacity": "148K位",
        },
    )
    entry_check = next(c for c in report.checks if c.field_name == "tag_entry_bits")
    assert entry_check.status == FieldStatus.MISSING
    assert entry_check.deducted is True
    assert "未给出" in entry_check.message
    # 其余采分点不受污染:仅扣标记项 6 分
    assert report.suggested_score == 19.0