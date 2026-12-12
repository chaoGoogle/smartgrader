package service

import (
	"testing"

	"smartgrader/backend/internal/model"
)

func TestQuestionSplit_BinaryDecimalNotSubListStart(t *testing.T) {
	questions := []model.AssignmentQuestion{
		{ID: 1, QuestionNo: "1"},
		{ID: 2, QuestionNo: "2"},
	}
	// 第 1 题正文行首包含二进制/十进制小数，不应被误判为 "1." 子列表导致后续弱锚点 "2." 被丢弃
	ocrText := "第1题\n计算过程：\n1.0110\n01.101\n1.5\n\n2. 主存容量为 64KB，按字节编址"
	slices := splitQuestionTexts(questions, nil, ocrText)
	if !slices[1].Matched {
		t.Fatalf("行首小数不应阻断第 2 题弱锚点匹配，slices=%+v", slices)
	}
}

func TestFindWeakQuestionMarkers_SubQuestionFollowedByDigits(t *testing.T) {
	text := "3.1：101101\n(3.1)148K\n3.1)148K\n3.10 不应匹配\n3.1.2 不应匹配"
	hits := findWeakQuestionMarkers(text, "3.1")
	if len(hits) != 3 {
		t.Fatalf("期望匹配 3 处合法子题号（排除 3.10 与 3.1.2），实际匹配 %d 处: %+v", len(hits), hits)
	}
}

func TestExtractRosterRows_BannerMentioningBothNoAndName(t *testing.T) {
	rows := [][]string{
		{"2026级计算机组成原理学生名单（含学号、姓名）"},
		{"序号", "学号", "姓名", "班级"},
		{"1", "20260001", "张三", "计科1班"},
		{"2", "20260002", "李四", "计科2班"},
	}
	entries := extractRosterRows(rows)
	if len(entries) != 2 {
		t.Fatalf("期望提取 2 名学生，实际 %d: %+v", len(entries), entries)
	}
	if entries[0].StudentNo != "20260001" || entries[0].StudentName != "张三" || entries[0].ClassName != "计科1班" {
		t.Fatalf("第 1 名学生字段不符: %+v", entries[0])
	}
}
