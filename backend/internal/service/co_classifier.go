package service

import (
	"math"
	"regexp"
	"strings"

	"smartgrader/backend/internal/model"
)

// COQuestionType 表示《计算机组成原理》（408）课程细分题型分类（共 14 种）。
type COQuestionType string

const (
	COTypeBinaryVertical  COQuestionType = "binary_vertical"  // 定点二进制竖式乘除（原码一位乘、Booth 补码乘、原码恢复/加减交替除）
	COTypeIEEE754Float    COQuestionType = "ieee754_float"    // IEEE 754 浮点数编码与运算
	COTypeCacheDirectMap  COQuestionType = "cache_direct_map" // Cache 直接映射地址划分与容量计算
	COTypeCacheSetAssoc   COQuestionType = "cache_set_assoc"  // Cache 组相联 / 全相联映射与替换策略
	COTypeMemoryExpansion COQuestionType = "memory_expansion" // 主存字扩展 / 位扩展 / 字位同时扩展与 CPU 连接
	COTypeVirtualMem      COQuestionType = "virtual_memory"   // 虚拟存储分页、页表、TLB 快表与有效访存时间 EAT
	COTypeHammingECC      COQuestionType = "hamming_ecc"      // 海明码 / CRC 等检错纠错编码
	COTypePipelineHazard  COQuestionType = "pipeline_hazard"  // 指令流水线性能计算、时空图与冒险/转发分析
	COTypeISAAddressing   COQuestionType = "isa_addressing"   // 指令系统、指令格式、扩展操作码与寻址方式
	COTypeDatapathControl COQuestionType = "datapath_control" // CPU 数据通路、微程序控制器与硬布线控制
	COTypeIODMAInterrupt  COQuestionType = "io_dma_interrupt" // I/O 方式、DMA 周期窃取、中断系统与总线仲裁
	COTypeCircuitTiming   COQuestionType = "circuit_timing"   // 时序图、逻辑电路图与硬件连线
	COTypeConceptCompare  COQuestionType = "concept_compare"  // 概念对比与简答（如 CISC vs RISC）
	COTypeGeneral         COQuestionType = "general"          // 通用计组题型兜底
)

// ClassificationResult 记录单题分类结果、判定来源、置信度及命中规则轨迹，
// 用于策略路由与 verifier_diff_json.analysis_profile 可观测性输出。
type ClassificationResult struct {
	QuestionType COQuestionType `json:"co_question_type"`
	Source       string         `json:"source"`
	Confidence   float64        `json:"confidence"`
	MatchedRules []string       `json:"matched_rules"`
}

// ValidCOQuestionType 判断 t 是否为已注册的 14 种计组细分题型之一。
func ValidCOQuestionType(t COQuestionType) bool {
	switch t {
	case COTypeBinaryVertical,
		COTypeIEEE754Float,
		COTypeCacheDirectMap,
		COTypeCacheSetAssoc,
		COTypeMemoryExpansion,
		COTypeVirtualMem,
		COTypeHammingECC,
		COTypePipelineHazard,
		COTypeISAAddressing,
		COTypeDatapathControl,
		COTypeIODMAInterrupt,
		COTypeCircuitTiming,
		COTypeConceptCompare,
		COTypeGeneral:
		return true
	default:
		return false
	}
}

// ParseCOQuestionType 将字符串规范化并校验为合法的 COQuestionType。
func ParseCOQuestionType(s string) (COQuestionType, bool) {
	t := COQuestionType(strings.ToLower(strings.TrimSpace(s)))
	if ValidCOQuestionType(t) {
		return t, true
	}
	return "", false
}

// COErrorTaxonomy 返回指定计组细分题型的标准错因标签词表（副本），
// 供 L1 语义判分提示词参考、错误归因统计与教师复核筛选。
func COErrorTaxonomy(t COQuestionType) []string {
	var tags []string
	switch t {
	case COTypeBinaryVertical:
		tags = []string{
			"符号位处理错误",
			"部分积加减错误",
			"移位方向或位数错误",
			"末步多余右移",
			"双符号位或溢出判定错误",
			"最终结果格式错误",
		}
	case COTypeIEEE754Float:
		tags = []string{
			"符号位错误",
			"阶码偏置计算错误",
			"尾数规格化或隐藏位错误",
			"舍入或截断错误",
			"十六进制编码拼接错误",
			"十进制真值换算错误",
		}
	case COTypeCacheDirectMap:
		tags = []string{
			"地址位宽划分错误",
			"总位宽不守恒",
			"遗漏有效位或脏位",
			"总容量单位换算错误",
			"主存地址分解错误",
		}
	case COTypeCacheSetAssoc:
		tags = []string{
			"组数或组号位宽错误",
			"误套用直接映射公式",
			"遗漏LRU替换位或脏位",
			"总容量计算错误",
			"命中次数或命中率计算错误",
		}
	case COTypeMemoryExpansion:
		tags = []string{
			"芯片总数或分组错误",
			"片内地址线位数错误",
			"译码器规格或高位地址错误",
			"各组地址范围划分错误",
			"片选或读写控制逻辑错误",
		}
	case COTypeVirtualMem:
		tags = []string{
			"页内偏移或虚页号位宽错误",
			"页框号或物理地址拼接错误",
			"页表项数或页表容量计算错误",
			"TLB快表命中率或EAT公式错误",
			"缺页处理或地址映射流程错误",
		}
	case COTypeHammingECC:
		tags = []string{
			"校验位数计算错误",
			"校验位位置错误",
			"奇偶校验方程错误",
			"指错字定位或纠错错误",
		}
	case COTypePipelineHazard:
		tags = []string{
			"时钟周期取值错误",
			"总执行时间公式错误",
			"吞吐率/加速比/效率计算错误",
			"冒险类型识别错误",
			"旁路转发或停顿周期错误",
		}
	case COTypeISAAddressing:
		tags = []string{
			"寻址方式混淆",
			"有效地址计算错误",
			"PC自增时机遗漏",
			"扩展操作码编码空间错误",
		}
	case COTypeDatapathControl:
		tags = []string{
			"控制信号取值错误",
			"微操作节拍顺序错误",
			"控存容量计算错误",
			"微指令字段划分错误",
		}
	case COTypeIODMAInterrupt:
		tags = []string{
			"中断响应条件或隐指令遗漏",
			"中断屏蔽字或嵌套顺序错误",
			"DMA周期窃取或传输流程错误",
			"CPU开销或带宽占比计算错误",
			"总线仲裁机制表述错误",
		}
	case COTypeCircuitTiming:
		tags = []string{
			"器件规格或标注缺失",
			"连线关系错误",
			"时钟沿或电平跳变错误",
			"状态转移逻辑错误",
		}
	case COTypeConceptCompare:
		tags = []string{
			"概念混淆或张冠李戴",
			"对比维度缺失",
			"单边描述不完整",
			"关键特性表述不准确",
		}
	default:
		tags = []string{
			"核心公式错误",
			"推导步骤缺失",
			"数值或单位换算错误",
			"概念表述不准确",
		}
	}
	out := make([]string, len(tags))
	copy(out, tags)
	return out
}

type coWeightedRule struct {
	keyword string
	pattern *regexp.Regexp // 若非 nil 则使用正则匹配（用于短英文缩写词边界 \b 与通用容量×位宽模式）
	weight  float64
	ruleID  string
}

func wordBoundaryRule(word string, weight float64, ruleID string) coWeightedRule {
	return coWeightedRule{
		keyword: word,
		pattern: regexp.MustCompile(`(?i)\b` + regexp.QuoteMeta(word) + `\b`),
		weight:  weight,
		ruleID:  ruleID,
	}
}

func regexRule(expr string, weight float64, ruleID string) coWeightedRule {
	return coWeightedRule{
		pattern: regexp.MustCompile(expr),
		weight:  weight,
		ruleID:  ruleID,
	}
}

func (r coWeightedRule) matches(corpus string) bool {
	if r.pattern != nil {
		return r.pattern.MatchString(corpus)
	}
	return strings.Contains(corpus, r.keyword)
}

type coTypeRuleSet struct {
	coType COQuestionType
	rules  []coWeightedRule
}

// 通用存储芯片容量×位宽模式（替代硬编码 16k×4 / 64k×8，支持如 16K×4、64K*8、32K×16、4M×8 等）。
var reGenericChipSpec = regexp.MustCompile(`(?i)\b\d+\s*[kmg]\s*[×*x]\s*\d+(?:\s*(?:位|bit|b))?\b`)

// 自定义/非标准浮点格式检测模式（如“自定义16位浮点”、“某机器浮点格式”、“阶码5位”等）。
var (
	reCustomFloatHint     = regexp.MustCompile(`(?i)(?:自定义|非标准|某机器|某计算机|某机型|16\s*位浮点|12\s*位浮点|8\s*位浮点)`)
	reCustomFloatExpWidth = regexp.MustCompile(`阶码\s*(?:占|为|共)?\s*(\d+)\s*位`)
)

// coClassifierRuleSets 定义规则分类器的加权词库，按优先级顺序排列（同分时靠前者优先）。
var coClassifierRuleSets = []coTypeRuleSet{
	{
		coType: COTypeIEEE754Float,
		rules: []coWeightedRule{
			{keyword: "ieee 754", weight: 5.0, ruleID: "kw:ieee_754"},
			{keyword: "ieee754", weight: 5.0, ruleID: "kw:ieee754"},
			{keyword: "单精度", weight: 4.0, ruleID: "kw:single_precision"},
			{keyword: "双精度", weight: 4.0, ruleID: "kw:double_precision"},
			{keyword: "浮点数", weight: 3.5, ruleID: "kw:float"},
			{keyword: "阶码", weight: 3.0, ruleID: "kw:exponent"},
			{keyword: "隐藏位", weight: 3.0, ruleID: "kw:hidden_bit"},
			{keyword: "移码", weight: 2.5, ruleID: "kw:biased_code"},
			{keyword: "尾数", weight: 2.5, ruleID: "kw:mantissa"},
			{keyword: "规格化", weight: 2.0, ruleID: "kw:normalize"},
			{keyword: "偏置", weight: 2.0, ruleID: "kw:bias"},
		},
	},
	{
		coType: COTypeBinaryVertical,
		rules: []coWeightedRule{
			{keyword: "原码一位乘", weight: 5.0, ruleID: "kw:sign_mag_mul"},
			{keyword: "补码一位乘", weight: 5.0, ruleID: "kw:booth_mul_zh"},
			wordBoundaryRule("booth", 5.0, "kw:booth"),
			{keyword: "布斯", weight: 5.0, ruleID: "kw:booth_cn"},
			{keyword: "恢复余数", weight: 5.0, ruleID: "kw:restoring_div"},
			{keyword: "加减交替", weight: 5.0, ruleID: "kw:non_restoring_div"},
			{keyword: "原码除法", weight: 4.5, ruleID: "kw:sign_mag_div"},
			// 双符号位/变形补码常用于普通定点加减法溢出判断，降为低权重辅助词，不得单独触发竖式乘除路由。
			{keyword: "双符号位", weight: 1.0, ruleID: "kw:double_sign"},
			{keyword: "变形补码", weight: 1.0, ruleID: "kw:mod_twos_comp"},
			{keyword: "部分积", weight: 3.0, ruleID: "kw:partial_product"},
			{keyword: "乘数寄存器", weight: 3.0, ruleID: "kw:multiplier_reg"},
			{keyword: "竖式", weight: 2.5, ruleID: "kw:vertical"},
		},
	},
	{
		coType: COTypeCacheSetAssoc,
		rules: []coWeightedRule{
			{keyword: "组相联", weight: 6.0, ruleID: "kw:set_assoc"},
			{keyword: "全相联", weight: 6.0, ruleID: "kw:fully_assoc"},
			{keyword: "set-associative", weight: 6.0, ruleID: "kw:set_assoc_en"},
			{keyword: "set associative", weight: 6.0, ruleID: "kw:set_assoc_en2"},
			{keyword: "路组", weight: 4.5, ruleID: "kw:n_way_set"},
			{keyword: "替换算法", weight: 3.0, ruleID: "kw:replacement_algo"},
			{keyword: "替换策略", weight: 3.0, ruleID: "kw:replacement_policy"},
			wordBoundaryRule("lru", 3.0, "kw:lru"),
			{keyword: "标记阵列", weight: 3.0, ruleID: "kw:tag_array"},
			{keyword: "块内地址", weight: 2.5, ruleID: "kw:block_offset"},
			{keyword: "回写法", weight: 2.5, ruleID: "kw:write_back"},
			{keyword: "脏位", weight: 2.5, ruleID: "kw:dirty_bit"},
			{keyword: "组号", weight: 2.5, ruleID: "kw:set_index"},
			wordBoundaryRule("cache", 1.5, "kw:cache"),
		},
	},
	{
		coType: COTypeCacheDirectMap,
		rules: []coWeightedRule{
			{keyword: "直接映射", weight: 5.0, ruleID: "kw:direct_map"},
			{keyword: "direct map", weight: 5.0, ruleID: "kw:direct_map_en"},
			{keyword: "direct-map", weight: 5.0, ruleID: "kw:direct_map_en2"},
			{keyword: "三格地址", weight: 4.5, ruleID: "kw:three_box_addr"},
			{keyword: "主存字块标记", weight: 3.5, ruleID: "kw:main_mem_tag"},
			{keyword: "cache字块标记", weight: 3.5, ruleID: "kw:cache_line_tag"},
			{keyword: "标记阵列", weight: 3.0, ruleID: "kw:tag_array"},
			{keyword: "块内地址", weight: 2.5, ruleID: "kw:block_offset"},
			{keyword: "回写法", weight: 2.5, ruleID: "kw:write_back"},
			{keyword: "脏位", weight: 2.5, ruleID: "kw:dirty_bit"},
			wordBoundaryRule("cache", 1.5, "kw:cache"),
		},
	},
	{
		coType: COTypeMemoryExpansion,
		rules: []coWeightedRule{
			{keyword: "字位同时扩展", weight: 6.0, ruleID: "kw:word_bit_expansion"},
			{keyword: "字位扩展", weight: 5.5, ruleID: "kw:word_bit_exp_short"},
			{keyword: "字扩展", weight: 5.0, ruleID: "kw:word_expansion"},
			{keyword: "位扩展", weight: 5.0, ruleID: "kw:bit_expansion"},
			{keyword: "主存扩展", weight: 5.0, ruleID: "kw:main_mem_expansion"},
			{keyword: "存储器扩展", weight: 5.0, ruleID: "kw:memory_expansion"},
			{pattern: reGenericChipSpec, weight: 3.5, ruleID: "re:mem_chip_spec"},
			{keyword: "2/4译码", weight: 3.0, ruleID: "kw:decoder_2_4"},
			{keyword: "3/8译码", weight: 3.0, ruleID: "kw:decoder_3_8"},
			{keyword: "2-4译码", weight: 3.0, ruleID: "kw:decoder_2_4_dash"},
			{keyword: "3-8译码", weight: 3.0, ruleID: "kw:decoder_3_8_dash"},
			{keyword: "译码器", weight: 3.0, ruleID: "kw:decoder"},
			{keyword: "片选", weight: 3.0, ruleID: "kw:chip_select"},
			{keyword: "/cs", weight: 3.0, ruleID: "kw:cs_pin"},
			{keyword: "/we", weight: 2.0, ruleID: "kw:we_pin"},
			{keyword: "ram芯片", weight: 3.0, ruleID: "kw:ram_chip"},
			wordBoundaryRule("sram", 2.5, "kw:sram"),
			wordBoundaryRule("dram", 2.5, "kw:dram"),
		},
	},
	{
		coType: COTypeVirtualMem,
		rules: []coWeightedRule{
			{keyword: "虚拟存储", weight: 5.5, ruleID: "kw:virtual_mem_cn"},
			{keyword: "虚拟内存", weight: 5.5, ruleID: "kw:virtual_memory_cn"},
			{keyword: "页式存储", weight: 5.0, ruleID: "kw:paging_mem"},
			{keyword: "多级页表", weight: 5.0, ruleID: "kw:multi_level_pt"},
			{keyword: "页表", weight: 4.5, ruleID: "kw:page_table"},
			{keyword: "虚页号", weight: 4.5, ruleID: "kw:vpn_cn"},
			{keyword: "页框号", weight: 4.5, ruleID: "kw:pfn_cn"},
			{keyword: "页内偏移", weight: 4.0, ruleID: "kw:page_offset"},
			{keyword: "快表", weight: 4.0, ruleID: "kw:tlb_cn"},
			wordBoundaryRule("tlb", 4.5, "kw:tlb"),
			{keyword: "缺页", weight: 3.5, ruleID: "kw:page_fault"},
			{keyword: "有效访存时间", weight: 4.0, ruleID: "kw:eat_cn"},
			wordBoundaryRule("eat", 2.5, "kw:eat"),
			{keyword: "逻辑地址", weight: 2.5, ruleID: "kw:logical_addr"},
			{keyword: "物理地址", weight: 2.5, ruleID: "kw:physical_addr"},
			{keyword: "段页式", weight: 4.5, ruleID: "kw:seg_paging"},
		},
	},
	{
		coType: COTypeHammingECC,
		rules: []coWeightedRule{
			{keyword: "海明码", weight: 5.5, ruleID: "kw:hamming_cn1"},
			{keyword: "汉明码", weight: 5.5, ruleID: "kw:hamming_cn2"},
			wordBoundaryRule("hamming", 5.5, "kw:hamming_en"),
			{keyword: "循环冗余", weight: 5.0, ruleID: "kw:crc_cn"},
			wordBoundaryRule("crc", 4.5, "kw:crc"),
			{keyword: "校验位", weight: 3.5, ruleID: "kw:parity_bits"},
			{keyword: "纠错码", weight: 4.0, ruleID: "kw:ecc_cn"},
			wordBoundaryRule("ecc", 3.5, "kw:ecc"),
			{keyword: "偶校验", weight: 2.5, ruleID: "kw:even_parity"},
			{keyword: "奇校验", weight: 2.5, ruleID: "kw:odd_parity"},
			{keyword: "指错字", weight: 3.5, ruleID: "kw:syndrome"},
			{keyword: "检错", weight: 2.0, ruleID: "kw:error_detect"},
			{keyword: "纠错", weight: 2.0, ruleID: "kw:error_correct"},
		},
	},
	{
		coType: COTypePipelineHazard,
		rules: []coWeightedRule{
			{keyword: "流水线", weight: 4.5, ruleID: "kw:pipeline_cn"},
			wordBoundaryRule("pipeline", 4.5, "kw:pipeline_en"),
			{keyword: "时空图", weight: 4.0, ruleID: "kw:space_time_diagram"},
			{keyword: "数据冒险", weight: 4.0, ruleID: "kw:data_hazard"},
			{keyword: "控制冒险", weight: 4.0, ruleID: "kw:control_hazard"},
			{keyword: "结构冒险", weight: 4.0, ruleID: "kw:structural_hazard"},
			{keyword: "吞吐率", weight: 3.5, ruleID: "kw:throughput"},
			{keyword: "加速比", weight: 3.5, ruleID: "kw:speedup"},
			{keyword: "旁路", weight: 3.0, ruleID: "kw:bypass"},
			{keyword: "转发", weight: 2.5, ruleID: "kw:forwarding"},
			wordBoundaryRule("forwarding", 3.0, "kw:forwarding_en"),
			{keyword: "分支预测", weight: 3.5, ruleID: "kw:branch_pred"},
			wordBoundaryRule("cpi", 2.0, "kw:cpi"),
			{keyword: "停顿", weight: 2.0, ruleID: "kw:stall"},
		},
	},
	{
		coType: COTypeISAAddressing,
		rules: []coWeightedRule{
			{keyword: "寻址方式", weight: 5.5, ruleID: "kw:addressing_mode"},
			{keyword: "有效地址", weight: 5.0, ruleID: "kw:effective_addr"},
			{keyword: "扩展操作码", weight: 5.5, ruleID: "kw:expanding_opcode"},
			wordBoundaryRule("isa", 4.5, "kw:isa"),
			{keyword: "指令系统", weight: 4.5, ruleID: "kw:instruction_set"},
			{keyword: "变址寻址", weight: 4.5, ruleID: "kw:indexed_addr"},
			{keyword: "基址寻址", weight: 4.5, ruleID: "kw:base_addr"},
			{keyword: "相对寻址", weight: 4.5, ruleID: "kw:relative_addr"},
			{keyword: "间接寻址", weight: 4.5, ruleID: "kw:indirect_addr"},
			{keyword: "立即寻址", weight: 4.5, ruleID: "kw:immediate_addr"},
			{keyword: "指令格式", weight: 4.0, ruleID: "kw:instruction_format"},
			{keyword: "指令字长", weight: 3.5, ruleID: "kw:instruction_len"},
			{keyword: "一地址指令", weight: 4.0, ruleID: "kw:one_addr_inst"},
			{keyword: "二地址指令", weight: 4.0, ruleID: "kw:two_addr_inst"},
			{keyword: "三地址指令", weight: 4.0, ruleID: "kw:three_addr_inst"},
			{keyword: "零地址指令", weight: 4.0, ruleID: "kw:zero_addr_inst"},
			{keyword: "操作码", weight: 3.5, ruleID: "kw:opcode"},
			{keyword: "地址码", weight: 3.0, ruleID: "kw:addr_field"},
			{keyword: "偏移量", weight: 2.0, ruleID: "kw:offset"},
		},
	},
	{
		coType: COTypeDatapathControl,
		rules: []coWeightedRule{
			{keyword: "数据通路", weight: 5.0, ruleID: "kw:datapath"},
			wordBoundaryRule("datapath", 5.0, "kw:datapath_en"),
			{keyword: "微程序", weight: 4.5, ruleID: "kw:microprogram"},
			{keyword: "微指令", weight: 4.5, ruleID: "kw:microinstruction"},
			{keyword: "控制存储器", weight: 4.5, ruleID: "kw:control_memory"},
			{keyword: "控存", weight: 3.5, ruleID: "kw:cm"},
			{keyword: "硬布线", weight: 4.0, ruleID: "kw:hardwired"},
			{keyword: "控制信号", weight: 3.0, ruleID: "kw:control_signal"},
			{keyword: "74181", weight: 4.0, ruleID: "kw:alu_74181"},
			{keyword: "先行进位", weight: 3.5, ruleID: "kw:cla"},
			{keyword: "取指周期", weight: 2.0, ruleID: "kw:fetch_cycle"},
			{keyword: "微操作", weight: 2.5, ruleID: "kw:micro_op"},
		},
	},
	{
		coType: COTypeIODMAInterrupt,
		rules: []coWeightedRule{
			wordBoundaryRule("dma", 5.5, "kw:dma"),
			{keyword: "直接存储器存取", weight: 5.5, ruleID: "kw:dma_cn"},
			{keyword: "周期窃取", weight: 5.0, ruleID: "kw:cycle_stealing"},
			{keyword: "周期挪用", weight: 5.0, ruleID: "kw:cycle_stealing2"},
			{keyword: "中断隐指令", weight: 5.0, ruleID: "kw:int_hidden_inst"},
			{keyword: "中断屏蔽", weight: 4.5, ruleID: "kw:int_mask"},
			{keyword: "中断嵌套", weight: 4.5, ruleID: "kw:int_nesting"},
			{keyword: "中断向量", weight: 4.5, ruleID: "kw:int_vector"},
			{keyword: "中断响应", weight: 4.0, ruleID: "kw:int_response"},
			{keyword: "中断服务", weight: 4.0, ruleID: "kw:isr"},
			{keyword: "程序查询", weight: 4.0, ruleID: "kw:programmed_io"},
			{keyword: "总线仲裁", weight: 4.5, ruleID: "kw:bus_arbitration"},
			regexRule(`(?i)i/o\s*接口|输入输出接口|外设接口`, 4.0, "kw:io_interface"),
			{keyword: "中断", weight: 3.0, ruleID: "kw:interrupt"},
		},
	},
	{
		coType: COTypeCircuitTiming,
		rules: []coWeightedRule{
			{keyword: "时序图", weight: 4.5, ruleID: "kw:timing_diagram"},
			{keyword: "波形图", weight: 4.5, ruleID: "kw:waveform"},
			{keyword: "电路图", weight: 4.0, ruleID: "kw:circuit_diagram"},
			{keyword: "电路连接图", weight: 5.0, ruleID: "kw:circuit_conn_diagram"},
			{keyword: "画出", weight: 3.0, ruleID: "kw:draw_diagram"},
			{keyword: "逻辑图", weight: 4.0, ruleID: "kw:logic_diagram"},
			{keyword: "状态机", weight: 3.5, ruleID: "kw:fsm"},
			{keyword: "触发器", weight: 3.5, ruleID: "kw:flip_flop"},
			{keyword: "卡诺图", weight: 4.0, ruleID: "kw:kmap"},
			{keyword: "真值表", weight: 3.5, ruleID: "kw:truth_table"},
			{keyword: "门电路", weight: 3.5, ruleID: "kw:logic_gate"},
		},
	},
	{
		coType: COTypeConceptCompare,
		rules: []coWeightedRule{
			wordBoundaryRule("cisc", 4.5, "kw:cisc"),
			wordBoundaryRule("risc", 4.5, "kw:risc"),
			{keyword: "对比", weight: 2.5, ruleID: "kw:compare"},
			{keyword: "比较", weight: 2.0, ruleID: "kw:comparison"},
			{keyword: "区别", weight: 2.5, ruleID: "kw:difference"},
			{keyword: "异同", weight: 3.0, ruleID: "kw:similarities_diff"},
			{keyword: "优缺点", weight: 3.0, ruleID: "kw:pros_cons"},
			{keyword: "简述", weight: 1.5, ruleID: "kw:brief_desc"},
		},
	},
}

// isExplicitSetAssociativeText 判断文本是否明确包含组相联或全相联 Cache 标识。
func isExplicitSetAssociativeText(low string) bool {
	return strings.Contains(low, "组相联") || strings.Contains(low, "全相联") ||
		strings.Contains(low, "set-associative") || strings.Contains(low, "set associative")
}

// isExplicitSetAssociative 判断题目文本、验算参数或采分清单（ChecklistItems）是否明确指向组相联/全相联 Cache。
func isExplicitSetAssociative(q *model.AssignmentQuestion) bool {
	if q == nil {
		return false
	}
	if q.VerifierParams != nil {
		if safeInt(q.VerifierParams["ways"], 0) > 1 || safeInt(q.VerifierParams["associativity"], 0) > 1 {
			return true
		}
	}
	var sb strings.Builder
	sb.WriteString(q.Title)
	sb.WriteByte(' ')
	sb.WriteString(q.StandardAnswer)
	for _, it := range q.ChecklistItems {
		sb.WriteByte(' ')
		sb.WriteString(it.Label)
		if strings.TrimSpace(it.Desc) != "" {
			sb.WriteByte(' ')
			sb.WriteString(it.Desc)
		}
	}
	return isExplicitSetAssociativeText(strings.ToLower(sb.String()))
}

// isCustomFloatFormat 判断题目是否描述自定义/非标准浮点格式（不含 IEEE 754 / 单双精度标识），避免误路由到 IEEE754。
func isCustomFloatFormat(corpus string) bool {
	if strings.Contains(corpus, "非ieee754") ||
		strings.Contains(corpus, "非 ieee754") ||
		strings.Contains(corpus, "非 ieee 754") ||
		strings.Contains(corpus, "自定义浮点") {
		return true
	}
	hasStandardIEEE := strings.Contains(corpus, "ieee 754") ||
		strings.Contains(corpus, "ieee754") ||
		strings.Contains(corpus, "单精度") ||
		strings.Contains(corpus, "双精度") ||
		strings.Contains(corpus, "float32") ||
		strings.Contains(corpus, "float64")
	if hasStandardIEEE {
		return false
	}
	if reCustomFloatHint.MatchString(corpus) {
		return true
	}
	if m := reCustomFloatExpWidth.FindStringSubmatch(corpus); len(m) == 2 {
		if m[1] != "8" && m[1] != "11" {
			return true
		}
	}
	return false
}

// isPureConceptCompareIntent 判断题干是否为典型的概念对比简答题（含对比/区别/异同/优缺点且不含计算/求值/画图任务），
// 防止因题干提及某具体领域名词（如“比较微程序与硬布线的区别”）而被该领域规则集劫持。
func isPureConceptCompareIntent(q *model.AssignmentQuestion) bool {
	if q == nil {
		return false
	}
	if q.CapabilityTier != "" && q.CapabilityTier != model.TierL1Text {
		return false
	}
	titleLow := strings.ToLower(strings.TrimSpace(q.Title))
	if titleLow == "" {
		return false
	}
	hasCompareCue := strings.Contains(titleLow, "对比") ||
		strings.Contains(titleLow, "比较") ||
		strings.Contains(titleLow, "区别") ||
		strings.Contains(titleLow, "异同") ||
		strings.Contains(titleLow, "优缺点") ||
		strings.Contains(titleLow, " vs ")
	if !hasCompareCue {
		return false
	}
	// 若题干包含明确计算/数值推导/画图动作，则不是纯概念对比题
	for _, calcCue := range []string{
		"计算", "求出", "求：", "求 ", "画出", "绘制", "连接图", "竖式",
		"总容量", "地址划分", "地址范围", "有效地址", "机器码", "十六进制",
		"吞吐率", "加速比", "页表大小", "物理地址",
	} {
		if strings.Contains(titleLow, calcCue) {
			return false
		}
	}
	return true
}

// computeClassifierConfidence 结合最高分与第一/二名分差（margin = bestScore - secondBestScore）计算分类置信度，
// 防止两类势均力敌时仍给出虚高置信度。
func computeClassifierConfidence(bestScore, secondBestScore float64) float64 {
	if bestScore <= 0 {
		return 0.50
	}
	margin := bestScore - secondBestScore
	if margin < 0 {
		margin = 0
	}
	var conf float64
	if secondBestScore <= 0 {
		conf = math.Min(0.95, 0.65+bestScore*0.035)
	} else {
		marginRatio := margin / bestScore
		// 基础置信度受绝对得分影响，再按 marginRatio 收缩：势均力敌（marginRatio≈0）时压低至 ~0.55-0.62
		rawConf := math.Min(0.95, 0.60+bestScore*0.035)
		conf = 0.52 + (rawConf-0.52)*marginRatio
	}
	if conf < 0.50 {
		conf = 0.50
	}
	if conf > 0.95 {
		conf = 0.95
	}
	return math.Round(conf*100) / 100
}

// ClassifyCOQuestion 按确定性四级优先级将一道题目归类为具体的计组细分题型：
//  1. 显式 RubricFlags["co_question_type"]（置信度 1.0）
//  2. 显式 VerifierPlugin 映射（cache_direct_map 若题干/参数/清单明确指示组相联/ways>1 则改判 cache_set_assoc）
//  3. 基于 Title + StandardAnswer + ChecklistItems 的加权规则分类器（含词边界、自定义浮点守卫、概念对比保护与 margin 置信度）
//  4. CapabilityTier 默认兜底
func ClassifyCOQuestion(q *model.AssignmentQuestion) ClassificationResult {
	if q == nil {
		return ClassificationResult{
			QuestionType: COTypeGeneral,
			Source:       "tier_default",
			Confidence:   0.5,
			MatchedRules: []string{},
		}
	}

	// 优先级 1：教师/系统显式标注的 RubricFlags["co_question_type"]
	if q.RubricFlags != nil {
		if raw, ok := q.RubricFlags["co_question_type"].(string); ok {
			if parsed, valid := ParseCOQuestionType(raw); valid {
				return ClassificationResult{
					QuestionType: parsed,
					Source:       "explicit_flag",
					Confidence:   1.0,
					MatchedRules: []string{"rubric_flag:" + string(parsed)},
				}
			}
		}
	}

	// 优先级 2：绑定的确定性验算插件
	if q.VerifierPlugin != nil {
		plugin := strings.ToLower(strings.TrimSpace(*q.VerifierPlugin))
		switch plugin {
		case "sign_mag_mul", "booth_mul", "restoring_div":
			return ClassificationResult{
				QuestionType: COTypeBinaryVertical,
				Source:       "verifier_plugin",
				Confidence:   0.98,
				MatchedRules: []string{"plugin:" + plugin},
			}
		case "cache_direct_map":
			if isExplicitSetAssociative(q) {
				return ClassificationResult{
					QuestionType: COTypeCacheSetAssoc,
					Source:       "verifier_plugin",
					Confidence:   0.92,
					MatchedRules: []string{"plugin:cache_direct_map", "override:set_assoc"},
				}
			}
			return ClassificationResult{
				QuestionType: COTypeCacheDirectMap,
				Source:       "verifier_plugin",
				Confidence:   0.98,
				MatchedRules: []string{"plugin:cache_direct_map"},
			}
		case "cache_set_assoc":
			return ClassificationResult{
				QuestionType: COTypeCacheSetAssoc,
				Source:       "verifier_plugin",
				Confidence:   0.98,
				MatchedRules: []string{"plugin:cache_set_assoc"},
			}
		case "memory_expansion":
			return ClassificationResult{
				QuestionType: COTypeMemoryExpansion,
				Source:       "verifier_plugin",
				Confidence:   0.98,
				MatchedRules: []string{"plugin:memory_expansion"},
			}
		case "ieee754_float":
			return ClassificationResult{
				QuestionType: COTypeIEEE754Float,
				Source:       "verifier_plugin",
				Confidence:   0.98,
				MatchedRules: []string{"plugin:ieee754_float"},
			}
		case "pipeline_perf":
			return ClassificationResult{
				QuestionType: COTypePipelineHazard,
				Source:       "verifier_plugin",
				Confidence:   0.98,
				MatchedRules: []string{"plugin:pipeline_perf"},
			}
		case "virtual_mem_paging":
			return ClassificationResult{
				QuestionType: COTypeVirtualMem,
				Source:       "verifier_plugin",
				Confidence:   0.98,
				MatchedRules: []string{"plugin:virtual_mem_paging"},
			}
		case "isa_addressing":
			return ClassificationResult{
				QuestionType: COTypeISAAddressing,
				Source:       "verifier_plugin",
				Confidence:   0.98,
				MatchedRules: []string{"plugin:isa_addressing"},
			}
		}
	}

	// 优先级 3：基于题干 + 标准答案 + 采分清单的加权规则匹配
	var corpusBuilder strings.Builder
	corpusBuilder.WriteString(q.Title)
	corpusBuilder.WriteByte('\n')
	corpusBuilder.WriteString(q.StandardAnswer)
	for _, it := range q.ChecklistItems {
		corpusBuilder.WriteByte('\n')
		corpusBuilder.WriteString(it.Label)
		if strings.TrimSpace(it.Desc) != "" {
			corpusBuilder.WriteByte(' ')
			corpusBuilder.WriteString(it.Desc)
		}
	}
	corpus := strings.ToLower(corpusBuilder.String())

	// 显式组相联/全相联排他守卫：命中组相联/全相联/set-associative 时绝不判为直接映射
	explicitSetAssoc := isExplicitSetAssociativeText(corpus) || isExplicitSetAssociative(q)
	// 自定义浮点格式守卫：非 IEEE 754 自定义浮点题绝不误路由到 ieee754_float
	customFloat := isCustomFloatFormat(corpus)
	// 纯概念对比题保护：避免被题干中提及的单一领域名词劫持
	pureCompare := isPureConceptCompareIntent(q)

	bestType := COTypeGeneral
	bestScore := 0.0
	secondBestScore := 0.0
	var bestRules []string
	var compareScore float64
	var compareRules []string

	for _, rs := range coClassifierRuleSets {
		if rs.coType == COTypeCacheDirectMap && explicitSetAssoc {
			continue
		}
		if rs.coType == COTypeIEEE754Float && customFloat {
			continue
		}
		score := 0.0
		var matched []string
		for _, r := range rs.rules {
			if r.matches(corpus) {
				score += r.weight
				matched = append(matched, r.ruleID)
			}
		}
		if rs.coType == COTypeCircuitTiming && q.CapabilityTier == model.TierL3CircuitDrawing && score > 0 {
			score += 6.0
			matched = append(matched, "tier:l3_circuit_drawing")
		}
		if rs.coType == COTypeConceptCompare {
			compareScore = score
			compareRules = matched
		}
		if score > bestScore {
			secondBestScore = bestScore
			bestScore = score
			bestType = rs.coType
			bestRules = matched
		} else if score > secondBestScore {
			secondBestScore = score
		}
	}

	// 若题干明确属于纯概念对比简答题（且命中了概念对比词），保护其归类为 concept_compare 不被弱领域名词覆盖；
	// 若某专项领域信号极强（>=10.0，如含多个 DMA/周期窃取/中断隐指令等核心术语），则保留该专项题型。
	if pureCompare && compareScore >= 2.0 && bestType != COTypeConceptCompare && bestScore < 10.0 {
		rules := append([]string{"intent:pure_concept_compare"}, compareRules...)
		conf := computeClassifierConfidence(compareScore+3.0, bestScore*0.5)
		return ClassificationResult{
			QuestionType: COTypeConceptCompare,
			Source:       "rule_classifier",
			Confidence:   conf,
			MatchedRules: rules,
		}
	}

	if bestScore >= 3.0 {
		conf := computeClassifierConfidence(bestScore, secondBestScore)
		return ClassificationResult{
			QuestionType: bestType,
			Source:       "rule_classifier",
			Confidence:   conf,
			MatchedRules: bestRules,
		}
	}

	// 优先级 4：按能力层级默认兜底
	switch q.CapabilityTier {
	case model.TierL2BinaryVertical:
		return ClassificationResult{
			QuestionType: COTypeBinaryVertical,
			Source:       "tier_default",
			Confidence:   0.70,
			MatchedRules: []string{"tier:" + model.TierL2BinaryVertical},
		}
	case model.TierL3CircuitDrawing:
		return ClassificationResult{
			QuestionType: COTypeCircuitTiming,
			Source:       "tier_default",
			Confidence:   0.65,
			MatchedRules: []string{"tier:" + model.TierL3CircuitDrawing},
		}
	default:
		ruleTag := "tier:default"
		if strings.TrimSpace(q.CapabilityTier) != "" {
			ruleTag = "tier:" + q.CapabilityTier
		}
		return ClassificationResult{
			QuestionType: COTypeGeneral,
			Source:       "tier_default",
			Confidence:   0.50,
			MatchedRules: []string{ruleTag},
		}
	}
}
