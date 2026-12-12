package service

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"smartgrader/backend/internal/config"
	"smartgrader/backend/internal/db"
	"smartgrader/backend/internal/model"
)

func TestRound2RosterImportPreservesEmptyColumns(t *testing.T) {
	tabCSV := "学号\t姓名\t年级\t班级\n2024001\t张三\t\t计科1班\n2024002\t李四\t2024级\t\n"
	entries, err := ParseRosterFile("roster_tab.csv", []byte(tabCSV))
	if err != nil {
		t.Fatalf("ParseRosterFile tab failed: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("expected 2 entries, got %d: %+v", len(entries), entries)
	}
	if entries[0].Grade != "" || entries[0].ClassName != "计科1班" {
		t.Fatalf("tab empty grade shifted class: %+v", entries[0])
	}
	if entries[1].Grade != "2024级" || entries[1].ClassName != "" {
		t.Fatalf("tab empty class mismatch: %+v", entries[1])
	}

	cnCommaCSV := "学号，姓名，年级，班级\n2024003，王五，，软工2班\n"
	entries2, err := ParseRosterFile("roster.csv", []byte(cnCommaCSV))
	if err != nil {
		t.Fatalf("ParseRosterFile cn comma failed: %v", err)
	}
	if len(entries2) != 1 || entries2[0].Grade != "" || entries2[0].ClassName != "软工2班" {
		t.Fatalf("cn comma empty grade shifted class: %+v", entries2)
	}
}

func TestRound2SubmissionRegradeLockMutualExclusion(t *testing.T) {
	const aid int64 = 990201
	const subA int64 = 990301
	const subB int64 = 990302

	if !TryStartSubmissionRegrade(aid, subA) {
		t.Fatal("expected first single-submission lock to succeed")
	}
	defer FinishSubmissionRegrade(aid, subA)

	if !IsGrading(aid) {
		t.Fatal("expected IsGrading to be true while single-submission regrade is active")
	}
	if TryStartGradeProgress(aid, 5) {
		FinishGradeProgress(aid)
		t.Fatal("expected TryStartGradeProgress to fail while single-submission regrade is active")
	}
	if TryStartSubmissionRegrade(aid, subA) {
		t.Fatal("expected duplicate lock on same submission to fail")
	}
	if !TryStartSubmissionRegrade(aid, subB) {
		t.Fatal("expected lock on different submission of same assignment to succeed")
	}
	FinishSubmissionRegrade(aid, subB)
	if !IsGrading(aid) {
		t.Fatal("expected IsGrading to remain true while subA is still locked")
	}
	FinishSubmissionRegrade(aid, subA)
	if IsGrading(aid) {
		t.Fatal("expected IsGrading to be false after all single-submission locks released")
	}
}

func TestRound2CleanupOrphanImagesAbortsOnQueryError(t *testing.T) {
	tmpDir := t.TempDir()
	conn, err := db.Open(filepath.Join(tmpDir, "test.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer conn.Close()

	storageDir := filepath.Join(tmpDir, "storage")
	assetFile := filepath.Join(storageDir, "assets", "keep", "preview.jpg")
	if err := os.MkdirAll(filepath.Dir(assetFile), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(assetFile, []byte("keep"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	res, err := conn.Exec(
		`INSERT INTO image_assets (sha256, original_filename, original_size_bytes, archive_size_bytes, width, height, archive_path, ocr_path, preview_path, thumb_path, allowed_owner_ids_json)
		 VALUES ('deadbeef', 'keep.jpg', 4, 4, 100, 100, '', '', 'assets/keep/preview.jpg', '', '[1]')`,
	)
	if err != nil {
		t.Fatalf("insert image_assets: %v", err)
	}
	assetID, _ := res.LastInsertId()

	// 人为删除 assignment_questions 模拟查询异常，验证不会误删候选图片。
	if _, err := conn.Exec(`DROP TABLE assignment_questions`); err != nil {
		t.Fatalf("drop table: %v", err)
	}

	removed := CleanupOrphanImages(conn, storageDir, []int64{assetID}, nil)
	if removed != 0 {
		t.Fatalf("expected 0 removed when reference query fails, got %d", removed)
	}
	if _, err := os.Stat(assetFile); err != nil {
		t.Fatalf("expected asset file to remain intact, stat err=%v", err)
	}
}

func TestRound2GradeAssignmentRecordsErrorBeforeFinish(t *testing.T) {
	const aid int64 = 990202
	tmpDir := t.TempDir()
	conn, err := db.Open(filepath.Join(tmpDir, "closed.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	_ = conn.Close()

	if !TryStartGradeProgress(aid, 0) {
		t.Fatal("TryStartGradeProgress failed")
	}
	_, err = GradeAssignmentWithLockHeld(
		context.Background(), conn, &config.Config{}, tmpDir, aid, &model.RuntimeSettings{}, nil, nil,
	)
	if err == nil {
		t.Fatal("expected error on closed db")
	}
	p := GetGradeProgress(aid)
	if p.Running {
		t.Fatal("expected Running=false after return")
	}
	if p.LastError == "" {
		t.Fatal("expected LastError to be recorded before FinishGradeProgress")
	}
}
