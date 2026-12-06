"""
SmartGrader v2.3 408 确定性验算引擎 —— 公共数据模型与纯二进制数学工具集。
"""

from __future__ import annotations

import re
from enum import Enum
from fractions import Fraction
from typing import Optional

from pydantic import BaseModel, ConfigDict, Field


class FieldStatus(str, Enum):
    """单个验算字段的判定状态。"""

    EXACT_MATCH = "exact_match"
    CARRY_OVER_EXEMPT = "carry_over_exempt"
    INDEPENDENT_ERROR = "independent_error"
    MISSING = "missing"


class BitMismatchDetail(BaseModel):
    """单个二进制错位详情（从左向右 0-based 索引）。"""

    model_config = ConfigDict(frozen=True)

    index: int = Field(..., ge=0, description="错位索引")
    expected_bit: str = Field(..., description="期望比特")
    actual_bit: str = Field(..., description="学生实际比特")


class BitDiffResult(BaseModel):
    """两个二进制串的逐位比对结果。"""

    model_config = ConfigDict(frozen=True)

    expected: str = Field(..., description="标准/期望二进制串")
    actual: str = Field(..., description="学生作答二进制串")
    is_exact_match: bool = Field(..., description="是否逐位一致")
    mismatch_indices: list[int] = Field(default_factory=list, description="错位索引列表")
    mismatches: list[BitMismatchDetail] = Field(default_factory=list, description="逐位错位详情")


class FieldCheckResult(BaseModel):
    """单字段验算结果（支持标准比对与连带顺延比对）。"""

    model_config = ConfigDict(frozen=True)

    field_name: str = Field(..., description="字段名")
    status: FieldStatus = Field(..., description="判定状态")
    expected_standard: Optional[str] = Field(default=None, description="标准期望值")
    expected_carry_over: Optional[str] = Field(default=None, description="连带顺延期望值")
    actual: Optional[str] = Field(default=None, description="学生作答值")
    bit_diff: Optional[BitDiffResult] = Field(default=None, description="逐位差异详情")
    deducted: bool = Field(..., description="是否独立扣分")
    message: str = Field(..., description="中文诊断评语")


class VerificationReport(BaseModel):
    """408 确定性验算插件统一报告基类。"""

    plugin_id: str = Field(..., description="插件标识")
    plugin_name: str = Field(..., description="插件名称")
    passed: bool = Field(..., description="是否无独立错误")
    total_independent_errors: int = Field(..., ge=0, description="独立错误数")
    total_carry_over_exemptions: int = Field(..., ge=0, description="连带免扣数")
    suggested_score: float = Field(..., ge=0.0, description="建议得分")
    max_score: float = Field(..., ge=0.0, description="本题满分")
    summary: str = Field(..., description="中文总结评语")


def normalize_bits(raw: str) -> str:
    """去除二进制字符串中的空格、小数点与分隔符，并校验仅包含 0/1。

    契约：点号/逗号/下划线/空格一律视为记号噪声（'0.1101' 与 '01101' 等价），
    因为本函数位宽无关、无法判断点号位置；整数/小数错位不会因此被掩盖——
    操作数真值由 parse_pure_fraction 守卫，学生位串字段由调用方的位宽校验
    （len == p_width / n 等）与 diff_bits 的长度差比对兜底。
    """
    cleaned = re.sub(r"[\s._,]", "", raw.strip())
    if not cleaned or any(ch not in ("0", "1") for ch in cleaned):
        raise ValueError(f"非法二进制字符串：{raw!r}")
    return cleaned


def diff_bits(expected: str, actual: str) -> BitDiffResult:
    """执行逐位精确比对，返回全部 0-based 错位索引。"""
    exp_n = normalize_bits(expected)
    act_n = normalize_bits(actual)
    max_len = max(len(exp_n), len(act_n))
    mismatches: list[BitMismatchDetail] = []
    for idx in range(max_len):
        eb = exp_n[idx] if idx < len(exp_n) else ""
        ab = act_n[idx] if idx < len(act_n) else ""
        if eb != ab:
            mismatches.append(BitMismatchDetail(index=idx, expected_bit=eb, actual_bit=ab))
    return BitDiffResult(
        expected=exp_n,
        actual=act_n,
        is_exact_match=len(mismatches) == 0,
        mismatch_indices=[m.index for m in mismatches],
        mismatches=mismatches,
    )


def parse_signed_fraction(raw: str) -> tuple[int, str, str]:
    """解析定点二进制小数真值（如 '+0.1101'、'-0.1011'），返回 (sign_bit, int_part, frac_part)。"""
    s = (
        raw.strip()
        .replace("_", "")
        .replace(" ", "")
        .replace("−", "-")
        .replace("–", "-")
        .replace("—", "-")
        .replace("－", "-")
        .replace("＋", "+")
    )
    sign_bit = 0
    if s.startswith("+"):
        s = s[1:]
    elif s.startswith("-"):
        sign_bit = 1
        s = s[1:]
    if "." not in s:
        raise ValueError(f"定点小数必须包含小数点：{raw!r}")
    int_part, frac_part = s.split(".", 1)
    int_part = int_part or "0"
    if not frac_part or any(c not in "01" for c in int_part + frac_part):
        raise ValueError(f"包含非法比特字符：{raw!r}")
    if len(int_part) + len(frac_part) > 64:
        raise ValueError(f"二进制定点小数位宽超出 64 位安全上限：{len(int_part) + len(frac_part)}")
    return sign_bit, int_part, frac_part


def parse_pure_fraction(raw: str) -> tuple[int, str]:
    """解析纯定点小数(|真值| < 1)验算入参,返回 (符号位, 小数位串)。

    原码乘 / Booth 乘 / 原码除的竖式与乘积、商表示均假定操作数为纯小数;
    整数部分非 0 时数值位会漏算或结果表示溢出,直接报错交由上层优雅降级。
    """
    sign_bit, int_part, frac_part = parse_signed_fraction(raw)
    if int_part != "0":
        raise ValueError(f"定点小数验算要求整数部分为 0（|真值| < 1）：{raw!r}")
    return sign_bit, frac_part


def format_capacity_label(total_bits: int) -> str:
    """总容量中文标签:恰被 1024 的整数次幂整除时才进位为 G/M/K位,
    否则回退原始位数,防止整除截断误导(如 17 位标成 0K位、1M位标成 1024K位)。"""
    for unit, divisor in (("G", 1024**3), ("M", 1024**2), ("K", 1024)):
        if total_bits % divisor == 0:
            return f"{total_bits // divisor}{unit}位"
    return f"{total_bits}位"


def add_binary_mod(a_bits: str, b_bits: str, width: int) -> str:
    """指定位宽模加，返回 width 位二进制字符串。"""
    mask = (1 << width) - 1
    return format((int(normalize_bits(a_bits), 2) + int(normalize_bits(b_bits), 2)) & mask, f"0{width}b")


def int_to_twos(value: int, width: int) -> str:
    """有符号整数转 width 位二进制补码。"""
    return format(value & ((1 << width) - 1), f"0{width}b")


def parse_capacity_to_bits(value: int | float | str, word_size_bits: int = 32) -> int:
    """将容量字符串（如 '148K位'、'18.5KB'、'4K字'）精确换算为 bit 数。"""
    if isinstance(value, bool):
        raise ValueError(f"非法容量值：{value!r}")
    if isinstance(value, (int, float)):
        return int(value)
    text = value.strip().replace(",", "").replace(" ", "")
    m = re.match(
        r"^(\d+(?:\.\d+)?)([KkMmGg])?(字节|Bytes|Byte|bytes|byte|B|位|bits|bit|b|字|words|word)?$",
        text,
    )
    if not m:
        raise ValueError(f"无法解析容量表达式：{value!r}")
    num_str, prefix, unit = m.groups()
    num = Fraction(num_str)
    mult = {"K": 1024, "M": 1024**2, "G": 1024**3}.get((prefix or "").upper(), 1)
    if unit in ("B", "字节", "Byte", "Bytes", "byte", "bytes"):
        unit_bits = 8
    elif unit in ("字", "word", "words"):
        unit_bits = word_size_bits
    else:
        unit_bits = 1
    total = num * mult * unit_bits
    if total.denominator != 1:
        raise ValueError(f"容量换算结果不是整数位：{value!r}")
    return int(total)
