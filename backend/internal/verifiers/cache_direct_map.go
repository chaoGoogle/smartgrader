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

// CacheBoxItem represents one labeled box in the 3-box Cache address diagram.
type CacheBoxItem struct {
	Label string `json:"label"`
	Bits  int    `json:"bits"`
}

// CacheDirectMapRequest holds Cache parameters and student answers for direct-mapping verification.
type CacheDirectMapRequest struct {
	MainMemAddrBits       int            `json:"main_mem_addr_bits"`
	WordSizeBits          int            `json:"word_size_bits"`
	WordsPerBlock         int            `json:"words_per_block"`
	CacheDataWords        int            `json:"cache_data_words"`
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
}

func defaultCacheDirectMapRequest() CacheDirectMapRequest {
	return CacheDirectMapRequest{
		MainMemAddrBits:       32,
		WordSizeBits:          32,
		WordsPerBlock:         4,
		CacheDataWords:        4096,
		WriteBack:             true,
		HasReplacementBits:    false,
		DiagramAsScoringPoint: true,
		MaxScore:              25.0,
	}
}

// WeightedFieldCheck extends FieldCheckResult with scaled item weight and earned points.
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

// CacheDirectMapReport is the full verification report for Cache direct-mapping questions.
type CacheDirectMapReport struct {
	PluginID                 string               `json:"plugin_id"`
	PluginName               string               `json:"plugin_name"`
	Passed                   bool                 `json:"passed"`
	NeedsAttention           bool                 `json:"needs_attention"`
	AttentionReason          string               `json:"attention_reason"`
	TotalIndependentErrors   int                  `json:"total_independent_errors"`
	TotalCarryOverExemptions int                  `json:"total_carry_over_exemptions"`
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
}

func classifyBoxRole(label string) string {
	s := strings.ToLower(strings.TrimSpace(label))
	if strings.Contains(s, "块内") || strings.Contains(s, "字块内") || strings.Contains(s, "offset") || strings.Contains(s, "偏移") {
		return "offset"
	}
	// 优先识别「主存块号/主存字块号/主存字块标记」等主存高位标记，避免被「块号」抢先归入 index。
	if strings.Contains(s, "主存") || strings.Contains(s, "tag") || strings.Contains(s, "区号") {
		return "tag"
	}
	if strings.Contains(s, "cache") || strings.Contains(s, "行号") || strings.Contains(s, "index") || strings.Contains(s, "组号") || strings.Contains(s, "块号") || strings.Contains(s, "字块号") || strings.Contains(s, "槽号") {
		return "index"
	}
	if strings.Contains(s, "标记") {
		return "tag"
	}
	return "unknown"
}

func formatOptInt(v *int) string {
	if v == nil {
		return "None"
	}
	return strconv.Itoa(*v)
}

func formatBoxesActual(boxes []CacheBoxItem) string {
	parts := make([]string, len(boxes))
	for i, b := range boxes {
		parts[i] = fmt.Sprintf("(%q, %d)", b.Label, b.Bits)
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

// VerifyCacheDirectMap verifies Cache direct-mapping address bit widths, 3-box diagram, tag entry width, and total capacity.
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
	if (req.WordsPerBlock*req.WordSizeBits)%8 != 0 || req.CacheDataWords%req.WordsPerBlock != 0 {
		return nil, fmt.Errorf("Cache 参数无法整除换算为字节与行数")
	}
	blockBytes := (req.WordsPerBlock * req.WordSizeBits) / 8
	cacheLines := req.CacheDataWords / req.WordsPerBlock
	if blockBytes <= 0 || (blockBytes&(blockBytes-1)) != 0 {
		return nil, fmt.Errorf("块大小 %dB 必须为 2 的正整数次幂", blockBytes)
	}
	if cacheLines <= 0 || (cacheLines&(cacheLines-1)) != 0 {
		return nil, fmt.Errorf("Cache 行数 %d 必须为 2 的正整数次幂", cacheLines)
	}

	expOffset := bits.Len(uint(blockBytes)) - 1
	expIndex := bits.Len(uint(cacheLines)) - 1
	expTag := req.MainMemAddrBits - expIndex - expOffset
	if expTag < 0 {
		return nil, fmt.Errorf("主存地址位宽(%d)小于 Cache 索引与块内偏移之和(%d)", req.MainMemAddrBits, expIndex+expOffset)
	}

	dirtyBits := 0
	if req.WriteBack {
		dirtyBits = 1
	}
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
	independentErrors := 0
	carryExemptions := 0
	totalEarned := 0.0

	// 1. Three-box diagram scoring point.
	if req.DiagramAsScoringPoint {
		w := nextWeight()
		boxOrderOK := len(boxRoles) == 3 && boxRoles[0] == "tag" && boxRoles[1] == "index" && boxRoles[2] == "offset"
		tagV, hasTag := boxMap["tag"]
		idxV, hasIdx := boxMap["index"]
		offV, hasOff := boxMap["offset"]
		boxValsOK := hasTag && hasIdx && hasOff && tagV == expTag && idxV == expIndex && offV == expOffset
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
		} else {
			independentErrors++
			checks = append(checks, WeightedFieldCheck{
				FieldCheckResult: FieldCheckResult{
					FieldName:        "three_box_diagram",
					Status:           StatusIndependentError,
					ExpectedStandard: strPtr(fmt.Sprintf("Tag(%d)|Index(%d)|Offset(%d)", expTag, expIndex, expOffset)),
					Actual:           strPtr(formatBoxesActual(req.StudentBoxes)),
					Deducted:         true,
					Message:          "三格地址结构框缺失、顺序错误或框内位数有误",
				},
				WeightPoints: w,
				EarnedPoints: 0.0,
			})
		}
	}

	// 2. Address bit widths.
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

	// 3. Tag entry width per line (with write-back dirty bit check).
	missedDirtyBit := false
	stuEntryBits := req.StudentTagEntryBits
	if stuEntryBits != nil && *stuEntryBits <= 0 {
		stuEntryBits = nil
	}
	{
		w := nextWeight()
		if stuEntryBits == nil {
			independentErrors++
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

	// 4. Total capacity check (supports 148K位 / 18.5KB equivalence & carry-over tolerance on missed dirty bit).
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
				independentErrors++
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        "total_capacity",
						Status:           StatusIndependentError,
						ExpectedStandard: strPtr(expKbitsLabel),
						Actual:           strPtr(capStr),
						Deducted:         true,
						Message:          fmt.Sprintf("学生总容量表达式 '%s' 无法自动解析，请教师目视核对（标准答案 %s）", capStr, expKbitsLabel),
					},
					WeightPoints: w,
					EarnedPoints: 0.0,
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
			} else if missedDirtyBit && stuBits == carryTotalBits {
				carryExemptions++
				deduct := round1(w * (2.0 / 6.0))
				earned := math.Max(0.0, round1(w-deduct))
				totalEarned += earned
				carryLabel := FormatCapacityLabel(carryTotalBits)
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:         "total_capacity",
						Status:            StatusCarryOverExempt,
						ExpectedStandard:  strPtr(expKbitsLabel),
						ExpectedCarryOver: strPtr(carryLabel),
						Actual:            strPtr(capStr),
						Deducted:          false,
						Message:           fmt.Sprintf("受漏加脏位连带影响算得 %s，总容量公式正确，触发连带容错保留步骤分", carryLabel),
					},
					WeightPoints: w,
					EarnedPoints: earned,
				})
			} else {
				independentErrors++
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

	// 5. Optional main memory address decomposition & bounds check.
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
			offVal := uint64(addr) & uint64(blockBytes-1)
			idxVal := (uint64(addr) >> uint(expOffset)) & uint64(cacheLines-1)
			tagVal := uint64(addr) >> uint(expOffset+expIndex)
			decomp := fmt.Sprintf("Tag=%d, Index=%d, Offset=%d", tagVal, idxVal, offVal)
			totalEarned += w
			checks = append(checks, WeightedFieldCheck{
				FieldCheckResult: FieldCheckResult{
					FieldName:        "address_decomposition",
					Status:           StatusExactMatch,
					ExpectedStandard: strPtr(decomp),
					Actual:           strPtr(decomp),
					Deducted:         false,
					Message:          fmt.Sprintf("地址 %d 分解：Tag=%d、行索引=%d、块内偏移=%d", addr, tagVal, idxVal, offVal),
				},
				WeightPoints: w,
				EarnedPoints: w,
			})
		}
	}

	suggested := math.Max(0.0, round1(totalEarned))
	if req.MaxScore > 0 {
		suggested = math.Min(round1(req.MaxScore), suggested)
	} else {
		suggested = 0.0
	}
	passed := independentErrors == 0
	attentionReason := ""
	if !passed {
		attentionReason = "Cache 位宽或回写脏位待复核"
	}

	return &CacheDirectMapReport{
		PluginID:                 CacheDirectMapPluginID,
		PluginName:               CacheDirectMapPluginName,
		Passed:                   passed,
		NeedsAttention:           !passed,
		AttentionReason:          attentionReason,
		TotalIndependentErrors:   independentErrors,
		TotalCarryOverExemptions: carryExemptions,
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
	}, nil
}
