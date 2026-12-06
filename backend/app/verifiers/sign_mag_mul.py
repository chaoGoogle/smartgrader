"""
408 确定性验算插件 1：原码一位乘双栏竖式验算器（SignMagMulVerifier）。
支持双符号/保护位部分积、右栏乘数同步右移与丢失位核对、符号位异或及逐步连带容错。
"""

from __future__ import annotations

from typing import Literal, Optional

from pydantic import BaseModel, Field

from app.verifiers.base import (
    FieldCheckResult,
    FieldStatus,
    VerificationReport,
    add_binary_mod,
    diff_bits,
    normalize_bits,
    parse_pure_fraction,
    parse_signed_fraction,
)


class SignMagMulStepInput(BaseModel):
    """学生单轮原码一位乘抄录数据。"""

    step: int = Field(..., ge=1, description="轮次编号（1~n）")
    multiplier_bit: Optional[str] = Field(default=None, description="本轮乘数末位")
    operation: Optional[str] = Field(default=None, description="操作（+X / +0）")
    sum_after_add: Optional[str] = Field(default=None, description="加后部分积")
    shifted_partial_product: Optional[str] = Field(default=None, description="右移后左栏部分积")
    shifted_multiplier_low: Optional[str] = Field(default=None, description="右移后右栏乘数低位")
    dropped_bit: Optional[str] = Field(default=None, description="右移丢失位")


class SignMagMulRequest(BaseModel):
    """原码一位乘验算请求。"""

    x: str = Field(..., description="被乘数真值，如 '+0.1101'")
    y: str = Field(..., description="乘数真值，如 '+0.1011'")
    guard_bits: Literal[1, 2] = Field(default=2, description="部分积保护位宽（默认双位 00）")
    max_score: float = Field(default=30.0, description="本题满分")
    allow_carry_over_tolerance: bool = Field(default=True, description="是否开启逐步连带容错")
    allow_omit_dropped_bit: bool = Field(default=True, description="是否允许省略手写丢失位")
    steps: list[SignMagMulStepInput] = Field(default_factory=list, description="学生各轮抄录过程")
    final_sign_bit: Optional[str] = Field(default=None, description="符号位异或结果")
    final_product: Optional[str] = Field(default=None, description="最终乘积（真值或原码）")


class SignMagMulStepDiff(BaseModel):
    """单轮原码一位乘验算对比行（直接驱动复核台红框 Diff 渲染）。"""

    step: int
    multiplier_bit: str
    operation: str
    expected_sum: str
    expected_shifted_p: str
    expected_shifted_q: str
    expected_dropped: str
    carry_over_expected_p: Optional[str] = None
    student_shifted_p: str = ""
    student_shifted_q: str = ""
    status: FieldStatus
    mismatch_indices: list[int] = Field(default_factory=list)
    deducted_points: float = 0.0
    note: str = ""


class SignMagMulReport(VerificationReport):
    """原码一位乘完整验算报告。"""

    expected_sign_bit: str
    expected_product: str
    step_diffs: list[SignMagMulStepDiff]
    sign_check: FieldCheckResult
    product_check: FieldCheckResult


def _norm_op(raw: Optional[str]) -> str:
    """规范化学生操作写法为 +X 或 +0。"""
    if not raw:
        return ""
    s = raw.strip().replace(" ", "").upper()
    if s in ("+X", "+|X|", "|X|", "X"):
        return "+X"
    if s in ("+0", "0"):
        return "+0"
    return s


def _norm_product_bits(raw: str) -> tuple[str, str]:
    """解析最终乘积为 (sign_bit, frac_bits)。"""
    s = raw.strip().replace(" ", "")
    if s.startswith(("+", "-")):
        sb, _, frac = parse_signed_fraction(s)
        return str(sb), frac
    if "." in s:
        left, right = s.split(".", 1)
        return normalize_bits(left)[0], normalize_bits(right)
    b = normalize_bits(s)
    return b[0], b[1:]


class SignMagMulVerifier:
    """原码一位乘双栏竖式确定性验算器。"""

    plugin_id = "sign_mag_mul"
    plugin_name = "原码一位乘（双栏部分积 + 乘数丢失位）验算器"

    def verify(self, req: SignMagMulRequest) -> SignMagMulReport:
        """逐轮生成标准精确值，并与学生抄录逐位比对（支持连带容错）。"""
        sx, x_frac = parse_pure_fraction(req.x)
        sy, y_frac = parse_pure_fraction(req.y)
        n = len(y_frac)
        p_width = req.guard_bits + len(x_frac)
        abs_x = ("0" * req.guard_bits) + x_frac
        zero_p = "0" * p_width

        # 1. 标准路径初始状态
        std_p = zero_p
        std_q = y_frac
        # 2. 学生连带追踪状态（用于第 k+1 轮连带推演）
        co_p = zero_p
        co_q = y_frac

        step_map = {item.step: item for item in req.steps}
        step_diffs: list[SignMagMulStepDiff] = []
        independent_errors = 0
        carry_exemptions = 0
        per_step_deduct = 4.0

        for step_idx in range(1, n + 1):
            std_bit = std_q[-1]
            std_op = "+X" if std_bit == "1" else "+0"
            std_add = abs_x if std_bit == "1" else zero_p
            std_sum = add_binary_mod(std_p, std_add, p_width)
            std_drop = std_q[-1]
            std_next_q = std_sum[-1] + std_q[:-1]
            std_next_p = "0" + std_sum[:-1]

            # 连带推演路径：按学生前一轮的真实值执行本轮标准规则
            co_bit = co_q[-1]
            co_add = abs_x if co_bit == "1" else zero_p
            co_sum = add_binary_mod(co_p, co_add, p_width)
            co_next_q = co_sum[-1] + co_q[:-1]
            co_next_p = "0" + co_sum[:-1]

            stu = step_map.get(step_idx)
            if stu is None or not stu.shifted_partial_product:
                independent_errors += 1
                step_diffs.append(
                    SignMagMulStepDiff(
                        step=step_idx,
                        multiplier_bit=std_bit,
                        operation=std_op,
                        expected_sum=std_sum,
                        expected_shifted_p=std_next_p,
                        expected_shifted_q=std_next_q,
                        expected_dropped=std_drop,
                        status=FieldStatus.MISSING,
                        deducted_points=per_step_deduct,
                        note=f"第 {step_idx} 轮作答缺失",
                    )
                )
                std_p, std_q = std_next_p, std_next_q
                co_p, co_q = std_next_p, std_next_q
                continue

            stu_p_norm = normalize_bits(stu.shifted_partial_product)
            stu_q_norm = normalize_bits(stu.shifted_multiplier_low) if stu.shifted_multiplier_low else std_next_q
            diff_std_p = diff_bits(std_next_p, stu_p_norm)
            diff_co_p = diff_bits(co_next_p, stu_p_norm)

            # 加后部分积 / 丢失位核对(仅当学生实际抄写对应字段时参与判定,双路径各比各的标准)
            aux_std_ok = True
            aux_co_ok = True
            if stu.sum_after_add:
                stu_sum = normalize_bits(stu.sum_after_add)
                aux_std_ok = stu_sum == std_sum
                aux_co_ok = stu_sum == co_sum
            if stu.dropped_bit:
                stu_drop = normalize_bits(stu.dropped_bit)
                aux_std_ok = aux_std_ok and stu_drop == std_drop
                aux_co_ok = aux_co_ok and stu_drop == co_q[-1]

            q_matches_std = stu_q_norm == std_next_q
            q_matches_co = stu_q_norm == co_next_q
            op_ok = (not stu.operation) or (_norm_op(stu.operation) == std_op)

            if diff_std_p.is_exact_match and q_matches_std and op_ok and aux_std_ok:
                status = FieldStatus.EXACT_MATCH
                deduct = 0.0
                mismatches: list[int] = []
                note = "本轮加法与右移完全准确"
            elif req.allow_carry_over_tolerance and co_next_p != std_next_p and diff_co_p.is_exact_match and q_matches_co and op_ok and aux_co_ok:
                status = FieldStatus.CARRY_OVER_EXEMPT
                carry_exemptions += 1
                deduct = 0.0
                mismatches = []
                note = f"按前轮错值连带推演一致（{co_next_p} | {co_next_q}），连带免扣"
            else:
                status = FieldStatus.INDEPENDENT_ERROR
                independent_errors += 1
                deduct = per_step_deduct
                mismatches = diff_std_p.mismatch_indices
                if diff_std_p.is_exact_match and q_matches_std and op_ok:
                    note = f"第 {step_idx} 轮加后部分积/丢失位与标准不符（应为 {std_sum} / {std_drop}）"
                else:
                    pos_text = "、".join(f"第{i + 1}位" for i in mismatches) if mismatches else "低位/操作"
                    note = f"第 {step_idx} 轮右移部分积错位（{pos_text}），标准值 {std_next_p}"

            step_diffs.append(
                SignMagMulStepDiff(
                    step=step_idx,
                    multiplier_bit=std_bit,
                    operation=std_op,
                    expected_sum=std_sum,
                    expected_shifted_p=std_next_p,
                    expected_shifted_q=std_next_q,
                    expected_dropped=std_drop,
                    carry_over_expected_p=co_next_p if co_next_p != std_next_p else None,
                    student_shifted_p=stu_p_norm,
                    student_shifted_q=stu_q_norm,
                    status=status,
                    mismatch_indices=mismatches,
                    deducted_points=deduct,
                    note=note,
                )
            )

            std_p, std_q = std_next_p, std_next_q
            # 若学生本轮输出位宽合法，将其作为下一轮连带推演输入
            co_p = stu_p_norm if len(stu_p_norm) == p_width else co_next_p
            co_q = stu_q_norm if len(stu_q_norm) == n else co_next_q

        # 3. 符号位异或核验
        exp_sign = str(sx ^ sy)
        if req.final_sign_bit is None:
            sign_check = FieldCheckResult(
                field_name="final_sign_bit",
                status=FieldStatus.MISSING,
                expected_standard=exp_sign,
                deducted=True,
                message=f"未写符号位异或结果（应为 {exp_sign}）",
            )
            independent_errors += 1
            sign_deduct = 2.0
        elif normalize_bits(req.final_sign_bit) == exp_sign:
            sign_check = FieldCheckResult(
                field_name="final_sign_bit",
                status=FieldStatus.EXACT_MATCH,
                expected_standard=exp_sign,
                actual=exp_sign,
                deducted=False,
                message="符号位异或正确",
            )
            sign_deduct = 0.0
        else:
            sign_check = FieldCheckResult(
                field_name="final_sign_bit",
                status=FieldStatus.INDEPENDENT_ERROR,
                expected_standard=exp_sign,
                actual=req.final_sign_bit,
                deducted=True,
                message=f"符号位错误，应为 {exp_sign}",
            )
            independent_errors += 1
            sign_deduct = 2.0

        # 4. 最终乘积核验
        std_mag = std_p[req.guard_bits :] + std_q
        co_mag = co_p[req.guard_bits :] + co_q
        sign_char = "-" if exp_sign == "1" else "+"
        exp_prod_str = f"{sign_char}0.{std_mag}"
        co_prod_str = f"{sign_char}0.{co_mag}"

        if not req.final_product:
            product_check = FieldCheckResult(
                field_name="final_product",
                status=FieldStatus.MISSING,
                expected_standard=exp_prod_str,
                deducted=True,
                message=f"未给出最终乘积（标准答案 {exp_prod_str}）",
            )
            independent_errors += 1
            prod_deduct = 4.0
        else:
            stu_sb, stu_mag = _norm_product_bits(req.final_product)
            if stu_sb == exp_sign and stu_mag == std_mag:
                product_check = FieldCheckResult(
                    field_name="final_product",
                    status=FieldStatus.EXACT_MATCH,
                    expected_standard=exp_prod_str,
                    actual=req.final_product,
                    deducted=False,
                    message="最终乘积完全准确",
                )
                prod_deduct = 0.0
            elif req.allow_carry_over_tolerance and stu_sb == exp_sign and stu_mag == co_mag and co_mag != std_mag:
                product_check = FieldCheckResult(
                    field_name="final_product",
                    status=FieldStatus.CARRY_OVER_EXEMPT,
                    expected_standard=exp_prod_str,
                    expected_carry_over=co_prod_str,
                    actual=req.final_product,
                    bit_diff=diff_bits(std_mag, stu_mag),
                    deducted=False,
                    message=f"最终结果受前轮偏差连带影响（{req.final_product} vs 标准 {exp_prod_str}），扣减结果偏差分",
                )
                # 对齐原题评分细则：最终值偏差仍扣结果分 4 分（过程连带不重复扣）
                prod_deduct = 4.0
            else:
                product_check = FieldCheckResult(
                    field_name="final_product",
                    status=FieldStatus.INDEPENDENT_ERROR,
                    expected_standard=exp_prod_str,
                    actual=req.final_product,
                    bit_diff=diff_bits(std_mag, stu_mag),
                    deducted=True,
                    message=f"最终乘积错误，标准答案应为 {exp_prod_str}",
                )
                independent_errors += 1
                prod_deduct = 4.0

        total_deduct = sum(d.deducted_points for d in step_diffs) + sign_deduct + prod_deduct
        suggested = max(0.0, round(req.max_score - total_deduct, 1))
        summary = (
            f"原码一位乘验算完成：独立错误 {independent_errors} 处，连带免扣 {carry_exemptions} 轮，"
            f"建议得分 {suggested:g}/{req.max_score:g}。"
        )
        return SignMagMulReport(
            plugin_id=self.plugin_id,
            plugin_name=self.plugin_name,
            passed=(independent_errors == 0 and prod_deduct == 0),
            total_independent_errors=independent_errors,
            total_carry_over_exemptions=carry_exemptions,
            suggested_score=suggested,
            max_score=req.max_score,
            summary=summary,
            expected_sign_bit=exp_sign,
            expected_product=exp_prod_str,
            step_diffs=step_diffs,
            sign_check=sign_check,
            product_check=product_check,
        )
