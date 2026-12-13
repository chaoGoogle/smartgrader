package service

import "strings"

// 不可变 JSON 输出契约尾部：无论教师如何自定义提示词，均拼接在 system prompt 最末尾，
// 防止自定义提示词抹除 JSON schema 导致解析退化。
const (
	analyzeChecklistBasePrompt = "你是高校《计算机组成原理》课程的命题与阅卷助手。根据题目信息、满分值、标准答案与（可选）标准参考图，" +
		"推导本题的采分核查清单：逐项给出 label（采分点名称，简短）、desc（判定说明，含标准要点）、" +
		"points（分值，全部项合计约等于满分）、mode（ai_precheck=器件/标注预检、human_visual=连线目视核查、" +
		"code_verify=确定性代码验算、l1_semantic=语义要点核查）。"

	analyzeChecklistJSONFooter = `只输出一个 JSON 对象：{"checklist_items": [{"label": 字符串, "desc": 字符串, "points": 数值, "mode": 字符串}], "note": 字符串}。`

	l1RefineBasePrompt = "你是高校《计算机组成原理》课程的 L1 语义初评助手。根据题目、满分值与" +
		"学生作答文本做语义判分：按题目采分点清单逐项判断作答是否命中采分点（语义命中即可，不要求逐字关键词），" +
		"给出 0 到满分的总分与供教师复核的中文反馈。"

	l1RefineJSONFooter = `只输出一个 JSON 对象：{"score": 数值, "feedback": 字符串, "matched_dimensions": [字符串], "missed_dimensions": [字符串], "dimension_scores": [{"label": 字符串, "status": "hit|partial|miss", "earned_points": 数值}], "error_tags": [字符串], "uncertain": 布尔, "relevant": 布尔}。` +
		"matched_dimensions / missed_dimensions 用清单 label 原文逐项填写；dimension_scores（支持 hit|partial|miss 与 earned_points）与 error_tags 为可选增强字段，向后兼容。"
)

// coPromptProfileName 返回写入 analysis_profile.prompt_profile 的提示词配置标识。
func coPromptProfileName(coType COQuestionType) string {
	if !ValidCOQuestionType(coType) {
		coType = COTypeGeneral
	}
	return "co_prompt_" + string(coType)
}

// coGradingPromptAddendum 返回各计组细分题型的专项阅卷提示词补充，
// 聚焦常见等价表达、单位换算、连带误差容错与易错边界条件。
func coGradingPromptAddendum(coType COQuestionType) string {
	switch coType {
	case COTypeIEEE754Float:
		return "【IEEE 754 浮点数专项阅卷要点】逐项核对符号位 S、移码阶码 E（单精度偏置 127、双精度偏置 1023）、规格化尾数 M（隐藏最高位 1）及最终十六进制机器码；" +
			"允许 0x 前缀、H 后缀或大小写十六进制等价写法，若仅阶码偏移算错但尾数与符号位正确应按采分点给予过程分。"
	case COTypePipelineHazard:
		return "【指令流水线与冒险专项阅卷要点】核对流水线时钟周期（取最慢段延迟）、总执行时间、吞吐率、加速比、效率及 CPI；" +
			"分数与小数等价表述均判正确，冒险分析需区分数据冒险（RAW/WAR/WAW）、控制冒险与结构冒险，并核对旁路转发与停顿周期数。"
	case COTypeCacheSetAssoc:
		return "【Cache 组相联/全相联专项阅卷要点】重点核对组数=总行数/路数、组号位宽、主存标记 Tag 位宽、块内偏移位宽，以及 LRU 替换位、有效位与回写脏位；" +
			"严禁套用直接映射公式误判组相联结果，注意 bit 与 Byte/KB 等价单位换算。"
	case COTypeCacheDirectMap:
		return "【Cache 直接映射专项阅卷要点】核对 Tag / Index / Offset 三格地址位宽之和等于主存地址总位数，核查回写法下的有效位与脏位，允许 148K位 与 18.5KB 等价单位表述。"
	case COTypeMemoryExpansion:
		return "【主存扩展专项阅卷要点】核对芯片总片数、字扩展组数与位扩展每组片数、片内地址线与高位译码器输入（如 2/4 或 3/8 译码器）、片选 /CS 与读写控制 /WE 逻辑关系。"
	case COTypeVirtualMem:
		return "【虚拟存储与分页专项阅卷要点】逐项核对页内偏移位宽（log2 页大小）、虚页号 VPN 位宽、页框号 PFN 位宽、页表项数与页表总容量（区分 Byte/KB/MB 单位等价换算）；" +
			"地址变换题核对查表/快表命中后页框号与页内偏移拼接所得物理地址 PA（允许 0x/H 等价写法）；有效访存时间 EAT 需核对同时查询与串行查询 TLB 两种约定（如 p*(t_tlb+t_mem)+(1-p)*(t_tlb+2*t_mem) 或并查公式），公式合理且数值等价均应给分。"
	case COTypeHammingECC:
		return "【海明码/纠错码专项阅卷要点】核对校验位数满足 2^k >= n + k + 1（或含全偶校验），校验位所在 2^i 位置、奇偶校验方程与指错字定位纠错结论，允许高低位编号习惯一致的等价推导。"
	case COTypeISAAddressing:
		return "【指令系统与寻址方式专项阅卷要点】核对指令字长与各字段（操作码、寄存器号、形式地址）位宽；扩展操作码题需严谨核算逐级留出扩展点后的最大编码空间（如留出 k 个状态给下级，乘以地址码组合数得一地址/零地址最多条数）；" +
			"寻址方式与有效地址 EA 题需重点核对相对寻址中 PC 自增（取指后 PC+指令长度）再加补码位移量、变址/基址寻址的寄存器与形式地址相加、间接寻址的二次访存语义，允许 0x/H 与大小写十六进制等价表示。"
	case COTypeDatapathControl:
		return "【数据通路与控制器专项阅卷要点】核对取指/译码/执行阶段微操作序列与关键控制信号（如 RegWrite、MemRead、ALUSrc、PCWrite），微程序题核对控存容量与水平/垂直微指令字段划分。"
	case COTypeIODMAInterrupt:
		return "【I/O、DMA 与中断系统专项阅卷要点】中断题核对中断响应条件（开中断、指令执行结束、无更高优先级）、中断隐指令（关中断、保存断点 PC、引出中断服务程序入口）、中断屏蔽字及嵌套执行时序；" +
			"DMA 题核对预处理—数据传送—后处理三阶段、周期窃取（挪用）对总线与 CPU 的影响，以及 CPU 占用率/最大传输带宽核算（注意 B/s、KB/s、MB/s 与时钟周期换算）。"
	case COTypeConceptCompare:
		return "【计组概念对比专项阅卷要点】按题目要求的对比维度逐项核对双方特征是否成对准确表述，语义等价即可得分；仅单边描述或张冠李戴应扣减对应维度分值。"
	case COTypeBinaryVertical:
		return "【定点二进制竖式专项阅卷要点】核对双符号位/保护位设置、每轮加减操作与移位方向（注意 Booth 乘最后一步不右移、原码除初减判溢出），前步出错但后续按错值正确推进时应体现连带容错。"
	case COTypeCircuitTiming:
		return "【电路与时序图专项阅卷要点】核对关键器件标识、时钟沿触发关系、状态转移或波形电平跳变点，结合文字说明给出客观过程分。"
	default:
		return "【通用计组阅卷要点】结合题干、标准答案与采分点清单严谨核对核心公式、推导过程与最终结论，承认等价单位与等价符号表述。"
	}
}

// coRubricPromptAddendum 返回各计组细分题型在 AI 一键生成采分核查清单时的专项命题指导。
func coRubricPromptAddendum(coType COQuestionType) string {
	switch coType {
	case COTypeIEEE754Float:
		return "【IEEE 754 采分点设计指导】建议拆分：符号位与二进制规格化、移码阶码计算、尾数截断/舍入、最终十六进制机器码。"
	case COTypePipelineHazard:
		return "【流水线采分点设计指导】建议拆分：流水线时钟周期与总时间、吞吐率/加速比/效率公式与数值、冒险类型识别与转发/停顿周期分析。"
	case COTypeCacheSetAssoc:
		return "【Cache 组相联采分点设计指导】建议拆分：组数与组号位宽、块内偏移与 Tag 位宽、标记阵列附加位（有效位/脏位/LRU位）、总容量或命中率计算。"
	case COTypeCacheDirectMap:
		return "【Cache 直接映射采分点设计指导】建议拆分：三格地址结构框、Tag/Index/Offset 位宽推导、标记项位宽（含有效位与回写脏位）、Cache 总容量核算。"
	case COTypeMemoryExpansion:
		return "【主存扩展采分点设计指导】建议拆分：芯片数量与分组方案（ai_precheck）、译码器与高位地址输入（ai_precheck）、片选 /CS 连线、低位地址线与 /WE 并联、数据线高低位分接（human_visual）。"
	case COTypeVirtualMem:
		return "【虚拟存储分页采分点设计指导】建议拆分：页内偏移与虚页号/页框号位宽划分、单级/多级页表容量计算、逻辑地址到物理地址变换过程（PA 拼接）、TLB 命中下的有效访存时间 EAT 推导。"
	case COTypeHammingECC:
		return "【海明码/CRC 采分点设计指导】建议拆分：校验位个数与位置确定、各校验位方程与取值、接收码校验/指错字计算与纠错结果。"
	case COTypeISAAddressing:
		return "【指令与寻址采分点设计指导】建议拆分：指令字长与字段位宽划分、扩展操作码逐级编码空间计算（一地址/零地址最大条数）、寻址方式判定与有效地址 EA 推导（含 PC 自增时机）。"
	case COTypeDatapathControl:
		return "【数据通路与控制器采分点设计指导】建议拆分：数据通路关键部件/控制信号、微操作节拍序列、控存容量或微指令格式计算。"
	case COTypeIODMAInterrupt:
		return "【I/O、DMA 与中断采分点设计指导】建议拆分：中断隐指令与屏蔽字/嵌套顺序分析、DMA 传输阶段与周期窃取机制说明、CPU 开销占比或数据传输率计算。"
	case COTypeConceptCompare:
		return "【概念对比采分点设计指导】按核心对比维度拆分为独立采分项（每项明确双方对应特征），mode 设为 l1_semantic。"
	case COTypeBinaryVertical:
		return "【定点二进制竖式采分点设计指导】建议拆分：操作数编码转换（原码/补码/双符号位）、逐轮部分积或余数递推过程、符号位与最终乘积/商结论，mode 优先设为 code_verify。"
	case COTypeCircuitTiming:
		return "【电路与时序图采分点设计指导】将关键器件/标注项设为 ai_precheck，复杂连线或波形细节项设为 human_visual。"
	default:
		return ""
	}
}

// buildAnalyzeChecklistSystemPrompt 构造一键推导采分清单的 system prompt：
// 将题型专项指导与教师自定义提示词以增量覆盖段拼接，并始终保留末尾不可变 JSON 输出契约，
// 修复教师自定义提示词覆盖整个 system prompt 导致 JSON schema 丢失的缺陷。
func buildAnalyzeChecklistSystemPrompt(coType COQuestionType, customPrompt string) string {
	var sb strings.Builder
	sb.WriteString(analyzeChecklistBasePrompt)
	if addendum := strings.TrimSpace(coRubricPromptAddendum(coType)); addendum != "" {
		sb.WriteString("\n")
		sb.WriteString(addendum)
	}
	if custom := strings.TrimSpace(customPrompt); custom != "" {
		sb.WriteString("\n教师补充采分清单要求（在不违反输出格式前提下优先遵循）：\n")
		sb.WriteString(custom)
	}
	sb.WriteString("\n")
	sb.WriteString(analyzeChecklistJSONFooter)
	return sb.String()
}

// buildL1RefineSystemPrompt 根据分类后的计组题型构造自适应的 L1 语义初评 system prompt。
func buildL1RefineSystemPrompt(coType COQuestionType) string {
	var sb strings.Builder
	sb.WriteString(l1RefineBasePrompt)
	if addendum := strings.TrimSpace(coGradingPromptAddendum(coType)); addendum != "" {
		sb.WriteString("\n")
		sb.WriteString(addendum)
	}
	if taxonomy := COErrorTaxonomy(coType); len(taxonomy) > 0 {
		sb.WriteString("\n【标准错因标签参考（如有扣分可从中选用写入 error_tags）】")
		sb.WriteString(strings.Join(taxonomy, "、"))
	}
	sb.WriteString("\n")
	sb.WriteString(l1RefineJSONFooter)
	return sb.String()
}
