import type { ChecklistItemDraft } from '../api/client';

/** 计算机组成原理（408）常见题型模板定义：用于「题目与标准」页一键填充配置与采分清单。 */
export interface COQuestionTemplate {
  id: string;
  name: string;
  shortLabel: string;
  title: string;
  capability_tier: 'L1_TEXT' | 'L1_DIAGRAM_CALC' | 'L2_BINARY_VERTICAL' | 'L3_CIRCUIT_DRAWING';
  max_score: number;
  diagram_as_scoring_point: boolean;
  verifier_plugin: string | null;
  verifier_params_json: Record<string, unknown>;
  rubric_flags_json?: Record<string, unknown>;
  custom_prompt: string;
  standard_answer: string;
  checklist_items_json: ChecklistItemDraft[];
}

/** 14 类《计算机组成原理》（408）细分题型标识（严格对齐后端第 40 轮 COQuestionType）。 */
export type COQuestionType =
  | 'binary_vertical'
  | 'ieee754_float'
  | 'cache_direct_map'
  | 'cache_set_assoc'
  | 'memory_expansion'
  | 'virtual_memory'
  | 'pipeline_hazard'
  | 'hamming_ecc'
  | 'isa_addressing'
  | 'datapath_control'
  | 'io_dma_interrupt'
  | 'concept_compare'
  | 'circuit_timing'
  | 'general';

/** 计组细分题型的展示元数据（中文名、分析模式说明与颜色标签）。 */
export interface COTypeMeta {
  value: COQuestionType;
  label: string;
  analysisModeDesc: string;
  color: string;
}

export interface AnalysisStrategyMeta {
  badge: string;
  strategyLabel: string;
  verifierLabel: string;
  color: string;
}

export interface CachePreviewResult {
  ok: boolean;
  error?: string;
  tagBits: number;
  indexBits: number;
  offsetBits: number;
  tagEntryBits: number;
  totalKbitsLabel: string;
}

/** 计算机组成原理 8 类高频题型模板（Cache 默认每块 4 字）。 */
export const CO_QUESTION_TEMPLATES: COQuestionTemplate[] = [
  {
    id: 'cisc_risc_compare',
    name: 'CISC/RISC 概念对比',
    shortLabel: 'CISC/RISC 对比',
    title: '简述 CISC 与 RISC 指令系统的核心设计差异',
    capability_tier: 'L1_TEXT',
    max_score: 10,
    diagram_as_scoring_point: false,
    verifier_plugin: null,
    verifier_params_json: {},
    custom_prompt: '重点核查指令长度、寻址方式、访存方式（Load/Store）、控制器实现及流水线友好性五个维度。',
    standard_answer:
      '1. 指令集与格式：RISC 指令精简且定长，CISC 指令复杂且变长。\n2. 访存方式：RISC 采用 Load/Store 结构，仅访存指令可访问主存；CISC 运算指令可直接访存。\n3. 控制器与寄存器：RISC 以硬布线控制为主、通用寄存器多，更易流水线化；CISC 多采用微程序控制。',
    checklist_items_json: [
      { id: 'cisc_1', label: '指令长度与寻址方式', desc: '说明定长/变长与寻址复杂度差异', points: 3, mode: 'l1_semantic' },
      { id: 'cisc_2', label: 'Load/Store 访存特征', desc: '指出 RISC 仅 Load/Store 访存', points: 3, mode: 'l1_semantic' },
      { id: 'cisc_3', label: '控制器与流水线适配', desc: '对比硬布线/微程序控制及流水线效率', points: 4, mode: 'l1_semantic' },
    ],
  },
  {
    id: 'cache_direct_map',
    name: 'Cache 直接映射',
    shortLabel: 'Cache 直接映射',
    title: 'Cache 直接映射主存地址划分与总容量计算',
    capability_tier: 'L1_DIAGRAM_CALC',
    max_score: 20,
    diagram_as_scoring_point: true,
    verifier_plugin: 'cache_direct_map',
    verifier_params_json: {
      main_mem_addr_bits: 32,
      words_per_block: 4,
      word_size_bits: 32,
      cache_data_words: 4096,
      write_back: true,
    },
    custom_prompt: '核查三段式地址结构（Tag / Index / Offset）、有效位与脏位，以及数据区 + 标记阵列总容量。',
    standard_answer:
      '块大小 = 4×4B = 16B，块内偏移 4 位；Cache 行数 = 4096/4 = 1024 行，行号 10 位；主存标记 Tag = 32 - 10 - 4 = 18 位；写回策略每行标记项 = 18 + 1(有效位) + 1(脏位) = 20 位；总容量 = 4096×32 + 1024×20 = 151552 bit = 148 Kbits。',
    checklist_items_json: [
      { id: 'cache_1', label: '块内偏移与行号位数', desc: '正确计算 Offset=4 位、Index=10 位', points: 6, mode: 'code_verify' },
      { id: 'cache_2', label: 'Tag 标记位数与三段式框图', desc: '正确给出 Tag=18 位并标明地址分段', points: 6, mode: 'code_verify' },
      { id: 'cache_3', label: '有效位/脏位与总容量计算', desc: '计入有效位与脏位，算出总容量 148 Kbits', points: 8, mode: 'code_verify' },
    ],
  },
  {
    id: 'ieee754_float',
    name: 'IEEE 754 浮点转换',
    shortLabel: 'IEEE 754 浮点',
    title: 'IEEE 754 单精度浮点数二进制与十六进制转换',
    capability_tier: 'L1_DIAGRAM_CALC',
    max_score: 15,
    diagram_as_scoring_point: false,
    verifier_plugin: 'ieee754_float',
    verifier_params_json: {
      precision: 'single',
      input_value: '-12.625',
    },
    custom_prompt: '依次核查数符 S、规格化二进制表示、移码阶码 E（偏置 127）、23 位尾数 M 及 8 位十六进制机器码。',
    standard_answer:
      '-12.625 = -(1100.101)2 = -1.100101 × 2^3；S=1，E=3+127=130=10000010，M=10010100000000000000000，十六进制为 0xC14A0000。',
    checklist_items_json: [
      { id: 'ieee_1', label: '符号位与二进制规格化', desc: '正确写出符号位 S 及规格化形式', points: 4, mode: 'code_verify' },
      { id: 'ieee_2', label: '移码阶码 E 计算', desc: '正确加上偏置常数 127 并转为 8 位二进制', points: 5, mode: 'code_verify' },
      { id: 'ieee_3', label: '尾数 M 与十六进制机器码', desc: '隐含最高位 1，给出正确 32 位十六进制结果', points: 6, mode: 'code_verify' },
    ],
  },
  {
    id: 'pipeline_perf',
    name: '流水线性能/CPI',
    shortLabel: '流水线性能/CPI',
    title: '五段指令流水线执行周期、CPI 与加速比计算',
    capability_tier: 'L1_DIAGRAM_CALC',
    max_score: 15,
    diagram_as_scoring_point: false,
    verifier_plugin: 'pipeline_perf',
    verifier_params_json: {
      stages: 5,
      instruction_count: 100,
      stall_cycles: 10,
    },
    custom_prompt: '核查流水线总时钟周期公式 (k + n - 1 + 停顿周期)、实际 CPI、加速比及吞吐率。',
    standard_answer:
      '总周期 = 5 + 100 - 1 + 10 = 114；CPI = 114 / 100 = 1.14；相对非流水线（500 周期）加速比 = 500 / 114 ≈ 4.39。',
    checklist_items_json: [
      { id: 'pipe_1', label: '总执行周期计算', desc: '正确计入装入周期与停顿周期', points: 5, mode: 'code_verify' },
      { id: 'pipe_2', label: '实际 CPI 计算', desc: '正确由总周期除以指令条数求得 CPI', points: 5, mode: 'code_verify' },
      { id: 'pipe_3', label: '加速比与吞吐率', desc: '正确计算相对串行执行的加速比', points: 5, mode: 'code_verify' },
    ],
  },
  {
    id: 'sign_mag_mul',
    name: '原码一位乘',
    shortLabel: '原码一位乘',
    title: '定点小数原码一位乘法竖式计算',
    capability_tier: 'L2_BINARY_VERTICAL',
    max_score: 20,
    diagram_as_scoring_point: true,
    verifier_plugin: 'sign_mag_mul',
    verifier_params_json: {
      x: '-0.1101',
      y: '0.1011',
      guard_bits: 2,
    },
    custom_prompt: '按原码一位乘逐轮核查部分积与逻辑右移，首错扣分且后续连带错误免扣，最后核查符号位异或结果。',
    standard_answer:
      '符号位 Sf = 1 ⊕ 0 = 1；数值位 |X|=0.1101, |Y|=0.1011，经 4 轮加/移位得 |X×Y|=0.10001111，最终 [X×Y]原 = 1.10001111。',
    checklist_items_json: [
      { id: 'sm_1', label: '符号位独立异或', desc: '正确计算 Sf = Xf ⊕ Yf', points: 4, mode: 'code_verify' },
      { id: 'sm_2', label: '逐轮部分积与右移步骤', desc: '4 轮判断乘数末位并完成加法与逻辑右移', points: 12, mode: 'code_verify' },
      { id: 'sm_3', label: '最终乘积原码还原', desc: '合并符号位与 8 位数值尾数', points: 4, mode: 'code_verify' },
    ],
  },
  {
    id: 'booth_mul',
    name: 'Booth 补码乘',
    shortLabel: 'Booth 补码乘',
    title: '定点小数补码一位乘法（Booth 算法）竖式计算',
    capability_tier: 'L2_BINARY_VERTICAL',
    max_score: 20,
    diagram_as_scoring_point: true,
    verifier_plugin: 'booth_mul',
    verifier_params_json: {
      x: '-0.1101',
      y: '0.1011',
    },
    custom_prompt: '核查双符号位 [X]补、[-X]补 与单符号位 [Y]补（含附加位 0），逐轮核查相邻位判断、算术右移及末轮不移位。',
    standard_answer:
      '[X]补 = 11.0011，[-X]补 = 00.1101，[Y]补 = 0.10110；按 Booth 规则完成 4 轮移位与第 5 轮不移位，最终 [X×Y]补 = 1.01110001。',
    checklist_items_json: [
      { id: 'booth_1', label: '双符号位补码准备', desc: '正确写出 [X]补、[-X]补 及带附加位的 [Y]补', points: 4, mode: 'code_verify' },
      { id: 'booth_2', label: '逐轮判别与算术右移', desc: '按 y_{i+1}-y_i 正确加减并执行算术右移', points: 12, mode: 'code_verify' },
      { id: 'booth_3', label: '末轮不移位与最终补码结果', desc: '第 n+1 步仅加减不移位，给出最终补码乘积', points: 4, mode: 'code_verify' },
    ],
  },
  {
    id: 'restoring_div',
    name: '原码加减交替除',
    shortLabel: '原码加减交替除',
    title: '定点小数原码加减交替法（不恢复余数）除法计算',
    capability_tier: 'L2_BINARY_VERTICAL',
    max_score: 20,
    diagram_as_scoring_point: true,
    verifier_plugin: 'restoring_div',
    verifier_params_json: {
      x: '-0.1011',
      y: '0.1101',
      mode: 'non_restoring',
    },
    custom_prompt: '核查初算 |X|-|Y| 溢出判断、逐轮左移加减与上商规则，以及末步负余数恢复与商符号位。',
    standard_answer:
      '商符号位 Qf = 1 ⊕ 0 = 1；初算 |X|-|Y| < 0 无溢出，商 0；经 4 轮左移并按余数符号加减 |Y| 得商数值 0.1101，最终 [Q]原 = 1.1101。',
    checklist_items_json: [
      { id: 'div_1', label: '初算判溢出与符号位', desc: '正确计算 |X|-|Y| 判溢出及商符号位', points: 4, mode: 'code_verify' },
      { id: 'div_2', label: '逐轮左移加减与上商', desc: '按加减交替规则正确求得各轮余数与商位', points: 12, mode: 'code_verify' },
      { id: 'div_3', label: '末步余数处理与最终结果', desc: '给出最终商与余数表示', points: 4, mode: 'code_verify' },
    ],
  },
  {
    id: 'cache_set_assoc',
    name: 'Cache 组相联映射',
    shortLabel: 'Cache 组相联',
    title: 'Cache 4 路组相联映射地址划分、命中率与替换策略计算',
    capability_tier: 'L1_DIAGRAM_CALC',
    max_score: 20,
    diagram_as_scoring_point: true,
    verifier_plugin: 'cache_set_assoc',
    verifier_params_json: {
      main_mem_addr_bits: 32,
      block_size_bytes: 64,
      cache_data_bytes: 32768,
      ways: 4,
      replacement_policy: 'LRU',
      write_back: true,
    },
    rubric_flags_json: { co_question_type: 'cache_set_assoc' },
    custom_prompt: '重点核查块内偏移、组号（Set Index）位数、主存标记 Tag 位数、LRU 替换轨迹与命中率计算。',
    standard_answer:
      '块大小 64B，块内偏移 6 位；总行数 = 32KB / 64B = 512 行；4 路组相联共 512 / 4 = 128 组，组号 7 位；Tag = 32 - 7 - 6 = 19 位；按 LRU 策略追踪访存序列计算命中次数与命中率。',
    checklist_items_json: [
      { id: 'csa_1', label: '块内偏移与组号位数', desc: '正确计算 Offset=6 位、Set Index=7 位', points: 6, mode: 'code_verify' },
      { id: 'csa_2', label: 'Tag 标记位宽与相联度', desc: '正确给出 Tag=19 位并说明 4 路组相联结构', points: 6, mode: 'code_verify' },
      { id: 'csa_3', label: '替换轨迹与命中率计算', desc: '按 LRU 替换策略算出命中次数与命中率', points: 8, mode: 'code_verify' },
    ],
  },
  {
    id: 'memory_expansion_calc',
    name: '主存字位扩展计算',
    shortLabel: '主存扩展计算',
    title: '主存字位同时扩展芯片数计算与地址区间分配',
    capability_tier: 'L1_DIAGRAM_CALC',
    max_score: 15,
    diagram_as_scoring_point: false,
    verifier_plugin: 'memory_expansion',
    verifier_params_json: {
      target_words: 65536,
      target_word_bits: 16,
      chip_words: 16384,
      chip_word_bits: 8,
      base_address: '0x0000',
    },
    rubric_flags_json: { co_question_type: 'memory_expansion' },
    custom_prompt: '核查字扩展组数、每组位扩展片数、总芯片数，以及各芯片组对应的起止十六进制地址范围。',
    standard_answer:
      '字扩展组数 = 64K / 16K = 4 组；每组位扩展片数 = 16 / 8 = 2 片；共需 4 × 2 = 8 片；4 组地址空间依次为 0000H~3FFFH、4000H~7FFFH、8000H~BFFFH、C000H~FFFFH。',
    checklist_items_json: [
      { id: 'me_1', label: '字扩展组数与位扩展片数', desc: '正确计算字扩展 4 组、位扩展 2 片', points: 5, mode: 'code_verify' },
      { id: 'me_2', label: '总芯片数计算', desc: '正确得出共需 8 片存储芯片', points: 4, mode: 'code_verify' },
      { id: 'me_3', label: '各组地址范围划分', desc: '准确列出 4 个片选组的十六进制起止地址', points: 6, mode: 'code_verify' },
    ],
  },
  {
    id: 'memory_expansion_circuit',
    name: '存储器扩展电路',
    shortLabel: '存储器扩展电路',
    title: '主存字位扩展芯片片选译码与连线设计',
    capability_tier: 'L3_CIRCUIT_DRAWING',
    max_score: 20,
    diagram_as_scoring_point: true,
    verifier_plugin: null,
    verifier_params_json: {},
    custom_prompt: '人工对照标准电路图核查芯片片数计算、地址线分组、数据线位扩展分配、片选译码器连接与读写控制信号。',
    standard_answer:
      '按目标容量与单片规格确定字扩展组数与位扩展片数；低位地址线并联所有芯片，高位地址线接译码器产生片选 CS；数据线按高低位分组连接，WE/RD 控制线并联。',
    checklist_items_json: [
      { id: 'mem_1', label: '芯片规格与片数计算', desc: '正确算出字扩展组数、位扩展片数及总片数', points: 4, mode: 'human_visual' },
      { id: 'mem_2', label: '片内地址线与数据线连线', desc: '低位地址并联、数据线按位宽正确分组', points: 6, mode: 'human_visual' },
      { id: 'mem_3', label: '高位地址译码与片选逻辑', desc: '译码器输入/使能端及各组 CS 信号连接无误', points: 6, mode: 'human_visual' },
      { id: 'mem_4', label: '读写控制信号标注', desc: 'WE/RD 与 MREQ 信号标注完整规范', points: 4, mode: 'human_visual' },
    ],
  },
  {
    id: 'virtual_mem_paging',
    name: '虚存分页地址变换',
    shortLabel: '虚存分页',
    title: '虚拟存储器分页地址划分、页表容量与物理地址变换计算',
    capability_tier: 'L1_DIAGRAM_CALC',
    max_score: 15,
    diagram_as_scoring_point: false,
    verifier_plugin: 'virtual_mem_paging',
    verifier_params_json: {
      virtual_addr_bits: 32,
      physical_addr_bits: 24,
      page_size_bytes: 4096,
      pte_bytes: 4,
      page_table_levels: 1,
    },
    rubric_flags_json: { co_question_type: 'virtual_memory' },
    custom_prompt: '核查页内偏移位数、虚页号 VPN 位宽、页表项总数与页表总大小，以及页表/TLB 查表后的物理地址拼接。',
    standard_answer:
      '页面大小 4KB = 2^12 B，页内偏移 12 位；虚页号 VPN = 32 - 12 = 20 位，共 2^20 个页表项；每项 4B，单级页表总大小 = 4MB；物理页框号 PPN = 24 - 12 = 12 位。',
    checklist_items_json: [
      { id: 'vm_1', label: '页内偏移与虚/实页号位宽', desc: '正确给出 Offset=12 位、VPN=20 位、PPN=12 位', points: 5, mode: 'code_verify' },
      { id: 'vm_2', label: '页表项数与页表容量', desc: '正确计算页表项数 2^20 及总大小 4MB', points: 5, mode: 'code_verify' },
      { id: 'vm_3', label: '物理地址拼接结果', desc: '查页表得到物理页框号并与页内偏移拼接', points: 5, mode: 'code_verify' },
    ],
  },
  {
    id: 'isa_addressing',
    name: '指令格式与寻址方式',
    shortLabel: '指令寻址',
    title: '指令字长、扩展操作码与有效地址（EA）计算',
    capability_tier: 'L1_TEXT',
    max_score: 15,
    diagram_as_scoring_point: false,
    verifier_plugin: 'isa_addressing',
    verifier_params_json: {
      instruction_bits: 16,
      addr_field_bits: 4,
      opcode_bits: 4,
      addressing_mode: 'relative',
    },
    rubric_flags_json: { co_question_type: 'isa_addressing' },
    custom_prompt: '核查操作码与地址码位宽划分、扩展操作码编码空间，以及相对/变址/基址/间址寻址的有效地址计算（注意 PC 自增时机）。',
    standard_answer:
      '16 位指令含 4 位操作码与 12 位地址码；相对寻址有效地址 EA = (PC) + A，注意取指后 PC 已指向下条指令地址。',
    checklist_items_json: [
      { id: 'isa_1', label: '指令字段与操作码位宽', desc: '正确划分操作码与地址码字段位宽', points: 5, mode: 'code_verify' },
      { id: 'isa_2', label: '寻址方式与 PC 自增判定', desc: '准确识别寻址公式并计入取指后 PC 增量', points: 5, mode: 'code_verify' },
      { id: 'isa_3', label: '有效地址与操作数结果', desc: '给出正确的有效地址 EA 及最终操作数值', points: 5, mode: 'code_verify' },
    ],
  },
];

const PLUGIN_META_MAP: Record<string, AnalysisStrategyMeta> = {
  cache_direct_map: {
    badge: 'Cache 直接映射',
    strategyLabel: '地址三段式 + 容量确定性验算',
    verifierLabel: 'cache_direct_map',
    color: 'cyan',
  },
  cache_set_assoc: {
    badge: 'Cache 组相联',
    strategyLabel: '组号/Tag 划分 + 替换命中率验算',
    verifierLabel: 'cache_set_assoc',
    color: 'cyan',
  },
  memory_expansion: {
    badge: '主存扩展验算',
    strategyLabel: '字位扩展片数 + 地址范围确定性验算',
    verifierLabel: 'memory_expansion',
    color: 'volcano',
  },
  ieee754_float: {
    badge: 'IEEE 754 验算',
    strategyLabel: 'S/E/M 浮点编码确定性验算',
    verifierLabel: 'ieee754_float',
    color: 'geekblue',
  },
  pipeline_perf: {
    badge: '流水线验算',
    strategyLabel: '周期/CPI/加速比/效率公式验算',
    verifierLabel: 'pipeline_perf',
    color: 'blue',
  },
  sign_mag_mul: {
    badge: '原码一位乘',
    strategyLabel: 'L2 逐轮竖式 + 连带免扣验算',
    verifierLabel: 'sign_mag_mul',
    color: 'purple',
  },
  booth_mul: {
    badge: 'Booth 补码乘',
    strategyLabel: 'L2 双符号位逐轮 + 连带免扣验算',
    verifierLabel: 'booth_mul',
    color: 'purple',
  },
  restoring_div: {
    badge: '加减交替除',
    strategyLabel: 'L2 商位与余数逐轮验算',
    verifierLabel: 'restoring_div',
    color: 'magenta',
  },
  virtual_mem_paging: {
    badge: '虚存分页验算',
    strategyLabel: 'VPN/PPN/页表大小与物理地址变换验算',
    verifierLabel: 'virtual_mem_paging',
    color: 'geekblue',
  },
  isa_addressing: {
    badge: '指令寻址验算',
    strategyLabel: '指令格式/扩展操作码与有效地址 EA 验算',
    verifierLabel: 'isa_addressing',
    color: 'lime',
  },
};

/** 严格对齐后端 14 类 COQuestionType 的中文名、分析模式说明与颜色标签。 */
export const CO_TYPE_LABEL_MAP: Record<COQuestionType, COTypeMeta> = {
  binary_vertical: {
    value: 'binary_vertical',
    label: '定点二进制竖式乘除',
    analysisModeDesc: 'L2 确定性逐轮竖式验算（连带错误免扣）',
    color: 'purple',
  },
  ieee754_float: {
    value: 'ieee754_float',
    label: 'IEEE 754 浮点编码',
    analysisModeDesc: '确定性 S/E/M 编码与十六进制/真值双向验算',
    color: 'geekblue',
  },
  cache_direct_map: {
    value: 'cache_direct_map',
    label: 'Cache 直接映射',
    analysisModeDesc: '确定性三段地址划分与总容量验算',
    color: 'cyan',
  },
  cache_set_assoc: {
    value: 'cache_set_assoc',
    label: 'Cache 组相联映射',
    analysisModeDesc: '组相联地址划分、替换策略与命中率验算',
    color: 'teal',
  },
  memory_expansion: {
    value: 'memory_expansion',
    label: '主存字位扩展',
    analysisModeDesc: '字/位扩展芯片数、地址区间或电路连线核查',
    color: 'volcano',
  },
  virtual_memory: {
    value: 'virtual_memory',
    label: '虚拟存储器与分页',
    analysisModeDesc: '虚实地址划分、页表容量、TLB 与多级页表变换验算',
    color: 'geekblue',
  },
  pipeline_hazard: {
    value: 'pipeline_hazard',
    label: '流水线性能与冒险',
    analysisModeDesc: '流水线周期/CPI/加速比/效率验算与冒险分析',
    color: 'blue',
  },
  hamming_ecc: {
    value: 'hamming_ecc',
    label: '海明码与检错纠错',
    analysisModeDesc: '计组专项 LLM 校验位/指错字/CRC 核查',
    color: 'gold',
  },
  isa_addressing: {
    value: 'isa_addressing',
    label: '指令系统与寻址方式',
    analysisModeDesc: '指令格式/扩展操作码/有效地址 EA 验算与语义核查',
    color: 'lime',
  },
  datapath_control: {
    value: 'datapath_control',
    label: '数据通路与控制器',
    analysisModeDesc: '计组专项 LLM 控制信号/微程序/时序节拍核查',
    color: 'magenta',
  },
  io_dma_interrupt: {
    value: 'io_dma_interrupt',
    label: 'I/O、中断与 DMA',
    analysisModeDesc: '中断响应/屏蔽字、DMA 周期挪用与总线带宽专项核查',
    color: 'cyan',
  },
  concept_compare: {
    value: 'concept_compare',
    label: '概念对比与简答',
    analysisModeDesc: '计组专项 LLM 多维度采分要点语义核查',
    color: 'blue',
  },
  circuit_timing: {
    value: 'circuit_timing',
    label: '时序图与电路连线',
    analysisModeDesc: 'L3 标准图与手绘图双图对照人工目视核查',
    color: 'orange',
  },
  general: {
    value: 'general',
    label: '通用计组题型',
    analysisModeDesc: '通用计组语义要点核查与采分点对齐',
    color: 'default',
  },
};

/** 14 类计组题型有序选项列表，供表单选择与学情聚合展示使用。 */
export const CO_TYPE_OPTIONS: COTypeMeta[] = [
  CO_TYPE_LABEL_MAP.binary_vertical,
  CO_TYPE_LABEL_MAP.ieee754_float,
  CO_TYPE_LABEL_MAP.cache_direct_map,
  CO_TYPE_LABEL_MAP.cache_set_assoc,
  CO_TYPE_LABEL_MAP.memory_expansion,
  CO_TYPE_LABEL_MAP.virtual_memory,
  CO_TYPE_LABEL_MAP.pipeline_hazard,
  CO_TYPE_LABEL_MAP.hamming_ecc,
  CO_TYPE_LABEL_MAP.isa_addressing,
  CO_TYPE_LABEL_MAP.datapath_control,
  CO_TYPE_LABEL_MAP.io_dma_interrupt,
  CO_TYPE_LABEL_MAP.concept_compare,
  CO_TYPE_LABEL_MAP.circuit_timing,
  CO_TYPE_LABEL_MAP.general,
];

/** 针对 14 类计组薄弱题型的课堂讲评与训练建议。 */
export const CO_TYPE_TEACHING_ADVICE: Record<COQuestionType, string> = {
  binary_vertical: '建议板书演练双符号位补码准备、算术/逻辑右移差异及 Booth 末轮不移位规则。',
  ieee754_float: '建议强化规格化隐含位 1、偏置常数（127/1023）加减及 4 位分组转十六进制训练。',
  cache_direct_map: '建议强调“Tag + Index + Offset = 主存地址位宽”守恒与有效位/脏位计入总容量。',
  cache_set_assoc: '建议对比直接映射与 k 路组相联的组号计算，并用表格逐步演示 LRU 替换轨迹。',
  memory_expansion: '建议梳理“先位扩展再字扩展”步骤，强化高位地址译码器输入与片选地址范围推导。',
  virtual_memory: '建议结合 TLB 查表与多级页表结构，演练页内偏移不变、VPN/PPN 位宽与页表容量换算。',
  pipeline_hazard: '建议通过时空图讲解时钟周期取最慢段延迟、Load-Use 停顿与旁路转发对 CPI 的影响。',
  hamming_ecc: '建议明确 2^r ≥ k + r + 1 校验位公式、2^i 位置排布以及指错字 S 直接定位出错位。',
  isa_addressing: '建议重点辨析相对/基址/变址/间址的有效地址公式，特别提醒取指后 PC 自动增量时机。',
  datapath_control: '建议结合单总线/多总线数据通路图，梳理取指/执行周期的微操作序列与控制信号。',
  io_dma_interrupt: '建议对比程序中断与 DMA 传输的 CPU 开销，强调中断屏蔽字与 DMA 周期挪用机制。',
  concept_compare: '建议使用对比表格梳理核心维度，训练学生从结构、性能与适用场景多维作答。',
  circuit_timing: '建议投屏展示典型错图与标准参考图，逐条核对片选、读写控制线与时钟沿标注。',
  general: '建议回看失分最高的采分点，规范公式书写、单位换算与关键推导步骤。',
};

/** 获取指定计组细分题型的展示元数据（未命中时兜底返回通用样式）。 */
export function getCOTypeMeta(coType?: string | null): COTypeMeta {
  const key = (coType || '').trim().toLowerCase() as COQuestionType;
  if (key && CO_TYPE_LABEL_MAP[key]) {
    return CO_TYPE_LABEL_MAP[key];
  }
  return {
    value: 'general',
    label: key || CO_TYPE_LABEL_MAP.general.label,
    analysisModeDesc: CO_TYPE_LABEL_MAP.general.analysisModeDesc,
    color: 'default',
  };
}

/** 计组常见错因标签（error_tags）中文映射表。 */
export const CO_ERROR_TAG_LABELS: Record<string, string> = {
  // IEEE 754 浮点
  sign_bit_error: '符号位错误',
  sign_bit_mismatch: '符号位错误',
  exponent_bias_error: '阶码偏置计算错误',
  exponent_bits_mismatch: '阶码编码错误',
  mantissa_hidden_bit_error: '尾数隐含位处理错误',
  mantissa_bits_mismatch: '尾数编码错误',
  hex_conversion_error: '十六进制转换错误',
  hex_mismatch: '十六进制结果偏差',
  decimal_value_mismatch: '十进制真值换算错误',
  // Cache 映射
  offset_bits_mismatch: '块内偏移位数错误',
  index_bits_mismatch: '行号/组号位数错误',
  set_index_bits_mismatch: '组号位数错误',
  tag_bits_mismatch: 'Tag 标记位数错误',
  dirty_bit_omitted: '漏计脏位/修改位',
  valid_bit_omitted: '漏计有效位',
  tag_entry_bits_mismatch: '标记项总位数错误',
  total_bits_mismatch: 'Cache 总容量计算错误',
  hit_count_mismatch: '命中次数统计错误',
  hit_rate_mismatch: '命中率计算错误',
  replacement_policy_error: '替换策略轨迹错误',
  // 主存扩展
  word_groups_mismatch: '字扩展组数错误',
  bit_chips_mismatch: '位扩展片数错误',
  total_chips_mismatch: '总芯片数计算错误',
  chip_addr_lines_mismatch: '片内地址线位数错误',
  total_addr_lines_mismatch: '总地址线位数错误',
  decoder_inputs_mismatch: '译码器输入位数错误',
  address_range_mismatch: '片选地址区间错误',
  // 虚存分页与指令寻址
  vpn_bits_mismatch: '虚页号 VPN 位宽错误',
  ppn_bits_mismatch: '物理页框号 PPN 位宽错误',
  page_offset_bits_mismatch: '页内偏移位宽错误',
  page_table_size_mismatch: '页表容量计算错误',
  physical_addr_mismatch: '物理地址变换结果错误',
  opcode_bits_mismatch: '操作码位宽错误',
  effective_addr_mismatch: '有效地址 EA 计算错误',
  operand_value_mismatch: '操作数取值错误',
  pc_increment_error: 'PC 自增时机遗漏',
  // I/O、中断与 DMA
  dma_cycle_stealing_error: 'DMA 周期挪用机制错误',
  interrupt_mask_error: '中断屏蔽字设置错误',
  // 流水线性能
  clock_cycle_mismatch: '时钟周期取值错误',
  total_time_mismatch: '总执行时间错误',
  throughput_mismatch: '吞吐率计算错误',
  speedup_mismatch: '加速比计算错误',
  efficiency_mismatch: '流水线效率错误',
  cpi_mismatch: '实际 CPI 计算错误',
  stall_cycle_omitted: '漏计流水线停顿周期',
  // L2 二进制竖式
  booth_last_step_shifted: 'Booth 末轮误移位',
  arithmetic_shift_error: '算术右移符号位错误',
  logical_shift_error: '逻辑右移错误',
  partial_product_error: '部分积加减错误',
  quotient_bit_error: '上商规则错误',
  remainder_restore_error: '末步余数恢复错误',
  overflow_check_missed: '漏做除法溢出判断',
  ocr_uncertain: '手写识别存疑',
  // 通用与降级
  verifier_fallback: '验算器参数不足已降级语义评阅',
  missing_key_points: '关键采分要点缺失',
  formula_error: '计算公式有误',
  unit_error: '单位换算错误',
};

/** 将后端返回的错因标签映射为简洁中文展示文本（直接透传后端中文新标签，并兼容旧英文码）。 */
export function getCOErrorTagLabel(tag: string): string {
  const key = (tag || '').trim();
  if (!key) return '';
  if (CO_ERROR_TAG_LABELS[key]) return CO_ERROR_TAG_LABELS[key];
  const lower = key.toLowerCase();
  if (CO_ERROR_TAG_LABELS[lower]) return CO_ERROR_TAG_LABELS[lower];
  // 后端新版错因标签已是规范中文时直接展示
  if (/[一-龥]/.test(key)) return key;
  return key;
}

/** 分类来源（analysis_profile.classification_source）中文标签映射。 */
export const CLASSIFICATION_SOURCE_LABELS: Record<string, string> = {
  rubric_flag: '教师手动指定',
  explicit_flag: '教师手动指定',
  verifier_plugin: '验算器插件推断',
  rule_classifier: '规则分类器识别',
  keyword_match: '题干关键词识别',
  keyword: '题干关键词识别',
  llm_classifier: 'LLM 语义分类',
  tier_default: '能力分级默认推断',
  tier_fallback: '能力分级兜底',
  fallback: '默认兜底',
};

/** 分析模式（analysis_profile.mode）中文标签映射。 */
export const ANALYSIS_MODE_LABELS: Record<string, string> = {
  deterministic_verifier: '确定性验算',
  hybrid_extract_verify: '抽取 + 确定性验算',
  hybrid_verifier_llm: '验算 + 语义混合',
  specialized_llm: '计组专项语义',
  diagram_visual_check: '图示预检 + 人工核查',
  human_visual_checklist: '人工双图核查',
};

/** 批改三阶段流水线阶段徽章元数据（对齐后端 pipeline_stats.stage_counts 与 analysis_profile.pipeline_stage）。 */
export interface PipelineStageMeta {
  key: string;
  label: string;
  color: string;
  desc: string;
}

export const PIPELINE_STAGE_META: Record<string, PipelineStageMeta> = {
  stage1_regex: {
    key: 'stage1_regex',
    label: '正则直提',
    color: 'green',
    desc: '阶段 1：正则直接抽取关键字段并由确定性验算器精准判分',
  },
  stage2_llm_extract: {
    key: 'stage2_llm_extract',
    label: 'LLM结构提取',
    color: 'cyan',
    desc: '阶段 2：LLM 结构化补抽缺失字段后由确定性验算器判分',
  },
  stage3_llm_fallback: {
    key: 'stage3_llm_fallback',
    label: 'L1语义降级',
    color: 'orange',
    desc: '阶段 3：验算抽取不足或参数异常，已优雅降级至计组专项语义评阅',
  },
  direct_llm: {
    key: 'direct_llm',
    label: '直通LLM',
    color: 'blue',
    desc: '直通计组专项语义 LLM 评阅（无绑定程序验算器）',
  },
  l3_visual: {
    key: 'l3_visual',
    label: 'L3图示预检',
    color: 'purple',
    desc: 'L3 画图裁切、VLM 预检与双图人工目视清单核查',
  },
};

export const PIPELINE_STAGE_ORDER = [
  'stage1_regex',
  'stage2_llm_extract',
  'stage3_llm_fallback',
  'direct_llm',
  'l3_visual',
] as const;

export function getPipelineStageMeta(stage?: string | null): PipelineStageMeta | null {
  const key = (stage || '').trim().toLowerCase();
  if (!key) return null;
  return PIPELINE_STAGE_META[key] || { key, label: key, color: 'default', desc: '' };
}

/** 确定性验算器 checks[].field_name 友好中文映射表（覆盖全部 10 个验算插件）。 */
export const VERIFIER_CHECK_FIELD_LABELS: Record<string, string> = {
  // Cache 直接映射 / 组相联
  offset_bits: '块内偏移位数 (Offset)',
  block_offset_bits: '块内偏移位数 (Offset)',
  index_bits: 'Cache 行号位数 (Index)',
  line_index_bits: 'Cache 行号位数 (Index)',
  set_index_bits: 'Cache 组号位数 (Set Index)',
  tag_bits: '主存标记位数 (Tag)',
  tag_entry_bits: '单行标记项总位数',
  total_capacity: 'Cache 总容量',
  total_capacity_bits: 'Cache 总容量 (bits)',
  total_bits: 'Cache 总容量 (bits)',
  hit_count: '访存命中次数',
  hits: '访存命中次数',
  hit_rate: 'Cache 命中率',
  addr_decomposition: '主存地址分解',
  // 主存字位扩展
  word_groups: '字扩展组数',
  bit_chips_per_group: '每组位扩展片数',
  total_chips: '所需总芯片数',
  chip_addr_lines: '片内地址线位数',
  total_addr_lines: '主存总地址线位数',
  decoder_inputs: '高位译码器输入位数',
  group_ranges: '各组片选地址范围',
  // IEEE 754 浮点
  sign_bit: '数符 S',
  exponent_bits: '阶码 E（移码）',
  mantissa_bits: '尾数 M',
  hex_code: '十六进制机器码',
  hex: '十六进制机器码',
  decimal_value: '十进制真值',
  decimal: '十进制真值',
  // 流水线性能
  clock_cycle_ns: '流水线时钟周期',
  total_time_ns: '总执行时间',
  total_cycles: '总时钟周期数',
  throughput: '流水线吞吐率',
  speedup: '流水线加速比',
  efficiency: '流水线效率',
  cpi: '实际 CPI',
  // L2 二进制竖式
  sign: '乘积/商符号位',
  sign_check: '符号位异或校验',
  product: '最终乘积',
  product_check: '最终乘积校验',
  quotient: '最终商',
  quotient_check: '最终商校验',
  remainder: '最终余数',
  // 虚存分页（virtual_mem_paging）
  page_offset_bits: '页内偏移位数',
  vpn_bits: '虚页号位数 (VPN)',
  ppn_bits: '物理页框号位数 (PPN)',
  page_table_entries: '页表项总数',
  page_table_size: '页表总容量',
  page_table_size_bytes: '页表总大小',
  physical_addr: '变换后物理地址',
  // 指令系统与寻址方式（isa_addressing）
  opcode_bits: '操作码位数',
  addr_bits: '地址码位数',
  effective_addr: '有效地址 (EA)',
  operand_value: '目标操作数值',
  max_instructions: '最大可编码指令数',
  pfn_bits: '物理页框号位数 (PFN)',
  pa_hex: '变换后物理地址 (PA)',
  eat_ns: '有效访问时间 (EAT)',
  max_one_addr_count: '最多一地址指令数',
  max_zero_addr_count: '最多零地址指令数',
  remaining_opcodes: '剩余可用操作码数',
  ea_hex: '有效地址 (EA)',
};

/** 将 checks[].field_name 映射为友好中文标题（已含中文则直接透传）。 */
export function getVerifierCheckFieldLabel(fieldName?: string | null): string {
  const raw = (fieldName || '').trim();
  if (!raw) return '';
  if (VERIFIER_CHECK_FIELD_LABELS[raw]) return VERIFIER_CHECK_FIELD_LABELS[raw];
  const lower = raw.toLowerCase();
  if (VERIFIER_CHECK_FIELD_LABELS[lower]) return VERIFIER_CHECK_FIELD_LABELS[lower];
  if (/[一-龥]/.test(raw)) return raw;
  return raw;
}

/** 根据当前配置推演只读的「推荐分析管线」摘要，供题目配置页预览。 */
export function inferRecommendedPipeline(
  tier?: string | null,
  verifierPlugin?: string | null,
  explicitCOType?: string | null,
): { coTypeMeta: COTypeMeta; modeLabel: string; detail: string } {
  const pluginKey = (verifierPlugin || '').trim();
  const explicitKey = (explicitCOType || '').trim().toLowerCase() as COQuestionType;

  let resolvedCOType: COQuestionType = 'general';
  if (explicitKey && CO_TYPE_LABEL_MAP[explicitKey]) {
    resolvedCOType = explicitKey;
  } else if (pluginKey === 'cache_direct_map') {
    resolvedCOType = 'cache_direct_map';
  } else if (pluginKey === 'cache_set_assoc') {
    resolvedCOType = 'cache_set_assoc';
  } else if (pluginKey === 'memory_expansion') {
    resolvedCOType = 'memory_expansion';
  } else if (pluginKey === 'ieee754_float') {
    resolvedCOType = 'ieee754_float';
  } else if (pluginKey === 'pipeline_perf') {
    resolvedCOType = 'pipeline_hazard';
  } else if (pluginKey === 'virtual_mem_paging') {
    resolvedCOType = 'virtual_memory';
  } else if (pluginKey === 'isa_addressing') {
    resolvedCOType = 'isa_addressing';
  } else if (pluginKey === 'sign_mag_mul' || pluginKey === 'booth_mul' || pluginKey === 'restoring_div') {
    resolvedCOType = 'binary_vertical';
  } else if (tier === 'L2_BINARY_VERTICAL') {
    resolvedCOType = 'binary_vertical';
  } else if (tier === 'L3_CIRCUIT_DRAWING') {
    resolvedCOType = 'circuit_timing';
  } else if (tier === 'L1_TEXT') {
    resolvedCOType = 'concept_compare';
  }

  const coTypeMeta = CO_TYPE_LABEL_MAP[resolvedCOType];
  if (tier === 'L3_CIRCUIT_DRAWING') {
    return {
      coTypeMeta,
      modeLabel: '人工双图核查',
      detail: '裁切学生手绘图并与标准参考图并排展示，按采分清单人工勾选核分。',
    };
  }
  if (pluginKey && PLUGIN_META_MAP[pluginKey]) {
    return {
      coTypeMeta,
      modeLabel: '确定性验算器',
      detail: `优先调用 ${PLUGIN_META_MAP[pluginKey].badge}（${pluginKey}）执行程序化精算，参数不足时自动降级计组专项语义评阅。`,
    };
  }
  return {
    coTypeMeta,
    modeLabel: '计组专项语义评阅',
    detail: `使用「${coTypeMeta.label}」专项计组提示词与采分点对齐引擎评阅（无程序验算器）。`,
  };
}

/** 根据题型能力分级、验算器插件与计组题型标识返回统一的分析策略展示元数据。 */
export function getAnalysisStrategyMeta(
  tier?: string | null,
  verifierPlugin?: string | null,
  coQuestionType?: string | null,
): AnalysisStrategyMeta {
  const pluginKey = (verifierPlugin || '').trim();
  if (pluginKey && PLUGIN_META_MAP[pluginKey]) {
    return PLUGIN_META_MAP[pluginKey];
  }
  const coKey = (coQuestionType || '').trim().toLowerCase();
  if (coKey && coKey !== 'general' && PLUGIN_META_MAP[coKey]) {
    return PLUGIN_META_MAP[coKey];
  }
  // 当 coQuestionType 为空或为 general 时，不覆盖能力分级自身的默认徽章与配色
  const coMeta =
    coKey && coKey !== 'general' ? CO_TYPE_LABEL_MAP[coKey as COQuestionType] : undefined;
  const extraLabel = coMeta ? coMeta.label : '';
  const extraColor = coMeta ? coMeta.color : '';

  switch (tier) {
    case 'L1_TEXT':
      return {
        badge: extraLabel || '语义要点判分',
        strategyLabel: coMeta?.analysisModeDesc || 'L1 多维度语义要点核查',
        verifierLabel: '无程序验算器',
        color: extraColor || 'blue',
      };
    case 'L1_DIAGRAM_CALC':
      return {
        badge: extraLabel || '图框与计算',
        strategyLabel: coMeta?.analysisModeDesc || 'L1 图框/公式语义核查',
        verifierLabel: '无程序验算器',
        color: extraColor || 'cyan',
      };
    case 'L2_BINARY_VERTICAL':
      return {
        badge: extraLabel || '二进制竖式',
        strategyLabel: coMeta?.analysisModeDesc || 'L2 竖式过程语义核查',
        verifierLabel: '未绑定竖式插件',
        color: extraColor || 'purple',
      };
    case 'L3_CIRCUIT_DRAWING':
      return {
        badge: extraLabel || '人工双图核查',
        strategyLabel: coMeta?.analysisModeDesc || 'L3 标准图与手绘图人工对照',
        verifierLabel: '人工目视核查',
        color: extraColor || 'orange',
      };
    default:
      return {
        badge: extraLabel || '通用语义判分',
        strategyLabel: coMeta?.analysisModeDesc || '默认语义核查策略',
        verifierLabel: '无程序验算器',
        color: extraColor || 'default',
      };
  }
}

function isPowerOfTwo(n: number): boolean {
  return Number.isInteger(n) && n > 0 && (n & (n - 1)) === 0;
}

/** 实时计算 Cache 直接映射地址三段位宽与总容量，与后端 cache_direct_map 验算器保持完全一致。 */
export function computeCachePreview(params: Record<string, unknown> | null | undefined): CachePreviewResult {
  const p = params || {};
  const mainMemAddrBits = Number(p.main_mem_addr_bits ?? p.main_memory_addr_bits ?? 32);
  const wordsPerBlock = Number(p.words_per_block ?? 4);
  const wordSizeBits = Number(p.word_size_bits ?? 32);
  const cacheDataWords = Number(p.cache_data_words ?? 4096);
  const writeBack = p.write_back === undefined ? true : Boolean(p.write_back);
  const hasReplacementBits = Boolean(p.has_replacement_bits ?? false);

  const invalid = (error: string): CachePreviewResult => ({
    ok: false,
    error,
    tagBits: 0,
    indexBits: 0,
    offsetBits: 0,
    tagEntryBits: 0,
    totalKbitsLabel: '--',
  });

  if (!Number.isInteger(mainMemAddrBits) || mainMemAddrBits <= 0 || mainMemAddrBits > 64) {
    return invalid('主存地址位宽须为 1~64 之间的正整数');
  }
  if (
    !Number.isInteger(wordsPerBlock) ||
    wordsPerBlock <= 0 ||
    !Number.isInteger(wordSizeBits) ||
    wordSizeBits <= 0 ||
    !Number.isInteger(cacheDataWords) ||
    cacheDataWords <= 0
  ) {
    return invalid('块大小、字长与 Cache 总字数须为正整数');
  }
  if ((wordsPerBlock * wordSizeBits) % 8 !== 0 || cacheDataWords % wordsPerBlock !== 0) {
    return invalid('参数无法整除换算为块字节数与 Cache 行数');
  }

  const blockBytes = (wordsPerBlock * wordSizeBits) / 8;
  const cacheLines = cacheDataWords / wordsPerBlock;
  if (!isPowerOfTwo(blockBytes)) {
    return invalid(`块大小 ${blockBytes}B 必须为 2 的正整数次幂`);
  }
  if (!isPowerOfTwo(cacheLines)) {
    return invalid(`Cache 行数 ${cacheLines} 必须为 2 的正整数次幂`);
  }

  const offsetBits = Math.round(Math.log2(blockBytes));
  const indexBits = Math.round(Math.log2(cacheLines));
  const tagBits = mainMemAddrBits - indexBits - offsetBits;
  if (tagBits < 0) {
    return invalid(`主存地址位宽(${mainMemAddrBits})小于行号与块内偏移之和(${indexBits + offsetBits})`);
  }

  const tagEntryBits = tagBits + 1 + (writeBack ? 1 : 0) + (hasReplacementBits ? 1 : 0);
  const totalBits = cacheDataWords * wordSizeBits + cacheLines * tagEntryBits;
  const kbits = totalBits / 1024;
  const formattedKbits = Number.isInteger(kbits) ? String(kbits) : String(Number(kbits.toFixed(2)));

  return {
    ok: true,
    tagBits,
    indexBits,
    offsetBits,
    tagEntryBits,
    totalKbitsLabel: `${formattedKbits} Kbits`,
  };
}
