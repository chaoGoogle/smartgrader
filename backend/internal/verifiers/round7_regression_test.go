package verifiers

import (
	"strings"
	"testing"
)

// TestRound7SignMagMulHandlesNoiseAndBlankSignBit 验证空白符号位与单步 OCR 噪声字符不会中止整题验算（#171）。
func TestRound7SignMagMulHandlesNoiseAndBlankSignBit(t *testing.T) {
	blankSign := "   "
	noisyP := "00.1O11"
	noisyProd := "-0.1O110011"
	req := SignMagMulRequest{
		X:                       "+0.1101",
		Y:                       "-0.1011",
		GuardBits:               2,
		MaxScore:                30,
		AllowCarryOverTolerance: true,
		Steps: []SignMagMulStepInput{
			{Step: 1, ShiftedPartialProduct: &noisyP},
		},
		FinalSignBit: &blankSign,
		FinalProduct: &noisyProd,
	}
	rep, err := VerifySignMagMul(req)
	if err != nil {
		t.Fatalf("VerifySignMagMul should not abort on OCR noise / blank sign bit, got err: %v", err)
	}
	if !rep.NeedsAttention || rep.TotalOCRUncertain < 2 {
		t.Fatalf("expected NeedsAttention=true and TotalOCRUncertain>=2, got needs=%v uncertain=%d", rep.NeedsAttention, rep.TotalOCRUncertain)
	}
	if rep.StepDiffs[0].Status != StatusOCRUncertain {
		t.Fatalf("expected step 1 status ocr_uncertain, got %s", rep.StepDiffs[0].Status)
	}
	if rep.SignCheck.Status != StatusMissing {
		t.Fatalf("expected blank sign bit status missing, got %s", rep.SignCheck.Status)
	}
	if rep.ProductCheck.Status != StatusOCRUncertain {
		t.Fatalf("expected noisy final product status ocr_uncertain, got %s", rep.ProductCheck.Status)
	}
}

// TestRound7UnicodeMinusAndFullWidthSignAccepted 验证 Unicode 负号与全角正负号在乘积与商校验中被正确识别（#172）。
func TestRound7UnicodeMinusAndFullWidthSignAccepted(t *testing.T) {
	sb, frac, err := normProductBits("−0.10001111")
	if err != nil {
		t.Fatalf("normProductBits failed on Unicode minus: %v", err)
	}
	if sb != "1" || frac != "10001111" {
		t.Fatalf("unexpected normProductBits result: sign=%q frac=%q", sb, frac)
	}

	// 原码除法最终商含 Unicode 负号 '−' 应判定正确
	finalQ := "−0.1101"
	req := RestoringDivRequest{
		X:             "+0.1011",
		Y:             "-0.1101",
		Mode:          "non_restoring",
		MaxScore:      20,
		FinalQuotient: &finalQ,
	}
	rep, err := VerifyRestoringDiv(req)
	if err != nil {
		t.Fatalf("VerifyRestoringDiv failed: %v", err)
	}
	if rep.QuotientCheck == nil || rep.QuotientCheck.Status != StatusExactMatch {
		t.Fatalf("expected final quotient with Unicode minus to match %s, got %+v", rep.ExpectedQuotient, rep.QuotientCheck)
	}
}

// TestRound7RestoringDivRejectsOverWideFraction 验证原码除法拒绝超过 60 位的小数，防止 int64 左移静默溢出（#173）。
func TestRound7RestoringDivRejectsOverWideFraction(t *testing.T) {
	req := RestoringDivRequest{
		X:        "+0." + strings.Repeat("0", 60) + "1",
		Y:        "+0.1" + strings.Repeat("0", 60),
		Mode:     "restoring",
		MaxScore: 20,
	}
	_, err := VerifyRestoringDiv(req)
	if err == nil || !strings.Contains(err.Error(), "60") {
		t.Fatalf("expected 60-bit width limit error, got: %v", err)
	}
}

// TestRound7BaseWidthAndCapacityOverflowGuards 验证非正位宽防护与容量换算 int64 溢出检查（#174）。
func TestRound7BaseWidthAndCapacityOverflowGuards(t *testing.T) {
	if _, err := AddBinaryMod("101", "010", 0); err == nil {
		t.Fatal("expected error for width=0 in AddBinaryMod")
	}
	if _, err := AddBinaryMod("101", "010", -4); err == nil {
		t.Fatal("expected error for width<0 in AddBinaryMod")
	}
	if got := IntToTwos(5, 0); got != "" {
		t.Fatalf("expected empty string for width=0 in IntToTwos, got %q", got)
	}
	if got := IntToTwos(-1, -3); got != "" {
		t.Fatalf("expected empty string for width<0 in IntToTwos, got %q", got)
	}
	if _, err := ParseCapacityToBits("999999999999999999GB", 32); err == nil {
		t.Fatal("expected int64 overflow error for huge capacity string")
	}
}
