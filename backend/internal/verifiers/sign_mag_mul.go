package verifiers

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

const (
	SignMagMulPluginID   = "sign_mag_mul"
	SignMagMulPluginName = "原码一位乘（双栏部分积 + 乘数丢失位）验算器"
)

// SignMagMulStepInput 表示学生单轮原码一位乘的转写结果。
type SignMagMulStepInput struct {
	Step                  int     `json:"step"`
	MultiplierBit         *string `json:"multiplier_bit,omitempty"`
	Operation             *string `json:"operation,omitempty"`
	SumAfterAdd           *string `json:"sum_after_add,omitempty"`
	ShiftedPartialProduct *string `json:"shifted_partial_product,omitempty"`
	ShiftedMultiplierLow  *string `json:"shifted_multiplier_low,omitempty"`
	DroppedBit            *string `json:"dropped_bit,omitempty"`
}

// SignMagMulRequest 保存原码一位乘验算的题目参数与学生作答步骤。
type SignMagMulRequest struct {
	X                       string  `json:"x"`
	Y                       string  `json:"y"`
	GuardBits               int     `json:"guard_bits"`
	MaxScore                float64 `json:"max_score"`
	AllowCarryOverTolerance bool    `json:"allow_carry_over_tolerance"`
	AllowOmitDroppedBit     *bool   `json:"allow_omit_dropped_bit,omitempty"`
	// AssumeMissingIsOCRUncertain 为 true 时，缺失的轮次/符号位/乘积视为 OCR 未识别，
	// 不扣分但标记待人工确认（避免一行 OCR 识别失败导致整题 0 分）。
	AssumeMissingIsOCRUncertain bool                  `json:"assume_missing_is_ocr_uncertain"`
	Steps                       []SignMagMulStepInput `json:"steps"`
	FinalSignBit                *string               `json:"final_sign_bit,omitempty"`
	FinalProduct                *string               `json:"final_product,omitempty"`
}

func defaultSignMagMulRequest() SignMagMulRequest {
	return SignMagMulRequest{
		GuardBits:               2,
		MaxScore:                30.0,
		AllowCarryOverTolerance: true,
	}
}

// SignMagMulStepDiff 对应前端 L2StepDiff JSON 协议的单步验算差异。
type SignMagMulStepDiff struct {
	Step               int         `json:"step"`
	MultiplierBit      string      `json:"multiplier_bit"`
	Operation          string      `json:"operation"`
	ExpectedSum        string      `json:"expected_sum"`
	ExpectedShiftedP   string      `json:"expected_shifted_p"`
	ExpectedShiftedQ   string      `json:"expected_shifted_q"`
	ExpectedDropped    string      `json:"expected_dropped"`
	CarryOverExpectedP *string     `json:"carry_over_expected_p,omitempty"`
	StudentShiftedP    string      `json:"student_shifted_p"`
	StudentShiftedQ    string      `json:"student_shifted_q"`
	Status             FieldStatus `json:"status"`
	MismatchIndices    []int       `json:"mismatch_indices"`
	WeightPoints       float64     `json:"weight_points"`
	EarnedPoints       float64     `json:"earned_points"`
	DeductedPoints     float64     `json:"deducted_points"`
	Note               string      `json:"note"`
}

// SignMagMulReport 是原码一位乘的完整验算报告。
type SignMagMulReport struct {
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
	ExpectedSignBit          string               `json:"expected_sign_bit"`
	ExpectedProduct          string               `json:"expected_product"`
	StepDiffs                []SignMagMulStepDiff `json:"step_diffs"`
	SignCheck                WeightedFieldCheck   `json:"sign_check"`
	ProductCheck             WeightedFieldCheck   `json:"product_check"`
	ErrorTags                []string             `json:"error_tags,omitempty"`
}

func normSignMagOp(raw *string) string {
	if raw == nil || strings.TrimSpace(*raw) == "" {
		return ""
	}
	s := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(*raw), " ", ""))
	switch s {
	case "+X", "+|X|", "|X|", "X":
		return "+X"
	case "+0", "0":
		return "+0"
	default:
		return s
	}
}

var errProductOverflow = errors.New("乘积整数位或符号位溢出")

func normProductBits(raw string) (string, string, error) {
	s := strings.ReplaceAll(normalizeSignPrefix(raw), " ", "")
	if strings.HasPrefix(s, "+") || strings.HasPrefix(s, "-") {
		sb, intPart, frac, err := ParseSignedFraction(s)
		if err != nil {
			return "", "", err
		}
		if strings.TrimLeft(intPart, "0") != "" {
			return "", "", fmt.Errorf("%w: 期望纯小数（整数部分为 0），实际 %q", errProductOverflow, raw)
		}
		return strconv.Itoa(sb), frac, nil
	}
	if idx := strings.IndexByte(s, '.'); idx >= 0 {
		left, err := NormalizeBits(s[:idx])
		if err != nil {
			return "", "", err
		}
		right, err := NormalizeBits(s[idx+1:])
		if err != nil {
			return "", "", err
		}
		// 仅允许单符号位（0/1）或一致双符号位（00/11），拒绝 01/10 溢出符号位静默截断。
		if left != "0" && left != "1" && left != "00" && left != "11" {
			return "", "", fmt.Errorf("%w: 乘积符号位异常（疑似溢出）：%q", errProductOverflow, raw)
		}
		return left[:1], right, nil
	}
	b, err := NormalizeBits(s)
	if err != nil {
		return "", "", err
	}
	// 单字符输入（如 "0" 或 "1"）避免切片 b[1:] 为空导致 DiffBits 报错触发 L1 降级。
	if len(b) == 1 {
		return b, b, nil
	}
	return b[:1], b[1:], nil
}

// VerifySignMagMul 对原码一位乘执行逐轮验算并支持连带容错与 OCR 不确定保护。
func VerifySignMagMul(req SignMagMulRequest) (*SignMagMulReport, error) {
	if req.GuardBits != 1 && req.GuardBits != 2 {
		return nil, fmt.Errorf("guard_bits 必须为 1 或 2，当前为 %d", req.GuardBits)
	}
	sx, xFrac, err := ParsePureFraction(req.X)
	if err != nil {
		return nil, err
	}
	sy, yFrac, err := ParsePureFraction(req.Y)
	if err != nil {
		return nil, err
	}

	// 若被乘数或乘数为 0，则乘积真值为 0，后续符号校验放行 ±0。
	isZeroProduct := strings.Trim(xFrac, "0") == "" || strings.Trim(yFrac, "0") == ""

	n := len(yFrac)
	pWidth := req.GuardBits + len(xFrac)
	absX := strings.Repeat("0", req.GuardBits) + xFrac
	zeroP := strings.Repeat("0", pWidth)

	stdP := zeroP
	stdQ := yFrac
	coP := zeroP
	coQ := yFrac

	stepMap := make(map[int]SignMagMulStepInput, len(req.Steps))
	for _, item := range req.Steps {
		stepMap[item.Step] = item
	}
	// 只有至少解析出一轮有效移位部分积时，才把其余缺失轮次判定为 OCR 未识别；
	// 空白步骤或越界步号不计入有效轮次，避免整体 OCR 失败时误给满分。
	hasAnyParsedStep := false
	for stepIdx := 1; stepIdx <= n; stepIdx++ {
		if item, ok := stepMap[stepIdx]; ok && item.ShiftedPartialProduct != nil && strings.TrimSpace(*item.ShiftedPartialProduct) != "" {
			hasAnyParsedStep = true
			break
		}
	}
	assumeOCRUncertain := req.AssumeMissingIsOCRUncertain && hasAnyParsedStep

	stepDiffs := make([]SignMagMulStepDiff, 0, n)
	errorTags := make([]string, 0, 4)
	independentErrors := 0
	carryExemptions := 0
	ocrUncertain := 0

	nominals := make([]float64, 0, n+2)
	for i := 0; i < n; i++ {
		nominals = append(nominals, 4.0)
	}
	nominals = append(nominals, 2.0, 4.0)
	scaledWeights := scaleWeights(nominals, req.MaxScore)
	stepWeight := 0.0
	if n > 0 {
		stepWeight = scaledWeights[0]
	}
	signWeight := scaledWeights[n]
	prodWeight := scaledWeights[n+1]

	for stepIdx := 1; stepIdx <= n; stepIdx++ {
		stdBit := stdQ[len(stdQ)-1:]
		stdOp := "+0"
		stdAdd := zeroP
		if stdBit == "1" {
			stdOp = "+X"
			stdAdd = absX
		}
		stdSum, err := AddBinaryMod(stdP, stdAdd, pWidth)
		if err != nil {
			return nil, err
		}
		stdDrop := stdQ[len(stdQ)-1:]
		stdNextQ := stdSum[len(stdSum)-1:] + stdQ[:len(stdQ)-1]
		stdNextP := "0" + stdSum[:len(stdSum)-1]

		coBit := coQ[len(coQ)-1:]
		coOp := "+0"
		coAdd := zeroP
		if coBit == "1" {
			coOp = "+X"
			coAdd = absX
		}
		coSum, err := AddBinaryMod(coP, coAdd, pWidth)
		if err != nil {
			return nil, err
		}
		coNextQ := coSum[len(coSum)-1:] + coQ[:len(coQ)-1]
		coNextP := "0" + coSum[:len(coSum)-1]

		stu, exists := stepMap[stepIdx]
		if !exists || stu.ShiftedPartialProduct == nil || strings.TrimSpace(*stu.ShiftedPartialProduct) == "" {
			if assumeOCRUncertain {
				// OCR 未转写本轮：无法区分学生漏写还是识别丢失 -> 不扣分，转人工确认。
				ocrUncertain++
				stepDiffs = append(stepDiffs, SignMagMulStepDiff{
					Step:             stepIdx,
					MultiplierBit:    stdBit,
					Operation:        stdOp,
					ExpectedSum:      stdSum,
					ExpectedShiftedP: stdNextP,
					ExpectedShiftedQ: stdNextQ,
					ExpectedDropped:  stdDrop,
					Status:           StatusOCRUncertain,
					MismatchIndices:  []int{},
					WeightPoints:     stepWeight,
					EarnedPoints:     stepWeight,
					DeductedPoints:   0,
					Note:             fmt.Sprintf("第 %d 轮 OCR 未识别到，不扣分，请人工确认", stepIdx),
				})
				stdP, stdQ = stdNextP, stdNextQ
				coP, coQ = coNextP, coNextQ
				continue
			}
			independentErrors++
			errorTags = appendUniqueTag(errorTags, "partial_product_error")
			stepDiffs = append(stepDiffs, SignMagMulStepDiff{
				Step:             stepIdx,
				MultiplierBit:    stdBit,
				Operation:        stdOp,
				ExpectedSum:      stdSum,
				ExpectedShiftedP: stdNextP,
				ExpectedShiftedQ: stdNextQ,
				ExpectedDropped:  stdDrop,
				Status:           StatusMissing,
				MismatchIndices:  []int{},
				WeightPoints:     stepWeight,
				EarnedPoints:     0.0,
				DeductedPoints:   stepWeight,
				Note:             fmt.Sprintf("第 %d 轮作答缺失", stepIdx),
			})
			stdP, stdQ = stdNextP, stdNextQ
			coP, coQ = coNextP, coNextQ
			continue
		}

		stuPNorm, pErr := NormalizeBits(*stu.ShiftedPartialProduct)
		hasStuQ := stu.ShiftedMultiplierLow != nil && strings.TrimSpace(*stu.ShiftedMultiplierLow) != ""
		stuQNorm := stdNextQ
		var qErr error
		if hasStuQ {
			stuQNorm, qErr = NormalizeBits(*stu.ShiftedMultiplierLow)
		}
		var auxErr error
		auxStdOK := true
		auxCoOK := true
		if pErr == nil && qErr == nil {
			if stu.SumAfterAdd != nil && strings.TrimSpace(*stu.SumAfterAdd) != "" {
				stuSum, sErr := NormalizeBits(*stu.SumAfterAdd)
				if sErr != nil {
					auxErr = sErr
				} else {
					auxStdOK = stuSum == stdSum
					auxCoOK = stuSum == coSum
				}
			}
			if auxErr == nil && stu.DroppedBit != nil && strings.TrimSpace(*stu.DroppedBit) != "" {
				stuDrop, dErr := NormalizeBits(*stu.DroppedBit)
				if dErr != nil {
					auxErr = dErr
				} else {
					auxStdOK = auxStdOK && stuDrop == stdDrop
					auxCoOK = auxCoOK && stuDrop == coQ[len(coQ)-1:]
				}
			} else if auxErr == nil && req.AllowOmitDroppedBit != nil && !*req.AllowOmitDroppedBit {
				auxStdOK = false
				auxCoOK = false
			}
		}
		if pErr != nil || qErr != nil || auxErr != nil {
			ocrUncertain++
			stepDiffs = append(stepDiffs, SignMagMulStepDiff{
				Step:             stepIdx,
				MultiplierBit:    stdBit,
				Operation:        stdOp,
				ExpectedSum:      stdSum,
				ExpectedShiftedP: stdNextP,
				ExpectedShiftedQ: stdNextQ,
				ExpectedDropped:  stdDrop,
				StudentShiftedP:  strings.TrimSpace(*stu.ShiftedPartialProduct),
				StudentShiftedQ:  stuQNorm,
				Status:           StatusOCRUncertain,
				MismatchIndices:  []int{},
				WeightPoints:     stepWeight,
				EarnedPoints:     stepWeight,
				DeductedPoints:   0.0,
				Note:             fmt.Sprintf("第 %d 轮存在非二进制 OCR 噪声字符，未扣分，待人工核对", stepIdx),
			})
			stdP, stdQ = stdNextP, stdNextQ
			coP, coQ = coNextP, coNextQ
			continue
		}

		diffStdP, err := DiffBits(stdNextP, stuPNorm)
		if err != nil {
			return nil, err
		}
		diffCoP, err := DiffBits(coNextP, stuPNorm)
		if err != nil {
			return nil, err
		}

		qMatchesStd := !hasStuQ || stuQNorm == stdNextQ
		qMatchesCo := !hasStuQ || stuQNorm == coNextQ
		opEmpty := stu.Operation == nil || strings.TrimSpace(*stu.Operation) == ""
		opStdOK := opEmpty || normSignMagOp(stu.Operation) == stdOp
		opCoOK := opEmpty || normSignMagOp(stu.Operation) == coOp

		var (
			status     FieldStatus
			earned     float64
			deduct     float64
			mismatches []int
			note       string
		)

		if diffStdP.IsExactMatch && qMatchesStd && opStdOK && auxStdOK {
			status = StatusExactMatch
			earned = stepWeight
			deduct = 0.0
			mismatches = []int{}
			note = "本轮加法与右移完全准确"
		} else if req.AllowCarryOverTolerance && (coNextP != stdNextP || (hasStuQ && coNextQ != stdNextQ)) && diffCoP.IsExactMatch && qMatchesCo && opCoOK && auxCoOK {
			status = StatusCarryOverExempt
			carryExemptions++
			earned = stepWeight
			deduct = 0.0
			mismatches = []int{}
			note = fmt.Sprintf("按前轮错值连带推演一致（%s | %s），连带免扣", coNextP, coNextQ)
		} else {
			status = StatusIndependentError
			independentErrors++
			errorTags = appendUniqueTag(errorTags, "partial_product_error")
			earned = 0.0
			deduct = stepWeight
			mismatches = diffStdP.MismatchIndices
			if diffStdP.IsExactMatch && qMatchesStd && opStdOK {
				note = fmt.Sprintf("第 %d 轮加后部分积/丢失位与标准不符（应为 %s / %s）", stepIdx, stdSum, stdDrop)
			} else {
				posText := "低位/操作"
				if len(mismatches) > 0 {
					parts := make([]string, len(mismatches))
					for i, idx := range mismatches {
						parts[i] = fmt.Sprintf("第%d位", idx+1)
					}
					posText = strings.Join(parts, "、")
				}
				note = fmt.Sprintf("第 %d 轮右移部分积错位（%s），标准值 %s", stepIdx, posText, stdNextP)
			}
		}

		var coExpP *string
		if coNextP != stdNextP {
			coExpP = strPtr(coNextP)
		}

		stepDiffs = append(stepDiffs, SignMagMulStepDiff{
			Step:               stepIdx,
			MultiplierBit:      stdBit,
			Operation:          stdOp,
			ExpectedSum:        stdSum,
			ExpectedShiftedP:   stdNextP,
			ExpectedShiftedQ:   stdNextQ,
			ExpectedDropped:    stdDrop,
			CarryOverExpectedP: coExpP,
			StudentShiftedP:    stuPNorm,
			StudentShiftedQ:    stuQNorm,
			Status:             status,
			MismatchIndices:    mismatches,
			WeightPoints:       stepWeight,
			EarnedPoints:       earned,
			DeductedPoints:     deduct,
			Note:               note,
		})

		stdP, stdQ = stdNextP, stdNextQ
		if len(stuPNorm) == pWidth {
			coP = stuPNorm
		} else {
			coP = coNextP
		}
		if hasStuQ && len(stuQNorm) == n {
			coQ = stuQNorm
		} else {
			coQ = coNextQ
		}
	}

	// 符号位异或校验（乘积为 0 时放行 0/1 两种符号位写法）。
	expSign := strconv.Itoa(sx ^ sy)
	var (
		signCheck  WeightedFieldCheck
		signDeduct float64
	)
	if req.FinalSignBit == nil || strings.TrimSpace(*req.FinalSignBit) == "" {
		if assumeOCRUncertain {
			ocrUncertain++
			signCheck = WeightedFieldCheck{
				FieldCheckResult: FieldCheckResult{
					FieldName:        "final_sign_bit",
					Status:           StatusOCRUncertain,
					ExpectedStandard: strPtr(expSign),
					Deducted:         false,
					Message:          fmt.Sprintf("符号位 OCR 未识别到（应为 %s），不扣分，请人工确认", expSign),
				},
				WeightPoints: signWeight,
				EarnedPoints: signWeight,
			}
			signDeduct = 0.0
		} else {
			signCheck = WeightedFieldCheck{
				FieldCheckResult: FieldCheckResult{
					FieldName:        "final_sign_bit",
					Status:           StatusMissing,
					ExpectedStandard: strPtr(expSign),
					Deducted:         true,
					Message:          fmt.Sprintf("未写符号位异或结果（应为 %s）", expSign),
				},
				WeightPoints: signWeight,
				EarnedPoints: 0.0,
			}
			independentErrors++
			errorTags = appendUniqueTag(errorTags, "sign_bit_error")
			signDeduct = signWeight
		}
	} else {
		stuSign, err := NormalizeBits(*req.FinalSignBit)
		if err != nil {
			ocrUncertain++
			signCheck = WeightedFieldCheck{
				FieldCheckResult: FieldCheckResult{
					FieldName:        "final_sign_bit",
					Status:           StatusOCRUncertain,
					ExpectedStandard: strPtr(expSign),
					Actual:           strPtr(strings.TrimSpace(*req.FinalSignBit)),
					Deducted:         false,
					Message:          fmt.Sprintf("符号位存在非二进制 OCR 噪声字符（应为 %s），不扣分，待人工核对", expSign),
				},
				WeightPoints: signWeight,
				EarnedPoints: signWeight,
			}
			signDeduct = 0.0
		} else if stuSign == expSign || (isZeroProduct && (stuSign == "0" || stuSign == "1")) {
			signCheck = WeightedFieldCheck{
				FieldCheckResult: FieldCheckResult{
					FieldName:        "final_sign_bit",
					Status:           StatusExactMatch,
					ExpectedStandard: strPtr(expSign),
					Actual:           strPtr(stuSign),
					Deducted:         false,
					Message:          "符号位异或正确",
				},
				WeightPoints: signWeight,
				EarnedPoints: signWeight,
			}
			signDeduct = 0.0
		} else {
			signCheck = WeightedFieldCheck{
				FieldCheckResult: FieldCheckResult{
					FieldName:        "final_sign_bit",
					Status:           StatusIndependentError,
					ExpectedStandard: strPtr(expSign),
					Actual:           strPtr(*req.FinalSignBit),
					Deducted:         true,
					Message:          fmt.Sprintf("符号位错误，应为 %s", expSign),
				},
				WeightPoints: signWeight,
				EarnedPoints: 0.0,
			}
			independentErrors++
			errorTags = appendUniqueTag(errorTags, "sign_bit_error")
			signDeduct = signWeight
		}
	}

	// 最终乘积核对。
	stdMag := stdP[req.GuardBits:] + stdQ
	coMag := coP[req.GuardBits:] + coQ
	signChar := "+"
	if expSign == "1" {
		signChar = "-"
	}
	expProdStr := fmt.Sprintf("%s0.%s", signChar, stdMag)
	coProdStr := fmt.Sprintf("%s0.%s", signChar, coMag)

	var (
		productCheck WeightedFieldCheck
		prodDeduct   float64
	)
	if req.FinalProduct == nil || strings.TrimSpace(*req.FinalProduct) == "" {
		if assumeOCRUncertain {
			ocrUncertain++
			productCheck = WeightedFieldCheck{
				FieldCheckResult: FieldCheckResult{
					FieldName:        "final_product",
					Status:           StatusOCRUncertain,
					ExpectedStandard: strPtr(expProdStr),
					Deducted:         false,
					Message:          fmt.Sprintf("最终乘积 OCR 未识别到（标准答案 %s），不扣分，请人工确认", expProdStr),
				},
				WeightPoints: prodWeight,
				EarnedPoints: prodWeight,
			}
			prodDeduct = 0.0
		} else {
			productCheck = WeightedFieldCheck{
				FieldCheckResult: FieldCheckResult{
					FieldName:        "final_product",
					Status:           StatusMissing,
					ExpectedStandard: strPtr(expProdStr),
					Deducted:         true,
					Message:          fmt.Sprintf("未给出最终乘积（标准答案 %s）", expProdStr),
				},
				WeightPoints: prodWeight,
				EarnedPoints: 0.0,
			}
			independentErrors++
			errorTags = appendUniqueTag(errorTags, "final_product_error")
			prodDeduct = prodWeight
		}
	} else {
		stuSB, stuMag, err := normProductBits(*req.FinalProduct)
		if err != nil {
			if errors.Is(err, errProductOverflow) {
				productCheck = WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        "final_product",
						Status:           StatusIndependentError,
						ExpectedStandard: strPtr(expProdStr),
						Actual:           strPtr(strings.TrimSpace(*req.FinalProduct)),
						Deducted:         true,
						Message:          fmt.Sprintf("最终乘积整数部分或符号位溢出（标准答案 %s）", expProdStr),
					},
					WeightPoints: prodWeight,
					EarnedPoints: 0.0,
				}
				independentErrors++
				errorTags = appendUniqueTag(errorTags, "overflow_error")
				prodDeduct = prodWeight
			} else {
				ocrUncertain++
				productCheck = WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        "final_product",
						Status:           StatusOCRUncertain,
						ExpectedStandard: strPtr(expProdStr),
						Actual:           strPtr(strings.TrimSpace(*req.FinalProduct)),
						Deducted:         false,
						Message:          fmt.Sprintf("最终乘积存在非二进制 OCR 噪声字符（标准答案 %s），不扣分，待人工核对", expProdStr),
					},
					WeightPoints: prodWeight,
					EarnedPoints: prodWeight,
				}
				prodDeduct = 0.0
			}
		} else if (stuSB == expSign || isZeroProduct) && (stuMag == stdMag || (isZeroProduct && strings.Trim(stuMag, "0") == "")) {
			productCheck = WeightedFieldCheck{
				FieldCheckResult: FieldCheckResult{
					FieldName:        "final_product",
					Status:           StatusExactMatch,
					ExpectedStandard: strPtr(expProdStr),
					Actual:           strPtr(*req.FinalProduct),
					Deducted:         false,
					Message:          "最终乘积完全准确",
				},
				WeightPoints: prodWeight,
				EarnedPoints: prodWeight,
			}
			prodDeduct = 0.0
		} else if req.AllowCarryOverTolerance && (stuSB == expSign || isZeroProduct) && stuMag == coMag && coMag != stdMag {
			// 最终乘积与前序错值连带推演结果一致，触发连带免扣，保留结果分。
			bd, err := DiffBits(stdMag, stuMag)
			if err != nil {
				return nil, err
			}
			productCheck = WeightedFieldCheck{
				FieldCheckResult: FieldCheckResult{
					FieldName:         "final_product",
					Status:            StatusCarryOverExempt,
					ExpectedStandard:  strPtr(expProdStr),
					ExpectedCarryOver: strPtr(coProdStr),
					Actual:            strPtr(*req.FinalProduct),
					BitDiff:           &bd,
					Deducted:          false,
					Message:           fmt.Sprintf("最终乘积按前轮错值连带推演一致（%s vs 标准 %s），触发连带免扣", *req.FinalProduct, expProdStr),
				},
				WeightPoints: prodWeight,
				EarnedPoints: prodWeight,
			}
			carryExemptions++
			prodDeduct = 0.0
		} else {
			var bdPtr *BitDiffResult
			if stuMag != "" {
				if bd, diffErr := DiffBits(stdMag, stuMag); diffErr == nil {
					bdPtr = &bd
				}
			}
			productCheck = WeightedFieldCheck{
				FieldCheckResult: FieldCheckResult{
					FieldName:        "final_product",
					Status:           StatusIndependentError,
					ExpectedStandard: strPtr(expProdStr),
					Actual:           strPtr(*req.FinalProduct),
					BitDiff:          bdPtr,
					Deducted:         true,
					Message:          fmt.Sprintf("最终乘积错误，标准答案应为 %s", expProdStr),
				},
				WeightPoints: prodWeight,
				EarnedPoints: 0.0,
			}
			independentErrors++
			errorTags = appendUniqueTag(errorTags, "final_product_error")
			prodDeduct = prodWeight
		}
	}

	_ = signDeduct
	totalEarned := signCheck.EarnedPoints + productCheck.EarnedPoints
	for _, d := range stepDiffs {
		totalEarned += d.EarnedPoints
	}
	suggested := math.Max(0.0, round1(totalEarned))
	if req.MaxScore > 0 {
		suggested = math.Min(round1(req.MaxScore), suggested)
	} else {
		suggested = 0.0
	}
	passed := independentErrors == 0 && prodDeduct == 0
	attentionReason := ""
	if !passed {
		attentionReason = fmt.Sprintf("L2 竖式检出 %d 处错位", independentErrors)
	}
	if ocrUncertain > 0 {
		ocrNote := fmt.Sprintf("%d 处 OCR 未识别（未扣分）", ocrUncertain)
		if attentionReason == "" {
			attentionReason = "L2 " + ocrNote + "，待人工确认"
		} else {
			attentionReason = attentionReason + "；" + ocrNote + "，待人工确认"
		}
	}
	summary := fmt.Sprintf(
		"原码一位乘验算完成：独立错误 %d 处，连带免扣 %d 轮，OCR 未识别 %d 处（未扣分），建议得分 %s/%s。",
		independentErrors,
		carryExemptions,
		ocrUncertain,
		formatFloatCompact(suggested),
		formatFloatCompact(req.MaxScore),
	)

	return &SignMagMulReport{
		PluginID:                 SignMagMulPluginID,
		PluginName:               SignMagMulPluginName,
		Passed:                   passed && ocrUncertain == 0,
		NeedsAttention:           !passed || ocrUncertain > 0,
		AttentionReason:          attentionReason,
		TotalIndependentErrors:   independentErrors,
		TotalCarryOverExemptions: carryExemptions,
		TotalOCRUncertain:        ocrUncertain,
		TotalScore:               suggested,
		SuggestedScore:           suggested,
		MaxScore:                 req.MaxScore,
		Summary:                  summary,
		ExpectedSignBit:          expSign,
		ExpectedProduct:          expProdStr,
		StepDiffs:                stepDiffs,
		SignCheck:                signCheck,
		ProductCheck:             productCheck,
		ErrorTags:                NormalizeErrorTags(errorTags),
	}, nil
}
