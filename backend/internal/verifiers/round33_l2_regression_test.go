package verifiers

import "testing"

func TestRound33BoothMulEmptyAfterStepPIsMissingNotFullCredit(t *testing.T) {
	rep, err := VerifyBoothMul(BoothMulRequest{
		X:        "-0.1101",
		Y:        "0.1011",
		MaxScore: 10,
		Steps: []BoothStepInput{
			{Step: 1, AfterStepP: ""},
			{Step: 2, AfterStepP: "   "},
			{Step: 3, AfterStepP: ""},
			{Step: 4, AfterStepP: ""},
			{Step: 5, AfterStepP: ""},
		},
	})
	if err != nil {
		t.Fatalf("VerifyBoothMul: %v", err)
	}
	if rep.SuggestedScore != 0 {
		t.Fatalf("expected blank Booth steps to score 0, got %v", rep.SuggestedScore)
	}
	if rep.TotalIndependentErrors == 0 {
		t.Fatalf("expected independent errors for blank Booth steps, got 0")
	}
}

func TestRound33SignMagMulAllowOmitDroppedBitFalseAndMissingStepCarryOver(t *testing.T) {
	p1 := "00.0110"
	q1 := "1101"
	rep, err := VerifySignMagMul(SignMagMulRequest{
		X:                   "0.1101",
		Y:                   "0.1011",
		GuardBits:           2,
		MaxScore:            10,
		AllowOmitDroppedBit: func() *bool { b := false; return &b }(),
		Steps: []SignMagMulStepInput{
			{Step: 1, ShiftedPartialProduct: &p1, ShiftedMultiplierLow: &q1}, // omitted DroppedBit
		},
	})
	if err != nil {
		t.Fatalf("VerifySignMagMul: %v", err)
	}
	if len(rep.StepDiffs) == 0 || rep.StepDiffs[0].Status != StatusIndependentError {
		t.Fatalf("expected step 1 without DroppedBit to be independent_error when AllowOmitDroppedBit=false, got %+v", rep.StepDiffs[0])
	}
}
