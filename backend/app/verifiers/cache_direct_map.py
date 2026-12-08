"""
408 确定性验算插件 4：Cache 直接映射三格地址结构与总容量验算器（CacheDirectMapVerifier）。
完整对应教材原 18 题：
- 主存地址 32 位，按字节编址，块大小 4×32 位 = 16B，Cache 数据容量 4K 字，回写法；
- 三格结构框：主存字块标记 18 位 | Cache 字块标记 10 位 | 字块内地址 4 位；
- 每行标记项 = 18(Tag) + 1(有效位) + 1(回写脏位) = 20 位；总容量 = 128K + 20K = 148K 位（18.5KB）；
- 支持「三格结构框是否独立计分」开关、英文 Tag/Index/Offset 等价、以及「漏加回写脏位（19位/行→147K位）」连带容错；
- 可选 student_address 字段:主存地址越界核对与 Tag/行索引/块内偏移真值分解（未提供不扣分）。
"""

from __future__ import annotations

from typing import Optional

from pydantic import BaseModel, Field

from app.verifiers.base import (
    FieldCheckResult,
    FieldStatus,
    VerificationReport,
    format_capacity_label,
    parse_capacity_to_bits,
)


class CacheBoxItem(BaseModel):
    """三格地址结构框单个格子标注。"""

    label: str = Field(..., description="格子名称（支持中文或英文 Tag/Index/Offset）")
    bits: int = Field(..., ge=1, description="标注位宽")


class CacheDirectMapRequest(BaseModel):
    """Cache 直接映射验算请求。"""

    main_mem_addr_bits: int = Field(default=32, description="主存地址总位宽")
    word_size_bits: int = Field(default=32, description="机器字长（位）")
    words_per_block: int = Field(default=4, description="每块字数")
    cache_data_words: int = Field(default=4096, description="Cache 可存放数据字数（如 4K 字 = 4096）")
    write_back: bool = Field(default=True, description="是否采用回写法（含 1 位脏位）")
    has_replacement_bits: bool = Field(default=False, description="是否含替换算法位（直接映射为 False）")
    diagram_as_scoring_point: bool = Field(default=True, description="三格结构框是否设为独立采分点")
    max_score: float = Field(default=25.0, description="本题满分")

    # 学生作答提取字段
    student_boxes: list[CacheBoxItem] = Field(default_factory=list, description="视觉层提取的三格结构框")
    student_tag_bits: Optional[int] = Field(default=None, description="学生推导的标记位数")
    student_index_bits: Optional[int] = Field(default=None, description="学生推导的 Cache 行号位数")
    student_offset_bits: Optional[int] = Field(default=None, description="学生推导的块内地址位数")
    student_tag_entry_bits: Optional[int] = Field(default=None, description="学生计算的每行标记项位宽")
    student_total_capacity: Optional[str | int] = Field(default=None, description="学生计算的总容量（如 '148K位' 或 '18.5KB'）")
    student_address: Optional[int] = Field(
        default=None,
        description="学生抄录/推导的主存地址（可选,经 verifier_params_json 或 API 载荷传入）:越界与分解一致性核对",
    )


class CacheDirectMapReport(VerificationReport):
    """Cache 直接映射验算完整报告。"""

    expected_tag_bits: int
    expected_index_bits: int
    expected_offset_bits: int
    expected_tag_entry_bits: int
    expected_total_bits: int
    expected_total_kbits_label: str
    checks: list[FieldCheckResult]


def _classify_box_role(label: str) -> str:
    """将中英文格子名称统一归一化为 tag / index / offset。"""
    s = label.strip().lower()
    if any(k in s for k in ("主存", "tag", "标记位")) and "cache" not in s:
        return "tag"
    if any(k in s for k in ("cache", "行号", "index", "组号")):
        return "index"
    if any(k in s for k in ("块内", "字块内", "offset", "偏移")):
        return "offset"
    return "unknown"


class CacheDirectMapVerifier:
    """Cache 直接映射三格地址结构与总容量确定性验算器。"""

    plugin_id = "cache_direct_map"
    plugin_name = "Cache 地址结构与总容量位宽验算器"

    def verify(self, req: CacheDirectMapRequest) -> CacheDirectMapReport:
        """精确推导三位宽、每行标记项位宽及总容量，支持图框融合与漏加脏位连带容错。"""
        if req.words_per_block <= 0 or req.word_size_bits <= 0 or req.cache_data_words <= 0:
            raise ValueError("Cache 块大小、字长与总字数必须为正整数")
        if (req.words_per_block * req.word_size_bits) % 8 != 0 or req.cache_data_words % req.words_per_block != 0:
            raise ValueError("Cache 参数无法整除换算为字节与行数")
        block_bytes = (req.words_per_block * req.word_size_bits) // 8
        cache_lines = req.cache_data_words // req.words_per_block
        if block_bytes <= 0 or (block_bytes & (block_bytes - 1)) != 0:
            raise ValueError(f"块大小 {block_bytes}B 必须为 2 的正整数次幂")
        if cache_lines <= 0 or (cache_lines & (cache_lines - 1)) != 0:
            raise ValueError(f"Cache 行数 {cache_lines} 必须为 2 的正整数次幂")
        exp_offset = block_bytes.bit_length() - 1
        exp_index = cache_lines.bit_length() - 1
        exp_tag = req.main_mem_addr_bits - exp_index - exp_offset
        if exp_tag < 0:
            raise ValueError(f"主存地址位宽({req.main_mem_addr_bits})小于 Cache 索引与块内偏移之和({exp_index + exp_offset})")

        # 每行标记项 = Tag + 有效位(1) + 脏位(回写法1) + 替换位(0)
        dirty_bits = 1 if req.write_back else 0
        exp_entry_bits = exp_tag + 1 + dirty_bits
        data_bits = req.cache_data_words * req.word_size_bits
        tag_array_bits = cache_lines * exp_entry_bits
        exp_total_bits = data_bits + tag_array_bits

        # 1. 图框与文字融合读取（防止学生仅把位数写在图框里而省略文字被误扣）
        box_map: dict[str, int] = {}
        box_roles: list[str] = []
        for box in req.student_boxes:
            role = _classify_box_role(box.label)
            box_roles.append(role)
            if role != "unknown":
                box_map[role] = box.bits

        eff_tag = req.student_tag_bits if req.student_tag_bits is not None else box_map.get("tag")
        eff_index = req.student_index_bits if req.student_index_bits is not None else box_map.get("index")
        eff_offset = req.student_offset_bits if req.student_offset_bits is not None else box_map.get("offset")

        checks: list[FieldCheckResult] = []
        independent_errors = 0
        carry_exemptions = 0
        deduction = 0.0

        # 采分点 1：三格地址结构框（受开关控制）
        if req.diagram_as_scoring_point:
            box_order_ok = box_roles == ["tag", "index", "offset"]
            box_vals_ok = (
                box_map.get("tag") == exp_tag
                and box_map.get("index") == exp_index
                and box_map.get("offset") == exp_offset
            )
            if box_order_ok and box_vals_ok:
                checks.append(
                    FieldCheckResult(
                        field_name="three_box_diagram",
                        status=FieldStatus.EXACT_MATCH,
                        expected_standard=f"{exp_tag}|{exp_index}|{exp_offset}",
                        actual=f"{box_map.get('tag')}|{box_map.get('index')}|{box_map.get('offset')}",
                        deducted=False,
                        message="三格地址结构框顺序与位宽标注完全正确",
                    )
                )
            else:
                independent_errors += 1
                deduction += 5.0
                checks.append(
                    FieldCheckResult(
                        field_name="three_box_diagram",
                        status=FieldStatus.INDEPENDENT_ERROR,
                        expected_standard=f"Tag({exp_tag})|Index({exp_index})|Offset({exp_offset})",
                        actual=str([(b.label, b.bits) for b in req.student_boxes]),
                        deducted=True,
                        message="三格地址结构框缺失、顺序错误或框内位数有误",
                    )
                )

        # 采分点 2：三位宽推导（融合图框读数）
        if (eff_tag, eff_index, eff_offset) == (exp_tag, exp_index, exp_offset):
            checks.append(
                FieldCheckResult(
                    field_name="address_bit_widths",
                    status=FieldStatus.EXACT_MATCH,
                    expected_standard=f"Tag={exp_tag}, Index={exp_index}, Offset={exp_offset}",
                    actual=f"Tag={eff_tag}, Index={eff_index}, Offset={eff_offset}",
                    deducted=False,
                    message="地址三位宽推导准确",
                )
            )
        else:
            independent_errors += 1
            deduction += 8.0
            checks.append(
                FieldCheckResult(
                    field_name="address_bit_widths",
                    status=FieldStatus.INDEPENDENT_ERROR,
                    expected_standard=f"Tag={exp_tag}, Index={exp_index}, Offset={exp_offset}",
                    actual=f"Tag={eff_tag}, Index={eff_index}, Offset={eff_offset}",
                    deducted=True,
                    message="地址位宽推导存在错误",
                )
            )

        # 采分点 3：每行标记项位宽（含回写脏位检查）
        missed_dirty_bit = False
        # 负/零位宽视同未给出:防止负值经 `or` 漏进连带容量推演,
        # 也防止误报「位宽错误」而应为 MISSING
        stu_entry_bits = req.student_tag_entry_bits
        if stu_entry_bits is not None and stu_entry_bits <= 0:
            stu_entry_bits = None
        if stu_entry_bits is None:
            independent_errors += 1
            deduction += 6.0
            checks.append(
                FieldCheckResult(
                    field_name="tag_entry_bits",
                    status=FieldStatus.MISSING,
                    expected_standard=str(exp_entry_bits),
                    deducted=True,
                    message=f"未给出每行标记项位宽（应为 {exp_entry_bits} 位/行）",
                )
            )
        elif stu_entry_bits == exp_entry_bits:
            checks.append(
                FieldCheckResult(
                    field_name="tag_entry_bits",
                    status=FieldStatus.EXACT_MATCH,
                    expected_standard=str(exp_entry_bits),
                    actual=str(stu_entry_bits),
                    deducted=False,
                    message=f"每行标记项 {exp_entry_bits} 位（含有效位与回写脏位）正确",
                )
            )
        elif req.write_back and stu_entry_bits == exp_entry_bits - 1:
            missed_dirty_bit = True
            independent_errors += 1
            deduction += 4.0
            checks.append(
                FieldCheckResult(
                    field_name="tag_entry_bits",
                    status=FieldStatus.INDEPENDENT_ERROR,
                    expected_standard=str(exp_entry_bits),
                    actual=str(stu_entry_bits),
                    deducted=True,
                    message=f"漏加回写脏位（实算 {stu_entry_bits} 位/行，应为 {exp_entry_bits} 位/行）",
                )
            )
        else:
            independent_errors += 1
            deduction += 6.0
            checks.append(
                FieldCheckResult(
                    field_name="tag_entry_bits",
                    status=FieldStatus.INDEPENDENT_ERROR,
                    expected_standard=str(exp_entry_bits),
                    actual=str(stu_entry_bits),
                    deducted=True,
                    message=f"每行标记项位宽错误（应为 {exp_entry_bits} 位/行）",
                )
            )

        # 采分点 4：总容量核算（支持 148K位 / 18.5KB 等价与漏加脏位 147K位 连带容错）
        exp_kbits_label = format_capacity_label(exp_total_bits)
        carry_total_bits = data_bits + cache_lines * (stu_entry_bits or exp_entry_bits)

        if req.student_total_capacity is None:
            independent_errors += 1
            deduction += 6.0
            checks.append(
                FieldCheckResult(
                    field_name="total_capacity",
                    status=FieldStatus.MISSING,
                    expected_standard=exp_kbits_label,
                    deducted=True,
                    message=f"未给出总容量（标准答案 {exp_kbits_label}）",
                )
            )
        else:
            try:
                stu_bits: int | None = parse_capacity_to_bits(req.student_total_capacity, word_size_bits=req.word_size_bits)
            except ValueError:
                stu_bits = None
            if stu_bits is None:
                independent_errors += 1
                deduction += 6.0
                checks.append(
                    FieldCheckResult(
                        field_name="total_capacity",
                        status=FieldStatus.INDEPENDENT_ERROR,
                        expected_standard=exp_kbits_label,
                        actual=str(req.student_total_capacity),
                        deducted=True,
                        message=f"学生总容量表达式 '{req.student_total_capacity}' 无法自动解析，请教师目视核对（标准答案 {exp_kbits_label}）",
                    )
                )
            elif stu_bits == exp_total_bits:
                checks.append(
                    FieldCheckResult(
                        field_name="total_capacity",
                        status=FieldStatus.EXACT_MATCH,
                        expected_standard=exp_kbits_label,
                        actual=str(req.student_total_capacity),
                        deducted=False,
                        message=f"总容量核算正确（等价 {exp_kbits_label}）",
                    )
                )
            elif missed_dirty_bit and stu_bits == carry_total_bits:
                carry_exemptions += 1
                deduction += 2.0  # 保留 4 分连带步骤分，不重复全扣 6 分
                carry_label = format_capacity_label(carry_total_bits)
                checks.append(
                    FieldCheckResult(
                        field_name="total_capacity",
                        status=FieldStatus.CARRY_OVER_EXEMPT,
                        expected_standard=exp_kbits_label,
                        expected_carry_over=carry_label,
                        actual=str(req.student_total_capacity),
                        deducted=False,
                        message=f"受漏加脏位连带影响算得 {carry_label}，总容量公式正确，触发连带容错保留步骤分",
                    )
                )
            else:
                independent_errors += 1
                deduction += 6.0
                checks.append(
                    FieldCheckResult(
                        field_name="total_capacity",
                        status=FieldStatus.INDEPENDENT_ERROR,
                        expected_standard=exp_kbits_label,
                        actual=str(req.student_total_capacity),
                        deducted=True,
                        message=f"总容量错误（应为 {exp_kbits_label}）",
                    )
                )

        # 采分点 5：主存地址分解与越界核对（可选字段,未提供不扣分）
        if req.student_address is not None:
            addr = req.student_address
            upper = 1 << req.main_mem_addr_bits
            if addr < 0 or addr >= upper:
                independent_errors += 1
                deduction += 4.0
                checks.append(
                    FieldCheckResult(
                        field_name="address_decomposition",
                        status=FieldStatus.INDEPENDENT_ERROR,
                        expected_standard=f"0 ~ {upper - 1}",
                        actual=str(addr),
                        deducted=True,
                        message=f"主存地址 {addr} 越界（{req.main_mem_addr_bits} 位地址应落在 0 ~ {upper - 1}）",
                    )
                )
            else:
                # 真值分解:块内偏移 = addr & (块字节-1);行索引 = (addr >> 偏移位) & (行数-1);
                # 标记 = addr >> (偏移位 + 索引位),越界时 tag 溢出 exp_tag 位,故先做范围核对
                off_val = addr & (block_bytes - 1)
                idx_val = (addr >> exp_offset) & (cache_lines - 1)
                tag_val = addr >> (exp_offset + exp_index)
                checks.append(
                    FieldCheckResult(
                        field_name="address_decomposition",
                        status=FieldStatus.EXACT_MATCH,
                        expected_standard=f"Tag={tag_val}, Index={idx_val}, Offset={off_val}",
                        actual=f"Tag={tag_val}, Index={idx_val}, Offset={off_val}",
                        deducted=False,
                        message=f"地址 {addr} 分解：Tag={tag_val}、行索引={idx_val}、块内偏移={off_val}",
                    )
                )

        suggested = max(0.0, round(req.max_score - deduction, 1))
        return CacheDirectMapReport(
            plugin_id=self.plugin_id,
            plugin_name=self.plugin_name,
            passed=independent_errors == 0,
            total_independent_errors=independent_errors,
            total_carry_over_exemptions=carry_exemptions,
            suggested_score=suggested,
            max_score=req.max_score,
            summary=f"Cache 直接映射验算完成：标准位宽 {exp_tag}|{exp_index}|{exp_offset}，总容量 {exp_kbits_label}，建议得分 {suggested:g}/{req.max_score:g}。",
            expected_tag_bits=exp_tag,
            expected_index_bits=exp_index,
            expected_offset_bits=exp_offset,
            expected_tag_entry_bits=exp_entry_bits,
            expected_total_bits=exp_total_bits,
            expected_total_kbits_label=exp_kbits_label,
            checks=checks,
        )
