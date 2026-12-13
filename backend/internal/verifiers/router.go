package verifiers

import (
	"encoding/json"
	"fmt"
	"strings"
)

// PluginMeta 描述设置页面与评分路由使用的确定性 408 验算插件元数据。
type PluginMeta struct {
	PluginID              string   `json:"plugin_id"`
	Name                  string   `json:"name"`
	Description           string   `json:"description,omitempty"`
	Category              string   `json:"category,omitempty"`
	Enabled               bool     `json:"enabled"`
	COQuestionTypes       []string `json:"co_question_types,omitempty"`
	DefaultRequiredFields []string `json:"default_required_fields,omitempty"`
	SupportsCarryOver     bool     `json:"supports_carry_over"`
	SupportsOCRUncertain  bool     `json:"supports_ocr_uncertain"`
}

// errorTagChineseMap 将全部英文错误码映射为统一的中文错误标签体系。
var errorTagChineseMap = map[string]string{
	// 定点乘除与编码类
	"sign_bit_error":           "符号位错误",
	"sign_error":               "符号位错误",
	"final_sign_error":         "符号位错误",
	"partial_product_error":    "部分积移位运算错误",
	"step_error":               "竖式步骤运算错误",
	"shift_error":              "移位运算错误",
	"final_product_error":      "最终乘积错误",
	"quotient_bit_error":       "商位计算错误",
	"remainder_error":          "余数计算错误",
	"final_quotient_error":     "最终商错误",
	"overflow_error":           "数值溢出错误",
	"carry_over_error":         "连带偏差错误",

	// IEEE 754 浮点数类
	"mantissa_error":           "尾数编码错误",
	"exponent_error":           "移码阶码错误",
	"bias_offset_error":        "移码阶码错误",
	"biased_exponent_error":    "移码阶码错误",
	"hex_pack_error":           "十六进制编码打包错误",
	"hex_encoding_error":       "十六进制编码打包错误",
	"decimal_conversion_error": "十进制真值换算错误",

	// Cache 直接映射与组相联类
	"offset_error":                "块内偏移位宽错误",
	"offset_bits_error":           "块内偏移位宽错误",
	"tag_error":                   "主存标记位宽错误",
	"tag_bits_error":              "主存标记位宽错误",
	"set_index_error":             "组索引位宽错误",
	"set_index_bits_error":        "组索引位宽错误",
	"index_bits_error":            "Cache行号位宽错误",
	"tag_entry_error":             "每行标记项位宽错误",
	"tag_entry_bits_error":        "每行标记项位宽错误",
	"missed_dirty_bit":            "漏加回写脏位",
	"dirty_bit_error":             "回写脏位错误",
	"three_box_diagram_error":     "三格地址结构框标注错误",
	"address_bit_widths_error":    "地址三位宽划分错误",
	"address_decomposition_error": "主存地址分解错误",
	"total_capacity_error":        "Cache总容量计算错误",
	"hit_miss_error":              "访存命中判定错误",
	"hit_count_error":             "访存命中次数错误",
	"hit_rate_error":              "访存命中率错误",

	// 主存扩展与译码类
	"word_groups_error":         "字扩展组数错误",
	"bit_chips_error":           "每组位扩展片数错误",
	"bit_chips_per_group_error": "每组位扩展片数错误",
	"total_chips_error":         "总芯片片数错误",
	"chip_addr_lines_error":     "片内地址线根数错误",
	"total_addr_lines_error":    "主存总地址线根数错误",
	"addr_range_error":          "译码地址区间错误",
	"group_ranges_error":        "译码地址区间错误",
	"addr_range_reversed_error": "地址区间起止顺序颠倒",
	"decoder_error":             "译码器输入位数错误",
	"decoder_inputs_error":      "译码器输入位数错误",

	// 流水线性能类
	"clock_cycle_error":  "流水线时钟周期错误",
	"total_time_error":   "流水线总耗时错误",
	"total_cycles_error": "流水线总周期数错误",
	"cpi_error":          "流水线CPI错误",
	"speedup_error":      "流水线加速比错误",
	"throughput_error":   "流水线吞吐率错误",
	"efficiency_error":   "流水线效率错误",

	// 虚拟存储分页与 TLB 类
	"page_offset_error":           "页内偏移位宽错误",
	"vpn_error":                   "虚页号位宽错误",
	"vpn_bits_error":              "虚页号位宽错误",
	"pfn_error":                   "实页号位宽错误",
	"pfn_bits_error":              "实页号位宽错误",
	"pa_error":                    "物理地址转换错误",
	"pa_hex_error":                "物理地址转换错误",
	"eat_error":                   "有效访问时间EAT错误",
	"eat_ns_error":                "有效访问时间EAT错误",
	"page_table_entries_error":    "页表项数计算错误",
	"page_table_size_error":       "页表总容量计算错误",
	"page_table_size_bytes_error": "页表总容量计算错误",

	// 指令格式与寻址方式类
	"opcode_space_error":       "扩展操作码空间计算错误",
	"max_one_addr_count_error": "一地址指令数量上限错误",
	"max_zero_addr_count_error": "零地址指令数量上限错误",
	"remaining_opcodes_error":  "剩余操作码数量错误",
	"ea_error":                 "有效地址EA计算错误",
	"ea_hex_error":             "有效地址EA计算错误",
	"pc_increment_error":       "相对寻址PC自增时机遗漏",
}

// NormalizeErrorTag 将单个英文错误码映射为统一中文错误标签；若已是中文或无映射则原样保留。
func NormalizeErrorTag(tag string) string {
	trimmed := strings.TrimSpace(tag)
	if trimmed == "" {
		return ""
	}
	if cn, ok := errorTagChineseMap[strings.ToLower(trimmed)]; ok {
		return cn
	}
	return trimmed
}

// NormalizeErrorTags 对错误标签切片执行规范化与保序去重。
func NormalizeErrorTags(tags []string) []string {
	if len(tags) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(tags))
	out := make([]string, 0, len(tags))
	for _, raw := range tags {
		norm := NormalizeErrorTag(raw)
		if norm == "" {
			continue
		}
		if _, exists := seen[norm]; exists {
			continue
		}
		seen[norm] = struct{}{}
		out = append(out, norm)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// ListPlugins 返回全部 10 个内置 408 确定性验算插件的元数据列表。
func ListPlugins() []PluginMeta {
	return []PluginMeta{
		{
			PluginID:              SignMagMulPluginID,
			Name:                  SignMagMulPluginName,
			Description:           "逐轮校验定点原码一位乘部分积、移位、符号位异或与最终乘积，支持连带免扣与 OCR 存疑保护。",
			Category:              "定点运算",
			Enabled:               true,
			COQuestionTypes:       []string{"原码一位乘", "定点小数乘法"},
			DefaultRequiredFields: []string{"steps", "final_sign_bit", "final_product"},
			SupportsCarryOver:     true,
			SupportsOCRUncertain:  true,
		},
		{
			PluginID:              BoothMulPluginID,
			Name:                  BoothMulPluginName,
			Description:           "逐轮校验补码一位乘（Booth 算法）双符号位算术右移、末步不移位及最终补码/真值乘积。",
			Category:              "定点运算",
			Enabled:               true,
			COQuestionTypes:       []string{"补码一位乘", "Booth乘法"},
			DefaultRequiredFields: []string{"steps", "final_product"},
			SupportsCarryOver:     true,
			SupportsOCRUncertain:  true,
		},
		{
			PluginID:              RestoringDivPluginID,
			Name:                  RestoringDivPluginName,
			Description:           "逐轮校验原码恢复余数除与加减交替除的商位、单/双符号位余数及最终商。",
			Category:              "定点运算",
			Enabled:               true,
			COQuestionTypes:       []string{"原码恢复余数除", "加减交替除", "定点小数除法"},
			DefaultRequiredFields: []string{"steps", "final_quotient"},
			SupportsCarryOver:     true,
			SupportsOCRUncertain:  true,
		},
		{
			PluginID:              CacheDirectMapPluginID,
			Name:                  CacheDirectMapPluginName,
			Description:           "校验直接映射 Cache 的三格地址结构框、Tag/Index/Offset 位宽、每行标记项、总容量与主存地址分解。",
			Category:              "存储系统",
			Enabled:               true,
			COQuestionTypes:       []string{"Cache直接映射", "Cache总容量", "主存地址分解"},
			DefaultRequiredFields: []string{"three_box_diagram", "address_bit_widths", "tag_entry_bits", "total_capacity"},
			SupportsCarryOver:     true,
			SupportsOCRUncertain:  true,
		},
		{
			PluginID:              IEEE754FloatPluginID,
			Name:                  IEEE754FloatPluginName,
			Description:           "双向校验单/双精度 IEEE 754 浮点数的符号位、移码阶码、尾数、十六进制编码与十进制真值。",
			Category:              "数据表示",
			Enabled:               true,
			COQuestionTypes:       []string{"IEEE754单精度", "IEEE754双精度", "浮点数编码换算"},
			DefaultRequiredFields: []string{"sign_bit", "biased_exponent", "mantissa", "hex_encoding"},
			SupportsCarryOver:     true,
			SupportsOCRUncertain:  true,
		},
		{
			PluginID:              PipelinePerfPluginID,
			Name:                  PipelinePerfPluginName,
			Description:           "校验同步/瓶颈段流水线的时钟周期、总耗时、吞吐率、加速比、效率与 CPI，支持多单位自动换算。",
			Category:              "中央处理器",
			Enabled:               true,
			COQuestionTypes:       []string{"指令流水线性能", "吞吐率加速比效率", "流水线CPI"},
			DefaultRequiredFields: []string{"total_time_ns", "throughput", "speedup", "efficiency"},
			SupportsCarryOver:     true,
			SupportsOCRUncertain:  true,
		},
		{
			PluginID:              CacheSetAssocPluginID,
			Name:                  CacheSetAssocPluginName,
			Description:           "校验 k 路组相联/全相联 Cache 地址划分、标记项位宽、总容量及 LRU/FIFO 访存命中率。",
			Category:              "存储系统",
			Enabled:               true,
			COQuestionTypes:       []string{"Cache组相联", "Cache全相联", "LRU替换命中率", "FIFO替换命中率"},
			DefaultRequiredFields: []string{"tag_bits", "set_index_bits", "offset_bits", "tag_entry_bits", "total_capacity"},
			SupportsCarryOver:     true,
			SupportsOCRUncertain:  true,
		},
		{
			PluginID:              MemoryExpansionPluginID,
			Name:                  MemoryExpansionPluginName,
			Description:           "校验主存字位扩展片数、片内与总地址线根数、片选译码器输入位数及各组十六进制地址区间。",
			Category:              "存储系统",
			Enabled:               true,
			COQuestionTypes:       []string{"主存字位扩展", "存储器译码地址范围"},
			DefaultRequiredFields: []string{"word_groups", "bit_chips_per_group", "total_chips", "chip_addr_lines", "total_addr_lines", "decoder_inputs", "group_ranges"},
			SupportsCarryOver:     true,
			SupportsOCRUncertain:  true,
		},
		{
			PluginID:              VirtualMemPagingPluginID,
			Name:                  VirtualMemPagingPluginName,
			Description:           "校验虚拟存储分页地址划分（页内偏移/虚页号/实页号）、单/多级页表容量、虚实地址转换与 TLB 有效访问时间 EAT。",
			Category:              "存储系统",
			Enabled:               true,
			COQuestionTypes:       []string{"虚拟存储分页", "多级页表容量", "虚实地址转换", "TLB有效访问时间"},
			DefaultRequiredFields: []string{"offset_bits", "vpn_bits", "pfn_bits", "page_table_entries", "page_table_size_bytes"},
			SupportsCarryOver:     true,
			SupportsOCRUncertain:  true,
		},
		{
			PluginID:              ISAAddressingPluginID,
			Name:                  ISAAddressingPluginName,
			Description:           "校验扩展操作码空间守恒（一地址/零地址数量上限与剩余操作码）及直接/间址/相对/基址/变址有效地址 EA 计算。",
			Category:              "指令系统",
			Enabled:               true,
			COQuestionTypes:       []string{"扩展操作码编码", "指令寻址方式", "有效地址计算"},
			DefaultRequiredFields: []string{"max_one_addr_count", "max_zero_addr_count", "remaining_opcodes", "ea_hex"},
			SupportsCarryOver:     true,
			SupportsOCRUncertain:  true,
		},
	}
}

// Verify 按 pluginName 归一化后路由并执行对应的确定性验算器，返回 JSON 友好的报告映射。
func Verify(pluginName string, params map[string]any) (map[string]any, error) {
	normalized := strings.ToLower(strings.TrimSpace(pluginName))

	raw, err := json.Marshal(params)
	if err != nil {
		return nil, fmt.Errorf("序列化验算参数失败：%w", err)
	}

	var report any
	switch normalized {
	case SignMagMulPluginID:
		req := defaultSignMagMulRequest()
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, fmt.Errorf("原码一位乘参数解析失败：%w", err)
		}
		report, err = VerifySignMagMul(req)
	case BoothMulPluginID:
		req := defaultBoothMulRequest()
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, fmt.Errorf("Booth 乘参数解析失败：%w", err)
		}
		report, err = VerifyBoothMul(req)
	case RestoringDivPluginID:
		req := defaultRestoringDivRequest()
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, fmt.Errorf("原码除法参数解析失败：%w", err)
		}
		report, err = VerifyRestoringDiv(req)
	case CacheDirectMapPluginID:
		req := defaultCacheDirectMapRequest()
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, fmt.Errorf("Cache 直接映射参数解析失败：%w", err)
		}
		report, err = VerifyCacheDirectMap(req)
	case IEEE754FloatPluginID:
		req := defaultIEEE754FloatRequest()
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, fmt.Errorf("IEEE 754 浮点数参数解析失败：%w", err)
		}
		report, err = VerifyIEEE754Float(req)
	case PipelinePerfPluginID:
		req := defaultPipelinePerfRequest()
		// 若调用方传入了 stage_delays_ns 但未显式传入 stages，则清零默认段数以自动按段延迟数组长度推导。
		if _, hasStages := params["stages"]; !hasStages {
			if _, hasDelays := params["stage_delays_ns"]; hasDelays {
				req.Stages = 0
			}
		}
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, fmt.Errorf("流水线性能参数解析失败：%w", err)
		}
		report, err = VerifyPipelinePerf(req)
	case CacheSetAssocPluginID:
		req := defaultCacheSetAssocRequest()
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, fmt.Errorf("Cache 组相联参数解析失败：%w", err)
		}
		report, err = VerifyCacheSetAssoc(req)
	case MemoryExpansionPluginID:
		req := defaultMemoryExpansionRequest()
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, fmt.Errorf("主存扩展参数解析失败：%w", err)
		}
		report, err = VerifyMemoryExpansion(req)
	case VirtualMemPagingPluginID:
		req := defaultVirtualMemPagingRequest()
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, fmt.Errorf("虚拟存储分页参数解析失败：%w", err)
		}
		report, err = VerifyVirtualMemPaging(req)
	case ISAAddressingPluginID:
		req := defaultISAAddressingRequest()
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, fmt.Errorf("指令系统与寻址方式参数解析失败：%w", err)
		}
		report, err = VerifyISAAddressing(req)
	default:
		return nil, fmt.Errorf("未注册的验算插件：%s", pluginName)
	}
	if err != nil {
		return nil, err
	}

	outBytes, err := json.Marshal(report)
	if err != nil {
		return nil, fmt.Errorf("序列化验算报告失败：%w", err)
	}
	var out map[string]any
	if err := json.Unmarshal(outBytes, &out); err != nil {
		return nil, fmt.Errorf("转换验算报告失败：%w", err)
	}
	return out, nil
}
