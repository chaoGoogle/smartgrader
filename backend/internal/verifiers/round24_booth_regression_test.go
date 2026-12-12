package verifiers

import "testing"

func TestBoothMul_CarryOverShiftedSolelyIntoQ(t *testing.T) {
	q1 := "00100"
	q2 := "10010"
	q3 := "01001"
	q4 := "00100"
	q5 := "00100"
	req := BoothMulRequest{
		X:                       "0.1010",
		Y:                       "0.1000",
		MaxScore:                20.0,
		AllowCarryOverTolerance: true,
		Steps: []BoothStepInput{
			{Step: 1, AfterStepP: "000001", AfterStepQ: &q1},
			{Step: 2, AfterStepP: "000000", AfterStepQ: &q2},
			{Step: 3, AfterStepP: "000000", AfterStepQ: &q3},
			{Step: 4, AfterStepP: "111011", AfterStepQ: &q4},
			{Step: 5, AfterStepP: "000101", AfterStepQ: &q5},
		},
	}

	report, err := VerifyBoothMul(req)
	if err != nil {
		t.Fatalf("VerifyBoothMul 返回错误: %v", err)
	}
	if len(report.StepDiffs) < 2 {
		t.Fatalf("期望至少 2 步 diff，实际 %d", len(report.StepDiffs))
	}
	if report.StepDiffs[0].Status != StatusIndependentError {
		t.Fatalf("第 1 步应为独立错误，实际 %s", report.StepDiffs[0].Status)
	}
	if report.StepDiffs[1].Status != StatusCarryOverExempt {
		t.Fatalf("第 2 步错误仅移入 Q 时应连带免扣，实际 status=%s note=%s", report.StepDiffs[1].Status, report.StepDiffs[1].Note)
	}
}
