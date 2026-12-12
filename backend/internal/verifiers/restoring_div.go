package verifiers

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

const (
	RestoringDivPluginID   = "restoring_div"
	RestoringDivPluginName = "原码恢复余数除 / 加减交替除逐位验算器"
)

// DivStepInput represents one student-transcribed division step.
type DivStepInput struct {
	Step        int     `json:"step"`
	QuotientBit string  `json:"quotient_bit"`
	Remainder   *string `json:"remainder,omitempty"`
}

// RestoringDivRequest holds parameters for restoring / non-restoring sign-magnitude division.
type RestoringDivRequest struct {
	X             string         `json:"x"`
	Y             string         `json:"y"`
	Mode          string         `json:"mode"`
	MaxScore      float64        `json:"max_score"`
	Steps         []DivStepInput `json:"steps"`
	FinalQuotient *string        `json:"final_quotient,omitempty"`
}

func defaultRestoringDivRequest() RestoringDivRequest {
	return RestoringDivRequest{
		Mode:     "non_restoring",
		MaxScore: 25.0,
	}
}

// DivStepDiff represents a per-step comparison for division verification.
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

// RestoringDivReport is the full verification report for restoring / non-restoring division.
type RestoringDivReport struct {
	PluginID                 string              `json:"plugin_id"`
	PluginName               string              `json:"plugin_name"`
	Passed                   bool                `json:"passed"`
	NeedsAttention           bool                `json:"needs_attention"`
	AttentionReason          string              `json:"attention_reason"`
	TotalIndependentErrors   int                 `json:"total_independent_errors"`
	TotalCarryOverExemptions int                 `json:"total_carry_over_exemptions"`
	TotalScore               float64             `json:"total_score"`
	SuggestedScore           float64             `json:"suggested_score"`
	MaxScore                 float64             `json:"max_score"`
	Summary                  string              `json:"summary"`
	ExpectedSignBit          string              `json:"expected_sign_bit"`
	ExpectedQuotient         string              `json:"expected_quotient"`
	StepDiffs                []DivStepDiff       `json:"step_diffs"`
	QuotientCheck            *WeightedFieldCheck `json:"quotient_check,omitempty"`
}

// VerifyRestoringDiv verifies fixed-point sign-magnitude division (restoring or non_restoring).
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

	n := len(xFrac)
	scale := len(xFrac)
	if len(yFrac) > scale {
		scale = len(yFrac)
	}
	if scale > 60 {
		return nil, fmt.Errorf("定点除法小数位宽超出 60 位安全上限：%d", scale)
	}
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
	expectedQBits = append(expectedQBits, "0")
	expectedRems = append(expectedRems, IntToTwos(rem, scale+1))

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
		}
	}

	stepMap := make(map[int]DivStepInput, len(req.Steps))
	for _, s := range req.Steps {
		stepMap[s.Step] = s
	}

	hasFinalQuotient := req.FinalQuotient != nil && strings.TrimSpace(*req.FinalQuotient) != ""
	// 最终商固定计入权重分母，防止漏写最终商反拿满分
	totalItems := len(expectedQBits) + 1
	nominals := make([]float64, totalItems)
	for i := range nominals {
		nominals[i] = 1.0
	}
	itemWeights := scaleWeights(nominals, req.MaxScore)

	stepDiffs := make([]DivStepDiff, 0, len(expectedQBits))
	independentErrors := 0
	carryOverExemptions := 0
	totalEarned := 0.0

	// 连带推演余数基准（基于前轮学生余数继续推演，支持连带免扣）
	coRem := absX - absY
	remBitWidth := scale + 1

	for idx, expQ := range expectedQBits {
		w := itemWeights[idx]
		expR := expectedRems[idx]

		var coExpQ, coExpR string
		var coNextRem int64
		if idx == 0 {
			coExpQ = "0"
			coExpR = IntToTwos(coRem, remBitWidth)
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
		}

		stu, exists := stepMap[idx]
		if !exists {
			independentErrors++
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
			independentErrors++
			stepDiffs = append(stepDiffs, DivStepDiff{
				Step:              idx,
				ExpectedQBit:      expQ,
				StudentQBit:       strings.TrimSpace(stu.QuotientBit),
				ExpectedRemainder: expR,
				StudentRemainder:  stuR,
				Status:            StatusIndependentError,
				WeightPoints:      w,
				EarnedPoints:      0.0,
				DeductedPoints:    w,
				Note:              fmt.Sprintf("第 %d 轮包含非二进制噪声字符，待人工核对", idx),
			})
			coRem = coNextRem
			continue
		}

		remOK := !hasRem || stuR == expR
		coRemOK := !hasRem || stuR == coExpR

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
		} else if idx > 0 && (coExpQ != expQ || coExpR != expR) && stuQ == coExpQ && coRemOK {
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
				note = fmt.Sprintf("第 %d 轮余数错（应为 %s，实填 %s）", idx, expR, stuR)
			} else {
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

		// 若学生填写了合法余数，以其作为下一轮连带推演基准
		if hasRem && len(stuR) == remBitWidth {
			if parsedRem, err := parseTwosBits(stuR); err == nil {
				if idx == 0 && req.Mode == "restoring" {
					coRem = parsedRem + absY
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

	qw := itemWeights[len(expectedQBits)]
	var quotientCheck *WeightedFieldCheck
	if hasFinalQuotient {
		sClean := normalizeSignPrefix(*req.FinalQuotient)
		var ok bool
		if strings.HasPrefix(sClean, "+") || strings.HasPrefix(sClean, "-") {
			fs, _, ff, err := ParseSignedFraction(sClean)
			if err == nil {
				if bd, err2 := DiffBits(fracQ, ff); err2 == nil {
					ok = strconv.Itoa(fs) == expSign && bd.IsExactMatch
				}
			}
		} else {
			if bd, err := DiffBits(expSign+fracQ, sClean); err == nil {
				ok = bd.IsExactMatch
			}
		}
		if ok {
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
		} else {
			independentErrors++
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
	} else {
		independentErrors++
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
	passed := independentErrors == 0
	attentionReason := ""
	if !passed {
		attentionReason = fmt.Sprintf("L2 竖式检出 %d 处错位", independentErrors)
	}

	return &RestoringDivReport{
		PluginID:                 RestoringDivPluginID,
		PluginName:               RestoringDivPluginName,
		Passed:                   passed,
		NeedsAttention:           !passed,
		AttentionReason:          attentionReason,
		TotalIndependentErrors:   independentErrors,
		TotalCarryOverExemptions: carryOverExemptions,
		TotalScore:               suggested,
		SuggestedScore:           suggested,
		MaxScore:                 req.MaxScore,
		Summary:                  fmt.Sprintf("原码除法验算完成：标准商 %s，独立错误 %d 处，连带免扣 %d 轮。", expQuot, independentErrors, carryOverExemptions),
		ExpectedSignBit:          expSign,
		ExpectedQuotient:         expQuot,
		StepDiffs:                stepDiffs,
		QuotientCheck:            quotientCheck,
	}, nil
}

func parseTwosBits(bits string) (int64, error) {
	if len(bits) == 0 || len(bits) > 62 {
		return 0, fmt.Errorf("invalid twos bit width: %d", len(bits))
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
