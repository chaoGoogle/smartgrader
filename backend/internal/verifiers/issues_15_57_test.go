package verifiers

import (
	"strings"
	"testing"
)

// TestIssue16RestoringDivMissingFinalQuotientAndCarryOver 验证 #16：
// 1. 缺失最终商时仍计入分母并扣分（不能拿满分）；
// 2. 步中非二进制 OCR 噪声仅降级该步而非整体中止。
func TestIssue16RestoringDivMissingFinalQuotientAndCarryOver(t *testing.T) {
	rep, err := VerifyRestoringDiv(RestoringDivRequest{
		X:        "0.1011",
		Y:        "0.1101",
		Mode:     "non_restoring",
		MaxScore: 25,
		Steps: []DivStepInput{
			{Step: 1, QuotientBit: "1"},
			{Step: 2, QuotientBit: "1"},
			{Step: 3, QuotientBit: "0"},
			{Step: 4, QuotientBit: "1"},
		},
		FinalQuotient: nil, // 缺失最终商
	})
	if err != nil {
		t.Fatalf("VerifyRestoringDiv returned error: %v", err)
	}
	if rep.SuggestedScore >= rep.MaxScore {
		t.Fatalf("expected deduction when final_quotient is missing, got %.2f / %.2f", rep.SuggestedScore, rep.MaxScore)
	}
	if !rep.NeedsAttention {
		t.Fatalf("expected NeedsAttention=true when final_quotient is missing")
	}

	// 非二进制噪声步应仅降级单步为 ocr_uncertain
	noiseRep, err := VerifyRestoringDiv(RestoringDivRequest{
		X:        "0.1011",
		Y:        "0.1101",
		Mode:     "non_restoring",
		MaxScore: 25,
		Steps: []DivStepInput{
			{Step: 1, QuotientBit: "1"},
			{Step: 2, QuotientBit: "模糊?"},
			{Step: 3, QuotientBit: "0"},
			{Step: 4, QuotientBit: "1"},
		},
	})
	if err != nil {
		t.Fatalf("VerifyRestoringDiv noise returned error: %v", err)
	}
	if len(noiseRep.StepDiffs) != 5 {
		t.Fatalf("expected 5 step diffs even with OCR noise, got %d", len(noiseRep.StepDiffs))
	}
	if noiseRep.StepDiffs[2].Status != StatusIndependentError || !strings.Contains(noiseRep.StepDiffs[2].Note, "非二进制噪声") {
		t.Fatalf("expected step 2 degraded with non-binary noise note, got status=%s note=%q", noiseRep.StepDiffs[2].Status, noiseRep.StepDiffs[2].Note)
	}
}

// TestIssue23ParseCapacityToBitsIECAndMultiUnit 验证 #23：KiB/MiB 与多单位等式表达式解析。
func TestIssue23ParseCapacityToBitsIECAndMultiUnit(t *testing.T) {
	bits, err := ParseCapacityToBits("16 KiB", 32)
	if err != nil || bits != 16*1024*8 {
		t.Fatalf("16 KiB expected %d bits, got %d (err=%v)", 16*1024*8, bits, err)
	}
	bits2, err := ParseCapacityToBits("131072 bits = 16 KB", 32)
	if err != nil || bits2 != 131072 {
		t.Fatalf("multi-unit expression expected 131072 bits, got %d (err=%v)", bits2, err)
	}
	bits3, err := ParseCapacityToBits("16 KB（131072 比特）", 32)
	if err != nil || bits3 != 131072 {
		t.Fatalf("Chinese parens + 比特 expected 131072 bits, got %d (err=%v)", bits3, err)
	}
}

// TestIssue42CacheDirectMap64BitGuardAndLabels 验证 #42：64位地址防移位溢出与中文标签识别。
func TestIssue42CacheDirectMap64BitGuardAndLabels(t *testing.T) {
	if role := classifyBoxRole("区号"); role != "tag" {
		t.Fatalf("expected 区号 -> tag, got %s", role)
	}
	if role := classifyBoxRole("字块号"); role != "index" {
		t.Fatalf("expected 字块号 -> index, got %s", role)
	}
	rep, err := VerifyCacheDirectMap(CacheDirectMapRequest{
		MainMemAddrBits: 64,
		WordsPerBlock:   8,
		WordSizeBits:    32,
		CacheDataWords:  4096,
		WriteBack:       true,
		MaxScore:        20,
	})
	if err != nil {
		t.Fatalf("VerifyCacheDirectMap returned error: %v", err)
	}
	if rep.ExpectedTotalBits <= 0 {
		t.Fatalf("expected valid total bits for 64-bit address, got %d", rep.ExpectedTotalBits)
	}
}

// TestIssue43BoothMulOCRNoisePerStep 验证 #43：Booth 算法单步 OCR 噪声降级单步而非整题中止。
func TestIssue43BoothMulOCRNoisePerStep(t *testing.T) {
	rep, err := VerifyBoothMul(BoothMulRequest{
		X:                       "-0.1101",
		Y:                       "0.1011",
		MaxScore:                30,
		AllowCarryOverTolerance: true,
		Steps: []BoothStepInput{
			{Step: 1, AfterStepP: "模糊无法识别"},
		},
	})
	if err != nil {
		t.Fatalf("VerifyBoothMul returned error: %v", err)
	}
	if len(rep.StepDiffs) == 0 {
		t.Fatalf("expected step diffs generated even with OCR noise")
	}
	if rep.StepDiffs[0].Status != StatusOCRUncertain {
		t.Fatalf("expected step 1 StatusOCRUncertain, got %s", rep.StepDiffs[0].Status)
	}
}

// TestIssue44SignMagMulRejectOverflowDoubleSign 验证 #44：原码一位乘拒绝 01/10 溢出双符号位。
func TestIssue44SignMagMulRejectOverflowDoubleSign(t *testing.T) {
	if _, _, err := normProductBits("01.10001111"); err == nil {
		t.Fatalf("expected 01.10001111 to be rejected as overflow double sign")
	}
	if _, _, err := normProductBits("10.10001111"); err == nil {
		t.Fatalf("expected 10.10001111 to be rejected as overflow double sign")
	}
	if s, f, err := normProductBits("00.10001111"); err != nil || s != "0" || f != "10001111" {
		t.Fatalf("expected 00.10001111 -> (0, 10001111), got (%q, %q, err=%v)", s, f, err)
	}
}
