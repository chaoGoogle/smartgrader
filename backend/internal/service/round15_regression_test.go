package service

import (
	"bytes"
	"testing"
	"unicode/utf8"

	"github.com/xuri/excelize/v2"

	"smartgrader/backend/internal/db"
	"smartgrader/backend/internal/model"
	"smartgrader/backend/internal/security"
)

func TestMaskSecretPreservesValidUTF8ForMultibyteSecrets(t *testing.T) {
	masked := security.MaskSecret("密钥测试123456")
	if !utf8.ValidString(masked) {
		t.Fatalf("MaskSecret produced invalid UTF-8: %q", masked)
	}
	if masked != "密钥测试****3456" {
		t.Fatalf("unexpected masked secret: %q", masked)
	}
	if got := security.MaskSecret("短密钥1234"); got != "****" {
		t.Fatalf("expected short multibyte secret to mask as ****, got %q", got)
	}
}

func TestExportAssignmentExcelDeduplicatesRosterAndMarksMissingQuestionGrade(t *testing.T) {
	conn, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer conn.Close()

	rosterJSON := `[
		{"student_no":"20230001","student_name":"张三","grade":"2023级","class_name":"计科1班"},
		{"student_no":"20230002","student_name":"李四","grade":"2023级","class_name":"计科1班"},
		{"student_no":"20230002","student_name":"李四重复","grade":"2023级","class_name":"计科1班"}
	]`
	resA, err := conn.Exec(`INSERT INTO assignments (title, roster_json) VALUES ('第15轮测试', ?)`, rosterJSON)
	if err != nil {
		t.Fatalf("insert assignment: %v", err)
	}
	asgID, _ := resA.LastInsertId()

	resQ1, _ := conn.Exec(`INSERT INTO assignment_questions (assignment_id, order_index, question_no, title, max_score) VALUES (?, 1, '第1题', '原题', 50)`, asgID)
	q1ID, _ := resQ1.LastInsertId()
	_, _ = conn.Exec(`INSERT INTO assignment_questions (assignment_id, order_index, question_no, title, max_score) VALUES (?, 2, '第2题', '新增题', 50)`, asgID)

	resS, _ := conn.Exec(`INSERT INTO submissions (assignment_id, student_no, student_name, review_status, ai_draft_total) VALUES (?, '20230001', '张三', ?, 40)`, asgID, model.StatusAIDraft)
	subID, _ := resS.LastInsertId()
	_, _ = conn.Exec(`INSERT INTO submission_question_grades (submission_id, question_id, ai_draft_score) VALUES (?, ?, 40)`, subID, q1ID)

	raw, _, err := ExportAssignmentExcel(conn, asgID, false)
	if err != nil {
		t.Fatalf("ExportAssignmentExcel failed: %v", err)
	}
	f, err := excelize.OpenReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("open exported xlsx: %v", err)
	}
	defer func() { _ = f.Close() }()

	missingRows, err := f.GetRows("缺交名单")
	if err != nil {
		t.Fatalf("get missing sheet rows: %v", err)
	}
	if len(missingRows) != 2 {
		t.Fatalf("expected 2 rows in 缺交名单 (header + 1 unique student), got %d: %+v", len(missingRows), missingRows)
	}

	cmpRows, err := f.GetRows("年级班级对比")
	if err != nil {
		t.Fatalf("get compare sheet rows: %v", err)
	}
	if len(cmpRows) < 2 || cmpRows[1][2] != "2" {
		t.Fatalf("expected deduplicated roster count 2 in 年级班级对比, got %+v", cmpRows)
	}

	summaryRows, err := f.GetRows("成绩总表")
	if err != nil {
		t.Fatalf("get summary sheet rows: %v", err)
	}
	var zhangRow []string
	for _, r := range summaryRows {
		if len(r) > 0 && r[0] == "20230001" {
			zhangRow = r
			break
		}
	}
	if len(zhangRow) < 6 || zhangRow[5] != "未评" {
		t.Fatalf("expected 张三 missing question cell to be '未评', got row: %+v", zhangRow)
	}
}
