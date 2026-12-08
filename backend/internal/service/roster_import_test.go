package service

import (
	"bytes"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"
)

// makeRosterXLSX 用 excelize 生成名单测试工作簿。
func makeRosterXLSX(t *testing.T, rows [][]string) []byte {
	t.Helper()
	f := excelize.NewFile()
	for i, row := range rows {
		for j, cell := range row {
			ref, err := excelize.CoordinatesToCellName(j+1, i+1)
			if err != nil {
				t.Fatalf("cell name: %v", err)
			}
			if err := f.SetCellValue("Sheet1", ref, cell); err != nil {
				t.Fatalf("set cell: %v", err)
			}
		}
	}
	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		t.Fatalf("write xlsx: %v", err)
	}
	return buf.Bytes()
}

func TestParseRosterExcelWithHeader(t *testing.T) {
	data := makeRosterXLSX(t, [][]string{
		{"班级", "学号", "姓名", "备注"},
		{"计组1", "202601", "张小明", ""},
		{"计组1", "202602", "王雨桐", ""},
		{"计组1", "202601", "重复学号", ""}, // 去重保留首条
		{"计组1", "202603.0", "", ""},       // Excel 数值尾 .0 清理 + 姓名缺省学号兜底
	})
	entries, err := ParseRosterFile("roster.xlsx", data)
	if err != nil {
		t.Fatalf("ParseRosterFile xlsx: %v", err)
	}
	if len(entries) != 3 {
		t.Fatalf("expected 3 deduped entries, got %+v", entries)
	}
	if entries[0].StudentNo != "202601" || entries[0].StudentName != "张小明" {
		t.Fatalf("unexpected first entry: %+v", entries[0])
	}
	if entries[2].StudentNo != "202603" || entries[2].StudentName != "202603" {
		t.Fatalf("expected .0 stripped + name fallback, got %+v", entries[2])
	}
}

func TestParseRosterCSVAndErrors(t *testing.T) {
	// CSV 无表头：第 1 列学号、第 2 列姓名
	entries, err := ParseRosterFile("roster.csv", []byte("202601,张小明\n202602,王雨桐\n"))
	if err != nil {
		t.Fatalf("ParseRosterFile csv: %v", err)
	}
	if len(entries) != 2 || entries[1].StudentNo != "202602" || entries[1].StudentName != "王雨桐" {
		t.Fatalf("unexpected csv entries: %+v", entries)
	}
	// 旧版 .xls 与未知类型给出友好错误
	if _, err := ParseRosterFile("old.xls", []byte("x")); err == nil ||
		!strings.Contains(err.Error(), ".xls") {
		t.Fatalf("expected .xls friendly error, got %v", err)
	}
	if _, err := ParseRosterFile("notes.txt", []byte("x")); err == nil {
		t.Fatalf("expected unsupported type error")
	}
}