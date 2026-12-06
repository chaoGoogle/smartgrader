"""
408 确定性验算插件 2：补码一位乘（Booth 算法）逐位验算器（BoothMulVerifier）。
严格遵循 408 规范：双符号位（00/11）、附加位 y_{n+1}、判断 y_{n+1}-y_n 决定 +[X]补 / -[X]补 / +0、
算术右移高位补符号位，共 n+1 步且最后一步仅做加法不移位；支持逐步连带容错。
"""

from __future__ import annotations

from typing import Optional

from pydantic import BaseModel, Field

from app.verifiers.base import (
    FieldStatus,
    VerificationReport,
    add_binary_mod,
    diff_bits,
    int_to_twos,
    normalize_bits,
    parse_pure_fraction,
)


class BoothStepInput(BaseModel):
    """学生单步 Booth 算法抄录。"""

    step: int = Field(..., ge=1, description="步号（1 ~ n+1）")
    after_step_p: str = Field(..., description="本步最终左栏部分积（前 n 步为算术右移后，末步为加后不移位）")
    after_step_q: Optional[str] = Field(default=None, description="本步最终右栏低位")


class BoothMulRequest(BaseModel):
    """补码一位乘 Booth 算法验算请求。"""

    x: str = Field(..., description="被乘数真值，如 '-0.1101'")
    y: str = Field(..., description="乘数真值，如 '+0.1011'")
    max_score: float = Field(default=30.0, description="本题满分")
    allow_carry_over_tolerance: bool = Field(default=True, description="是否开启逐步连带容错")
    steps: list[BoothStepInput] = Field(default_factory=list, description="学生各步抄录")


class BoothStepDiff(BaseModel):
    """Booth 算法单步比对结果。"""

    step: int
    judge_pair: str
    operation: str
    is_final_step: bool
    expected_p: str
    expected_q: str
    student_p: str = ""
    student_q: str = ""
    status: FieldStatus
    mismatch_indices: list[int] = Field(default_factory=list)
    note: str = ""


class BoothMulReport(VerificationReport):
    """Booth 算法完整验算报告。"""

    x_twos: str
    neg_x_twos: str
    y_twos: str
    expected_product_twos: str
    step_diffs: list[BoothStepDiff]


class BoothMulVerifier:
    """补码一位乘（Booth 算法）确定性验算器。"""

    plugin_id = "booth_mul"
    plugin_name = "补码一位乘（Booth 算法）逐位验算器"

    def verify(self, req: BoothMulRequest) -> BoothMulReport:
        """精确推演 Booth 算法全过程（n 步移位 + 第 n+1 步不移位）并逐位比对。"""
        sx, x_frac = parse_pure_fraction(req.x)
        sy, y_frac = parse_pure_fraction(req.y)
        n = len(y_frac)
        p_width = len(x_frac) + 2  # 双符号位 + 尾数位

        x_int = int(x_frac, 2) * (-1 if sx else 1)
        y_int = int(y_frac, 2) * (-1 if sy else 1)

        x_twos = int_to_twos(x_int, p_width)
        neg_x_twos = int_to_twos(-x_int, p_width)
        y_twos = int_to_twos(y_int, n + 1)  # 乘数采用单符号位补码
        zero_p = "0" * p_width

        std_p = zero_p
        std_q = y_twos
        std_y_extra = "0"

        co_p = zero_p
        co_q = y_twos
        co_y_extra = "0"

        step_map = {s.step: s for s in req.steps}
        step_diffs: list[BoothStepDiff] = []
        independent_errors = 0
        carry_exemptions = 0
        total_steps = n + 1

        for step_idx in range(1, total_steps + 1):
            is_final = step_idx == total_steps
            pair = std_q[-1] + std_y_extra
            if pair == "01":
                op, addend = "+[X]补", x_twos
            elif pair == "10":
                op, addend = "-[X]补", neg_x_twos
            else:
                op, addend = "+0", zero_p

            std_sum = add_binary_mod(std_p, addend, p_width)
            if is_final:
                std_next_p, std_next_q, std_next_extra = std_sum, std_q, std_y_extra
            else:
                # 算术右移：最高位补双符号位首比特
                std_next_extra = std_q[-1]
                std_next_q = std_sum[-1] + std_q[:-1]
                std_next_p = std_sum[0] + std_sum[:-1]

            # 连带推演路径
            co_pair = co_q[-1] + co_y_extra
            co_addend = x_twos if co_pair == "01" else (neg_x_twos if co_pair == "10" else zero_p)
            co_sum = add_binary_mod(co_p, co_addend, p_width)
            if is_final:
                co_next_p, co_next_q, co_next_extra = co_sum, co_q, co_y_extra
            else:
                co_next_extra = co_q[-1]
                co_next_q = co_sum[-1] + co_q[:-1]
                co_next_p = co_sum[0] + co_sum[:-1]

            stu = step_map.get(step_idx)
            if stu is None:
                independent_errors += 1
                step_diffs.append(
                    BoothStepDiff(
                        step=step_idx,
                        judge_pair=pair,
                        operation=op,
                        is_final_step=is_final,
                        expected_p=std_next_p,
                        expected_q=std_next_q,
                        status=FieldStatus.MISSING,
                        note=f"第 {step_idx} 步缺失",
                    )
                )
            else:
                stu_p = normalize_bits(stu.after_step_p)
                diff_std = diff_bits(std_next_p, stu_p)
                diff_co = diff_bits(co_next_p, stu_p)
                # 右栏低位(after_step_q)接入逐轮核对:仅当学生抄写时参与判定,
                # 标准路径比 std、连带路径比 co(与原码乘丢失位同模式)
                stu_q_raw = normalize_bits(stu.after_step_q) if stu.after_step_q else None
                q_std_ok = stu_q_raw is None or stu_q_raw == std_next_q
                q_co_ok = stu_q_raw is None or stu_q_raw == co_next_q
                if diff_std.is_exact_match and q_std_ok:
                    status = FieldStatus.EXACT_MATCH
                    mismatches: list[int] = []
                    note = "末步不移位精确匹配" if is_final else "算术右移精确匹配"
                elif req.allow_carry_over_tolerance and co_next_p != std_next_p and diff_co.is_exact_match and q_co_ok:
                    status = FieldStatus.CARRY_OVER_EXEMPT
                    carry_exemptions += 1
                    mismatches = []
                    note = "按前步错值顺延推演正确，连带免扣"
                else:
                    status = FieldStatus.INDEPENDENT_ERROR
                    independent_errors += 1
                    mismatches = diff_std.mismatch_indices
                    if diff_std.is_exact_match and not q_std_ok:
                        note = f"第 {step_idx} 步右栏低位与标准不符（期望 {std_next_q}，实填 {stu_q_raw}）"
                    else:
                        note = f"第 {step_idx} 步错位（期望 {std_next_p}，实填 {stu_p}）"

                step_diffs.append(
                    BoothStepDiff(
                        step=step_idx,
                        judge_pair=pair,
                        operation=op,
                        is_final_step=is_final,
                        expected_p=std_next_p,
                        expected_q=std_next_q,
                        student_p=stu_p,
                        student_q=stu_q_raw or "",
                        status=status,
                        mismatch_indices=mismatches,
                        note=note,
                    )
                )
                co_p = stu_p if len(stu_p) == p_width else co_next_p
                # 连带乘数栏同样要求 n+1 位宽,非法位宽退回标准连带路径(与原码乘一致)
                co_q = stu_q_raw if stu_q_raw is not None and len(stu_q_raw) == n + 1 else co_next_q
                co_y_extra = co_next_extra

            std_p, std_q, std_y_extra = std_next_p, std_next_q, std_next_extra

        # 2n 位补码乘积：单符号位 + (std_p 尾数) + (std_q 高 n 位)
        prod_bits = std_p[1:] + std_q[:n]
        expected_prod = f"{prod_bits[0]}.{prod_bits[1:]}"
        suggested = max(0.0, round(req.max_score - independent_errors * 5.0, 1))
        return BoothMulReport(
            plugin_id=self.plugin_id,
            plugin_name=self.plugin_name,
            passed=independent_errors == 0,
            total_independent_errors=independent_errors,
            total_carry_over_exemptions=carry_exemptions,
            suggested_score=suggested,
            max_score=req.max_score,
            summary=f"Booth 补码一位乘验算完成：独立错误 {independent_errors} 处，连带免扣 {carry_exemptions} 步。",
            x_twos=x_twos,
            neg_x_twos=neg_x_twos,
            y_twos=y_twos,
            expected_product_twos=expected_prod,
            step_diffs=step_diffs,
        )
