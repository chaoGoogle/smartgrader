package verifiers

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

const (
	BoothMulPluginID   = "booth_mul"
	BoothMulPluginName = "补码一位乘（Booth 算法）逐位验算器"
)

// BoothStepInput represents one student-transcribed step of Booth's multiplication algorithm.
type BoothStepInput struct {
	Step       int     `json:"step"`
	AfterStepP string  `json:"after_step_p"`
	AfterStepQ *string `json:"after_step_q,omitempty"`
}

// BoothMulRequest holds the inputs for Booth 2's-complement multiplication verification.
type BoothMulRequest struct {
	X                       string           `json:"x"`
	Y                       string           `json:"y"`
	MaxScore                float64          `json:"max_score"`
	AllowCarryOverTolerance bool             `json:"allow_carry_over_tolerance"`
	Steps                   []BoothStepInput `json:"steps"`
}

func defaultBoothMulRequest() BoothMulRequest {
	return BoothMulRequest{
		MaxScore:                30.0,
		AllowCarryOverTolerance: true,
	}
}

// BoothStepDiff represents a per-step comparison for Booth multiplication.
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

// BoothMulReport is the full verification report for Booth multiplication.
type BoothMulReport struct {
	PluginID                 string          `json:"plugin_id"`
	PluginName               string          `json:"plugin_name"`
	Passed                   bool            `json:"passed"`
	NeedsAttention           bool            `json:"needs_attention"`
	AttentionReason          string          `json:"attention_reason"`
	TotalIndependentErrors   int             `json:"total_independent_errors"`
	TotalCarryOverExemptions int             `json:"total_carry_over_exemptions"`
	TotalScore               float64         `json:"total_score"`
	SuggestedScore           float64         `json:"suggested_score"`
	MaxScore                 float64         `json:"max_score"`
	Summary                  string          `json:"summary"`
	XTwos                    string          `json:"x_twos"`
	NegXTwos                 string          `json:"neg_x_twos"`
	YTwos                    string          `json:"y_twos"`
	ExpectedProductTwos      string          `json:"expected_product_twos"`
	StepDiffs                []BoothStepDiff `json:"step_diffs"`
}

// VerifyBoothMul verifies Booth 2's-complement 1-bit multiplication (n shifted steps + final unshifted step).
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
	nominals := make([]float64, totalSteps)
	for i := range nominals {
		nominals[i] = 1.0
	}
	stepWeights := scaleWeights(nominals, req.MaxScore)

	stepDiffs := make([]BoothStepDiff, 0, totalSteps)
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

		w := stepWeights[stepIdx-1]
		stu, exists := stepMap[stepIdx]
		if !exists || strings.TrimSpace(stu.AfterStepP) == "" {
			independentErrors++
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
			// 同步推进连带基准，避免缺失单步后后续所有步骤连带基准永久停滞错位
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
		TotalScore:               suggested,
		SuggestedScore:           suggested,
		MaxScore:                 req.MaxScore,
		Summary:                  fmt.Sprintf("Booth 补码一位乘验算完成：独立错误 %d 处，连带免扣 %d 步。", independentErrors, carryExemptions),
		XTwos:                    xTwos,
		NegXTwos:                 negXTwos,
		YTwos:                    yTwos,
		ExpectedProductTwos:      expectedProd,
		StepDiffs:                stepDiffs,
	}, nil
}
