package verifiers

import (
	"errors"
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
)

const (
	BoothMulPluginID   = "booth_mul"
	BoothMulPluginName = "补码一位乘（Booth 算法）逐位验算器"
)

// BoothStepInput 表示学生单步 Booth 补码一位乘的转写结果。
type BoothStepInput struct {
	Step       int     `json:"step"`
	AfterStepP string  `json:"after_step_p"`
	AfterStepQ *string `json:"after_step_q,omitempty"`
}

// BoothMulRequest 保存 Booth 补码一位乘验算请求参数。
type BoothMulRequest struct {
	X                       string  `json:"x"`
	Y                       string  `json:"y"`
	MaxScore                float64 `json:"max_score"`
	AllowCarryOverTolerance bool    `json:"allow_carry_over_tolerance"`
	// AssumeMissingIsOCRUncertain 为 true 且至少解析出一个有效步骤时，其余缺失步骤/最终乘积按 OCR 未识别处理（不扣分、转人工确认）。
	AssumeMissingIsOCRUncertain bool             `json:"assume_missing_is_ocr_uncertain"`
	Steps                       []BoothStepInput `json:"steps"`
	FinalProduct                *string          `json:"final_product,omitempty"`
}

func defaultBoothMulRequest() BoothMulRequest {
	return BoothMulRequest{
		MaxScore:                30.0,
		AllowCarryOverTolerance: true,
	}
}

// BoothStepDiff 表示 Booth 乘法单步逐位比对结果。
type BoothStepDiff struct {
	Step            int         `json:"step"`
	JudgePair       string      `json:"judge_pair"`
	Operation       string      `json:"operation"`
	IsFinalStep     bool        `json:"is_final_step"`
	ExpectedP       string      `json:"expected_p"`
	ExpectedQ       string      `json:"expected_q"`
	StudentP        string      `json:"student_p"`
	StudentQ        string      `json:"student_q"`
	Status          FieldStatus `json:"status"`
	MismatchIndices []int       `json:"mismatch_indices"`
	WeightPoints    float64     `json:"weight_points"`
	EarnedPoints    float64     `json:"earned_points"`
	DeductedPoints  float64     `json:"deducted_points"`
	Note            string      `json:"note"`
}

// BoothMulReport 是 Booth 补码一位乘的完整验算报告。
type BoothMulReport struct {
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
	XTwos                    string              `json:"x_twos"`
	NegXTwos                 string              `json:"neg_x_twos"`
	YTwos                    string              `json:"y_twos"`
	ExpectedProductTwos      string              `json:"expected_product_twos"`
	StepDiffs                []BoothStepDiff     `json:"step_diffs"`
	ProductCheck             *WeightedFieldCheck `json:"product_check,omitempty"`
	ErrorTags                []string            `json:"error_tags,omitempty"`
}

// twosFracToSignMag 将单符号位补码定点小数（1 位符号 + 若干小数位）转换为符号位与绝对值小数串。
func twosFracToSignMag(twosBits string) (signBit string, frac string, isNegOne bool) {
	if len(twosBits) < 2 {
		return "0", "", false
	}
	fracLen := len(twosBits) - 1
	if twosBits[0] == '0' {
		return "0", twosBits[1:], false
	}
	rawFrac, ok := new(big.Int).SetString(twosBits[1:], 2)
	if !ok {
		return "1", twosBits[1:], false
	}
	if rawFrac.Sign() == 0 {
		// 1.000...0 表示 -1.0，无法写作 -0.xxxx 纯小数。
		return "1", strings.Repeat("0", fracLen), true
	}
	mod := new(big.Int).Lsh(big.NewInt(1), uint(fracLen))
	mag := new(big.Int).Sub(mod, rawFrac)
	return "1", formatBigBinary(mag, fracLen), false
}

// VerifyBoothMul 对 Booth 补码一位乘（n 步移位 + 末步不移位，及可选最终乘积）执行确定性验算。
func VerifyBoothMul(req BoothMulRequest) (*BoothMulReport, error) {
	sx, xFrac, err := ParsePureFraction(req.X)
	if err != nil {
		return nil, err
	}
	sy, yFrac, err := ParsePureFraction(req.Y)
	if err != nil {
		return nil, err
	}

	n := len(yFrac)
	pWidth := len(xFrac) + 2

	xMag, err := strconv.ParseInt(xFrac, 2, 64)
	if err != nil {
		return nil, err
	}
	yMag, err := strconv.ParseInt(yFrac, 2, 64)
	if err != nil {
		return nil, err
	}
	xInt := xMag
	if sx == 1 {
		xInt = -xMag
	}
	yInt := yMag
	if sy == 1 {
		yInt = -yMag
	}

	xTwos := IntToTwos(xInt, pWidth)
	negXTwos := IntToTwos(-xInt, pWidth)
	yTwos := IntToTwos(yInt, n+1)
	zeroP := strings.Repeat("0", pWidth)

	stdP := zeroP
	stdQ := yTwos
	stdYExtra := "0"

	coP := zeroP
	coQ := yTwos
	coYExtra := "0"

	stepMap := make(map[int]BoothStepInput, len(req.Steps))
	for _, s := range req.Steps {
		stepMap[s.Step] = s
	}

	totalSteps := n + 1
	// 仅当至少识别出一步有效 AfterStepP 时，才把其余缺失步骤/最终乘积按 OCR 未识别保护处理，防止整题空卷拿满分。
	hasAnyParsedStep := false
	for stepIdx := 1; stepIdx <= totalSteps; stepIdx++ {
		if item, ok := stepMap[stepIdx]; ok && strings.TrimSpace(item.AfterStepP) != "" {
			hasAnyParsedStep = true
			break
		}
	}
	assumeOCRUncertain := req.AssumeMissingIsOCRUncertain && hasAnyParsedStep

	hasFinalProductField := req.FinalProduct != nil
	totalItems := totalSteps
	if hasFinalProductField {
		totalItems++
	}
	nominals := make([]float64, totalItems)
	for i := range nominals {
		nominals[i] = 1.0
	}
	itemWeights := scaleWeights(nominals, req.MaxScore)

	stepDiffs := make([]BoothStepDiff, 0, totalSteps)
	errorTags := make([]string, 0, 4)
	independentErrors := 0
	carryExemptions := 0
	ocrUncertain := 0
	totalEarned := 0.0

	for stepIdx := 1; stepIdx <= totalSteps; stepIdx++ {
		isFinal := stepIdx == totalSteps
		pair := stdQ[len(stdQ)-1:] + stdYExtra
		var op, addend string
		switch pair {
		case "01":
			op, addend = "+[X]补", xTwos
		case "10":
			op, addend = "-[X]补", negXTwos
		default:
			op, addend = "+0", zeroP
		}

		stdSum, err := AddBinaryMod(stdP, addend, pWidth)
		if err != nil {
			return nil, err
		}
		var stdNextP, stdNextQ, stdNextExtra string
		if isFinal {
			stdNextP, stdNextQ, stdNextExtra = stdSum, stdQ, stdYExtra
		} else {
			stdNextExtra = stdQ[len(stdQ)-1:]
			stdNextQ = stdSum[len(stdSum)-1:] + stdQ[:len(stdQ)-1]
			stdNextP = stdSum[:1] + stdSum[:len(stdSum)-1]
		}

		coPair := coQ[len(coQ)-1:] + coYExtra
		coAddend := zeroP
		switch coPair {
		case "01":
			coAddend = xTwos
		case "10":
			coAddend = negXTwos
		}
		coSum, err := AddBinaryMod(coP, coAddend, pWidth)
		if err != nil {
			return nil, err
		}
		var coNextP, coNextQ, coNextExtra string
		if isFinal {
			coNextP, coNextQ, coNextExtra = coSum, coQ, coYExtra
		} else {
			coNextExtra = coQ[len(coQ)-1:]
			coNextQ = coSum[len(coSum)-1:] + coQ[:len(coQ)-1]
			coNextP = coSum[:1] + coSum[:len(coSum)-1]
		}

		w := itemWeights[stepIdx-1]
		stu, exists := stepMap[stepIdx]
		if !exists || strings.TrimSpace(stu.AfterStepP) == "" {
			if assumeOCRUncertain {
				ocrUncertain++
				totalEarned += w
				stepDiffs = append(stepDiffs, BoothStepDiff{
					Step:            stepIdx,
					JudgePair:       pair,
					Operation:       op,
					IsFinalStep:     isFinal,
					ExpectedP:       stdNextP,
					ExpectedQ:       stdNextQ,
					Status:          StatusOCRUncertain,
					MismatchIndices: []int{},
					WeightPoints:    w,
					EarnedPoints:    w,
					DeductedPoints:  0.0,
					Note:            fmt.Sprintf("第 %d 步 OCR 未识别到，暂不扣分，待人工确认", stepIdx),
				})
			} else {
				independentErrors++
				errorTags = appendUniqueTag(errorTags, "partial_product_error")
				stepDiffs = append(stepDiffs, BoothStepDiff{
					Step:            stepIdx,
					JudgePair:       pair,
					Operation:       op,
					IsFinalStep:     isFinal,
					ExpectedP:       stdNextP,
					ExpectedQ:       stdNextQ,
					Status:          StatusMissing,
					MismatchIndices: []int{},
					WeightPoints:    w,
					EarnedPoints:    0.0,
					DeductedPoints:  w,
					Note:            fmt.Sprintf("第 %d 步缺失", stepIdx),
				})
			}
			// 同步推进连带基准，避免缺失单步后后续所有步骤连带基准永久停滞错位。
			coP, coQ, coYExtra = coNextP, coNextQ, coNextExtra
		} else {
			stuP, pErr := NormalizeBits(stu.AfterStepP)
			var stuQRaw string
			var qErr error
			hasStuQ := stu.AfterStepQ != nil && strings.TrimSpace(*stu.AfterStepQ) != ""
			if hasStuQ {
				stuQRaw, qErr = NormalizeBits(*stu.AfterStepQ)
			}
			if pErr != nil || qErr != nil {
				ocrUncertain++
				totalEarned += w
				studentQDisplay := stuQRaw
				if hasStuQ && qErr != nil {
					studentQDisplay = strings.TrimSpace(*stu.AfterStepQ)
				}
				stepDiffs = append(stepDiffs, BoothStepDiff{
					Step:            stepIdx,
					JudgePair:       pair,
					Operation:       op,
					IsFinalStep:     isFinal,
					ExpectedP:       stdNextP,
					ExpectedQ:       stdNextQ,
					StudentP:        strings.TrimSpace(stu.AfterStepP),
					StudentQ:        studentQDisplay,
					Status:          StatusOCRUncertain,
					MismatchIndices: []int{},
					WeightPoints:    w,
					EarnedPoints:    w,
					DeductedPoints:  0.0,
					Note:            fmt.Sprintf("第 %d 步存在非二进制 OCR 噪声字符，暂不扣分，待人工核对", stepIdx),
				})
				coP, coQ, coYExtra = coNextP, coNextQ, coNextExtra
				stdP, stdQ, stdYExtra = stdNextP, stdNextQ, stdNextExtra
				continue
			}
			diffStd, err := DiffBits(stdNextP, stuP)
			if err != nil {
				return nil, err
			}
			diffCo, err := DiffBits(coNextP, stuP)
			if err != nil {
				return nil, err
			}
			qStdOK := !hasStuQ || stuQRaw == stdNextQ
			qCoOK := !hasStuQ || stuQRaw == coNextQ

			var (
				status     FieldStatus
				earned     float64
				deduct     float64
				mismatches []int
				note       string
			)
			if diffStd.IsExactMatch && qStdOK {
				status = StatusExactMatch
				earned = w
				deduct = 0.0
				mismatches = []int{}
				if isFinal {
					note = "末步不移位精确匹配"
				} else {
					note = "算术右移精确匹配"
				}
			} else if req.AllowCarryOverTolerance && (coNextP != stdNextP || (hasStuQ && coNextQ != stdNextQ)) && diffCo.IsExactMatch && qCoOK {
				status = StatusCarryOverExempt
				carryExemptions++
				earned = w
				deduct = 0.0
				mismatches = []int{}
				note = "按前步错值顺延推演正确，连带免扣"
			} else {
				status = StatusIndependentError
				independentErrors++
				errorTags = appendUniqueTag(errorTags, "partial_product_error")
				earned = 0.0
				deduct = w
				mismatches = diffStd.MismatchIndices
				if diffStd.IsExactMatch && !qStdOK {
					note = fmt.Sprintf("第 %d 步右栏低位与标准不符（期望 %s，实填 %s）", stepIdx, stdNextQ, stuQRaw)
				} else {
					note = fmt.Sprintf("第 %d 步错位（期望 %s，实填 %s）", stepIdx, stdNextP, stuP)
				}
			}
			totalEarned += earned

			stepDiffs = append(stepDiffs, BoothStepDiff{
				Step:            stepIdx,
				JudgePair:       pair,
				Operation:       op,
				IsFinalStep:     isFinal,
				ExpectedP:       stdNextP,
				ExpectedQ:       stdNextQ,
				StudentP:        stuP,
				StudentQ:        stuQRaw,
				Status:          status,
				MismatchIndices: mismatches,
				WeightPoints:    w,
				EarnedPoints:    earned,
				DeductedPoints:  deduct,
				Note:            note,
			})

			if len(stuP) == pWidth {
				coP = stuP
			} else {
				coP = coNextP
			}
			if hasStuQ && len(stuQRaw) == n+1 {
				coQ = stuQRaw
			} else {
				coQ = coNextQ
			}
			coYExtra = coNextExtra
		}

		stdP, stdQ, stdYExtra = stdNextP, stdNextQ, stdNextExtra
	}

	prodBits := stdP[1:] + stdQ[:n]
	expectedProd := prodBits[:1] + "." + prodBits[1:]

	// 基于前序连带状态计算连带推演乘积（支持补码单/双符号位及真值比对）。
	coProdBits := coP[1:] + coQ[:n]
	coExpectedProd := coProdBits[:1] + "." + coProdBits[1:]
	coDoubleProdBits := coProdBits[:1] + coProdBits
	coSignBit, coTrueFrac, coIsNegOne := twosFracToSignMag(coProdBits)
	coSignChar := "+"
	if coSignBit == "1" {
		coSignChar = "-"
	}
	coExpectedTrueVal := fmt.Sprintf("%s0.%s", coSignChar, coTrueFrac)

	// 可选校验学生最终乘积：兼容补码 [X*Y]补（单/双符号位）、真值 X*Y（±0.xxxx）及前序连带推演结果。
	var productCheck *WeightedFieldCheck
	if hasFinalProductField {
		pw := itemWeights[totalSteps]
		rawFP := normalizeSignPrefix(*req.FinalProduct)
		absProd := new(big.Int).Mul(big.NewInt(xMag), big.NewInt(yMag))
		trueFrac := formatBigBinary(absProd, len(xFrac)+len(yFrac))
		expSignBit := "0"
		signChar := "+"
		if (sx^sy) == 1 && absProd.Sign() != 0 {
			expSignBit = "1"
			signChar = "-"
		}
		expectedTrueVal := fmt.Sprintf("%s0.%s", signChar, trueFrac)
		doubleProdBits := prodBits[:1] + prodBits

		if rawFP == "" {
			if assumeOCRUncertain {
				ocrUncertain++
				totalEarned += pw
				productCheck = &WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        "final_product",
						Status:           StatusOCRUncertain,
						ExpectedStandard: strPtr(expectedProd),
						Deducted:         false,
						Message:          fmt.Sprintf("最终乘积 OCR 未识别到（补码 %s / 真值 %s），暂不扣分，待人工确认", expectedProd, expectedTrueVal),
					},
					WeightPoints: pw,
					EarnedPoints: pw,
				}
			} else {
				independentErrors++
				errorTags = appendUniqueTag(errorTags, "final_product_error")
				productCheck = &WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        "final_product",
						Status:           StatusMissing,
						ExpectedStandard: strPtr(expectedProd),
						Deducted:         true,
						Message:          fmt.Sprintf("未填写最终乘积（补码 %s / 真值 %s）", expectedProd, expectedTrueVal),
					},
					WeightPoints: pw,
					EarnedPoints: 0.0,
				}
			}
		} else if strings.HasPrefix(rawFP, "+") || strings.HasPrefix(rawFP, "-") {
			// 带显式正负号：按真值比对，同时支持基于前序步骤连带推演值的免扣。
			fs, ff, perr := normProductBits(rawFP)
			if perr != nil {
				// 仅当明确为整数位/符号位溢出时判错；"+-0.1011" 等多重符号或非法字符均视为 OCR 噪声，不扣分转人工确认。
				if errors.Is(perr, errProductOverflow) {
					independentErrors++
					errorTags = appendUniqueTag(errorTags, "overflow_error")
					productCheck = &WeightedFieldCheck{
						FieldCheckResult: FieldCheckResult{
							FieldName:        "final_product",
							Status:           StatusIndependentError,
							ExpectedStandard: strPtr(expectedTrueVal),
							Actual:           strPtr(rawFP),
							Deducted:         true,
							Message:          fmt.Sprintf("最终乘积真值整数位溢出（应为 %s 或补码 %s）", expectedTrueVal, expectedProd),
						},
						WeightPoints: pw,
						EarnedPoints: 0.0,
					}
				} else {
					ocrUncertain++
					totalEarned += pw
					productCheck = &WeightedFieldCheck{
						FieldCheckResult: FieldCheckResult{
							FieldName:        "final_product",
							Status:           StatusOCRUncertain,
							ExpectedStandard: strPtr(expectedTrueVal),
							Actual:           strPtr(rawFP),
							Deducted:         false,
							Message:          "最终乘积存在 OCR 符号或非二进制噪声字符，暂不扣分，待人工核对",
						},
						WeightPoints: pw,
						EarnedPoints: pw,
					}
				}
			} else if (fs == expSignBit || absProd.Sign() == 0) && ff == trueFrac {
				totalEarned += pw
				productCheck = &WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        "final_product",
						Status:           StatusExactMatch,
						ExpectedStandard: strPtr(expectedTrueVal),
						Actual:           strPtr(rawFP),
						Deducted:         false,
						Message:          "最终乘积真值匹配正确",
					},
					WeightPoints: pw,
					EarnedPoints: pw,
				}
			} else if req.AllowCarryOverTolerance && coProdBits != prodBits && !coIsNegOne &&
				(fs == coSignBit || strings.Trim(coTrueFrac, "0") == "") && ff == coTrueFrac {
				carryExemptions++
				totalEarned += pw
				productCheck = &WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:         "final_product",
						Status:            StatusCarryOverExempt,
						ExpectedStandard:  strPtr(expectedTrueVal),
						ExpectedCarryOver: strPtr(coExpectedTrueVal),
						Actual:            strPtr(rawFP),
						Deducted:          false,
						Message:           fmt.Sprintf("最终乘积真值与前序连带推演结果 %s 一致，触发连带免扣", coExpectedTrueVal),
					},
					WeightPoints: pw,
					EarnedPoints: pw,
				}
			} else {
				independentErrors++
				errorTags = appendUniqueTag(errorTags, "final_product_error")
				productCheck = &WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        "final_product",
						Status:           StatusIndependentError,
						ExpectedStandard: strPtr(expectedTrueVal),
						Actual:           strPtr(rawFP),
						Deducted:         true,
						Message:          fmt.Sprintf("最终乘积真值错误（期望 %s，实填 %s）", expectedTrueVal, rawFP),
					},
					WeightPoints: pw,
					EarnedPoints: 0.0,
				}
			}
		} else {
			// 无正负号前缀：按补码 [X*Y]补（支持单/双符号位）比对，同时支持基于前序步骤连带推演值的免扣。
			normBits, berr := NormalizeBits(rawFP)
			if berr != nil {
				ocrUncertain++
				totalEarned += pw
				productCheck = &WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        "final_product",
						Status:           StatusOCRUncertain,
						ExpectedStandard: strPtr(expectedProd),
						Actual:           strPtr(rawFP),
						Deducted:         false,
						Message:          "最终乘积存在非二进制 OCR 噪声字符，暂不扣分，待人工核对",
					},
					WeightPoints: pw,
					EarnedPoints: pw,
				}
			} else if normBits == prodBits || normBits == doubleProdBits {
				totalEarned += pw
				productCheck = &WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        "final_product",
						Status:           StatusExactMatch,
						ExpectedStandard: strPtr(expectedProd),
						Actual:           strPtr(rawFP),
						Deducted:         false,
						Message:          "最终乘积补码匹配正确",
					},
					WeightPoints: pw,
					EarnedPoints: pw,
				}
			} else if req.AllowCarryOverTolerance && coProdBits != prodBits && (normBits == coProdBits || normBits == coDoubleProdBits) {
				carryExemptions++
				totalEarned += pw
				productCheck = &WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:         "final_product",
						Status:            StatusCarryOverExempt,
						ExpectedStandard:  strPtr(expectedProd),
						ExpectedCarryOver: strPtr(coExpectedProd),
						Actual:            strPtr(rawFP),
						Deducted:          false,
						Message:           fmt.Sprintf("最终乘积补码与前序连带推演结果 %s 一致，触发连带免扣", coExpectedProd),
					},
					WeightPoints: pw,
					EarnedPoints: pw,
				}
			} else {
				independentErrors++
				errorTags = appendUniqueTag(errorTags, "final_product_error")
				productCheck = &WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        "final_product",
						Status:           StatusIndependentError,
						ExpectedStandard: strPtr(expectedProd),
						Actual:           strPtr(rawFP),
						Deducted:         true,
						Message:          fmt.Sprintf("最终乘积补码错误（期望 %s，实填 %s）", expectedProd, rawFP),
					},
					WeightPoints: pw,
					EarnedPoints: 0.0,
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
		attentionReason = fmt.Sprintf("L2 竖式检出 %d 处错位，另有 %d 步存在 OCR 噪声待人工核对", independentErrors, ocrUncertain)
	} else if independentErrors > 0 {
		attentionReason = fmt.Sprintf("L2 竖式检出 %d 处错位", independentErrors)
	} else if ocrUncertain > 0 {
		attentionReason = fmt.Sprintf("L2 竖式有 %d 步存在 OCR 噪声字符，暂不扣分，待人工核对", ocrUncertain)
	}

	return &BoothMulReport{
		PluginID:                 BoothMulPluginID,
		PluginName:               BoothMulPluginName,
		Passed:                   passed,
		NeedsAttention:           !passed,
		AttentionReason:          attentionReason,
		TotalIndependentErrors:   independentErrors,
		TotalCarryOverExemptions: carryExemptions,
		TotalOCRUncertain:        ocrUncertain,
		TotalScore:               suggested,
		SuggestedScore:           suggested,
		MaxScore:                 req.MaxScore,
		Summary:                  fmt.Sprintf("Booth 补码一位乘验算完成：独立错误 %d 处，连带免扣 %d 步。", independentErrors, carryExemptions),
		XTwos:                    xTwos,
		NegXTwos:                 negXTwos,
		YTwos:                    yTwos,
		ExpectedProductTwos:      expectedProd,
		StepDiffs:                stepDiffs,
		ProductCheck:             productCheck,
		ErrorTags:                NormalizeErrorTags(errorTags),
	}, nil
}
