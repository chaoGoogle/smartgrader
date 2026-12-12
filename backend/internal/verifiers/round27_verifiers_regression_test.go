package verifiers

import "testing"

func TestSignMagMul_CarryOverWithOmittedQAndCoOp(t *testing.T) {
	// x = +0.1101, y = +0.1011 (n=4, pWidth=5)
	// Step 1 (stdBit=1, +|x|): stdSum=01101 -> stdNextP=00110, stdNextQ=1101
	// 假设学生第 1 步把 ShiftedPartialProduct 算错为 00100（且省略 ShiftedMultiplierLow）：
	// 连带推演 Step 2 (coBit=1, +|x|): coSum=00100+01101=10001 -> coNextP=01000, coNextQ=1110
	// 连带推演 Step 3 (coBit=0, +0):   coSum=01000+00000=01000 -> coNextP=00100, coNextQ=0111
	// 连带推演 Step 4 (coBit=1, +|x|): coSum=00100+01101=10001 -> coNextP=01000, coNextQ=1011
	req := SignMagMulRequest{
		X:                    "+0.1101",
		Y:                    "+0.1011",
		GuardBits:               1,
		AllowCarryOverTolerance:     true,
		AssumeMissingIsOCRUncertain: true,
		MaxScore:                10,
		Steps: []SignMagMulStepInput{
			{Step: 1, ShiftedPartialProduct: strPtr("00100")},
			{Step: 2, ShiftedPartialProduct: strPtr("01000")},
			{Step: 3, ShiftedPartialProduct: strPtr("00100")},
			{Step: 4, ShiftedPartialProduct: strPtr("01000")},
		},
	}
	rep, err := VerifySignMagMul(req)
	if err != nil {
		t.Fatalf("VerifySignMagMul error: %v", err)
	}
	if rep.TotalIndependentErrors != 1 {
		t.Fatalf("expected 1 independent error (only step 1), got %d", rep.TotalIndependentErrors)
	}
	if rep.StepDiffs[1].Status != StatusCarryOverExempt {
		t.Fatalf("expected step 2 to be carry_over_exempt when Q omitted, got %s", rep.StepDiffs[1].Status)
	}
}

func TestSignMagMul_CarryOverWhenErrorOnlyInQAndOpFollowsCoBit(t *testing.T) {
	// x = +0.1010, y = +0.1010 (n=4, pWidth=5)
	// Step 1 (stdBit=0): stdNextP=00000, stdNextQ=0101
	// 学生第 1 步 P 正确(00000)，但把 Q 写错为 0100（末位由 1 变成 0）
	// Step 2: stdBit=1 (stdOp="+|x|"), 但 coBit=0 (coOp="+0") -> coNextP=00000, coNextQ=0010
	// 学生第 2 步按 coBit=0 执行 "+0"，得到 P=00000, Q=0010 -> 应触发连带免扣
	req := SignMagMulRequest{
		X:                    "+0.1010",
		Y:                    "+0.1010",
		GuardBits:               1,
		AllowCarryOverTolerance:     true,
		AssumeMissingIsOCRUncertain: true,
		MaxScore:                10,
		Steps: []SignMagMulStepInput{
			{Step: 1, Operation: strPtr("+0"), ShiftedPartialProduct: strPtr("00000"), ShiftedMultiplierLow: strPtr("0100")},
			{Step: 2, Operation: strPtr("+0"), ShiftedPartialProduct: strPtr("00000"), ShiftedMultiplierLow: strPtr("0010")},
			{Step: 3, Operation: strPtr("+0"), ShiftedPartialProduct: strPtr("00000"), ShiftedMultiplierLow: strPtr("0001")},
			{Step: 4, Operation: strPtr("+|x|"), ShiftedPartialProduct: strPtr("00101"), ShiftedMultiplierLow: strPtr("0000")},
		},
	}
	rep, err := VerifySignMagMul(req)
	if err != nil {
		t.Fatalf("VerifySignMagMul error: %v", err)
	}
	if rep.TotalIndependentErrors != 1 {
		t.Fatalf("expected only step 1 independent error, got %d", rep.TotalIndependentErrors)
	}
	if rep.TotalCarryOverExemptions < 1 || rep.StepDiffs[1].Status != StatusCarryOverExempt {
		t.Fatalf("expected step 2 to be carry_over_exempt, got status=%s (exemptions=%d)", rep.StepDiffs[1].Status, rep.TotalCarryOverExemptions)
	}
}

func TestRestoringDiv_FinalQuotientOverflowAndDoubleSign(t *testing.T) {
	// x = +0.1001, y = +0.1011 -> expSign=0, fracQ=1101 (4-bit)
	// 1. 溢出写法 "01.101" 必须被拒绝
	overflowQ := "01.101"
	repOverflow, err := VerifyRestoringDiv(RestoringDivRequest{
		X:          "+0.1001",
		Y:          "+0.1011",
		Mode:          "restoring",
		FinalQuotient: &overflowQ,
		MaxScore:      10,
	})
	if err != nil {
		t.Fatalf("VerifyRestoringDiv overflow error: %v", err)
	}
	if repOverflow.QuotientCheck == nil || repOverflow.QuotientCheck.Status == StatusExactMatch {
		t.Fatalf("expected overflowing final quotient 01.101 to be rejected, got %+v", repOverflow.QuotientCheck)
	}

	// 2. 合法双符号位正数 "00.1101" 必须被接受
	doubleSignQ := "00.1101"
	repDouble, err := VerifyRestoringDiv(RestoringDivRequest{
		X:          "+0.1001",
		Y:          "+0.1011",
		Mode:          "restoring",
		FinalQuotient: &doubleSignQ,
		MaxScore:      10,
	})
	if err != nil {
		t.Fatalf("VerifyRestoringDiv double-sign error: %v", err)
	}
	if repDouble.QuotientCheck == nil || repDouble.QuotientCheck.Status != StatusExactMatch {
		t.Fatalf("expected valid double-sign final quotient 00.1101 to match, got %+v", repDouble.QuotientCheck)
	}
}

func TestBoothMul_OCRUncertainNoDeductionAndPreservesRawQ(t *testing.T) {
	// 构造一步含非二进制噪声的 Q，其余步骤不扣分时，OCR 不确定步不应计为独立错位、不应扣分、且保留原始 StudentQ
	badQ := "01?01"
	req := BoothMulRequest{
		X:     "+0.1101",
		Y:     "+0.1011",
		MaxScore: 10,
		Steps: []BoothStepInput{
			{Step: 1, AfterStepP: "11001", AfterStepQ: &badQ},
		},
	}
	rep, err := VerifyBoothMul(req)
	if err != nil {
		t.Fatalf("VerifyBoothMul error: %v", err)
	}
	if len(rep.StepDiffs) == 0 {
		t.Fatalf("expected step diffs")
	}
	s1 := rep.StepDiffs[0]
	if s1.Status != StatusOCRUncertain {
		t.Fatalf("expected step 1 status=%s, got %s", StatusOCRUncertain, s1.Status)
	}
	if s1.DeductedPoints != 0 || s1.EarnedPoints != s1.WeightPoints {
		t.Fatalf("expected OCR uncertain step not to deduct: earned=%.2f deduct=%.2f weight=%.2f", s1.EarnedPoints, s1.DeductedPoints, s1.WeightPoints)
	}
	if s1.StudentQ != "01?01" {
		t.Fatalf("expected raw StudentQ '01?01' preserved, got %q", s1.StudentQ)
	}
	if rep.Passed || !rep.NeedsAttention {
		t.Fatalf("expected NeedsAttention=true and Passed=false when OCR uncertain exists")
	}
}
