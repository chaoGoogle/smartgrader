package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"smartgrader/backend/internal/model"
	"smartgrader/backend/internal/service"
)

func seedConfirmedSubmissionForRound26(t *testing.T, srv *Server) (userID, assignmentID, q1ID, subID, assetID int64, token string) {
	t.Helper()
	tok, prof := registerUser(t, srv, "r26_teacher", "R26 教师", "Pass123456!")
	userID = prof.ID
	token = tok

	res, err := srv.db.Exec(
		`INSERT INTO assignments (owner_id, title, course_name, total_score, roster_json) VALUES (?, '第26轮测试作业', '计算机组成原理', 20, '[]')`,
		userID,
	)
	if err != nil {
		t.Fatalf("insert assignment: %v", err)
	}
	assignmentID, _ = res.LastInsertId()

	res, err = srv.db.Exec(
		`INSERT INTO assignment_questions (assignment_id, order_index, question_no, title, capability_tier, max_score, verifier_params_json, checklist_items_json, rubric_flags_json)
		 VALUES (?, 1, '第 1 题', '原题 1', 'L1_TEXT', 10, '{}', '[]', '{}')`,
		assignmentID,
	)
	if err != nil {
		t.Fatalf("insert q1: %v", err)
	}
	q1ID, _ = res.LastInsertId()

	res, err = srv.db.Exec(
		`INSERT INTO image_assets (sha256, original_filename, original_size_bytes, archive_size_bytes, width, height, archive_path, ocr_path, preview_path, thumb_path, allowed_owner_ids_json)
		 VALUES ('sha_r26_1', 'p1.png', 100, 100, 100, 100, '/tmp/p1.png', '/tmp/p1.png', '/tmp/p1.png', '/tmp/p1.png', ?)`,
		fmt.Sprintf("[%d]", userID),
	)
	if err != nil {
		t.Fatalf("insert asset: %v", err)
	}
	assetID, _ = res.LastInsertId()

	res, err = srv.db.Exec(
		`INSERT INTO submissions (assignment_id, student_no, student_name, page_image_ids_json, review_status, ai_draft_total, final_total, confirmed_at)
		 VALUES (?, '2026001', '张三', ?, ?, 8.0, 9.0, CURRENT_TIMESTAMP)`,
		assignmentID, fmt.Sprintf("[%d]", assetID), model.StatusTeacherConfirmed,
	)
	if err != nil {
		t.Fatalf("insert submission: %v", err)
	}
	subID, _ = res.LastInsertId()

	_, err = srv.db.Exec(
		`INSERT INTO submission_question_grades (submission_id, question_id, ai_draft_score, final_score, teacher_adjusted, checklist_state_json)
		 VALUES (?, ?, 8.0, 9.0, 1, '[]')`,
		subID, q1ID,
	)
	if err != nil {
		t.Fatalf("insert grade: %v", err)
	}
	return
}

func TestRound26_CreateQuestionDowngradesConfirmedAndBlocksOfficialExport(t *testing.T) {
	srv := newTestServer(t)
	_, assignmentID, _, subID, _, token := seedConfirmedSubmissionForRound26(t, srv)

	// 添加第 2 题前，正式导出应通过（覆盖全部 1 题且已终审）
	if _, _, err := service.ExportAssignmentExcel(srv.db, assignmentID, true); err != nil {
		t.Fatalf("expected official export to succeed before adding question, got: %v", err)
	}

	// 通过 handleCreateQuestion 新增第 2 题
	body, _ := json.Marshal(map[string]any{
		"order_index":     2,
		"question_no":     "第 2 题",
		"title":           "新增题 2",
		"capability_tier": "L1_TEXT",
		"max_score":       10,
	})
	req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/assignments/%d/questions", assignmentID), bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("create question status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 验证已终审答卷已被降级为 ai_draft，final_total 已清空
	var status string
	var finalTotal *float64
	if err := srv.db.QueryRow(`SELECT review_status, final_total FROM submissions WHERE id = ?`, subID).Scan(&status, &finalTotal); err != nil {
		t.Fatalf("query submission: %v", err)
	}
	if status != model.StatusAIDraft || finalTotal != nil {
		t.Fatalf("expected submission downgraded to ai_draft with nil final_total, got status=%s final_total=%v", status, finalTotal)
	}

	// 即使强行把 review_status 改回 teacher_confirmed（模拟旧脏数据），正式导出仍必须因缺新题评分而被拦截
	_, _ = srv.db.Exec(`UPDATE submissions SET review_status = ?, final_total = 9.0 WHERE id = ?`, model.StatusTeacherConfirmed, subID)
	_, _, err := service.ExportAssignmentExcel(srv.db, assignmentID, true)
	if !errors.Is(err, service.ErrReviewGateLocked) {
		t.Fatalf("expected ErrReviewGateLocked when submission misses new question grade, got: %v", err)
	}
}

func TestRound26_AppendModeClearsTeacherAdjustedAndAIDraftTotal(t *testing.T) {
	srv := newTestServer(t)
	userID, assignmentID, q1ID, subID, _, token := seedConfirmedSubmissionForRound26(t, srv)

	// 插入第二张图片用于追加页
	res, err := srv.db.Exec(
		`INSERT INTO image_assets (sha256, original_filename, original_size_bytes, archive_size_bytes, width, height, archive_path, ocr_path, preview_path, thumb_path, allowed_owner_ids_json)
		 VALUES ('sha_r26_2', 'p2.png', 100, 100, 100, 100, '/tmp/p2.png', '/tmp/p2.png', '/tmp/p2.png', '/tmp/p2.png', ?)`,
		fmt.Sprintf("[%d]", userID),
	)
	if err != nil {
		t.Fatalf("insert asset2: %v", err)
	}
	asset2ID, _ := res.LastInsertId()

	body, _ := json.Marshal(map[string]any{
		"student_no":     "2026001",
		"student_name":   "张三",
		"page_image_ids": []int64{asset2ID},
		"mode":           "append",
	})
	req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/assignments/%d/submissions", assignmentID), bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("append submission status=%d body=%s", rec.Code, rec.Body.String())
	}

	var aiDraftTotal float64
	if err := srv.db.QueryRow(`SELECT ai_draft_total FROM submissions WHERE id = ?`, subID).Scan(&aiDraftTotal); err != nil {
		t.Fatalf("query ai_draft_total: %v", err)
	}
	if aiDraftTotal != 0 {
		t.Fatalf("expected ai_draft_total reset to 0 on append, got %v", aiDraftTotal)
	}

	var finalScore *float64
	var adjusted int
	if err := srv.db.QueryRow(
		`SELECT final_score, teacher_adjusted FROM submission_question_grades WHERE submission_id = ? AND question_id = ?`,
		subID, q1ID,
	).Scan(&finalScore, &adjusted); err != nil {
		t.Fatalf("query grade: %v", err)
	}
	if finalScore != nil || adjusted != 0 {
		t.Fatalf("expected final_score=NULL and teacher_adjusted=0 after append, got final_score=%v adjusted=%d", finalScore, adjusted)
	}
}

func TestRound26_ConfirmSubmissionBlockedDuringSubRegradeLock(t *testing.T) {
	srv := newTestServer(t)
	_, assignmentID, q1ID, subID, _, token := seedConfirmedSubmissionForRound26(t, srv)

	if !service.TryStartSubmissionRegrade(assignmentID, subID) {
		t.Fatalf("failed to acquire submission regrade lock")
	}
	defer service.FinishSubmissionRegrade(assignmentID, subID)

	body, _ := json.Marshal(map[string]any{
		"question_scores": []map[string]any{
			{"question_id": q1ID, "final_score": 10.0},
		},
		"teacher_comment": "ok",
	})
	req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/submissions/%d/confirm", subID), bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict when submission regrade lock is held, got %d: %s", rec.Code, rec.Body.String())
	}
}
