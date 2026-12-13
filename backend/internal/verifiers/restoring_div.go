package verifiers

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

const (
	RestoringDivPluginID   = "restoring_div"
	RestoringDivPluginName = "原码恢复余数除 / 加减交替除逐位验算器"
)

// DivStepInput 表示学生单轮除法的转写结果。
type DivStepInput struct {
	Step        int     `json:"step"`
	QuotientBit string  `json:"quotient_bit"`
	Remainder   *string `json:"remainder,omitempty"`
}

// RestoringDivRequest 保存原码恢复余数除 / 加减交替除的题目与作答参数。
type RestoringDivRequest struct {
	X                       string         `json:"x"`
	Y                       string         `json:"y"`
	Mode                    string         `json:"mode"`
	MaxScore                float64        `json:"max_score"`
	AllowCarryOverTolerance bool           `json:"allow_carry_over_tolerance"`
	Steps                   []DivStepInput `json:"steps"`
	FinalQuotient           *string        `json:"final_quotient,omitempty"`
}

func defaultRestoringDivRequest() RestoringDivRequest {
	return RestoringDivRequest{
		Mode:                    "non_restoring",
		MaxScore:                25.0,
		AllowCarryOverTolerance: true,
	}
}

// DivStepDiff 表示原码除法单轮验算差异。
type DivStepDiff struct {
	Step              int         `json:"step"`
	ExpectedQBit      string      `json:"expected_q_bit"`
	StudentQBit       string      `json:"student_q_bit"`
	ExpectedRemainder string      `json:"expected_remainder"`
	StudentRemainder  string      `json:"student_remainder"`
	Status            FieldStatus `json:"status"`
	WeightPoints      float64     `json:"weight_points"`
	EarnedPoints      float64     `json:"earned_points"`
	DeductedPoints    float64     `json:"deducted_points"`
	Note              string      `json:"note"`
}

// RestoringDivReport 是原码恢复余数除 / 加减交替除的完整验算报告。
type RestoringDivReport struct {
	PluginID                 string              `json:"plugin_id"`
	PluginName               string              `json:"plugin_name"`
	Passed                   bool                `json:"passed"`
	NeedsAttention           bool                `json:"needs_attention"`
	AttentionReason          string              `json:"attention_reason"`
	TotalIndependentErrors   int                 `json:"total_independent_errors"`
	TotalCarryOverExemptions int                 `json:"total_carry_over_exemptions"`
	TotalOCRUncertain        int                 `json:"total_ocr_uncertain"`
	TotalScore               float64             `json:"total_score"`
	SuggestedScore           float64             `json:"suggested_score"`
	MaxScore                 float64             `json:"max_score"`
	Summary                  string              `json:"summary"`
	ExpectedSignBit          string              `json:"expected_sign_bit"`
	ExpectedQuotient         string              `json:"expected_quotient"`
	StepDiffs                []DivStepDiff       `json:"step_diffs"`
	QuotientCheck            *WeightedFieldCheck `json:"quotient_check,omitempty"`
	ErrorTags                []string            `json:"error_tags,omitempty"`
}

// VerifyRestoringDiv 对原码定点小数恢复余数除 / 加减交替除执行逐轮确定性验算。
func VerifyRestoringDiv(req RestoringDivRequest) (*RestoringDivReport, error) {
	if req.Mode != "restoring" && req.Mode != "non_restoring" {
		return nil, fmt.Errorf("mode 必须为 restoring 或 non_restoring，当前为 %q", req.Mode)
	}
	sx, xFrac, err := ParsePureFraction(req.X)
	if err != nil {
		return nil, err
	}
	sy, yFrac, err := ParsePureFraction(req.Y)
	if err != nil {
		return nil, err
	}

	// 按 max(len(xFrac), len(yFrac)) 对齐小数位宽，避免 len(yFrac) > len(xFrac) 时商位被过早截断。
	scale := len(xFrac)
	if len(yFrac) > scale {
		scale = len(yFrac)
	}
	if scale > 60 {
		return nil, fmt.Errorf("定点除法小数位宽超出 60 位安全上限：%d", scale)
	}
	n := scale

	xRaw, err := strconv.ParseInt(xFrac, 2, 64)
	if err != nil {
		return nil, err
	}
	yRaw, err := strconv.ParseInt(yFrac, 2, 64)
	if err != nil {
		return nil, err
	}
	absX := xRaw << (scale - len(xFrac))
	absY := yRaw << (scale - len(yFrac))
	if absY == 0 {
		return nil, fmt.Errorf("除数不能为 0")
	}
	if absX >= absY {
		return nil, fmt.Errorf("定点小数原码除法要求 |X| < |Y| 才不溢出")
	}

	rem := absX - absY
	expectedQBits := make([]string, 0, n+1)
	expectedRems := make([]string, 0, n+1)
	expectedRemVals := make([]int64, 0, n+1)
	expectedQBits = append(expectedQBits, "0")
	expectedRems = append(expectedRems, IntToTwos(rem, scale+1))
	expectedRemVals = append(expectedRemVals, rem)

	if req.Mode == "restoring" {
		rem += absY
		for i := 0; i < n; i++ {
			rem = (rem << 1) - absY
			if rem >= 0 {
				expectedQBits = append(expectedQBits, "1")
			} else {
				expectedQBits = append(expectedQBits, "0")
				rem += absY
			}
			expectedRems = append(expectedRems, IntToTwos(rem, scale+1))
			expectedRemVals = append(expectedRemVals, rem)
		}
	} else {
		for i := 0; i < n; i++ {
			if rem < 0 {
				rem = (rem << 1) + absY
			} else {
				rem = (rem << 1) - absY
			}
			if rem >= 0 {
				expectedQBits = append(expectedQBits, "1")
			} else {
				expectedQBits = append(expectedQBits, "0")
			}
			expectedRems = append(expectedRems, IntToTwos(rem, scale+1))
			expectedRemVals = append(expectedRemVals, rem)
		}
	}

	stepMap := make(map[int]DivStepInput, len(req.Steps))
	for _, s := range req.Steps {
		stepMap[s.Step] = s
	}

	hasFinalQuotient := req.FinalQuotient != nil && strings.TrimSpace(*req.FinalQuotient) != ""
	// 最终商固定计入权重分母，防止漏写最终商反拿满分。
	totalItems := len(expectedQBits) + 1
	nominals := make([]float64, totalItems)
	for i := range nominals {
		nominals[i] = 1.0
	}
	itemWeights := scaleWeights(nominals, req.MaxScore)

	stepDiffs := make([]DivStepDiff, 0, len(expectedQBits))
	errorTags := make([]string, 0, 4)
	independentErrors := 0
	carryOverExemptions := 0
	ocrUncertain := 0
	totalEarned := 0.0

	// 连带推演余数基准（基于前轮学生余数继续推演，支持连带免扣）及学生商位序列。
	coRem := absX - absY
	remBitWidth := scale + 1
	doubleRemBitWidth := scale + 2
	step0RestoredRem := IntToTwos(absX, remBitWidth)
	step0RestoredRemDouble := IntToTwos(absX, doubleRemBitWidth)
	coQuotientBits := make([]string, 0, n)

	for idx, expQ := range expectedQBits {
		w := itemWeights[idx]
		expR := expectedRems[idx]
		expRDouble := IntToTwos(expectedRemVals[idx], doubleRemBitWidth)
		isFinalStep := idx == len(expectedQBits)-1

		var coExpQ, coExpR, coExpRDouble string
		var coNextRem int64
		if idx == 0 {
			coExpQ = "0"
			coExpR = IntToTwos(coRem, remBitWidth)
			coExpRDouble = IntToTwos(coRem, doubleRemBitWidth)
			coNextRem = coRem
			if req.Mode == "restoring" {
				coNextRem = coRem + absY
			}
		} else if req.Mode == "restoring" {
			rTmp := (coRem << 1) - absY
			if rTmp >= 0 {
				coExpQ = "1"
				coNextRem = rTmp
			} else {
				coExpQ = "0"
				coNextRem = rTmp + absY
			}
			coExpR = IntToTwos(coNextRem, remBitWidth)
			coExpRDouble = IntToTwos(coNextRem, doubleRemBitWidth)
		} else {
			var rTmp int64
			if coRem < 0 {
				rTmp = (coRem << 1) + absY
			} else {
				rTmp = (coRem << 1) - absY
			}
			if rTmp >= 0 {
				coExpQ = "1"
			} else {
				coExpQ = "0"
			}
			coNextRem = rTmp
			coExpR = IntToTwos(coNextRem, remBitWidth)
			coExpRDouble = IntToTwos(coNextRem, doubleRemBitWidth)
		}

		stu, exists := stepMap[idx]
		if !exists {
			independentErrors++
			errorTags = appendUniqueTag(errorTags, "quotient_bit_error")
			stepDiffs = append(stepDiffs, DivStepDiff{
				Step:              idx,
				ExpectedQBit:      expQ,
				ExpectedRemainder: expR,
				Status:            StatusMissing,
				WeightPoints:      w,
				EarnedPoints:      0.0,
				DeductedPoints:    w,
				Note:              fmt.Sprintf("第 %d 轮商位缺失（应为 %s）", idx, expQ),
			})
			if idx > 0 {
				coQuotientBits = append(coQuotientBits, coExpQ)
			}
			coRem = coNextRem
			continue
		}

		stuQ, qErr := NormalizeBits(stu.QuotientBit)
		stuR := ""
		var rErr error
		hasRem := stu.Remainder != nil && strings.TrimSpace(*stu.Remainder) != ""
		if hasRem {
			stuR, rErr = NormalizeBits(*stu.Remainder)
		}
		if qErr != nil || rErr != nil {
			// OCR 非二进制噪声按不确定处理：不扣分，但必须标红转人工复核。
			ocrUncertain++
			totalEarned += w
			studentRemDisplay := stuR
			if hasRem && rErr != nil {
				studentRemDisplay = strings.TrimSpace(*stu.Remainder)
			}
			stepDiffs = append(stepDiffs, DivStepDiff{
				Step:              idx,
				ExpectedQBit:      expQ,
				StudentQBit:       strings.TrimSpace(stu.QuotientBit),
				ExpectedRemainder: expR,
				StudentRemainder:  studentRemDisplay,
				Status:            StatusOCRUncertain,
				WeightPoints:      w,
				EarnedPoints:      w,
				DeductedPoints:    0.0,
				Note:              fmt.Sprintf("第 %d 轮包含非二进制噪声字符，暂不扣分，待人工核对", idx),
			})
			if idx > 0 {
				coQuotientBits = append(coQuotientBits, coExpQ)
			}
			coRem = coNextRem
			continue
		}

		// 同时支持单符号位（scale+1 位）与双符号位（scale+2 位，如 00.xxxx / 11.xxxx）补码余数。
		remOK := !hasRem || stuR == expR || (len(stuR) == doubleRemBitWidth && stuR == expRDouble)
		// 恢复余数法 Step 0 同时兼容未恢复余数（absX-absY）与已恢复余数（absX）两种写法。
		if !remOK && idx == 0 && req.Mode == "restoring" {
			if stuR == step0RestoredRem || (len(stuR) == doubleRemBitWidth && stuR == step0RestoredRemDouble) {
				remOK = true
			}
		}
		// 加减交替法末步若余数为负，允许学生按教材规范再加 |Y| 恢复为正余数。
		if !remOK && isFinalStep && req.Mode == "non_restoring" && expectedRemVals[idx] < 0 {
			restoredFinal := IntToTwos(expectedRemVals[idx]+absY, remBitWidth)
			restoredFinalDouble := IntToTwos(expectedRemVals[idx]+absY, doubleRemBitWidth)
			if stuR == restoredFinal || (len(stuR) == doubleRemBitWidth && stuR == restoredFinalDouble) {
				remOK = true
			}
		}

		coRemOK := !hasRem || stuR == coExpR || (len(stuR) == doubleRemBitWidth && stuR == coExpRDouble)
		if !coRemOK && isFinalStep && req.Mode == "non_restoring" && coNextRem < 0 {
			coRestoredFinal := IntToTwos(coNextRem+absY, remBitWidth)
			coRestoredFinalDouble := IntToTwos(coNextRem+absY, doubleRemBitWidth)
			if stuR == coRestoredFinal || (len(stuR) == doubleRemBitWidth && stuR == coRestoredFinalDouble) {
				coRemOK = true
			}
		}

		if stuQ == expQ && remOK {
			note := "商位正确"
			if hasRem {
				note = "商位与余数均正确"
			}
			totalEarned += w
			stepDiffs = append(stepDiffs, DivStepDiff{
				Step:              idx,
				ExpectedQBit:      expQ,
				StudentQBit:       stuQ,
				ExpectedRemainder: expR,
				StudentRemainder:  stuR,
				Status:            StatusExactMatch,
				WeightPoints:      w,
				EarnedPoints:      w,
				DeductedPoints:    0.0,
				Note:              note,
			})
		} else if req.AllowCarryOverTolerance && idx > 0 && (coExpQ != expQ || coExpR != expR) && stuQ == coExpQ && coRemOK {
			carryOverExemptions++
			totalEarned += w
			stepDiffs = append(stepDiffs, DivStepDiff{
				Step:              idx,
				ExpectedQBit:      expQ,
				StudentQBit:       stuQ,
				ExpectedRemainder: expR,
				StudentRemainder:  stuR,
				Status:            StatusCarryOverExempt,
				WeightPoints:      w,
				EarnedPoints:      w,
				DeductedPoints:    0.0,
				Note:              fmt.Sprintf("按前轮错值余数连带推演一致（商位 %s），连带免扣", coExpQ),
			})
		} else {
			independentErrors++
			var note string
			if stuQ == expQ {
				errorTags = appendUniqueTag(errorTags, "remainder_error")
				note = fmt.Sprintf("第 %d 轮余数错（应为 %s，实填 %s）", idx, expR, stuR)
			} else {
				errorTags = appendUniqueTag(errorTags, "quotient_bit_error")
				note = fmt.Sprintf("第 %d 轮商位错（应为 %s，实填 %s）", idx, expQ, stuQ)
			}
			stepDiffs = append(stepDiffs, DivStepDiff{
				Step:              idx,
				ExpectedQBit:      expQ,
				StudentQBit:       stuQ,
				ExpectedRemainder: expR,
				StudentRemainder:  stuR,
				Status:            StatusIndependentError,
				WeightPoints:      w,
				EarnedPoints:      0.0,
				DeductedPoints:    w,
				Note:              note,
			})
		}

		if idx > 0 {
			if len(stuQ) == 1 {
				coQuotientBits = append(coQuotientBits, stuQ)
			} else {
				coQuotientBits = append(coQuotientBits, coExpQ)
			}
		}

		// 若学生填写了合法单符号位或双符号位余数，以其作为下一轮连带推演基准。
		if hasRem && (len(stuR) == remBitWidth || len(stuR) == doubleRemBitWidth) {
			if parsedRem, err := parseTwosBits(stuR); err == nil {
				if idx == 0 && req.Mode == "restoring" {
					// 若学生 Step 0 填写的是未恢复负余数（如 absX-absY），进入下一轮前加 |Y| 恢复；
					// 若已为非负余数（已恢复为 absX），则直接使用，避免双重加 |Y|。
					if parsedRem < 0 {
						coRem = parsedRem + absY
					} else {
						coRem = parsedRem
					}
				} else {
					coRem = parsedRem
				}
			} else {
				coRem = coNextRem
			}
		} else {
			coRem = coNextRem
		}
	}

	expSign := strconv.Itoa(sx ^ sy)
	signChar := "+"
	if expSign == "1" {
		signChar = "-"
	}
	fracQ := strings.Join(expectedQBits[1:], "")
	expQuot := fmt.Sprintf("%s0.%s", signChar, fracQ)
	coFracQ := strings.Join(coQuotientBits, "")
	coExpQuot := fmt.Sprintf("%s0.%s", signChar, coFracQ)

	qw := itemWeights[len(expectedQBits)]
	var quotientCheck *WeightedFieldCheck
	if hasFinalQuotient {
		sClean := normalizeSignPrefix(*req.FinalQuotient)
		fs, ff, parseErr := normProductBits(sClean)
		if parseErr != nil {
			if errors.Is(parseErr, errProductOverflow) {
				independentErrors++
				errorTags = appendUniqueTag(errorTags, "overflow_error")
				quotientCheck = &WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        "final_quotient",
						Status:           StatusIndependentError,
						ExpectedStandard: strPtr(expQuot),
						Actual:           strPtr(sClean),
						Deducted:         true,
						Message:          fmt.Sprintf("最终商整数位或符号位溢出，标准答案应为 %s", expQuot),
					},
					WeightPoints: qw,
					EarnedPoints: 0.0,
				}
			} else {
				// 非二进制 OCR 噪声按不确定处理：不扣分，但转人工确认。
				ocrUncertain++
				totalEarned += qw
				quotientCheck = &WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        "final_quotient",
						Status:           StatusOCRUncertain,
						ExpectedStandard: strPtr(expQuot),
						Actual:           strPtr(sClean),
						Deducted:         false,
						Message:          fmt.Sprintf("最终商包含非二进制 OCR 噪声字符（标准答案 %s），暂不扣分，待人工核对", expQuot),
					},
					WeightPoints: qw,
					EarnedPoints: qw,
				}
			}
		} else {
			bd, err2 := DiffBits(fracQ, ff)
			// 被除数为 0 时商为 0，放行 +0 / -0 两种符号写法。
			signOK := fs == expSign || absX == 0
			if err2 == nil && signOK && bd.IsExactMatch {
				totalEarned += qw
				quotientCheck = &WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        "final_quotient",
						Status:           StatusExactMatch,
						ExpectedStandard: strPtr(expQuot),
						Actual:           strPtr(sClean),
						Deducted:         false,
						Message:          "最终商结论正确",
					},
					WeightPoints: qw,
					EarnedPoints: qw,
				}
			} else if req.AllowCarryOverTolerance && signOK && coFracQ != fracQ && ff == coFracQ {
				// 最终商与学生各轮连带推演得到的商位序列完全一致，触发连带免扣。
				carryOverExemptions++
				totalEarned += qw
				quotientCheck = &WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:         "final_quotient",
						Status:            StatusCarryOverExempt,
						ExpectedStandard:  strPtr(expQuot),
						ExpectedCarryOver: strPtr(coExpQuot),
						Actual:            strPtr(sClean),
						Deducted:          false,
						Message:           fmt.Sprintf("最终商与各轮连带推演商位 %s 一致，触发连带免扣", coExpQuot),
					},
					WeightPoints: qw,
					EarnedPoints: qw,
				}
			} else {
				independentErrors++
				errorTags = appendUniqueTag(errorTags, "final_quotient_error")
				quotientCheck = &WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        "final_quotient",
						Status:           StatusIndependentError,
						ExpectedStandard: strPtr(expQuot),
						Actual:           strPtr(sClean),
						Deducted:         true,
						Message:          fmt.Sprintf("最终商错误，标准答案应为 %s", expQuot),
					},
					WeightPoints: qw,
					EarnedPoints: 0.0,
				}
			}
		}
	} else {
		independentErrors++
		errorTags = appendUniqueTag(errorTags, "final_quotient_error")
		quotientCheck = &WeightedFieldCheck{
			FieldCheckResult: FieldCheckResult{
				FieldName:        "final_quotient",
				Status:           StatusMissing,
				ExpectedStandard: strPtr(expQuot),
				Actual:           nil,
				Deducted:         true,
				Message:          fmt.Sprintf("未写出最终商，标准答案应为 %s", expQuot),
			},
			WeightPoints: qw,
			EarnedPoints: 0.0,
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
		attentionReason = fmt.Sprintf("L2 竖式检出 %d 处错位，另有 %d 轮存在 OCR 噪声待人工核对", independentErrors, ocrUncertain)
	} else if independentErrors > 0 {
		attentionReason = fmt.Sprintf("L2 竖式检出 %d 处错位", independentErrors)
	} else if ocrUncertain > 0 {
		attentionReason = fmt.Sprintf("L2 竖式有 %d 轮存在 OCR 噪声字符，暂不扣分，待人工核对", ocrUncertain)
	}

	return &RestoringDivReport{
		PluginID:                 RestoringDivPluginID,
		PluginName:               RestoringDivPluginName,
		Passed:                   passed,
		NeedsAttention:           !passed,
		AttentionReason:          attentionReason,
		TotalIndependentErrors:   independentErrors,
		TotalCarryOverExemptions: carryOverExemptions,
		TotalOCRUncertain:        ocrUncertain,
		TotalScore:               suggested,
		SuggestedScore:           suggested,
		MaxScore:                 req.MaxScore,
		Summary:                  fmt.Sprintf("原码除法验算完成：标准商 %s，独立错误 %d 处，连带免扣 %d 轮。", expQuot, independentErrors, carryOverExemptions),
		ExpectedSignBit:          expSign,
		ExpectedQuotient:         expQuot,
		StepDiffs:                stepDiffs,
		QuotientCheck:            quotientCheck,
		ErrorTags:                NormalizeErrorTags(errorTags),
	}, nil
}

// parseTwosBits 将单/双符号位补码二进制串解析为有符号整数。
func parseTwosBits(bits string) (int64, error) {
	if len(bits) == 0 || len(bits) > 62 {
		return 0, fmt.Errorf("非法补码位宽：%d", len(bits))
	}
	u, err := strconv.ParseInt(bits, 2, 64)
	if err != nil {
		return 0, err
	}
	if bits[0] == '1' {
		u -= int64(1) << uint(len(bits))
	}
	return u, nil
}
