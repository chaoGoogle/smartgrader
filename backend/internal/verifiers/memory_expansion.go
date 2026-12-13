package verifiers

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/bits"
	"strconv"
	"strings"
)

const (
	// MemoryExpansionPluginID 是主存字位扩展与译码地址区间验算器的插件标识。
	MemoryExpansionPluginID = "memory_expansion"
	// MemoryExpansionPluginName 是主存字位扩展与译码地址区间验算器的展示名称。
	MemoryExpansionPluginName = "主存字位扩展与译码地址区间验算器"
)

// MemoryExpansionRequest 保存主存字位扩展题目参数与学生作答字段。
type MemoryExpansionRequest struct {
	TargetWords             int64    `json:"target_words"`
	TargetWordBits          int      `json:"target_word_bits"`
	ChipWords               int64    `json:"chip_words"`
	ChipWordBits            int      `json:"chip_word_bits"`
	BaseAddress             any      `json:"base_address,omitempty"`
	AddressingMode          string   `json:"addressing_mode,omitempty"`
	RequiredFields          []string `json:"required_fields,omitempty"`
	MaxScore                float64  `json:"max_score"`
	AllowCarryOverTolerance bool     `json:"allow_carry_over_tolerance"`
	StudentWordGroups       *int     `json:"student_word_groups,omitempty"`
	StudentBitChipsPerGroup *int     `json:"student_bit_chips_per_group,omitempty"`
	StudentTotalChips       *int     `json:"student_total_chips,omitempty"`
	StudentChipAddrLines    *int     `json:"student_chip_addr_lines,omitempty"`
	StudentTotalAddrLines   *int     `json:"student_total_addr_lines,omitempty"`
	StudentDecoderInputs    *int     `json:"student_decoder_inputs,omitempty"`
	StudentGroupRanges      []string `json:"student_group_ranges,omitempty"`
}

// UnmarshalJSON 向后兼容旧前端参数别名（target_bits -> target_word_bits、chip_bits -> chip_word_bits、base_addr_hex -> base_address）。
func (r *MemoryExpansionRequest) UnmarshalJSON(data []byte) error {
	type alias MemoryExpansionRequest
	aux := struct {
		*alias
		TargetBitsAlias  *int `json:"target_bits,omitempty"`
		ChipBitsAlias    *int `json:"chip_bits,omitempty"`
		BaseAddrHexAlias any  `json:"base_addr_hex,omitempty"`
	}{
		alias: (*alias)(r),
	}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	if r.TargetWordBits == 0 && aux.TargetBitsAlias != nil {
		r.TargetWordBits = *aux.TargetBitsAlias
	}
	if r.ChipWordBits == 0 && aux.ChipBitsAlias != nil {
		r.ChipWordBits = *aux.ChipBitsAlias
	}
	if r.BaseAddress == nil && aux.BaseAddrHexAlias != nil {
		r.BaseAddress = aux.BaseAddrHexAlias
	}
	return nil
}

func defaultMemoryExpansionRequest() MemoryExpansionRequest {
	return MemoryExpansionRequest{
		AddressingMode:          "word",
		MaxScore:                20.0,
		AllowCarryOverTolerance: true,
	}
}

// MemoryExpansionReport 是主存字位扩展验算器的统一报告结构。
type MemoryExpansionReport struct {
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
	ExpectedWordGroups       int                  `json:"expected_word_groups"`
	ExpectedBitChipsPerGroup int                  `json:"expected_bit_chips_per_group"`
	ExpectedTotalChips       int                  `json:"expected_total_chips"`
	ExpectedChipAddrLines    int                  `json:"expected_chip_addr_lines"`
	ExpectedTotalAddrLines   int                  `json:"expected_total_addr_lines"`
	ExpectedDecoderInputs    int                  `json:"expected_decoder_inputs"`
	ExpectedGroupRanges      []string             `json:"expected_group_ranges"`
	Checks                   []WeightedFieldCheck `json:"checks"`
	ErrorTags                []string             `json:"error_tags,omitempty"`
}

// addrRange 表示归一化后的闭区间 [Start, End]。
type addrRange struct {
	Start uint64
	End   uint64
}

var errReversedAddrRange = errors.New("地址区间起始地址大于结束地址")

// parseHexAddressToken 将单个十六进制地址标记（支持 0x/0X 前缀、H/h 后缀或无前缀十六进制串）解析为 uint64。
func parseHexAddressToken(raw string) (uint64, error) {
	s := strings.TrimSpace(raw)
	s = strings.ReplaceAll(s, " ", "")
	s = strings.ReplaceAll(s, "_", "")
	s = strings.Trim(s, "[]()（）")
	if s == "" {
		return 0, fmt.Errorf("地址为空")
	}
	upper := strings.ToUpper(s)
	upper = strings.TrimPrefix(upper, "0X")
	upper = strings.TrimSuffix(upper, "H")
	if upper == "" {
		return 0, fmt.Errorf("地址格式非法：%q", raw)
	}
	val, err := strconv.ParseUint(upper, 16, 64)
	if err != nil {
		return 0, fmt.Errorf("无法解析十六进制地址 %q：%w", raw, err)
	}
	return val, nil
}

// parseAddrRange 归一化并解析地址区间字符串（支持 ~、～、-、–、—、－、至、到 分隔符，以及 0x / H 进制写法）。
func parseAddrRange(raw string) (addrRange, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return addrRange{}, fmt.Errorf("地址区间为空")
	}
	// 统一区间分隔符为 "~"，兼容常见中英文连字符与波浪线。
	repl := strings.NewReplacer(
		"～", "~",
		"—", "~",
		"–", "~",
		"－", "~",
		"-", "~",
		"至", "~",
		"到", "~",
	)
	norm := repl.Replace(s)
	parts := strings.Split(norm, "~")
	if len(parts) != 2 {
		return addrRange{}, fmt.Errorf("地址区间格式非法：%q", raw)
	}
	start, err1 := parseHexAddressToken(parts[0])
	end, err2 := parseHexAddressToken(parts[1])
	if err1 != nil || err2 != nil {
		return addrRange{}, fmt.Errorf("地址区间端点解析失败：%q", raw)
	}
	if start > end {
		return addrRange{}, fmt.Errorf("%w：%q", errReversedAddrRange, raw)
	}
	return addrRange{Start: start, End: end}, nil
}

// VerifyMemoryExpansion 对主存字位扩展片数、地址线根数、译码器输入位宽及各组地址区间执行确定性验算。
func VerifyMemoryExpansion(req MemoryExpansionRequest) (*MemoryExpansionReport, error) {
	if math.IsNaN(req.MaxScore) || math.IsInf(req.MaxScore, 0) || req.MaxScore < 0 {
		req.MaxScore = 0
	}
	if req.TargetWords <= 0 || req.TargetWordBits <= 0 || req.ChipWords <= 0 || req.ChipWordBits <= 0 {
		return nil, fmt.Errorf("主存与芯片的字数、字长必须均为正整数")
	}
	if req.TargetWords%req.ChipWords != 0 {
		return nil, fmt.Errorf("目标主存字数(%d)无法整除单片字数(%d)", req.TargetWords, req.ChipWords)
	}
	if req.TargetWordBits%req.ChipWordBits != 0 {
		return nil, fmt.Errorf("目标主存字长(%d)无法整除单片位宽(%d)", req.TargetWordBits, req.ChipWordBits)
	}
	if (req.ChipWords & (req.ChipWords - 1)) != 0 {
		return nil, fmt.Errorf("单片芯片字数(%d)必须为 2 的正整数次幂", req.ChipWords)
	}
	if (req.TargetWords & (req.TargetWords - 1)) != 0 {
		return nil, fmt.Errorf("目标主存字数(%d)必须为 2 的正整数次幂", req.TargetWords)
	}

	addrMode := strings.ToLower(strings.TrimSpace(req.AddressingMode))
	if addrMode == "" {
		addrMode = "word"
	}
	if addrMode != "word" && addrMode != "byte" {
		return nil, fmt.Errorf("addressing_mode 必须为 word 或 byte，当前为 %q", req.AddressingMode)
	}

	var bytesPerWord int64 = 1
	if addrMode == "byte" {
		if req.TargetWordBits%8 != 0 {
			return nil, fmt.Errorf("按字节编址时目标字长(%d)必须为 8 的整数倍", req.TargetWordBits)
		}
		bytesPerWord = int64(req.TargetWordBits / 8)
		if (bytesPerWord & (bytesPerWord - 1)) != 0 {
			return nil, fmt.Errorf("按字节编址时每字字节数(%d)必须为 2 的正整数次幂", bytesPerWord)
		}
	}

	var baseAddr uint64
	if req.BaseAddress != nil {
		b, err := parseUint64Addr(req.BaseAddress)
		if err != nil {
			return nil, fmt.Errorf("起始地址 base_address 解析失败：%w", err)
		}
		baseAddr = b
	}

	expWordGroups := int(req.TargetWords / req.ChipWords)
	expBitChipsPerGroup := req.TargetWordBits / req.ChipWordBits
	expTotalChips := expWordGroups * expBitChipsPerGroup
	expChipAddrLines := bits.Len64(uint64(req.ChipWords)) - 1
	groupSpan := uint64(req.ChipWords) * uint64(bytesPerWord)
	totalAddrUnits := uint64(expWordGroups) * groupSpan
	if totalAddrUnits > 0 && baseAddr > math.MaxUint64-(totalAddrUnits-1) {
		return nil, fmt.Errorf("起始地址与存储容量之和超出 64 位地址空间上限")
	}
	maxEndAddr := baseAddr + totalAddrUnits - 1
	// 主存总地址线根数必须覆盖最高物理地址（baseAddr + totalAddrUnits - 1），例如 0x8000 起始的 32K 存储空间最高地址 0xFFFF 需要 16 根地址线。
	expTotalAddrLines := bits.Len64(maxEndAddr)
	expDecoderInputs := 0
	if expWordGroups > 1 {
		expDecoderInputs = bits.Len(uint(expWordGroups - 1))
	}

	// 计算各字扩展组的标准地址区间（统一按十六进制格式化）。
	hexWidth := (expTotalAddrLines + 3) / 4
	if hexWidth < 4 {
		hexWidth = 4
	}
	maxHexLen := len(fmt.Sprintf("%X", maxEndAddr))
	if maxHexLen > hexWidth {
		hexWidth = maxHexLen
	}

	expectedRanges := make([]addrRange, expWordGroups)
	expectedRangeStrs := make([]string, expWordGroups)
	for i := 0; i < expWordGroups; i++ {
		start := baseAddr + uint64(i)*groupSpan
		end := start + groupSpan - 1
		expectedRanges[i] = addrRange{Start: start, End: end}
		expectedRangeStrs[i] = fmt.Sprintf("0x%0*X~0x%0*X", hexWidth, start, hexWidth, end)
	}

	// 决定纳入评分的检查项集合：优先按 required_fields；未指定时默认必答全部 7 项，杜绝只答 1 项归一化拿满分。
	validFields := map[string]bool{
		"word_groups":         true,
		"bit_chips_per_group": true,
		"total_chips":         true,
		"chip_addr_lines":     true,
		"total_addr_lines":    true,
		"decoder_inputs":      true,
		"group_ranges":        true,
	}
	requiredSet := make(map[string]bool, len(req.RequiredFields))
	for _, rf := range req.RequiredFields {
		normRF := strings.ToLower(strings.TrimSpace(rf))
		if normRF == "" {
			continue
		}
		if !validFields[normRF] {
			return nil, fmt.Errorf("required_fields 包含未知字段：%q", rf)
		}
		requiredSet[normRF] = true
	}
	if len(requiredSet) == 0 {
		for k := range validFields {
			requiredSet[k] = true
		}
	}

	type fieldPlan struct {
		name     string
		nominal  float64
		provided bool
	}
	allPlans := []fieldPlan{
		{"word_groups", 2.0, req.StudentWordGroups != nil},
		{"bit_chips_per_group", 2.0, req.StudentBitChipsPerGroup != nil},
		{"total_chips", 3.0, req.StudentTotalChips != nil},
		{"chip_addr_lines", 2.0, req.StudentChipAddrLines != nil},
		{"total_addr_lines", 2.0, req.StudentTotalAddrLines != nil},
		{"decoder_inputs", 3.0, req.StudentDecoderInputs != nil},
		{"group_ranges", 6.0, len(req.StudentGroupRanges) > 0},
	}
	plan := make([]fieldPlan, 0, len(allPlans))
	for _, p := range allPlans {
		if requiredSet[p.name] || p.provided {
			plan = append(plan, p)
		}
	}

	nominals := make([]float64, len(plan))
	for i, p := range plan {
		nominals[i] = p.nominal
	}
	weights := scaleWeights(nominals, req.MaxScore)

	checks := make([]WeightedFieldCheck, 0, len(plan))
	errorTags := make([]string, 0, len(plan))
	independentErrors := 0
	carryExemptions := 0
	ocrUncertain := 0
	totalEarned := 0.0

	checkInt := func(fieldName, cnName, errTag string, expected int, student *int, w float64) {
		expStr := strconv.Itoa(expected)
		if student == nil {
			independentErrors++
			errorTags = appendUniqueTag(errorTags, errTag)
			checks = append(checks, WeightedFieldCheck{
				FieldCheckResult: FieldCheckResult{
					FieldName:        fieldName,
					Status:           StatusMissing,
					ExpectedStandard: strPtr(expStr),
					Deducted:         true,
					Message:          fmt.Sprintf("未给出%s（标准答案 %d）", cnName, expected),
				},
				WeightPoints: w,
				EarnedPoints: 0.0,
			})
			return
		}
		if *student == expected {
			totalEarned += w
			checks = append(checks, WeightedFieldCheck{
				FieldCheckResult: FieldCheckResult{
					FieldName:        fieldName,
					Status:           StatusExactMatch,
					ExpectedStandard: strPtr(expStr),
					Actual:           strPtr(strconv.Itoa(*student)),
					Deducted:         false,
					Message:          fmt.Sprintf("%s正确（%d）", cnName, expected),
				},
				WeightPoints: w,
				EarnedPoints: w,
			})
			return
		}
		independentErrors++
		errorTags = appendUniqueTag(errorTags, errTag)
		checks = append(checks, WeightedFieldCheck{
			FieldCheckResult: FieldCheckResult{
				FieldName:        fieldName,
				Status:           StatusIndependentError,
				ExpectedStandard: strPtr(expStr),
				Actual:           strPtr(strconv.Itoa(*student)),
				Deducted:         true,
				Message:          fmt.Sprintf("%s错误（期望 %d，实填 %d）", cnName, expected, *student),
			},
			WeightPoints: w,
			EarnedPoints: 0.0,
		})
	}

	// 计算基于学生自算组数与每组位扩展片数的总片数连带基准。
	effGroups := expWordGroups
	if req.StudentWordGroups != nil && *req.StudentWordGroups > 0 {
		effGroups = *req.StudentWordGroups
	}
	effBitChips := expBitChipsPerGroup
	if req.StudentBitChipsPerGroup != nil && *req.StudentBitChipsPerGroup > 0 {
		effBitChips = *req.StudentBitChipsPerGroup
	}
	carryTotalChips := effGroups * effBitChips

	for i, p := range plan {
		w := weights[i]
		switch p.name {
		case "word_groups":
			checkInt("word_groups", "字扩展组数", "word_groups_error", expWordGroups, req.StudentWordGroups, w)
		case "bit_chips_per_group":
			checkInt("bit_chips_per_group", "每组位扩展片数", "bit_chips_error", expBitChipsPerGroup, req.StudentBitChipsPerGroup, w)
		case "total_chips":
			expStr := strconv.Itoa(expTotalChips)
			if req.StudentTotalChips == nil {
				independentErrors++
				errorTags = appendUniqueTag(errorTags, "total_chips_error")
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        "total_chips",
						Status:           StatusMissing,
						ExpectedStandard: strPtr(expStr),
						Deducted:         true,
						Message:          fmt.Sprintf("未给出总芯片数（标准答案 %d 片）", expTotalChips),
					},
					WeightPoints: w,
					EarnedPoints: 0.0,
				})
			} else if *req.StudentTotalChips == expTotalChips {
				totalEarned += w
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        "total_chips",
						Status:           StatusExactMatch,
						ExpectedStandard: strPtr(expStr),
						Actual:           strPtr(strconv.Itoa(*req.StudentTotalChips)),
						Deducted:         false,
						Message:          fmt.Sprintf("总芯片数正确（%d 片）", expTotalChips),
					},
					WeightPoints: w,
					EarnedPoints: w,
				})
			} else if req.AllowCarryOverTolerance && carryTotalChips != expTotalChips && *req.StudentTotalChips == carryTotalChips {
				carryExemptions++
				totalEarned += w
				carryStr := strconv.Itoa(carryTotalChips)
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:         "total_chips",
						Status:            StatusCarryOverExempt,
						ExpectedStandard:  strPtr(expStr),
						ExpectedCarryOver: strPtr(carryStr),
						Actual:            strPtr(strconv.Itoa(*req.StudentTotalChips)),
						Deducted:          false,
						Message:           fmt.Sprintf("总芯片数按学生自算组数×每组片数（%d×%d=%d）一致推导，触发连带免扣", effGroups, effBitChips, carryTotalChips),
					},
					WeightPoints: w,
					EarnedPoints: w,
				})
			} else {
				independentErrors++
				errorTags = appendUniqueTag(errorTags, "total_chips_error")
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        "total_chips",
						Status:           StatusIndependentError,
						ExpectedStandard: strPtr(expStr),
						Actual:           strPtr(strconv.Itoa(*req.StudentTotalChips)),
						Deducted:         true,
						Message:          fmt.Sprintf("总芯片数错误（期望 %d 片，实填 %d 片）", expTotalChips, *req.StudentTotalChips),
					},
					WeightPoints: w,
					EarnedPoints: 0.0,
				})
			}
		case "chip_addr_lines":
			checkInt("chip_addr_lines", "片内地址线根数", "chip_addr_lines_error", expChipAddrLines, req.StudentChipAddrLines, w)
		case "total_addr_lines":
			checkInt("total_addr_lines", "主存总地址线根数", "total_addr_lines_error", expTotalAddrLines, req.StudentTotalAddrLines, w)
		case "decoder_inputs":
			checkInt("decoder_inputs", "片选译码器输入位数", "decoder_inputs_error", expDecoderInputs, req.StudentDecoderInputs, w)
		case "group_ranges":
			expJoined := strings.Join(expectedRangeStrs, ", ")
			if len(req.StudentGroupRanges) == 0 {
				independentErrors++
				errorTags = appendUniqueTag(errorTags, "group_ranges_error")
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        "group_ranges",
						Status:           StatusMissing,
						ExpectedStandard: strPtr(expJoined),
						Deducted:         true,
						Message:          fmt.Sprintf("未给出各组地址区间（标准答案：%s）", expJoined),
					},
					WeightPoints: w,
					EarnedPoints: 0.0,
				})
			} else {
				stuRanges := make([]addrRange, 0, len(req.StudentGroupRanges))
				var ocrParseErr error
				hasReversed := false
				for _, rawR := range req.StudentGroupRanges {
					pr, err := parseAddrRange(rawR)
					if err != nil {
						if errors.Is(err, errReversedAddrRange) {
							hasReversed = true
							continue
						}
						ocrParseErr = err
						break
					}
					stuRanges = append(stuRanges, pr)
				}
				actualJoined := strings.Join(req.StudentGroupRanges, ", ")
				if ocrParseErr != nil {
					ocrUncertain++
					totalEarned += w
					checks = append(checks, WeightedFieldCheck{
						FieldCheckResult: FieldCheckResult{
							FieldName:        "group_ranges",
							Status:           StatusOCRUncertain,
							ExpectedStandard: strPtr(expJoined),
							Actual:           strPtr(actualJoined),
							Deducted:         false,
							Message:          fmt.Sprintf("地址区间包含无法自动解析的格式（%v），暂不扣分，待人工核对", ocrParseErr),
						},
						WeightPoints: w,
						EarnedPoints: w,
					})
				} else {
					// 按正确组数比例计分（一一匹配，防止重复/多余区间刷分，且反向区间明确判错）。
					usedExp := make([]bool, len(expectedRanges))
					matched := 0
					for _, sr := range stuRanges {
						for idx, er := range expectedRanges {
							if !usedExp[idx] && sr == er {
								usedExp[idx] = true
								matched++
								break
							}
						}
					}
					exact := !hasReversed && matched == len(expectedRanges) && len(req.StudentGroupRanges) == len(expectedRanges)
					if exact {
						totalEarned += w
						checks = append(checks, WeightedFieldCheck{
							FieldCheckResult: FieldCheckResult{
								FieldName:        "group_ranges",
								Status:           StatusExactMatch,
								ExpectedStandard: strPtr(expJoined),
								Actual:           strPtr(actualJoined),
								Deducted:         false,
								Message:          "各组译码地址区间集合完全匹配",
							},
							WeightPoints: w,
							EarnedPoints: w,
						})
					} else {
						independentErrors++
						if hasReversed {
							errorTags = appendUniqueTag(errorTags, "addr_range_reversed_error")
						} else {
							errorTags = appendUniqueTag(errorTags, "group_ranges_error")
						}
						denom := len(expectedRanges)
						if len(req.StudentGroupRanges) > denom {
							denom = len(req.StudentGroupRanges)
						}
						earned := 0.0
						if matched > 0 && denom > 0 {
							earned = round1(w * float64(matched) / float64(denom))
							if earned >= w && w > 0 {
								earned = math.Max(0.0, round1(w-0.1))
							}
						}
						totalEarned += earned
						msg := fmt.Sprintf("各组译码地址区间部分错误（答对 %d/%d 组，期望 %s，实填 %s）", matched, len(expectedRanges), expJoined, actualJoined)
						if hasReversed {
							msg = fmt.Sprintf("存在起止地址顺序颠倒的区间（答对 %d/%d 组，期望 %s，实填 %s）", matched, len(expectedRanges), expJoined, actualJoined)
						}
						checks = append(checks, WeightedFieldCheck{
							FieldCheckResult: FieldCheckResult{
								FieldName:        "group_ranges",
								Status:           StatusIndependentError,
								ExpectedStandard: strPtr(expJoined),
								Actual:           strPtr(actualJoined),
								Deducted:         true,
								Message:          msg,
							},
							WeightPoints: w,
							EarnedPoints: earned,
						})
					}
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
		attentionReason = fmt.Sprintf("主存扩展验算检出 %d 处独立错误，另有 %d 项存在 OCR 噪声待人工核对", independentErrors, ocrUncertain)
	} else if independentErrors > 0 {
		attentionReason = fmt.Sprintf("主存扩展验算检出 %d 处独立错误", independentErrors)
	} else if ocrUncertain > 0 {
		attentionReason = fmt.Sprintf("主存扩展验算有 %d 项无法自动解析，暂不扣分，待人工核对", ocrUncertain)
	}

	return &MemoryExpansionReport{
		PluginID:                 MemoryExpansionPluginID,
		PluginName:               MemoryExpansionPluginName,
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
			"主存扩展验算完成：字扩展 %d 组 × 位扩展 %d 片 = %d 片，片内地址线 %d 根，总地址线 %d 根，译码器输入 %d 位；建议得分 %s/%s。",
			expWordGroups, expBitChipsPerGroup, expTotalChips,
			expChipAddrLines, expTotalAddrLines, expDecoderInputs,
			formatFloatCompact(suggested), formatFloatCompact(req.MaxScore),
		),
		ExpectedWordGroups:       expWordGroups,
		ExpectedBitChipsPerGroup: expBitChipsPerGroup,
		ExpectedTotalChips:       expTotalChips,
		ExpectedChipAddrLines:    expChipAddrLines,
		ExpectedTotalAddrLines:   expTotalAddrLines,
		ExpectedDecoderInputs:    expDecoderInputs,
		ExpectedGroupRanges:      expectedRangeStrs,
		Checks:                   checks,
		ErrorTags:                NormalizeErrorTags(errorTags),
	}, nil
}
