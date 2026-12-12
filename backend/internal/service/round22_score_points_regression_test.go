package service

import (
	"testing"

	"smartgrader/backend/internal/model"
)

func TestFindEvidenceSnippet_UnicodeCaseLengthCancellationAndFullWidthSpaces(t *testing.T) {
	// İ(2->3, +1) x2 与 K(3->1, -2) 字节长度变化相互抵消，但行间偏移发生变化
	text := "İİ\nA\nK"
	got := findEvidenceSnippet(text, []string{"a"})
	if got != "A" {
		t.Fatalf("期望精准定位命中行 \"A\"，实际 %q", got)
	}
}

func TestReconcileOutcomeScorePoints_PreservesManualStatusOnScaleDown(t *testing.T) {
	q := &model.AssignmentQuestion{
		QuestionNo:     "1",
		MaxScore:       10,
		CapabilityTier: model.TierL2BinaryVertical,
	}
	out := gradeOutcome{
		Score: 8.0,
		Diff: map[string]any{
			"score_points": []ScorePoint{
				{Label: "第1步", Points: 5, EarnedPoints: 5, Status: ScorePointHit},
				{Label: "第2步", Points: 5, EarnedPoints: 5, Status: ScorePointManual},
			},
		},
	}
	reconcileOutcomeScorePoints(q, &out)
	pts, ok := out.Diff["score_points"].([]ScorePoint)
	if !ok || len(pts) != 2 {
		t.Fatalf("score_points 结构异常: %+v", out.Diff["score_points"])
	}
	if pts[1].Status != ScorePointManual {
		t.Fatalf("缩分对账时不得篡改 manual 采分点状态，实际 %q", pts[1].Status)
	}
}
