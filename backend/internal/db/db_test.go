package db

import (
	"path/filepath"
	"testing"
)

func TestOpenMemoryAndCascade(t *testing.T) {
	conn, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open(:memory:) error: %v", err)
	}
	defer conn.Close()

	// Verify all 7 tables exist
	tables := []string{
		"teacher_users",
		"system_settings",
		"image_assets",
		"assignments",
		"assignment_questions",
		"submissions",
		"submission_question_grades",
	}
	for _, tbl := range tables {
		var name string
		err := conn.QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name=?`, tbl).Scan(&name)
		if err != nil || name != tbl {
			t.Fatalf("expected table %s to exist, got name=%q err=%v", tbl, name, err)
		}
	}

	// Verify foreign_keys ON + ON DELETE CASCADE
	res, err := conn.Exec(`INSERT INTO assignments (title, course_name, total_score) VALUES ('HW1', '408', 100)`)
	if err != nil {
		t.Fatalf("insert assignment: %v", err)
	}
	aid, _ := res.LastInsertId()

	res, err = conn.Exec(`INSERT INTO assignment_questions (assignment_id, order_index, question_no, title, capability_tier, max_score) VALUES (?, 1, 'Q1', 'Cache', 'L1_DIAGRAM_CALC', 25)`, aid)
	if err != nil {
		t.Fatalf("insert question: %v", err)
	}
	qid, _ := res.LastInsertId()

	res, err = conn.Exec(`INSERT INTO submissions (assignment_id, student_no, student_name) VALUES (?, '2026001', '张三')`, aid)
	if err != nil {
		t.Fatalf("insert submission: %v", err)
	}
	sid, _ := res.LastInsertId()

	if _, err := conn.Exec(`INSERT INTO submission_question_grades (submission_id, question_id, ai_draft_score) VALUES (?, ?, 20.0)`, sid, qid); err != nil {
		t.Fatalf("insert grade: %v", err)
	}

	// Deleting assignment must cascade to questions, submissions, and grades
	if _, err := conn.Exec(`DELETE FROM assignments WHERE id = ?`, aid); err != nil {
		t.Fatalf("delete assignment: %v", err)
	}

	var count int
	_ = conn.QueryRow(`SELECT COUNT(*) FROM submission_question_grades`).Scan(&count)
	if count != 0 {
		t.Fatalf("expected cascade delete to remove grades, got %d remaining", count)
	}
}

func TestOpenFileURLWithPrefix(t *testing.T) {
	tmpDir := t.TempDir()
	dbFile := filepath.ToSlash(filepath.Join(tmpDir, "nested", "test.db"))
	conn, err := Open("sqlite:///" + dbFile)
	if err != nil {
		t.Fatalf("Open(sqlite:///...) error: %v", err)
	}
	defer conn.Close()

	var fk int
	if err := conn.QueryRow(`PRAGMA foreign_keys;`).Scan(&fk); err != nil || fk != 1 {
		t.Fatalf("expected foreign_keys=1, got %d (err=%v)", fk, err)
	}
}
