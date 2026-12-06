"""
408 确定性验算插件 3：原码恢复余数除 & 加减交替除验算器（RestoringDivVerifier）。
核对定点小数原码除法（|X| < |Y|）每轮商位、余数左移及符号位异或。
"""

from __future__ import annotations

from typing import Literal, Optional

from pydantic import BaseModel, Field

from app.verifiers.base import (
    FieldStatus,
    VerificationReport,
    diff_bits,
    int_to_twos,
    normalize_bits,
    parse_pure_fraction,
    parse_signed_fraction,
)


class DivStepInput(BaseModel):
    """学生单轮除法商位与余数抄录。"""

    step: int = Field(..., ge=0, description="步号（0 为初试商，1~n 为各小数位商）")
    quotient_bit: str = Field(..., description="本轮商位（'0' 或 '1'）")
    remainder: Optional[str] = Field(
        default=None,
        description=(
            "本轮余数:真值 rem/2^scale 写成 (scale+1) 位补码位串（含符号位,"
            "scale = max(X 小数位, Y 小数位)）;仅当填写时参与核对"
        ),
    )


class RestoringDivRequest(BaseModel):
    """原码除法验算请求。"""

    x: str = Field(..., description="被除数真值，如 '+0.1011'")
    y: str = Field(..., description="除数真值，如 '+0.1101'")
    mode: Literal["restoring", "non_restoring"] = Field(
        default="non_restoring", description="restoring=恢复余数法，non_restoring=加减交替法"
    )
    max_score: float = Field(default=25.0, description="本题满分")
    steps: list[DivStepInput] = Field(default_factory=list, description="学生各轮抄录")
    final_quotient: Optional[str] = Field(default=None, description="最终商（如 '+0.1101'）")


class DivStepDiff(BaseModel):
    """单轮除法比对结果。"""

    step: int
    expected_q_bit: str
    student_q_bit: str = ""
    expected_remainder: str = ""
    student_remainder: str = ""
    status: FieldStatus
    note: str = ""


class RestoringDivReport(VerificationReport):
    """原码除法完整验算报告。"""

    expected_sign_bit: str
    expected_quotient: str
    step_diffs: list[DivStepDiff]


class RestoringDivVerifier:
    """原码恢复余数除 / 加减交替除确定性验算器。"""

    plugin_id = "restoring_div"
    plugin_name = "原码恢复余数除 / 加减交替除逐位验算器"

    def verify(self, req: RestoringDivRequest) -> RestoringDivReport:
        """精确模拟定点小数原码除法并逐轮核对商位与最终商。"""
        sx, x_frac = parse_pure_fraction(req.x)
        sy, y_frac = parse_pure_fraction(req.y)
        n = len(x_frac)
        # 被除数/除数小数位宽可能不一致:统一左移到 max(a, b) 位公共刻度,
        # 否则整数刻度的 |X|<|Y| 判断与商截断会随位宽差发生偏移(如 x=+0.0001、y=+0.1)。
        scale = max(len(x_frac), len(y_frac))
        abs_x = int(x_frac, 2) << (scale - len(x_frac))
        abs_y = int(y_frac, 2) << (scale - len(y_frac))
        if abs_y == 0:
            raise ValueError("除数不能为 0")
        if abs_x >= abs_y:
            raise ValueError("定点小数原码除法要求 |X| < |Y| 才不溢出")

        # 计算第 0 步初试商 + 1~n 位小数商(余数同步按 (scale+1) 位补码留档,供学生抄录核对)
        rem = abs_x - abs_y  # 第 0 步：|X| - |Y| < 0 -> q0 = 0
        expected_q_bits: list[str] = ["0"]
        expected_rems: list[str] = [int_to_twos(rem, scale + 1)]
        if req.mode == "restoring":
            rem += abs_y  # 恢复余数
            for _ in range(n):
                rem = (rem << 1) - abs_y
                if rem >= 0:
                    expected_q_bits.append("1")
                else:
                    expected_q_bits.append("0")
                    rem += abs_y
                expected_rems.append(int_to_twos(rem, scale + 1))
        else:
            # 加减交替法：余数 < 0 时左移一位 + |Y|；余数 >= 0 时左移一位 - |Y|
            for _ in range(n):
                if rem < 0:
                    rem = (rem << 1) + abs_y
                else:
                    rem = (rem << 1) - abs_y
                expected_q_bits.append("1" if rem >= 0 else "0")
                expected_rems.append(int_to_twos(rem, scale + 1))

        step_map = {s.step: s for s in req.steps}
        step_diffs: list[DivStepDiff] = []
        independent_errors = 0

        for idx, exp_q in enumerate(expected_q_bits):
            exp_r = expected_rems[idx]
            stu = step_map.get(idx)
            if stu is None:
                # 仅在学生提供了部分步骤时对缺失步计错
                if req.steps:
                    independent_errors += 1
                    step_diffs.append(
                        DivStepDiff(
                            step=idx,
                            expected_q_bit=exp_q,
                            expected_remainder=exp_r,
                            status=FieldStatus.MISSING,
                            note=f"第 {idx} 轮商位缺失（应为 {exp_q}）",
                        )
                    )
                continue
            stu_q = normalize_bits(stu.quotient_bit)
            # 余数核对:仅当学生实际抄写本轮余数时参与判定(与原码乘丢失位同模式)
            rem_ok = True
            stu_r = ""
            if stu.remainder:
                stu_r = normalize_bits(stu.remainder)
                rem_ok = stu_r == exp_r
            if stu_q == exp_q and rem_ok:
                step_diffs.append(
                    DivStepDiff(
                        step=idx,
                        expected_q_bit=exp_q,
                        student_q_bit=stu_q,
                        expected_remainder=exp_r,
                        student_remainder=stu_r,
                        status=FieldStatus.EXACT_MATCH,
                        note="商位正确" if not stu.remainder else "商位与余数均正确",
                    )
                )
            else:
                independent_errors += 1
                if stu_q == exp_q:
                    note = f"第 {idx} 轮余数错（应为 {exp_r}，实填 {stu_r}）"
                else:
                    note = f"第 {idx} 轮商位错（应为 {exp_q}，实填 {stu_q}）"
                step_diffs.append(
                    DivStepDiff(
                        step=idx,
                        expected_q_bit=exp_q,
                        student_q_bit=stu_q,
                        expected_remainder=exp_r,
                        student_remainder=stu_r,
                        status=FieldStatus.INDEPENDENT_ERROR,
                        note=note,
                    )
                )

        exp_sign = str(sx ^ sy)
        sign_char = "-" if exp_sign == "1" else "+"
        frac_q = "".join(expected_q_bits[1:])
        exp_quot = f"{sign_char}0.{frac_q}"

        if req.final_quotient:
            s_clean = req.final_quotient.strip()
            if s_clean.startswith(("+", "-")):
                fs, _, ff = parse_signed_fraction(s_clean)
                ok = str(fs) == exp_sign and diff_bits(frac_q, ff).is_exact_match
            else:
                ok = diff_bits(exp_sign + frac_q, s_clean).is_exact_match
            if not ok:
                independent_errors += 1

        suggested = max(0.0, round(req.max_score - independent_errors * 4.0, 1))
        return RestoringDivReport(
            plugin_id=self.plugin_id,
            plugin_name=self.plugin_name,
            passed=independent_errors == 0,
            total_independent_errors=independent_errors,
            total_carry_over_exemptions=0,
            suggested_score=suggested,
            max_score=req.max_score,
            summary=f"原码除法验算完成：标准商 {exp_quot}，独立错误 {independent_errors} 处。",
            expected_sign_bit=exp_sign,
            expected_quotient=exp_quot,
            step_diffs=step_diffs,
        )
