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

// 小数（3.13 / 3.17）不得误匹配为第 3 题锚点。
func TestSplitQuestionTextsIgnoresDecimals(t *testing.T) {
	questions := []model.AssignmentQuestion{
		{QuestionNo: "第 1 题"},
		{QuestionNo: "第 3 题"},
		{QuestionNo: "第 4 题"},
	}
	fullText := "第 1 题\nCISC 与 RISC\n第 4 题\n3.13 存储器扩展图\n3.17 补充说明"
	blocks := []ParsingBlock{{BlockContent: fullText}}
	got := splitQuestionTexts(questions, blocks, fullText)
	if !got[0].Matched || !got[2].Matched {
		t.Fatalf("expected q1 and q4 matched, got %+v", got)
	}
	if got[1].Matched || got[1].Text != "" {
		t.Fatalf("q3 must NOT match decimal 3.13/3.17: %+v", got[1])
	}
	if !strings.Contains(got[2].Text, "3.13") || !strings.Contains(got[2].Text, "3.17") {
		t.Fatalf("q4 lost decimal content: %q", got[2].Text)
	}
}

// 显式「第 N 题 / QN」锚点优先于题干内部编号列表「1. ... 2. ...」。
func TestSplitQuestionTextsPrioritizesExplicitAnchorsOverSubLists(t *testing.T) {
	questions := []model.AssignmentQuestion{
		{QuestionNo: "Q1"},
		{QuestionNo: "Q2"},
		{QuestionNo: "Q3"},
	}
	fullText := "Q1:\n1. 指令变长\n2. 微程序控制\nQ3:\n3.17 答案"
	blocks := []ParsingBlock{{BlockContent: fullText}}
	got := splitQuestionTexts(questions, blocks, fullText)
	if !got[0].Matched || !strings.Contains(got[0].Text, "2. 微程序控制") {
		t.Fatalf("Q1 should retain its sub-list item 2: %+v", got[0])
	}
	if got[1].Matched || got[1].Text != "" {
		t.Fatalf("Q2 must NOT steal Q1's sub-list item 2: %+v", got[1])
	}
	if !got[2].Matched || !strings.Contains(got[2].Text, "3.17") {
		t.Fatalf("Q3 should match Q3: %+v", got[2])
	}
}

// 单锚点命中（仅出现第 3 题）不得被 assignUnclaimedBlocks 塞给第 1 题（out[0]）。
func TestSplitQuestionTextsSingleAnchorInMultiQuestionAssignment(t *testing.T) {
	questions := []model.AssignmentQuestion{
		{QuestionNo: "第 1 题"},
		{QuestionNo: "第 2 题"},
		{QuestionNo: "第 3 题"},
	}
	fullText := "第 3 题\n第1轮: y=1 +X 001101 -> 右移 000110 | 1101"
	blocks := []ParsingBlock{
		{BlockContent: "第 3 题"},
		{BlockContent: "第1轮: y=1 +X 001101 -> 右移 000110 | 1101"},
	}
	got := splitQuestionTexts(questions, blocks, fullText)
	if got[0].Text != "" || got[0].Matched {
		t.Fatalf("q1 must remain empty when only q3 is on page, got %+v", got[0])
	}
	if got[1].Text != "" || got[1].Matched {
		t.Fatalf("q2 must remain empty, got %+v", got[1])
	}
	if !got[2].Matched || !strings.Contains(got[2].Text, "第1轮") {
		t.Fatalf("q3 should receive its answer, got %+v", got[2])
	}
}

// 未占用块若包含其他题号锚点，不得被误分配给别的题。
func TestAssignUnclaimedBlocksSkipsOtherQuestionAnchor(t *testing.T) {
	questions := []model.AssignmentQuestion{
		{QuestionNo: "第 1 题"},
		{QuestionNo: "第 2 题"},
		{QuestionNo: "第 3 题"},
	}
	blocks := []ParsingBlock{
		{BlockContent: "第 3 题 补充内容"},
	}
	out := make([]questionTextSlice, 3)
	assignUnclaimedBlocks(questions, blocks, map[int]bool{}, out)
	if out[0].Text != "" || out[1].Text != "" {
		t.Fatalf("q1/q2 must not steal block with q3 anchor: %+v", out)
	}
	if out[2].Text != "第 3 题 补充内容" {
		t.Fatalf("q3 should receive block with q3 anchor, got %+v", out[2])
	}
}
