package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"smartgrader/backend/internal/model"
)

func TestRound30MatchQuestionsToPagesSingleQuestionMergeAndContinuationNotStolen(t *testing.T) {
	// (A) Single-question multi-page submission must merge all pages in order
	singleQ := []model.AssignmentQuestion{
		{ID: 1, QuestionNo: "第 1 题", Title: "综合推导", CapabilityTier: model.TierL1Text, MaxScore: 10},
	}
	pagesA := []ocrPageResult{
		{PageIndex: 0, OK: true, FullText: "第 1 题 前半段推导"},
		{PageIndex: 1, OK: true, FullText: "后半段结论与最终答案"},
	}
	matchedA := matchQuestionsToPages(context.Background(), singleQ, pagesA, nil)
	if len(matchedA) != 1 || !strings.Contains(matchedA[0].slice.Text, "前半段推导") || !strings.Contains(matchedA[0].slice.Text, "后半段结论与最终答案") {
		t.Fatalf("expected single-question multi-page merge, got %+v", matchedA)
	}

	// (B) Multi-question continuation page must not be stolen by unanswered Q2
	twoQ := []model.AssignmentQuestion{
		{ID: 1, QuestionNo: "第 1 题", Title: "指令系统", CapabilityTier: model.TierL1Text, MaxScore: 10},
		{ID: 2, QuestionNo: "第 2 题", Title: "Cache 直接映射", CapabilityTier: model.TierL1DiagramCalc, MaxScore: 10},
	}
	pagesB := []ocrPageResult{
		{PageIndex: 0, OK: true, FullText: "1. 指令系统采用定长指令格式，前半段说明"},
		{PageIndex: 1, OK: true, FullText: "因此流水线控制逻辑更为规整，续写完结"},
	}
	matchedB := matchQuestionsToPages(context.Background(), twoQ, pagesB, nil)
	if !strings.Contains(matchedB[0].slice.Text, "续写完结") {
		t.Fatalf("expected Q1 to receive continuation page text, got Q1=%q Q2=%q", matchedB[0].slice.Text, matchedB[1].slice.Text)
	}
	if strings.Contains(matchedB[1].slice.Text, "续写完结") {
		t.Fatalf("expected unanswered Q2 NOT to steal Q1 continuation page, got Q2=%q", matchedB[1].slice.Text)
	}
}

func TestRound30CacheDecimalCapacityRegex(t *testing.T) {
	text := "总容量 = 18.5KB，标记项 = 20 位"
	clause := reCacheCapLine.FindString(text)
	if !strings.Contains(clause, "18.5KB") {
		t.Fatalf("expected reCacheCapLine to preserve decimal 18.5KB, got %q", clause)
	}
	m := reCacheCapVal.FindStringSubmatch(clause)
	if len(m) < 2 || !strings.EqualFold(strings.ReplaceAll(m[1], " ", ""), "18.5KB") {
		t.Fatalf("expected reCacheCapVal to capture 18.5KB, got %v", m)
	}
}

func TestRound30PostOpenAIVisionOCRPreservesParagraphBlankLines(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "vlm-test-1",
			"choices": []map[string]any{
				{
					"finish_reason": "stop",
					"message": map[string]any{
						"content": "\n第一段内容\n\n\n第二段内容\n  \n第三段内容\n\n",
					},
				},
			},
		})
	}))
	defer srv.Close()

	client := NewOCRClient(OCRConfig{
		BaseURL:        srv.URL + "/v1",
		ModelName:      "test-vlm",
		TimeoutSeconds: 10,
	}, srv.Client())
	res, err := client.postOpenAIVisionOCR(context.Background(), []byte("fake-img"))
	if err != nil {
		t.Fatalf("postOpenAIVisionOCR: %v", err)
	}
	want := "第一段内容\n\n第二段内容\n\n第三段内容"
	if len(res.Pages) == 0 || res.Pages[0].MarkdownText != want {
		t.Fatalf("expected paragraph blank lines preserved as %q, got %+v", want, res.Pages)
	}
}

func TestRound30ScorePointsPartialStatusAndZeroMaxScoreClamp(t *testing.T) {
	checks := []any{
		map[string]any{
			"field_name":    "tag_entry_bits",
			"status":        "independent_error",
			"weight_points": 2.0,
			"earned_points": 1.0,
			"message":       "漏写脏位扣一半分",
		},
	}
	pts := mapScorePoints(checks)
	if len(pts) != 1 {
		t.Fatalf("expected 1 score point, got %d", len(pts))
	}
	if pts[0].Status != ScorePointPartial {
		t.Fatalf("expected partial status when earned>0 on independent_error, got %q", pts[0].Status)
	}

	qZero := &model.AssignmentQuestion{MaxScore: 0}
	out := &gradeOutcome{Score: 5.0, Diff: map[string]any{}}
	reconcileOutcomeScorePoints(qZero, out)
	if out.Score != 0 {
		t.Fatalf("expected out.Score clamped to 0 when q.MaxScore <= 0, got %v", out.Score)
	}
}
