package verifiers

import "testing"

func TestRound36SignMagMulBlankOrOutOfRangeStepDoesNotTriggerOCRUncertainFullCredit(t *testing.T) {
	empty := "   "
	valid := "00010"

	cases := []struct {
		name  string
		steps []SignMagMulStepInput
	}{
		{
			name: "blank shifted partial product",
			steps: []SignMagMulStepInput{
				{Step: 1, ShiftedPartialProduct: &empty},
			},
		},
		{
			name: "out-of-range step index",
			steps: []SignMagMulStepInput{
				{Step: 99, ShiftedPartialProduct: &valid},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rep, err := VerifySignMagMul(SignMagMulRequest{
				X:                        "0.1101",
				Y:                        "-0.1011",
				GuardBits:                1,
				Steps:                       tc.steps,
				MaxScore:                    30,
				AssumeMissingIsOCRUncertain: true,
			})
			if err != nil {
				t.Fatalf("VerifySignMagMul error: %v", err)
			}
			if rep.Passed {
				t.Fatalf("expected Passed=false for %s, got true (score=%v)", tc.name, rep.SuggestedScore)
			}
			if rep.SuggestedScore != 0 {
				t.Fatalf("expected SuggestedScore=0 for %s, got %v", tc.name, rep.SuggestedScore)
			}
		})
	}
}
