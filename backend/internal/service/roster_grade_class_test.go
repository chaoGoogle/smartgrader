package service

import (
	"testing"
)

func TestParseRosterFileWithGradeAndClass(t *testing.T) {
	csvData := []byte("\xEF\xBB\xBF学号,姓名,年级,班级\n202401,张小明,2024级,计科1班\n202402,李思远,2024级,计科2班\n202301,王五,2023级,软工1班\n")
	entries, err := ParseRosterFile("students.csv", csvData)
	if err != nil {
		t.Fatalf("ParseRosterFile returned error: %v", err)
	}
	if len(entries) != 3 {
		t.Fatalf("expected 3 entries, got %d", len(entries))
	}
	if entries[0].Grade != "2024级" || entries[0].ClassName != "计科1班" {
		t.Fatalf("unexpected entry[0]: %+v", entries[0])
	}
	if entries[1].Grade != "2024级" || entries[1].ClassName != "计科2班" {
		t.Fatalf("unexpected entry[1]: %+v", entries[1])
	}
	if entries[2].Grade != "2023级" || entries[2].ClassName != "软工1班" {
		t.Fatalf("unexpected entry[2]: %+v", entries[2])
	}

	// 无表头 4 列兜底
	noHeader := []byte("202501,赵六,2025级,计科3班\n")
	entries2, err := ParseRosterFile("plain.csv", noHeader)
	if err != nil || len(entries2) != 1 {
		t.Fatalf("expected 1 entry, got %d (err=%v)", len(entries2), err)
	}
	if entries2[0].Grade != "2025级" || entries2[0].ClassName != "计科3班" {
		t.Fatalf("unexpected no-header entry: %+v", entries2[0])
	}

	// 学号大小写不敏感去重 (#134)
	caseDup := []byte("学号,姓名,年级,班级\nCS202501,甲,2025级,计科1班\ncs202501,甲改,2025级,计科2班\n")
	entries3, err := ParseRosterFile("case.csv", caseDup)
	if err != nil {
		t.Fatalf("ParseRosterFile caseDup returned error: %v", err)
	}
	if len(entries3) != 1 {
		t.Fatalf("expected 1 deduplicated entry, got %d: %+v", len(entries3), entries3)
	}
	if entries3[0].StudentNo != "CS202501" || entries3[0].StudentName != "甲" || entries3[0].ClassName != "计科1班" {
		t.Fatalf("expected first case-insensitive entry to be preserved, got %+v", entries3[0])
	}
}
