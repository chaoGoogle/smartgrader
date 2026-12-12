package service

import (
	"context"
	"encoding/binary"
	"strings"
	"testing"
	"unicode/utf16"

	"smartgrader/backend/internal/db"
	"smartgrader/backend/internal/model"
)

func encodeUTF16LEWithBOM(s string) []byte {
	u16 := utf16.Encode([]rune(s))
	out := make([]byte, 2+len(u16)*2)
	out[0], out[1] = 0xFF, 0xFE
	for i, v := range u16 {
		binary.LittleEndian.PutUint16(out[2+i*2:], v)
	}
	return out
}

func TestParseRosterFileSupportsUTF16LEBOMAndSemicolonDelimiter(t *testing.T) {
	rawUTF16 := encodeUTF16LEWithBOM("学号\t姓名\t年级\t班级\r\n20230001\t张三\t2023级\t计科1班\r\n")
	entries, err := ParseRosterFile("roster.csv", rawUTF16)
	if err != nil {
		t.Fatalf("ParseRosterFile UTF-16LE failed: %v", err)
	}
	if len(entries) != 1 || entries[0].StudentNo != "20230001" || entries[0].StudentName != "张三" || entries[0].Grade != "2023级" || entries[0].ClassName != "计科1班" {
		t.Fatalf("unexpected UTF-16LE parsed entries: %+v", entries)
	}

	rawSemicolon := []byte("学号;姓名;年级;班级\n20230002;李四;2023级;计科2班\n")
	entries2, err := ParseRosterFile("roster_semi.csv", rawSemicolon)
	if err != nil {
		t.Fatalf("ParseRosterFile semicolon failed: %v", err)
	}
	if len(entries2) != 1 || entries2[0].StudentNo != "20230002" || entries2[0].StudentName != "李四" || entries2[0].ClassName != "计科2班" {
		t.Fatalf("unexpected semicolon parsed entries: %+v", entries2)
	}
}

func TestRegradeGradePageRejectsMissingImageAsset(t *testing.T) {
	conn, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer conn.Close()

	resA, err := conn.Exec(`INSERT INTO assignments (title) VALUES ('测试作业')`)
	if err != nil {
		t.Fatalf("insert assignment: %v", err)
	}
	asgID, _ := resA.LastInsertId()

	resQ, err := conn.Exec(`INSERT INTO assignment_questions (assignment_id, question_no, title) VALUES (?, '第1题', '测试题')`, asgID)
	if err != nil {
		t.Fatalf("insert question: %v", err)
	}
	qID, _ := resQ.LastInsertId()

	resS, err := conn.Exec(`INSERT INTO submissions (assignment_id, student_no, student_name, page_image_ids_json) VALUES (?, '20230001', '张三', '[99999]')`, asgID)
	if err != nil {
		t.Fatalf("insert submission: %v", err)
	}
	subID, _ := resS.LastInsertId()

	resG, err := conn.Exec(`INSERT INTO submission_question_grades (submission_id, question_id) VALUES (?, ?)`, subID, qID)
	if err != nil {
		t.Fatalf("insert grade: %v", err)
	}
	gradeID, _ := resG.LastInsertId()

	err = RegradeGradePageWithOptions(
		context.Background(),
		conn,
		nil,
		t.TempDir(),
		model.Submission{ID: subID, AssignmentID: asgID, StudentNo: "20230001"},
		gradeID,
		0,
		nil,
		false,
	)
	if err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("expected missing image asset error, got: %v", err)
	}
}
