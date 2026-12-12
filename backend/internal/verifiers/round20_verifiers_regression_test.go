package verifiers

import (
	"strings"
	"testing"
)

func TestCacheDirectMap_MainMemBlockLabelClassifiedAsTag(t *testing.T) {
	if got := classifyBoxRole("主存块号"); got != "tag" {
		t.Fatalf("「主存块号」应归类为 tag，实际 %q", got)
	}
	if got := classifyBoxRole("主存字块号"); got != "tag" {
		t.Fatalf("「主存字块号」应归类为 tag，实际 %q", got)
	}
	if got := classifyBoxRole("Cache块号"); got != "index" {
		t.Fatalf("「Cache块号」应归类为 index，实际 %q", got)
	}
	if got := classifyBoxRole("Cache字块标记"); got != "index" {
		t.Fatalf("「Cache字块标记」应归类为 index，实际 %q", got)
	}
}

func TestRestoringDivAndSignMagMul_RejectNonZeroIntegerPartOverflow(t *testing.T) {
	// 1. restoring_div: +1.1101 不应被当作 +0.1101 满分通过
	badQ := "+1.1101"
	divRep, err := VerifyRestoringDiv(RestoringDivRequest{
		X:             "+0.1011",
		Y:             "+0.1101",
		Mode:          "non_restoring",
		MaxScore:      20,
		FinalQuotient: &badQ,
	})
	if err != nil {
		t.Fatalf("VerifyRestoringDiv 返回意外错误: %v", err)
	}
	if divRep.QuotientCheck == nil || divRep.QuotientCheck.Status == StatusExactMatch {
		t.Fatalf("整数位为 1 的溢出商 +1.1101 不应判定为 exact_match: %+v", divRep.QuotientCheck)
	}

	// 2. sign_mag_mul: +1.10001111 应判定为独立错误（扣分），而非 exact_match 或 ocr_uncertain
	badProd := "+1.10001111"
	sign0 := "0"
	mulRep, err := VerifySignMagMul(SignMagMulRequest{
		X:            "+0.1101",
		Y:            "+0.1011",
		GuardBits:    2,
		MaxScore:     30,
		FinalSignBit: &sign0,
		FinalProduct: &badProd,
	})
	if err != nil {
		t.Fatalf("VerifySignMagMul 返回意外错误: %v", err)
	}
	if mulRep.ProductCheck.Status != StatusIndependentError || !mulRep.ProductCheck.Deducted {
		t.Fatalf("整数位溢出乘积 +1.10001111 应判为独立错误并扣分，实际 %+v", mulRep.ProductCheck)
	}
}

func TestSignMagMul_OCRNoiseUncertainDoesNotDeductOrSayZeroErrors(t *testing.T) {
	sign0 := "0"
	noisyProd := "+0.1000111O" // 末尾 0 被 OCR 误识别为字母 O
	s1 := "000110"
	q1 := "1101"
	s2 := "001001"
	q2 := "1110"
	s3 := "000100"
	q3 := "1111"
	s4 := "001000"
	q4 := "1111"
	rep, err := VerifySignMagMul(SignMagMulRequest{
		X:            "+0.1101",
		Y:            "+0.1011",
		GuardBits:    2,
		MaxScore:     30,
		FinalSignBit: &sign0,
		FinalProduct: &noisyProd,
		Steps: []SignMagMulStepInput{
			{Step: 1, ShiftedPartialProduct: &s1, ShiftedMultiplierLow: &q1},
			{Step: 2, ShiftedPartialProduct: &s2, ShiftedMultiplierLow: &q2},
			{Step: 3, ShiftedPartialProduct: &s3, ShiftedMultiplierLow: &q3},
			{Step: 4, ShiftedPartialProduct: &s4, ShiftedMultiplierLow: &q4},
		},
	})
	if err != nil {
		t.Fatalf("VerifySignMagMul 返回意外错误: %v", err)
	}
	if rep.ProductCheck.Status != StatusOCRUncertain || rep.ProductCheck.Deducted {
		t.Fatalf("OCR 噪声字符应标记为 ocr_uncertain 且不扣分，实际 %+v", rep.ProductCheck)
	}
	if rep.SuggestedScore != 30.0 {
		t.Fatalf("仅含 OCR 噪声未扣分时建议分应保持满分 30.0，实际 %.1f", rep.SuggestedScore)
	}
	if strings.Contains(rep.AttentionReason, "0 处错位") {
		t.Fatalf("AttentionReason 不应出现矛盾文案「0 处错位」，实际: %s", rep.AttentionReason)
	}
}
