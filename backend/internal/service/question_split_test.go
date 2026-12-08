package service

import (
	"strings"
	"testing"

	"smartgrader/backend/internal/model"
)

// 多题页面：按题号锚点切段，每题只拿自己的作答区域，绝不整页复用。
func TestSplitQuestionTextsByMarkers(t *testing.T) {
	questions := []model.AssignmentQuestion{
		{QuestionNo: "第 1 题", CapabilityTier: model.TierL1Text},
		{QuestionNo: "第 2 题", CapabilityTier: model.TierL1Text},
	}
	fullText := "第 1 题\nCISC 复杂变长，RISC 精简定长\n第 2 题\nCache 共 148K 位"
	blocks := []ParsingBlock{
		{BlockContent: "第 1 题\nCISC 复杂变长，RISC 精简定长"},
		{BlockContent: "第 2 题\nCache 共 148K 位"},
	}

	got := splitQuestionTexts(questions, blocks, fullText)
	if len(got) != 2 {
		t.Fatalf("want 2 slices, got %d", len(got))
	}
	if !strings.Contains(got[0].Text, "CISC") {
		t.Fatalf("q1 text = %q", got[0].Text)
	}
	if strings.Contains(got[0].Text, "148K") {
		t.Fatalf("q1 must not contain q2 content: %q", got[0].Text)
	}
	if !strings.Contains(got[1].Text, "148K") {
		t.Fatalf("q2 text = %q", got[1].Text)
	}
	if strings.Contains(got[1].Text, "CISC") {
		t.Fatalf("q2 must not contain q1 content: %q", got[1].Text)
	}
}

// 无题号锚点且版面块不足：剩余题给空文本，而不是把整页文本塞给每道题。
func TestSplitQuestionTextsNoMarkerNoDuplication(t *testing.T) {
	questions := []model.AssignmentQuestion{
		{QuestionNo: "第 1 题"},
		{QuestionNo: "第 2 题"},
		{QuestionNo: "第 3 题"},
	}
	blocks := []ParsingBlock{{BlockContent: "只有一段 OCR 文本"}}
	got := splitQuestionTexts(questions, blocks, "只有一段 OCR 文本")
	if got[0].Text != "只有一段 OCR 文本" {
		t.Fatalf("first slice = %q", got[0].Text)
	}
	if got[1].Text != "" || got[2].Text != "" {
		t.Fatalf("extra questions must not reuse text: %q / %q", got[1].Text, got[2].Text)
	}
	if got[1].Matched || got[2].Matched {
		t.Fatalf("unmatched questions should be flagged")
	}
}

// 单题任务：整页文本即本题，允许直接使用。
func TestSplitQuestionTextsSingleQuestion(t *testing.T) {
	questions := []model.AssignmentQuestion{{QuestionNo: "第 1 题"}}
	got := splitQuestionTexts(questions, nil, "整页手写内容")
	if len(got) != 1 || got[0].Text != "整页手写内容" || !got[0].Matched {
		t.Fatalf("unexpected single split: %+v", got)
	}
}
