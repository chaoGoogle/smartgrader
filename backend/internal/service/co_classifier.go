package service

import (
	"math"
	"strings"

	"smartgrader/backend/internal/model"
)

// COQuestionType 表示《计算机组成原理》（408）课程细分题型分类。
type COQuestionType string

const (
	COTypeBinaryVertical  COQuestionType = "binary_vertical"  // 定点二进制竖式乘除（原码一位乘、Booth 补码乘、原码恢复/加减交替除）
	COTypeIEEE754Float    COQuestionType = "ieee754_float"    // IEEE 754 浮点数编码与运算
	COTypeCacheDirectMap  COQuestionType = "cache_direct_map" // Cache 直接映射地址划分与容量计算
	COTypeCacheSetAssoc   COQuestionType = "cache_set_assoc"  // Cache 组相联 / 全相联映射与替换策略
	COTypeMemoryExpansion COQuestionType = "memory_expansion" // 主存字扩展 / 位扩展 / 字位同时扩展与 CPU 连接
	COTypeHammingECC      COQuestionType = "hamming_ecc"      // 海明码 / CRC 等检错纠错编码
	COTypePipelineHazard  COQuestionType = "pipeline_hazard"  // 指令流水线性能计算、时空图与冒险/转发分析
	COTypeISAAddressing   COQuestionType = "isa_addressing"   // 指令系统、指令格式、扩展操作码与寻址方式
	COTypeDatapathControl COQuestionType = "datapath_control" // CPU 数据通路、微程序控制器与硬布线控制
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

// ValidCOQuestionType 判断 t 是否为已注册的计组细分题型。
func ValidCOQuestionType(t COQuestionType) bool {
	switch t {
	case COTypeBinaryVertical,
		COTypeIEEE754Float,
		COTypeCacheDirectMap,
		COTypeCacheSetAssoc,
		COTypeMemoryExpansion,
		COTypeHammingECC,
		COTypePipelineHazard,
		COTypeISAAddressing,
		COTypeDatapathControl,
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
	weight  float64
	ruleID  string
}

type coTypeRuleSet struct {
	coType COQuestionType
	rules  []coWeightedRule
}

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
			{keyword: "booth", weight: 5.0, ruleID: "kw:booth"},
			{keyword: "布斯", weight: 5.0, ruleID: "kw:booth_cn"},
			{keyword: "恢复余数", weight: 5.0, ruleID: "kw:restoring_div"},
			{keyword: "加减交替", weight: 5.0, ruleID: "kw:non_restoring_div"},
			{keyword: "原码除法", weight: 4.5, ruleID: "kw:sign_mag_div"},
			{keyword: "双符号位", weight: 3.0, ruleID: "kw:double_sign"},
			{keyword: "变形补码", weight: 3.0, ruleID: "kw:mod_twos_comp"},
			{keyword: "部分积", weight: 3.0, ruleID: "kw:partial_product"},
			{keyword: "乘数寄存器", weight: 3.0, ruleID: "kw:multiplier_reg"},
			{keyword: "竖式", weight: 2.5, ruleID: "kw:vertical"},
		},
	},
	{
		coType: COTypeCacheSetAssoc,
		rules: []coWeightedRule{
			{keyword: "组相联", weight: 5.5, ruleID: "kw:set_assoc"},
			{keyword: "全相联", weight: 5.5, ruleID: "kw:fully_assoc"},
			{keyword: "set-associative", weight: 5.5, ruleID: "kw:set_assoc_en"},
			{keyword: "set associative", weight: 5.5, ruleID: "kw:set_assoc_en2"},
			{keyword: "路组", weight: 4.0, ruleID: "kw:n_way_set"},
			{keyword: "替换算法", weight: 3.0, ruleID: "kw:replacement_algo"},
			{keyword: "替换策略", weight: 3.0, ruleID: "kw:replacement_policy"},
			{keyword: "lru", weight: 3.0, ruleID: "kw:lru"},
			{keyword: "标记阵列", weight: 3.0, ruleID: "kw:tag_array"},
			{keyword: "块内地址", weight: 2.5, ruleID: "kw:block_offset"},
			{keyword: "回写法", weight: 2.5, ruleID: "kw:write_back"},
			{keyword: "脏位", weight: 2.5, ruleID: "kw:dirty_bit"},
			{keyword: "组号", weight: 2.0, ruleID: "kw:set_index"},
			{keyword: "cache", weight: 1.5, ruleID: "kw:cache"},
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
			{keyword: "cache", weight: 1.5, ruleID: "kw:cache"},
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
			{keyword: "16k×4", weight: 4.0, ruleID: "kw:chip_16kx4"},
			{keyword: "16k*4", weight: 4.0, ruleID: "kw:chip_16kx4_ascii"},
			{keyword: "64k×8", weight: 3.5, ruleID: "kw:mem_64kx8"},
			{keyword: "2/4译码", weight: 3.0, ruleID: "kw:decoder_2_4"},
			{keyword: "3/8译码", weight: 3.0, ruleID: "kw:decoder_3_8"},
			{keyword: "2-4译码", weight: 3.0, ruleID: "kw:decoder_2_4_dash"},
			{keyword: "3-8译码", weight: 3.0, ruleID: "kw:decoder_3_8_dash"},
			{keyword: "译码器", weight: 3.0, ruleID: "kw:decoder"},
			{keyword: "片选", weight: 3.0, ruleID: "kw:chip_select"},
			{keyword: "/cs", weight: 3.0, ruleID: "kw:cs_pin"},
			{keyword: "/we", weight: 2.0, ruleID: "kw:we_pin"},
			{keyword: "ram芯片", weight: 3.0, ruleID: "kw:ram_chip"},
			{keyword: "sram", weight: 2.5, ruleID: "kw:sram"},
			{keyword: "dram", weight: 2.5, ruleID: "kw:dram"},
		},
	},
	{
		coType: COTypeHammingECC,
		rules: []coWeightedRule{
			{keyword: "海明码", weight: 5.5, ruleID: "kw:hamming_cn1"},
			{keyword: "汉明码", weight: 5.5, ruleID: "kw:hamming_cn2"},
			{keyword: "hamming", weight: 5.5, ruleID: "kw:hamming_en"},
			{keyword: "循环冗余", weight: 5.0, ruleID: "kw:crc_cn"},
			{keyword: "crc", weight: 4.5, ruleID: "kw:crc"},
			{keyword: "校验位", weight: 3.5, ruleID: "kw:parity_bits"},
			{keyword: "纠错码", weight: 4.0, ruleID: "kw:ecc_cn"},
			{keyword: "ecc", weight: 3.5, ruleID: "kw:ecc"},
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
			{keyword: "pipeline", weight: 4.5, ruleID: "kw:pipeline_en"},
			{keyword: "时空图", weight: 4.0, ruleID: "kw:space_time_diagram"},
			{keyword: "数据冒险", weight: 4.0, ruleID: "kw:data_hazard"},
			{keyword: "控制冒险", weight: 4.0, ruleID: "kw:control_hazard"},
			{keyword: "结构冒险", weight: 4.0, ruleID: "kw:structural_hazard"},
			{keyword: "吞吐率", weight: 3.5, ruleID: "kw:throughput"},
			{keyword: "加速比", weight: 3.5, ruleID: "kw:speedup"},
			{keyword: "旁路", weight: 3.0, ruleID: "kw:bypass"},
			{keyword: "转发", weight: 2.5, ruleID: "kw:forwarding"},
			{keyword: "forwarding", weight: 3.0, ruleID: "kw:forwarding_en"},
			{keyword: "分支预测", weight: 3.5, ruleID: "kw:branch_pred"},
			{keyword: "cpi", weight: 2.0, ruleID: "kw:cpi"},
			{keyword: "停顿", weight: 2.0, ruleID: "kw:stall"},
		},
	},
	{
		coType: COTypeISAAddressing,
		rules: []coWeightedRule{
			{keyword: "寻址方式", weight: 5.0, ruleID: "kw:addressing_mode"},
			{keyword: "有效地址", weight: 4.5, ruleID: "kw:effective_addr"},
			{keyword: "扩展操作码", weight: 5.0, ruleID: "kw:expanding_opcode"},
			{keyword: "变址寻址", weight: 4.0, ruleID: "kw:indexed_addr"},
			{keyword: "基址寻址", weight: 4.0, ruleID: "kw:base_addr"},
			{keyword: "相对寻址", weight: 4.0, ruleID: "kw:relative_addr"},
			{keyword: "间接寻址", weight: 4.0, ruleID: "kw:indirect_addr"},
			{keyword: "立即寻址", weight: 4.0, ruleID: "kw:immediate_addr"},
			{keyword: "指令格式", weight: 3.5, ruleID: "kw:instruction_format"},
			{keyword: "操作码", weight: 3.0, ruleID: "kw:opcode"},
			{keyword: "偏移量", weight: 2.0, ruleID: "kw:offset"},
		},
	},
	{
		coType: COTypeDatapathControl,
		rules: []coWeightedRule{
			{keyword: "数据通路", weight: 5.0, ruleID: "kw:datapath"},
			{keyword: "datapath", weight: 5.0, ruleID: "kw:datapath_en"},
			{keyword: "微程序", weight: 4.0, ruleID: "kw:microprogram"},
			{keyword: "微指令", weight: 4.0, ruleID: "kw:microinstruction"},
			{keyword: "控制存储器", weight: 4.0, ruleID: "kw:control_memory"},
			{keyword: "控存", weight: 3.5, ruleID: "kw:cm"},
			{keyword: "硬布线", weight: 3.5, ruleID: "kw:hardwired"},
			{keyword: "控制信号", weight: 3.0, ruleID: "kw:control_signal"},
			{keyword: "74181", weight: 4.0, ruleID: "kw:alu_74181"},
			{keyword: "先行进位", weight: 3.5, ruleID: "kw:cla"},
			{keyword: "总线仲裁", weight: 4.0, ruleID: "kw:bus_arbitration"},
			{keyword: "取指周期", weight: 2.5, ruleID: "kw:fetch_cycle"},
			{keyword: "微操作", weight: 2.5, ruleID: "kw:micro_op"},
		},
	},
	{
		coType: COTypeCircuitTiming,
		rules: []coWeightedRule{
			{keyword: "时序图", weight: 4.5, ruleID: "kw:timing_diagram"},
			{keyword: "波形图", weight: 4.5, ruleID: "kw:waveform"},
			{keyword: "电路图", weight: 4.0, ruleID: "kw:circuit_diagram"},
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
			{keyword: "cisc", weight: 4.5, ruleID: "kw:cisc"},
			{keyword: "risc", weight: 4.5, ruleID: "kw:risc"},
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

// isExplicitSetAssociative 判断题目文本或验算参数是否明确指向组相联/全相联 Cache。
func isExplicitSetAssociative(q *model.AssignmentQuestion) bool {
	if q == nil {
		return false
	}
	if q.VerifierParams != nil {
		if safeInt(q.VerifierParams["ways"], 0) > 1 || safeInt(q.VerifierParams["associativity"], 0) > 1 {
			return true
		}
	}
	low := strings.ToLower(q.Title + " " + q.StandardAnswer)
	return isExplicitSetAssociativeText(low)
}

// ClassifyCOQuestion 按确定性四级优先级将一道题目归类为具体的计组细分题型：
//  1. 显式 RubricFlags["co_question_type"]（置信度 1.0）
//  2. 显式 VerifierPlugin 映射（cache_direct_map 若题干/参数明确指示组相联/ways>1 则改判 cache_set_assoc）
//  3. 基于 Title + StandardAnswer + ChecklistItems 的加权规则分类器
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

	bestType := COTypeGeneral
	bestScore := 0.0
	var bestRules []string
	for _, rs := range coClassifierRuleSets {
		if rs.coType == COTypeCacheDirectMap && explicitSetAssoc {
			continue
		}
		score := 0.0
		var matched []string
		for _, r := range rs.rules {
			if strings.Contains(corpus, r.keyword) {
				score += r.weight
				matched = append(matched, r.ruleID)
			}
		}
		if score > bestScore {
			bestScore = score
			bestType = rs.coType
			bestRules = matched
		}
	}
	if bestScore >= 3.0 {
		conf := math.Min(0.95, 0.60+bestScore*0.04)
		conf = math.Round(conf*100) / 100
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
