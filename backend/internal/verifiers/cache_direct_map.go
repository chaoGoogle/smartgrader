package verifiers

import (
	"fmt"
	"math"
	"math/bits"
	"strconv"
	"strings"
)

const (
	CacheDirectMapPluginID   = "cache_direct_map"
	CacheDirectMapPluginName = "Cache 地址结构与总容量位宽验算器"
)

// CacheBoxItem 表示三格 Cache 地址结构图中的单个标注框。
type CacheBoxItem struct {
	Label string `json:"label"`
	Bits  int    `json:"bits"`
}

// CacheDirectMapRequest 保存 Cache 直接映射题目参数及学生作答。
type CacheDirectMapRequest struct {
	MainMemAddrBits       int            `json:"main_mem_addr_bits"`
	WordSizeBits          int            `json:"word_size_bits"`
	WordsPerBlock         int            `json:"words_per_block"`
	CacheDataWords        int            `json:"cache_data_words"`
	AddressingMode        string         `json:"addressing_mode,omitempty"`
	WriteBack             bool           `json:"write_back"`
	HasReplacementBits    bool           `json:"has_replacement_bits"`
	DiagramAsScoringPoint bool           `json:"diagram_as_scoring_point"`
	MaxScore              float64        `json:"max_score"`
	StudentBoxes          []CacheBoxItem `json:"student_boxes"`
	StudentTagBits        *int           `json:"student_tag_bits,omitempty"`
	StudentIndexBits      *int           `json:"student_index_bits,omitempty"`
	StudentOffsetBits     *int           `json:"student_offset_bits,omitempty"`
	StudentTagEntryBits   *int           `json:"student_tag_entry_bits,omitempty"`
	StudentTotalCapacity  any            `json:"student_total_capacity,omitempty"`
	StudentAddress        *int64         `json:"student_address,omitempty"`
	StudentAddrTag        *int64         `json:"student_addr_tag,omitempty"`
	StudentAddrIndex      *int64         `json:"student_addr_index,omitempty"`
	StudentAddrOffset     *int64         `json:"student_addr_offset,omitempty"`
}

func defaultCacheDirectMapRequest() CacheDirectMapRequest {
	return CacheDirectMapRequest{
		MainMemAddrBits:       32,
		WordSizeBits:          32,
		WordsPerBlock:         4,
		CacheDataWords:        4096,
		AddressingMode:        "byte",
		WriteBack:             true,
		HasReplacementBits:    false,
		DiagramAsScoringPoint: true,
		MaxScore:              25.0,
	}
}

// WeightedFieldCheck 在 FieldCheckResult 基础上附加折算后的分值权重与实得分。
type WeightedFieldCheck struct {
	FieldCheckResult
	WeightPoints float64 `json:"weight_points"`
	EarnedPoints float64 `json:"earned_points"`
}

func scaleWeights(nominals []float64, maxScore float64) []float64 {
	out := make([]float64, len(nominals))
	if len(nominals) == 0 || math.IsNaN(maxScore) || math.IsInf(maxScore, 0) || maxScore <= 0 {
		return out
	}
	totalNominal := 0.0
	for _, w := range nominals {
		if w > 0 {
			totalNominal += w
		}
	}
	if totalNominal <= 0 {
		return out
	}
	target := round1(maxScore)
	if len(nominals) == 1 {
		out[0] = target
		return out
	}
	prefix := 0.0
	for i := 0; i < len(nominals)-1; i++ {
		w := round1(nominals[i] * target / totalNominal)
		out[i] = w
		prefix += w
	}
	if prefix > target {
		prefix = 0.0
		for i := 0; i < len(nominals)-1; i++ {
			w := math.Floor(nominals[i]*target/totalNominal*10) / 10
			out[i] = w
			prefix += w
		}
	}
	out[len(nominals)-1] = math.Max(0.0, round1(target-prefix))
	return out
}

// CacheDirectMapReport 是 Cache 直接映射验算器的完整报告结构。
type CacheDirectMapReport struct {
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
	ExpectedTagBits          int                  `json:"expected_tag_bits"`
	ExpectedIndexBits        int                  `json:"expected_index_bits"`
	ExpectedOffsetBits       int                  `json:"expected_offset_bits"`
	ExpectedTagEntryBits     int                  `json:"expected_tag_entry_bits"`
	ExpectedTotalBits        int64                `json:"expected_total_bits"`
	ExpectedTotalKbitsLabel  string               `json:"expected_total_kbits_label"`
	Checks                   []WeightedFieldCheck `json:"checks"`
	ErrorTags                []string             `json:"error_tags,omitempty"`
}

func classifyBoxRole(label string) string {
	s := strings.ToLower(strings.TrimSpace(label))
	if strings.Contains(s, "块内") || strings.Contains(s, "字块内") || strings.Contains(s, "offset") || strings.Contains(s, "偏移") {
		return "offset"
	}
	// 优先识别 Cache 行号/索引类描述（如 "主存块在Cache中的行号"、"Cache字块标记"、"行号"），避免被 "主存" 误归入 tag。
	if strings.Contains(s, "cache") || strings.Contains(s, "行号") || strings.Contains(s, "index") || strings.Contains(s, "组号") || strings.Contains(s, "槽号") {
		return "index"
	}
	// 其次识别主存高位标记（如 "主存块号"、"主存字块标记"、"区号"、"Tag"）。
	if strings.Contains(s, "主存") || strings.Contains(s, "tag") || strings.Contains(s, "区号") || strings.Contains(s, "标记") {
		return "tag"
	}
	if strings.Contains(s, "块号") || strings.Contains(s, "字块号") {
		return "index"
	}
	return "unknown"
}

func formatOptInt(v *int) string {
	if v == nil {
		return "None"
	}
	return strconv.Itoa(*v)
}

func formatOptInt64(v *int64) string {
	if v == nil {
		return "未填"
	}
	return strconv.FormatInt(*v, 10)
}

func formatBoxesActual(boxes []CacheBoxItem) string {
	parts := make([]string, len(boxes))
	for i, b := range boxes {
		parts[i] = fmt.Sprintf("(%q, %d)", b.Label, b.Bits)
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

// VerifyCacheDirectMap 验算 Cache 直接映射的地址位宽、三格地址框、每行标记项位宽、总容量与主存地址分解。
func VerifyCacheDirectMap(req CacheDirectMapRequest) (*CacheDirectMapReport, error) {
	if math.IsNaN(req.MaxScore) || math.IsInf(req.MaxScore, 0) || req.MaxScore < 0 {
		req.MaxScore = 0
	}
	if req.MainMemAddrBits <= 0 || req.MainMemAddrBits > 64 {
		return nil, fmt.Errorf("主存地址位宽(%d)必须为 1~64 之间的正整数", req.MainMemAddrBits)
	}
	if req.WordsPerBlock <= 0 || req.WordSizeBits <= 0 || req.CacheDataWords <= 0 {
		return nil, fmt.Errorf("Cache 块大小、字长与总字数必须为正整数")
	}
	if req.CacheDataWords%req.WordsPerBlock != 0 {
		return nil, fmt.Errorf("Cache 总字数无法整除每块字数换算为行数")
	}

	addrMode := strings.ToLower(strings.TrimSpace(req.AddressingMode))
	if addrMode == "" {
		addrMode = "byte"
	}
	if addrMode != "byte" && addrMode != "word" {
		return nil, fmt.Errorf("addressing_mode 必须为 byte 或 word，当前为 %q", req.AddressingMode)
	}

	var (
		expOffset  int
		offsetMask uint64
	)
	if addrMode == "word" {
		// 按字编址：块内偏移位数仅由每块字数决定。
		if (req.WordsPerBlock & (req.WordsPerBlock - 1)) != 0 {
			return nil, fmt.Errorf("按字编址时每块字数 %d 必须为 2 的正整数次幂", req.WordsPerBlock)
		}
		expOffset = bits.Len(uint(req.WordsPerBlock)) - 1
		offsetMask = uint64(req.WordsPerBlock - 1)
	} else {
		// 按字节编址：块内偏移位数由每块字节数决定。
		if (req.WordsPerBlock*req.WordSizeBits)%8 != 0 {
			return nil, fmt.Errorf("Cache 参数无法整除换算为字节")
		}
		blockBytes := (req.WordsPerBlock * req.WordSizeBits) / 8
		if blockBytes <= 0 || (blockBytes&(blockBytes-1)) != 0 {
			return nil, fmt.Errorf("块大小 %dB 必须为 2 的正整数次幂", blockBytes)
		}
		expOffset = bits.Len(uint(blockBytes)) - 1
		offsetMask = uint64(blockBytes - 1)
	}

	cacheLines := req.CacheDataWords / req.WordsPerBlock
	if cacheLines <= 0 || (cacheLines&(cacheLines-1)) != 0 {
		return nil, fmt.Errorf("Cache 行数 %d 必须为 2 的正整数次幂", cacheLines)
	}

	expIndex := bits.Len(uint(cacheLines)) - 1
	expTag := req.MainMemAddrBits - expIndex - expOffset
	if expTag < 0 {
		return nil, fmt.Errorf("主存地址位宽(%d)小于 Cache 索引与块内偏移之和(%d)", req.MainMemAddrBits, expIndex+expOffset)
	}

	dirtyBits := 0
	if req.WriteBack {
		dirtyBits = 1
	}
	// 直接映射默认无替换位；仅当调用方显式指定 HasReplacementBits 时保留兼容计入 1 位。
	replBits := 0
	if req.HasReplacementBits {
		replBits = 1
	}
	expEntryBits := expTag + 1 + dirtyBits + replBits
	dataBits := int64(req.CacheDataWords) * int64(req.WordSizeBits)
	tagArrayBits := int64(cacheLines) * int64(expEntryBits)
	expTotalBits := dataBits + tagArrayBits

	boxMap := make(map[string]int, 3)
	boxRoles := make([]string, 0, len(req.StudentBoxes))
	for _, box := range req.StudentBoxes {
		role := classifyBoxRole(box.Label)
		boxRoles = append(boxRoles, role)
		if role != "unknown" {
			boxMap[role] = box.Bits
		}
	}

	effTag := req.StudentTagBits
	if effTag == nil {
		if v, ok := boxMap["tag"]; ok {
			vv := v
			effTag = &vv
		}
	}
	effIndex := req.StudentIndexBits
	if effIndex == nil {
		if v, ok := boxMap["index"]; ok {
			vv := v
			effIndex = &vv
		}
	}
	effOffset := req.StudentOffsetBits
	if effOffset == nil {
		if v, ok := boxMap["offset"]; ok {
			vv := v
			effOffset = &vv
		}
	}

	nominals := make([]float64, 0, 5)
	if req.DiagramAsScoringPoint {
		nominals = append(nominals, 5.0)
	}
	nominals = append(nominals, 8.0, 6.0, 6.0)
	if req.StudentAddress != nil {
		nominals = append(nominals, 4.0)
	}
	scaledWeights := scaleWeights(nominals, req.MaxScore)
	wIdx := 0
	nextWeight := func() float64 {
		w := scaledWeights[wIdx]
		wIdx++
		return w
	}

	checks := make([]WeightedFieldCheck, 0, len(nominals))
	errorTags := make([]string, 0, len(nominals))
	independentErrors := 0
	carryExemptions := 0
	ocrUncertain := 0
	totalEarned := 0.0

	// 1. 三格地址结构框核对：若三框顺序与标注均正确且框内数值与学生自算位宽一致，则仅在 address_bit_widths 扣分，避免双重扣分。
	if req.DiagramAsScoringPoint {
		w := nextWeight()
		boxOrderOK := len(boxRoles) == 3 && boxRoles[0] == "tag" && boxRoles[1] == "index" && boxRoles[2] == "offset"
		tagV, hasTag := boxMap["tag"]
		idxV, hasIdx := boxMap["index"]
		offV, hasOff := boxMap["offset"]
		boxValsOK := hasTag && hasIdx && hasOff && tagV == expTag && idxV == expIndex && offV == expOffset
		boxMatchesDerived := hasTag && hasIdx && hasOff &&
			effTag != nil && effIndex != nil && effOffset != nil &&
			tagV == *effTag && idxV == *effIndex && offV == *effOffset
		if boxOrderOK && boxValsOK {
			totalEarned += w
			checks = append(checks, WeightedFieldCheck{
				FieldCheckResult: FieldCheckResult{
					FieldName:        "three_box_diagram",
					Status:           StatusExactMatch,
					ExpectedStandard: strPtr(fmt.Sprintf("%d|%d|%d", expTag, expIndex, expOffset)),
					Actual:           strPtr(fmt.Sprintf("%d|%d|%d", tagV, idxV, offV)),
					Deducted:         false,
					Message:          "三格地址结构框顺序与位宽标注完全正确",
				},
				WeightPoints: w,
				EarnedPoints: w,
			})
		} else if boxOrderOK && boxMatchesDerived {
			// 三格框结构与顺序完全正确，位宽偏差由 address_bit_widths 单独扣分，此处连带免扣避免双重扣分。
			carryExemptions++
			totalEarned += w
			checks = append(checks, WeightedFieldCheck{
				FieldCheckResult: FieldCheckResult{
					FieldName:         "three_box_diagram",
					Status:            StatusCarryOverExempt,
					ExpectedStandard:  strPtr(fmt.Sprintf("%d|%d|%d", expTag, expIndex, expOffset)),
					ExpectedCarryOver: strPtr(fmt.Sprintf("%d|%d|%d", tagV, idxV, offV)),
					Actual:            strPtr(fmt.Sprintf("%d|%d|%d", tagV, idxV, offV)),
					Deducted:          false,
					Message:           "三格地址结构框顺序与标注正确，框内位宽随地址位宽推导连带一致，免重复扣分",
				},
				WeightPoints: w,
				EarnedPoints: w,
			})
		} else {
			independentErrors++
			errorTags = appendUniqueTag(errorTags, "three_box_diagram_error")
			checks = append(checks, WeightedFieldCheck{
				FieldCheckResult: FieldCheckResult{
					FieldName:        "three_box_diagram",
					Status:           StatusIndependentError,
					ExpectedStandard: strPtr(fmt.Sprintf("Tag(%d)|Index(%d)|Offset(%d)", expTag, expIndex, expOffset)),
					Actual:           strPtr(formatBoxesActual(req.StudentBoxes)),
					Deducted:         true,
					Message:          "三格地址结构框缺失、顺序错误或框内位数与推导值不符",
				},
				WeightPoints: w,
				EarnedPoints: 0.0,
			})
		}
	}

	// 2. 地址三位宽核对。
	{
		w := nextWeight()
		if effTag != nil && effIndex != nil && effOffset != nil &&
			*effTag == expTag && *effIndex == expIndex && *effOffset == expOffset {
			totalEarned += w
			checks = append(checks, WeightedFieldCheck{
				FieldCheckResult: FieldCheckResult{
					FieldName:        "address_bit_widths",
					Status:           StatusExactMatch,
					ExpectedStandard: strPtr(fmt.Sprintf("Tag=%d, Index=%d, Offset=%d", expTag, expIndex, expOffset)),
					Actual:           strPtr(fmt.Sprintf("Tag=%d, Index=%d, Offset=%d", *effTag, *effIndex, *effOffset)),
					Deducted:         false,
					Message:          "地址三位宽推导准确",
				},
				WeightPoints: w,
				EarnedPoints: w,
			})
		} else {
			independentErrors++
			if effOffset == nil || *effOffset != expOffset {
				errorTags = appendUniqueTag(errorTags, "offset_error")
			}
			if effIndex == nil || *effIndex != expIndex {
				errorTags = appendUniqueTag(errorTags, "index_bits_error")
			}
			if effTag == nil || *effTag != expTag {
				errorTags = appendUniqueTag(errorTags, "tag_error")
			}
			checks = append(checks, WeightedFieldCheck{
				FieldCheckResult: FieldCheckResult{
					FieldName:        "address_bit_widths",
					Status:           StatusIndependentError,
					ExpectedStandard: strPtr(fmt.Sprintf("Tag=%d, Index=%d, Offset=%d", expTag, expIndex, expOffset)),
					Actual:           strPtr(fmt.Sprintf("Tag=%s, Index=%s, Offset=%s", formatOptInt(effTag), formatOptInt(effIndex), formatOptInt(effOffset))),
					Deducted:         true,
					Message:          "地址位宽推导存在错误",
				},
				WeightPoints: w,
				EarnedPoints: 0.0,
			})
		}
	}

	// 3. 每行标记项位宽核对（含回写脏位漏加检测）。
	missedDirtyBit := false
	stuEntryBits := req.StudentTagEntryBits
	if stuEntryBits != nil && *stuEntryBits <= 0 {
		stuEntryBits = nil
	}
	{
		w := nextWeight()
		if stuEntryBits == nil {
			independentErrors++
			errorTags = appendUniqueTag(errorTags, "tag_entry_bits_error")
			checks = append(checks, WeightedFieldCheck{
				FieldCheckResult: FieldCheckResult{
					FieldName:        "tag_entry_bits",
					Status:           StatusMissing,
					ExpectedStandard: strPtr(strconv.Itoa(expEntryBits)),
					Deducted:         true,
					Message:          fmt.Sprintf("未给出每行标记项位宽（应为 %d 位/行）", expEntryBits),
				},
				WeightPoints: w,
				EarnedPoints: 0.0,
			})
		} else if *stuEntryBits == expEntryBits {
			totalEarned += w
			checks = append(checks, WeightedFieldCheck{
				FieldCheckResult: FieldCheckResult{
					FieldName:        "tag_entry_bits",
					Status:           StatusExactMatch,
					ExpectedStandard: strPtr(strconv.Itoa(expEntryBits)),
					Actual:           strPtr(strconv.Itoa(*stuEntryBits)),
					Deducted:         false,
					Message:          fmt.Sprintf("每行标记项 %d 位（含有效位与回写脏位）正确", expEntryBits),
				},
				WeightPoints: w,
				EarnedPoints: w,
			})
		} else if req.WriteBack && *stuEntryBits == expEntryBits-1 {
			missedDirtyBit = true
			independentErrors++
			errorTags = appendUniqueTag(errorTags, "missed_dirty_bit")
			deduct := round1(w * (4.0 / 6.0))
			earned := math.Max(0.0, round1(w-deduct))
			totalEarned += earned
			checks = append(checks, WeightedFieldCheck{
				FieldCheckResult: FieldCheckResult{
					FieldName:        "tag_entry_bits",
					Status:           StatusIndependentError,
					ExpectedStandard: strPtr(strconv.Itoa(expEntryBits)),
					Actual:           strPtr(strconv.Itoa(*stuEntryBits)),
					Deducted:         true,
					Message:          fmt.Sprintf("漏加回写脏位（实算 %d 位/行，应为 %d 位/行）", *stuEntryBits, expEntryBits),
				},
				WeightPoints: w,
				EarnedPoints: earned,
			})
		} else {
			independentErrors++
			errorTags = appendUniqueTag(errorTags, "tag_entry_bits_error")
			checks = append(checks, WeightedFieldCheck{
				FieldCheckResult: FieldCheckResult{
					FieldName:        "tag_entry_bits",
					Status:           StatusIndependentError,
					ExpectedStandard: strPtr(strconv.Itoa(expEntryBits)),
					Actual:           strPtr(strconv.Itoa(*stuEntryBits)),
					Deducted:         true,
					Message:          fmt.Sprintf("每行标记项位宽错误（应为 %d 位/行）", expEntryBits),
				},
				WeightPoints: w,
				EarnedPoints: 0.0,
			})
		}
	}

	// 4. 总容量核对（支持 148K位 / 18.5KB 等价换算、OCR 存疑保护及基于学生每行标记项位宽的连带免扣）。
	expKbitsLabel := FormatCapacityLabel(expTotalBits)
	effEntryForCarry := expEntryBits
	if stuEntryBits != nil {
		effEntryForCarry = *stuEntryBits
	}
	carryTotalBits := dataBits + int64(cacheLines)*int64(effEntryForCarry)

	{
		w := nextWeight()
		if req.StudentTotalCapacity == nil {
			independentErrors++
			errorTags = appendUniqueTag(errorTags, "total_capacity_error")
			checks = append(checks, WeightedFieldCheck{
				FieldCheckResult: FieldCheckResult{
					FieldName:        "total_capacity",
					Status:           StatusMissing,
					ExpectedStandard: strPtr(expKbitsLabel),
					Deducted:         true,
					Message:          fmt.Sprintf("未给出总容量（标准答案 %s）", expKbitsLabel),
				},
				WeightPoints: w,
				EarnedPoints: 0.0,
			})
		} else {
			capStr := fmt.Sprintf("%v", req.StudentTotalCapacity)
			stuBits, err := ParseCapacityToBits(req.StudentTotalCapacity, req.WordSizeBits)
			if err != nil {
				// 无法自动解析的表达式按 OCR 存疑处理：暂不扣分，标红转人工核对。
				ocrUncertain++
				totalEarned += w
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        "total_capacity",
						Status:           StatusOCRUncertain,
						ExpectedStandard: strPtr(expKbitsLabel),
						Actual:           strPtr(capStr),
						Deducted:         false,
						Message:          fmt.Sprintf("学生总容量表达式 %q 无法自动解析，暂不扣分，请教师目视核对（标准答案 %s）", capStr, expKbitsLabel),
					},
					WeightPoints: w,
					EarnedPoints: w,
				})
			} else if stuBits == expTotalBits {
				totalEarned += w
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        "total_capacity",
						Status:           StatusExactMatch,
						ExpectedStandard: strPtr(expKbitsLabel),
						Actual:           strPtr(capStr),
						Deducted:         false,
						Message:          fmt.Sprintf("总容量核算正确（等价 %s）", expKbitsLabel),
					},
					WeightPoints: w,
					EarnedPoints: w,
				})
			} else if stuEntryBits != nil && *stuEntryBits != expEntryBits && stuBits == carryTotalBits {
				// 触发连带免扣且 Deducted=false 时全额保留该项权重，不再扣减 1/3。
				carryExemptions++
				totalEarned += w
				carryLabel := FormatCapacityLabel(carryTotalBits)
				msg := fmt.Sprintf("受每行标记项位宽（实算 %d 位/行）连带影响算得 %s，总容量公式正确，触发连带免扣", *stuEntryBits, carryLabel)
				if missedDirtyBit {
					msg = fmt.Sprintf("受漏加脏位连带影响算得 %s，总容量公式正确，触发连带免扣", carryLabel)
				}
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:         "total_capacity",
						Status:            StatusCarryOverExempt,
						ExpectedStandard:  strPtr(expKbitsLabel),
						ExpectedCarryOver: strPtr(carryLabel),
						Actual:            strPtr(capStr),
						Deducted:          false,
						Message:           msg,
					},
					WeightPoints: w,
					EarnedPoints: w,
				})
			} else {
				independentErrors++
				errorTags = appendUniqueTag(errorTags, "total_capacity_error")
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        "total_capacity",
						Status:           StatusIndependentError,
						ExpectedStandard: strPtr(expKbitsLabel),
						Actual:           strPtr(capStr),
						Deducted:         true,
						Message:          fmt.Sprintf("总容量错误（应为 %s）", expKbitsLabel),
					},
					WeightPoints: w,
					EarnedPoints: 0.0,
				})
			}
		}
	}

	// 5. 可选主存地址分解与越界核对：需三项均非 nil 且全部匹配才判 exact_match，部分缺失按比例扣分。
	if req.StudentAddress != nil {
		w := nextWeight()
		addr := *req.StudentAddress
		outOfBounds := addr < 0
		var upper uint64
		if req.MainMemAddrBits > 0 && req.MainMemAddrBits < 64 {
			upper = uint64(1) << uint(req.MainMemAddrBits)
			if addr >= 0 && uint64(addr) >= upper {
				outOfBounds = true
			}
		}
		if outOfBounds {
			independentErrors++
			errorTags = appendUniqueTag(errorTags, "address_decomposition_error")
			rangeDesc := ">= 0"
			if upper > 0 {
				rangeDesc = fmt.Sprintf("0 ~ %d", upper-1)
			}
			checks = append(checks, WeightedFieldCheck{
				FieldCheckResult: FieldCheckResult{
					FieldName:        "address_decomposition",
					Status:           StatusIndependentError,
					ExpectedStandard: strPtr(rangeDesc),
					Actual:           strPtr(strconv.FormatInt(addr, 10)),
					Deducted:         true,
					Message:          fmt.Sprintf("主存地址 %d 越界（%d 位地址应落在 %s）", addr, req.MainMemAddrBits, rangeDesc),
				},
				WeightPoints: w,
				EarnedPoints: 0.0,
			})
		} else {
			offVal := uint64(addr) & offsetMask
			idxVal := (uint64(addr) >> uint(expOffset)) & uint64(cacheLines-1)
			tagVal := uint64(addr) >> uint(expOffset+expIndex)
			decomp := fmt.Sprintf("Tag=%d, Index=%d, Offset=%d", tagVal, idxVal, offVal)

			if req.StudentAddrTag == nil && req.StudentAddrIndex == nil && req.StudentAddrOffset == nil {
				// 未提供任何学生分解字段时不得循环自证判对，记为缺失待复核。
				independentErrors++
				errorTags = appendUniqueTag(errorTags, "address_decomposition_error")
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        "address_decomposition",
						Status:           StatusMissing,
						ExpectedStandard: strPtr(decomp),
						Deducted:         true,
						Message:          fmt.Sprintf("未提供地址 %d 的学生分解结果（标准答案：%s）", addr, decomp),
					},
					WeightPoints: w,
					EarnedPoints: 0.0,
				})
			} else {
				actualDesc := fmt.Sprintf("Tag=%s, Index=%s, Offset=%s",
					formatOptInt64(req.StudentAddrTag),
					formatOptInt64(req.StudentAddrIndex),
					formatOptInt64(req.StudentAddrOffset),
				)
				correctCount := 0
				missingCount := 0
				wrongCount := 0

				checkPart := func(stu *int64, exp uint64) {
					if stu == nil {
						missingCount++
					} else if *stu == int64(exp) {
						correctCount++
					} else {
						wrongCount++
					}
				}
				checkPart(req.StudentAddrTag, tagVal)
				checkPart(req.StudentAddrIndex, idxVal)
				checkPart(req.StudentAddrOffset, offVal)

				if correctCount == 3 && missingCount == 0 && wrongCount == 0 {
					totalEarned += w
					checks = append(checks, WeightedFieldCheck{
						FieldCheckResult: FieldCheckResult{
							FieldName:        "address_decomposition",
							Status:           StatusExactMatch,
							ExpectedStandard: strPtr(decomp),
							Actual:           strPtr(actualDesc),
							Deducted:         false,
							Message:          fmt.Sprintf("地址 %d 分解正确（%s）", addr, actualDesc),
						},
						WeightPoints: w,
						EarnedPoints: w,
					})
				} else if missingCount > 0 && wrongCount == 0 {
					// 部分缺失且已填项均正确：标记 StatusMissing 并按正确项比例计分，不给满分。
					independentErrors++
					errorTags = appendUniqueTag(errorTags, "address_decomposition_error")
					earned := math.Min(w, round1(w*float64(correctCount)/3.0))
					if earned >= w && w > 0 {
						earned = math.Max(0.0, round1(w-0.1))
					}
					totalEarned += earned
					checks = append(checks, WeightedFieldCheck{
						FieldCheckResult: FieldCheckResult{
							FieldName:        "address_decomposition",
							Status:           StatusMissing,
							ExpectedStandard: strPtr(decomp),
							Actual:           strPtr(actualDesc),
							Deducted:         true,
							Message:          fmt.Sprintf("地址 %d 分解部分缺失（答对 %d/3 项，标准答案：%s）", addr, correctCount, decomp),
						},
						WeightPoints: w,
						EarnedPoints: earned,
					})
				} else {
					independentErrors++
					errorTags = appendUniqueTag(errorTags, "address_decomposition_error")
					checks = append(checks, WeightedFieldCheck{
						FieldCheckResult: FieldCheckResult{
							FieldName:        "address_decomposition",
							Status:           StatusIndependentError,
							ExpectedStandard: strPtr(decomp),
							Actual:           strPtr(actualDesc),
							Deducted:         true,
							Message:          fmt.Sprintf("地址 %d 分解错误（期望 %s，实填 %s）", addr, decomp, actualDesc),
						},
						WeightPoints: w,
						EarnedPoints: 0.0,
					})
				}
			}
		}
	}

	suggested := math.Max(0.0, round1(totalEarned))
	if req.MaxScore > 0 {
		suggested = math.Min(round1(req.MaxScore), suggested)
	} else {
		suggested = 0.0
	}
	passed := independentErrors == 0 && ocrUncertain == 0
	attentionReason := ""
	if independentErrors > 0 && ocrUncertain > 0 {
		attentionReason = fmt.Sprintf("Cache 验算检出 %d 处独立错误，另有 %d 项存在 OCR 噪声待人工核对", independentErrors, ocrUncertain)
	} else if independentErrors > 0 {
		attentionReason = "Cache 位宽、地址分解或回写脏位待复核"
	} else if ocrUncertain > 0 {
		attentionReason = fmt.Sprintf("Cache 验算有 %d 项无法自动解析，暂不扣分，待人工核对", ocrUncertain)
	}

	return &CacheDirectMapReport{
		PluginID:                 CacheDirectMapPluginID,
		PluginName:               CacheDirectMapPluginName,
		Passed:                   passed,
		NeedsAttention:           !passed,
		AttentionReason:          attentionReason,
		TotalIndependentErrors:   independentErrors,
		TotalCarryOverExemptions: carryExemptions,
		TotalOCRUncertain:        ocrUncertain,
		TotalScore:               suggested,
		SuggestedScore:           suggested,
		MaxScore:                 req.MaxScore,
		Summary: fmt.Sprintf(
			"Cache 直接映射验算完成：标准位宽 %d|%d|%d，总容量 %s，建议得分 %s/%s。",
			expTag, expIndex, expOffset, expKbitsLabel,
			formatFloatCompact(suggested), formatFloatCompact(req.MaxScore),
		),
		ExpectedTagBits:         expTag,
		ExpectedIndexBits:       expIndex,
		ExpectedOffsetBits:      expOffset,
		ExpectedTagEntryBits:    expEntryBits,
		ExpectedTotalBits:       expTotalBits,
		ExpectedTotalKbitsLabel: expKbitsLabel,
		Checks:                  checks,
		ErrorTags:               NormalizeErrorTags(errorTags),
	}, nil
}
