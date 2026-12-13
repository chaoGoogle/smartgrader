package verifiers

import (
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
)

const (
	// ISAAddressingPluginID 是指令格式与寻址方式验算器的插件标识。
	ISAAddressingPluginID = "isa_addressing"
	// ISAAddressingPluginName 是指令格式与寻址方式验算器的展示名称。
	ISAAddressingPluginName = "指令格式与寻址方式验算器"
)

// ISAAddressingRequest 保存扩展操作码空间守恒参数、寻址方式参数及学生作答。
type ISAAddressingRequest struct {
	// 扩展操作码编码参数（可选）
	InstructionBits int   `json:"instruction_bits,omitempty"` // 指令字长 W（位），如 16
	AddrFieldBits   int   `json:"addr_field_bits,omitempty"`  // 每个地址字段位宽 a（位），如 4
	ThreeAddrCount  int64 `json:"three_addr_count,omitempty"` // 三地址指令条数 N_3
	TwoAddrCount    int64 `json:"two_addr_count,omitempty"`   // 二地址指令条数 N_2
	OneAddrCount    int64 `json:"one_addr_count,omitempty"`   // 一地址指令条数 N_1
	ZeroAddrCount   int64 `json:"zero_addr_count,omitempty"`  // 零地址指令条数 N_0

	// 寻址方式有效地址 EA 参数（可选）
	// 支持：direct（直接）、indirect（间接）、relative（相对）、base（基址）、indexed（变址）
	AddressingMode      string         `json:"addressing_mode,omitempty"`
	AddrBits            int            `json:"addr_bits,omitempty"`             // 可选：地址位宽（>0 时按无符号位宽取模截断）
	FormalAddr          any            `json:"formal_addr,omitempty"`           // 形式地址 A 或偏移量 disp（支持负偏移与十六进制）
	PCValue             any            `json:"pc_value,omitempty"`              // 当前指令 PC 值
	PCIncrement         int64          `json:"pc_increment,omitempty"`          // 取指阶段 PC 自增量（如 2 或 4）
	BaseRegValue        any            `json:"base_reg_value,omitempty"`        // 基址寄存器 BR 值
	IndexRegValue       any            `json:"index_reg_value,omitempty"`       // 变址寄存器 IX 值
	IndirectTargetValue any            `json:"indirect_target_value,omitempty"` // 间址直接提供的 (A) 内容
	MemoryMap           map[string]any `json:"memory_map,omitempty"`            // 内存映像（地址 -> 内容），用于 indirect 查找

	// 评分控制参数
	RequiredFields          []string `json:"required_fields,omitempty"`
	MaxScore                float64  `json:"max_score"`
	AllowCarryOverTolerance bool     `json:"allow_carry_over_tolerance"`

	// 学生作答字段
	StudentMaxOneAddrCount  any `json:"student_max_one_addr_count,omitempty"`
	StudentMaxZeroAddrCount any `json:"student_max_zero_addr_count,omitempty"`
	StudentRemainingOpcodes any `json:"student_remaining_opcodes,omitempty"`
	StudentEAHex            any `json:"student_ea_hex,omitempty"`
}

func defaultISAAddressingRequest() ISAAddressingRequest {
	return ISAAddressingRequest{
		InstructionBits:         16,
		AddrFieldBits:           4,
		MaxScore:                12.0,
		AllowCarryOverTolerance: true,
	}
}

// ISAAddressingReport 是指令格式与寻址方式验算器的标准输出报告。
type ISAAddressingReport struct {
	PluginID                 string               `json:"plugin_id"`
	PluginName               string               `json:"plugin_name"`
	Passed                   bool                 `json:"passed"`
	NeedsAttention           bool                 `json:"needs_attention"`
	AttentionReason          string               `json:"attention_reason"`
	TotalIndependentErrors   int                  `json:"total_independent_errors"`
	TotalCarryOverExemptions int                  `json:"total_carry_over_exemptions"`
	TotalOCRUncertain        int                  `json:"total_ocr_uncertain"`
	TotalScore               float64              `json:"total_score"`
	SuggestedScore           float64              `json:"suggested_score"`
	MaxScore                 float64              `json:"max_score"`
	Summary                  string               `json:"summary"`
	ExpectedMaxOneAddrCount  string               `json:"expected_max_one_addr_count,omitempty"`
	ExpectedMaxZeroAddrCount string               `json:"expected_max_zero_addr_count,omitempty"`
	ExpectedRemainingOpcodes string               `json:"expected_remaining_opcodes,omitempty"`
	ExpectedEAHex            string               `json:"expected_ea_hex,omitempty"`
	Checks                   []WeightedFieldCheck `json:"checks"`
	ErrorTags                []string             `json:"error_tags,omitempty"`
}

// parseISASignedInt64 解析指令寻址参数中的有符号整数（支持十进制、带正负号的十六进制 0x / H 后缀）。
func parseISASignedInt64(v any) (int64, string, bool, error) {
	if v == nil {
		return 0, "", true, nil
	}
	switch x := v.(type) {
	case bool:
		return 0, fmt.Sprintf("%v", x), false, fmt.Errorf("非法布尔数值：%v", x)
	case int:
		return int64(x), strconv.Itoa(x), false, nil
	case int64:
		return x, strconv.FormatInt(x, 10), false, nil
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) || math.Floor(x) != x {
			return 0, formatFloatCompact(x), false, fmt.Errorf("非整数值：%v", x)
		}
		return int64(x), formatFloatCompact(x), false, nil
	case json.Number:
		return parseISASignedInt64(x.String())
	case string:
		raw := strings.TrimSpace(x)
		if raw == "" {
			return 0, "", true, nil
		}
		s := normalizeSignPrefix(raw)
		s = strings.ReplaceAll(s, "_", "")
		s = strings.ReplaceAll(s, " ", "")
		neg := false
		if strings.HasPrefix(s, "-") {
			neg = true
			s = s[1:]
		} else if strings.HasPrefix(s, "+") {
			s = s[1:]
		}
		lower := strings.ToLower(s)
		var u uint64
		var err error
		if strings.HasPrefix(lower, "0x") {
			u, err = strconv.ParseUint(lower[2:], 16, 64)
		} else if strings.HasSuffix(lower, "h") {
			u, err = strconv.ParseUint(lower[:len(lower)-1], 16, 64)
		} else {
			u, err = strconv.ParseUint(lower, 10, 64)
		}
		if err != nil {
			return 0, raw, false, fmt.Errorf("无法解析整数：%q", raw)
		}
		if neg {
			return -int64(u), raw, false, nil
		}
		return int64(u), raw, false, nil
	default:
		return 0, fmt.Sprintf("%v", v), false, fmt.Errorf("不支持的数值类型：%T", v)
	}
}

// maskAddrBits 若指定了正地址位宽（<=63），将地址值按该位宽无符号截断。
func maskAddrBits(val int64, addrBits int) uint64 {
	u := uint64(val)
	if addrBits > 0 && addrBits < 64 {
		mask := (uint64(1) << uint(addrBits)) - 1
		return u & mask
	}
	return u
}

// formatISAHex 按地址位宽格式化十六进制有效地址字符串。
func formatISAHex(u uint64, addrBits int) string {
	digits := 4
	if addrBits > 0 {
		digits = (addrBits + 3) / 4
		if digits < 1 {
			digits = 1
		}
	}
	return fmt.Sprintf("0x%0*X", digits, u)
}

// lookupIndirectMemory 在 MemoryMap 中按数值等价匹配形式地址 A 对应的内存单元内容。
func lookupIndirectMemory(mem map[string]any, formalAddr uint64) (int64, bool, error) {
	for k, v := range mem {
		addr, _, empty, err := parsePagingHexUint64(k)
		if err != nil || empty {
			continue
		}
		if addr == formalAddr {
			val, _, vEmpty, vErr := parseISASignedInt64(v)
			if vErr != nil || vEmpty {
				return 0, true, fmt.Errorf("内存单元 %q 的内容解析失败", k)
			}
			return val, true, nil
		}
	}
	return 0, false, nil
}

// VerifyISAAddressing 对扩展操作码空间守恒与寻址方式有效地址 EA 执行确定性验算。
func VerifyISAAddressing(req ISAAddressingRequest) (ISAAddressingReport, error) {
	if req.MaxScore <= 0 {
		req.MaxScore = 12.0
	}

	hasOpcode := req.InstructionBits > 0 && req.AddrFieldBits > 0
	mode := strings.ToLower(strings.TrimSpace(req.AddressingMode))
	hasEA := mode != ""

	if !hasOpcode && !hasEA {
		return ISAAddressingReport{}, fmt.Errorf("参数不足：需至少提供扩展操作码参数（instruction_bits/addr_field_bits）或寻址方式参数（addressing_mode）")
	}

	var (
		expMaxOne    *big.Int
		expMaxZero   *big.Int
		expRemaining *big.Int

		expEA           uint64
		expEAHex        string
		hasPCIncTrap    bool
		pcIncOmittedEA  uint64
		pcIncOmittedHex string
		relativeDispVal int64
		relativePCVal   int64
	)

	if hasOpcode {
		if req.ThreeAddrCount < 0 || req.TwoAddrCount < 0 || req.OneAddrCount < 0 || req.ZeroAddrCount < 0 {
			return ISAAddressingReport{}, fmt.Errorf("各类指令条数不能为负数")
		}
		if req.InstructionBits > 128 {
			return ISAAddressingReport{}, fmt.Errorf("instruction_bits(%d) 超出支持上限 128", req.InstructionBits)
		}
		if req.AddrFieldBits >= req.InstructionBits {
			return ISAAddressingReport{}, fmt.Errorf("addr_field_bits(%d) 必须小于 instruction_bits(%d)", req.AddrFieldBits, req.InstructionBits)
		}
		if req.ThreeAddrCount > 0 && 3*req.AddrFieldBits > req.InstructionBits {
			return ISAAddressingReport{}, fmt.Errorf("三地址字段总位宽(%d)超过指令字长(%d)", 3*req.AddrFieldBits, req.InstructionBits)
		}
		if req.TwoAddrCount > 0 && 2*req.AddrFieldBits > req.InstructionBits {
			return ISAAddressingReport{}, fmt.Errorf("二地址字段总位宽(%d)超过指令字长(%d)", 2*req.AddrFieldBits, req.InstructionBits)
		}

		totalSpace := new(big.Int).Lsh(big.NewInt(1), uint(req.InstructionBits))
		unit1 := new(big.Int).Lsh(big.NewInt(1), uint(req.AddrFieldBits))
		unit2 := new(big.Int).Lsh(big.NewInt(1), uint(2*req.AddrFieldBits))
		unit3 := new(big.Int).Lsh(big.NewInt(1), uint(3*req.AddrFieldBits))

		used3 := new(big.Int).Mul(big.NewInt(req.ThreeAddrCount), unit3)
		used2 := new(big.Int).Mul(big.NewInt(req.TwoAddrCount), unit2)
		used1 := new(big.Int).Mul(big.NewInt(req.OneAddrCount), unit1)
		used0 := big.NewInt(req.ZeroAddrCount)

		// 空间守恒约束校验：sum(N_k * 2^(k*a)) <= 2^W
		usedTotal := new(big.Int).Add(used3, used2)
		usedTotal.Add(usedTotal, used1)
		usedTotal.Add(usedTotal, used0)
		if usedTotal.Cmp(totalSpace) > 0 {
			return ISAAddressingReport{}, fmt.Errorf("指令编码空间超限：已占用 %s > 总编码空间 %s", usedTotal.String(), totalSpace.String())
		}

		// 扣除三地址与二地址后的剩余空间（再预留已给定的零地址指令条数）用于计算一地址上限
		remAfter2 := new(big.Int).Sub(totalSpace, used3)
		remAfter2.Sub(remAfter2, used2)
		remForOne := new(big.Int).Sub(remAfter2, used0)
		expMaxOne = new(big.Int).Div(remForOne, unit1)

		// 扣除三、二、一地址后的剩余空间即为零地址最大条数
		expMaxZero = new(big.Int).Sub(remAfter2, used1)

		// 扣除全部已知三、二、一、零地址后的剩余编码空间
		expRemaining = new(big.Int).Sub(totalSpace, usedTotal)
	}

	if hasEA {
		formalVal, _, fEmpty, err := parseISASignedInt64(req.FormalAddr)
		if err != nil {
			return ISAAddressingReport{}, fmt.Errorf("formal_addr 解析失败：%w", err)
		}
		if fEmpty {
			return ISAAddressingReport{}, fmt.Errorf("寻址方式 %q 需要提供 formal_addr", mode)
		}

		switch mode {
		case "direct", "直接寻址":
			expEA = maskAddrBits(formalVal, req.AddrBits)

		case "indirect", "间接寻址":
			if req.IndirectTargetValue != nil {
				targetVal, _, tEmpty, tErr := parseISASignedInt64(req.IndirectTargetValue)
				if tErr != nil || tEmpty {
					return ISAAddressingReport{}, fmt.Errorf("indirect_target_value 解析失败")
				}
				expEA = maskAddrBits(targetVal, req.AddrBits)
			} else if len(req.MemoryMap) > 0 {
				targetVal, found, lErr := lookupIndirectMemory(req.MemoryMap, maskAddrBits(formalVal, req.AddrBits))
				if lErr != nil {
					return ISAAddressingReport{}, lErr
				}
				if !found {
					return ISAAddressingReport{}, fmt.Errorf("memory_map 中未找到形式地址 0x%X 对应的单元", maskAddrBits(formalVal, req.AddrBits))
				}
				expEA = maskAddrBits(targetVal, req.AddrBits)
			} else {
				return ISAAddressingReport{}, fmt.Errorf("间接寻址必须提供 indirect_target_value 或 memory_map")
			}

		case "relative", "相对寻址":
			pcVal, _, pEmpty, pErr := parseISASignedInt64(req.PCValue)
			if pErr != nil || pEmpty {
				return ISAAddressingReport{}, fmt.Errorf("相对寻址必须提供有效的 pc_value")
			}
			relativePCVal = pcVal
			relativeDispVal = formalVal
			expEA = maskAddrBits(pcVal+req.PCIncrement+formalVal, req.AddrBits)
			if req.PCIncrement != 0 {
				hasPCIncTrap = true
				pcIncOmittedEA = maskAddrBits(pcVal+formalVal, req.AddrBits)
				pcIncOmittedHex = formatISAHex(pcIncOmittedEA, req.AddrBits)
			}

		case "base", "基址寻址":
			brVal, _, bEmpty, bErr := parseISASignedInt64(req.BaseRegValue)
			if bErr != nil || bEmpty {
				return ISAAddressingReport{}, fmt.Errorf("基址寻址必须提供有效的 base_reg_value")
			}
			expEA = maskAddrBits(brVal+formalVal, req.AddrBits)

		case "indexed", "变址寻址":
			ixVal, _, iEmpty, iErr := parseISASignedInt64(req.IndexRegValue)
			if iErr != nil || iEmpty {
				return ISAAddressingReport{}, fmt.Errorf("变址寻址必须提供有效的 index_reg_value")
			}
			expEA = maskAddrBits(ixVal+formalVal, req.AddrBits)

		default:
			return ISAAddressingReport{}, fmt.Errorf("不支持的 addressing_mode：%q（支持 direct/indirect/relative/base/indexed）", req.AddressingMode)
		}
		expEAHex = formatISAHex(expEA, req.AddrBits)
	}

	// 确定必答字段集合（固定基准分母，杜绝权重膨胀漏洞）
	reqSet := make(map[string]bool)
	if len(req.RequiredFields) > 0 {
		for _, f := range req.RequiredFields {
			reqSet[strings.ToLower(strings.TrimSpace(f))] = true
		}
	} else {
		if hasOpcode {
			reqSet["max_one_addr_count"] = true
			reqSet["max_zero_addr_count"] = true
			reqSet["remaining_opcodes"] = true
		}
		if hasEA {
			reqSet["ea_hex"] = true
		}
	}

	activeOrder := []string{
		"max_one_addr_count",
		"max_zero_addr_count",
		"remaining_opcodes",
		"ea_hex",
	}
	baseWeights := map[string]float64{
		"max_one_addr_count":  0.25,
		"max_zero_addr_count": 0.25,
		"remaining_opcodes":   0.20,
		"ea_hex":              0.30,
	}

	activeFields := make([]string, 0, len(activeOrder))
	totalWeight := 0.0
	for _, f := range activeOrder {
		if !reqSet[f] {
			continue
		}
		switch f {
		case "max_one_addr_count", "max_zero_addr_count", "remaining_opcodes":
			if !hasOpcode {
				continue
			}
		case "ea_hex":
			if !hasEA {
				continue
			}
		}
		activeFields = append(activeFields, f)
		totalWeight += baseWeights[f]
	}
	if len(activeFields) == 0 || totalWeight <= 0 {
		return ISAAddressingReport{}, fmt.Errorf("未匹配到任何有效必答校验字段")
	}

	checks := make([]WeightedFieldCheck, 0, len(activeFields))
	errorTags := make([]string, 0)
	independentErrors := 0
	carryExemptions := 0
	ocrUncertainCount := 0
	earnedScore := 0.0

	for _, field := range activeFields {
		w := req.MaxScore * (baseWeights[field] / totalWeight)
		switch field {
		case "max_one_addr_count":
			expStr := expMaxOne.String()
			val, raw, empty, err := parsePagingBigInt(req.StudentMaxOneAddrCount)
			if empty {
				independentErrors++
				errorTags = append(errorTags, "max_one_addr_count_error")
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        field,
						Status:           StatusMissing,
						ExpectedStandard: strPtr(expStr),
						Deducted:         true,
						Message:          fmt.Sprintf("未作答最多可设计的一地址指令条数（标准应为 %s 条）。", expStr),
					},
					WeightPoints: w,
					EarnedPoints: 0,
				})
				continue
			}
			if err != nil {
				ocrUncertainCount++
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        field,
						Status:           StatusOCRUncertain,
						ExpectedStandard: strPtr(expStr),
						Actual:           strPtr(raw),
						Deducted:         false,
						Message:          fmt.Sprintf("一地址指令上限作答 %q 无法解析（疑似 OCR 噪声），暂不扣分并转人工复核。", raw),
					},
					WeightPoints: w,
					EarnedPoints: w,
				})
				continue
			}
			if val.Cmp(expMaxOne) == 0 {
				earnedScore += w
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        field,
						Status:           StatusExactMatch,
						ExpectedStandard: strPtr(expStr),
						Actual:           strPtr(raw),
						Deducted:         false,
						Message:          fmt.Sprintf("一地址指令数量上限正确（%s 条）。", expStr),
					},
					WeightPoints: w,
					EarnedPoints: w,
				})
			} else {
				independentErrors++
				errorTags = append(errorTags, "max_one_addr_count_error")
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        field,
						Status:           StatusIndependentError,
						ExpectedStandard: strPtr(expStr),
						Actual:           strPtr(raw),
						Deducted:         true,
						Message:          fmt.Sprintf("一地址指令数量上限错误：标准为 %s 条，学生答 %s 条。", expStr, val.String()),
					},
					WeightPoints: w,
					EarnedPoints: 0,
				})
			}

		case "max_zero_addr_count":
			expStr := expMaxZero.String()
			val, raw, empty, err := parsePagingBigInt(req.StudentMaxZeroAddrCount)
			if empty {
				independentErrors++
				errorTags = append(errorTags, "max_zero_addr_count_error")
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        field,
						Status:           StatusMissing,
						ExpectedStandard: strPtr(expStr),
						Deducted:         true,
						Message:          fmt.Sprintf("未作答最多可设计的零地址指令条数（标准应为 %s 条）。", expStr),
					},
					WeightPoints: w,
					EarnedPoints: 0,
				})
				continue
			}
			if err != nil {
				ocrUncertainCount++
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        field,
						Status:           StatusOCRUncertain,
						ExpectedStandard: strPtr(expStr),
						Actual:           strPtr(raw),
						Deducted:         false,
						Message:          fmt.Sprintf("零地址指令上限作答 %q 无法解析（疑似 OCR 噪声），暂不扣分并转人工复核。", raw),
					},
					WeightPoints: w,
					EarnedPoints: w,
				})
				continue
			}
			if val.Cmp(expMaxZero) == 0 {
				earnedScore += w
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        field,
						Status:           StatusExactMatch,
						ExpectedStandard: strPtr(expStr),
						Actual:           strPtr(raw),
						Deducted:         false,
						Message:          fmt.Sprintf("零地址指令数量上限正确（%s 条）。", expStr),
					},
					WeightPoints: w,
					EarnedPoints: w,
				})
			} else {
				independentErrors++
				errorTags = append(errorTags, "max_zero_addr_count_error")
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        field,
						Status:           StatusIndependentError,
						ExpectedStandard: strPtr(expStr),
						Actual:           strPtr(raw),
						Deducted:         true,
						Message:          fmt.Sprintf("零地址指令数量上限错误：标准为 %s 条，学生答 %s 条。", expStr, val.String()),
					},
					WeightPoints: w,
					EarnedPoints: 0,
				})
			}

		case "remaining_opcodes":
			expStr := expRemaining.String()
			val, raw, empty, err := parsePagingBigInt(req.StudentRemainingOpcodes)
			if empty {
				independentErrors++
				errorTags = append(errorTags, "remaining_opcodes_error")
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        field,
						Status:           StatusMissing,
						ExpectedStandard: strPtr(expStr),
						Deducted:         true,
						Message:          fmt.Sprintf("未作答剩余操作码数量（标准应为 %s）。", expStr),
					},
					WeightPoints: w,
					EarnedPoints: 0,
				})
				continue
			}
			if err != nil {
				ocrUncertainCount++
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        field,
						Status:           StatusOCRUncertain,
						ExpectedStandard: strPtr(expStr),
						Actual:           strPtr(raw),
						Deducted:         false,
						Message:          fmt.Sprintf("剩余操作码作答 %q 无法解析（疑似 OCR 噪声），暂不扣分并转人工复核。", raw),
					},
					WeightPoints: w,
					EarnedPoints: w,
				})
				continue
			}
			if val.Cmp(expRemaining) == 0 {
				earnedScore += w
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        field,
						Status:           StatusExactMatch,
						ExpectedStandard: strPtr(expStr),
						Actual:           strPtr(raw),
						Deducted:         false,
						Message:          fmt.Sprintf("剩余操作码数量正确（%s）。", expStr),
					},
					WeightPoints: w,
					EarnedPoints: w,
				})
			} else {
				independentErrors++
				errorTags = append(errorTags, "remaining_opcodes_error")
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        field,
						Status:           StatusIndependentError,
						ExpectedStandard: strPtr(expStr),
						Actual:           strPtr(raw),
						Deducted:         true,
						Message:          fmt.Sprintf("剩余操作码数量错误：标准为 %s，学生答 %s。", expStr, val.String()),
					},
					WeightPoints: w,
					EarnedPoints: 0,
				})
			}

		case "ea_hex":
			val, raw, empty, err := parsePagingHexUint64(req.StudentEAHex)
			if empty {
				independentErrors++
				errorTags = append(errorTags, "ea_hex_error")
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        field,
						Status:           StatusMissing,
						ExpectedStandard: strPtr(expEAHex),
						Deducted:         true,
						Message:          fmt.Sprintf("未作答有效地址 EA（标准应为 %s）。", expEAHex),
					},
					WeightPoints: w,
					EarnedPoints: 0,
				})
				continue
			}
			if err != nil {
				ocrUncertainCount++
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        field,
						Status:           StatusOCRUncertain,
						ExpectedStandard: strPtr(expEAHex),
						Actual:           strPtr(raw),
						Deducted:         false,
						Message:          fmt.Sprintf("有效地址 EA 作答 %q 无法解析（疑似 OCR 噪声），暂不扣分并转人工复核。", raw),
					},
					WeightPoints: w,
					EarnedPoints: w,
				})
				continue
			}
			stuMasked := val
			if req.AddrBits > 0 && req.AddrBits < 64 {
				stuMasked = val & ((uint64(1) << uint(req.AddrBits)) - 1)
			}
			if stuMasked == expEA {
				earnedScore += w
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        field,
						Status:           StatusExactMatch,
						ExpectedStandard: strPtr(expEAHex),
						Actual:           strPtr(raw),
						Deducted:         false,
						Message:          fmt.Sprintf("有效地址 EA 计算正确（%s）。", expEAHex),
					},
					WeightPoints: w,
					EarnedPoints: w,
				})
			} else if hasPCIncTrap && stuMasked == pcIncOmittedEA {
				independentErrors++
				errorTags = append(errorTags, "pc_increment_error")
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        field,
						Status:           StatusIndependentError,
						ExpectedStandard: strPtr(expEAHex),
						Actual:           strPtr(raw),
						Deducted:         true,
						Message:          fmt.Sprintf("相对寻址 PC 自增时机遗漏：学生按 PC(0x%X) + disp(%d) 得到 %s，遗漏了取指阶段 PC 自增量 %d（正确 EA 应为 %s）。", uint64(relativePCVal), relativeDispVal, pcIncOmittedHex, req.PCIncrement, expEAHex),
					},
					WeightPoints: w,
					EarnedPoints: 0,
				})
			} else {
				independentErrors++
				errorTags = append(errorTags, "ea_hex_error")
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        field,
						Status:           StatusIndependentError,
						ExpectedStandard: strPtr(expEAHex),
						Actual:           strPtr(raw),
						Deducted:         true,
						Message:          fmt.Sprintf("有效地址 EA 计算错误：标准为 %s，学生答 0x%X。", expEAHex, stuMasked),
					},
					WeightPoints: w,
					EarnedPoints: 0,
				})
			}
		}
	}

	suggested := round1(earnedScore)
	if suggested < 0 {
		suggested = 0
	}
	if suggested > req.MaxScore {
		suggested = req.MaxScore
	}

	needsAttention := ocrUncertainCount > 0 || carryExemptions > 0
	attentionReasons := make([]string, 0, 2)
	if ocrUncertainCount > 0 {
		attentionReasons = append(attentionReasons, fmt.Sprintf("存在 %d 处 OCR 存疑作答待人工复核", ocrUncertainCount))
	}
	if carryExemptions > 0 {
		attentionReasons = append(attentionReasons, fmt.Sprintf("触发 %d 处连带免扣", carryExemptions))
	}

	normTags := NormalizeErrorTags(errorTags)
	passed := independentErrors == 0 && ocrUncertainCount == 0

	summary := fmt.Sprintf(
		"指令格式与寻址方式验算完成：共核验 %d 项，独立错误 %d 处，连带免扣 %d 处，OCR 存疑 %d 处，建议得分 %.1f / %.1f。",
		len(checks), independentErrors, carryExemptions, ocrUncertainCount, suggested, req.MaxScore,
	)

	report := ISAAddressingReport{
		PluginID:                 ISAAddressingPluginID,
		PluginName:               ISAAddressingPluginName,
		Passed:                   passed,
		NeedsAttention:           needsAttention,
		AttentionReason:          strings.Join(attentionReasons, "；"),
		TotalIndependentErrors:   independentErrors,
		TotalCarryOverExemptions: carryExemptions,
		TotalOCRUncertain:        ocrUncertainCount,
		TotalScore:               req.MaxScore,
		SuggestedScore:           suggested,
		MaxScore:                 req.MaxScore,
		Summary:                  summary,
		ExpectedEAHex:            expEAHex,
		Checks:                   checks,
		ErrorTags:                normTags,
	}
	if expMaxOne != nil {
		report.ExpectedMaxOneAddrCount = expMaxOne.String()
	}
	if expMaxZero != nil {
		report.ExpectedMaxZeroAddrCount = expMaxZero.String()
	}
	if expRemaining != nil {
		report.ExpectedRemainingOpcodes = expRemaining.String()
	}
	return report, nil
}
