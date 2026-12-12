package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"smartgrader/backend/internal/model"
)

func TestRound33LowerQuestionMaxScoreDowngradesConfirmedAndBlocksOverMaxConfirm(t *testing.T) {
	srv := newTestServer(t)
	tok, prof := registerUser(t, srv, "r33_teacher", "R33 教师", "Pass123456!")

	res, err := srv.db.Exec(
		`INSERT INTO assignments (owner_id, title, course_name, total_score, roster_json) VALUES (?, '第33轮测试', '计组', 30, '[]')`,
		prof.ID,
	)
	if err != nil {
		t.Fatalf("insert assignment: %v", err)
	}
	aid, _ := res.LastInsertId()

	res, err = srv.db.Exec(
		`INSERT INTO assignment_questions (assignment_id, order_index, question_no, title, capability_tier, max_score, verifier_params_json, checklist_items_json, rubric_flags_json)
		 VALUES (?, 1, '第 1 题', '原题', 'L1_TEXT', 30, '{}', '[]', '{}')`,
		aid,
	)
	if err != nil {
		t.Fatalf("insert question: %v", err)
	}
	qid, _ := res.LastInsertId()

	res, err = srv.db.Exec(
		`INSERT INTO submissions (assignment_id, student_no, student_name, page_image_ids_json, review_status, ai_draft_total, final_total, confirmed_at)
		 VALUES (?, '2026001', '张三', '[]', ?, 25.0, 25.0, CURRENT_TIMESTAMP)`,
		aid, model.StatusTeacherConfirmed,
	)
	if err != nil {
		t.Fatalf("insert submission: %v", err)
	}
	subID, _ := res.LastInsertId()

	if _, err := srv.db.Exec(
		`INSERT INTO submission_question_grades (submission_id, question_id, ai_draft_score, final_score, verifier_diff_json, checklist_state_json)
		 VALUES (?, ?, 25.0, 25.0, '{}', '[]')`,
		subID, qid,
	); err != nil {
		t.Fatalf("insert grade: %v", err)
	}

	// Lower max_score from 30 -> 10
	putBody := `{"order_index":1,"question_no":"第 1 题","title":"原题","capability_tier":"L1_TEXT","max_score":10,"verifier_params_json":{},"checklist_items_json":[]}`
	req := httptest.NewRequest(http.MethodPut, fmt.Sprintf("/api/questions/%d", qid), strings.NewReader(putBody))
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/questions/%d failed: %d %s", qid, rec.Code, rec.Body.String())
	}

	// Submission must be downgraded from teacher_confirmed to ai_draft
	var status string
	if err := srv.db.QueryRow(`SELECT review_status FROM submissions WHERE id = ?`, subID).Scan(&status); err != nil {
		t.Fatalf("query submission status: %v", err)
	}
	if status != model.StatusAIDraft {
		t.Fatalf("expected submission downgraded to %q after lowering max_score, got %q", model.StatusAIDraft, status)
	}

	// Attempting to confirm without overriding the 25 > 10 score must return 409 Conflict
	confirmReq := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/submissions/%d/confirm", subID), strings.NewReader(`{"question_scores":[],"teacher_comment":""}`))
	confirmReq.Header.Set("Authorization", "Bearer "+tok)
	confirmReq.Header.Set("Content-Type", "application/json")
	confirmRec := httptest.NewRecorder()
	srv.ServeHTTP(confirmRec, confirmReq)
	if confirmRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict when confirming untouched score > lowered max_score, got %d %s", confirmRec.Code, confirmRec.Body.String())
	}
}
