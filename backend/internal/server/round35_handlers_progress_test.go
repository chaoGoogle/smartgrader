package server

import (
	"bytes"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"smartgrader/backend/internal/model"
	"smartgrader/backend/internal/service"
)

func TestRound35ConfirmClampsTwoDecimalMaxScore(t *testing.T) {
	srv := newTestServer(t)
	tok, prof := registerUser(t, srv, "r35_clamp", "R35 教师", "Pass123456!")

	res, err := srv.db.Exec(
		`INSERT INTO assignments (owner_id, title, course_name, total_score, roster_json) VALUES (?, '第35轮满分测试', '计组', 12.25, '[]')`,
		prof.ID,
	)
	if err != nil {
		t.Fatalf("insert assignment: %v", err)
	}
	aid, _ := res.LastInsertId()

	res, err = srv.db.Exec(
		`INSERT INTO assignment_questions (assignment_id, order_index, question_no, title, capability_tier, max_score, verifier_params_json, checklist_items_json, rubric_flags_json)
		 VALUES (?, 1, '第 1 题', '小数满分题', 'L1_TEXT', 12.25, '{}', '[]', '{}')`,
		aid,
	)
	if err != nil {
		t.Fatalf("insert question: %v", err)
	}
	qid, _ := res.LastInsertId()

	res, err = srv.db.Exec(
		`INSERT INTO submissions (assignment_id, student_no, student_name, page_image_ids_json, review_status, ai_draft_total)
		 VALUES (?, '20263501', '李明', '[]', ?, 10.0)`,
		aid, model.StatusAIDraft,
	)
	if err != nil {
		t.Fatalf("insert submission: %v", err)
	}
	subID, _ := res.LastInsertId()

	if _, err := srv.db.Exec(
		`INSERT INTO submission_question_grades (submission_id, question_id, ai_draft_score, verifier_diff_json, checklist_state_json)
		 VALUES (?, ?, 10.0, '{}', '[]')`,
		subID, qid,
	); err != nil {
		t.Fatalf("insert grade: %v", err)
	}

	// 第一次确认提交 12.25（round1 会进位成 12.3，必须被截断到 max_score=12.25）
	body := fmt.Sprintf(`{"question_scores":[{"question_id":%d,"final_score":12.25}],"teacher_comment":"ok"}`, qid)
	req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/submissions/%d/confirm", subID), strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("first confirm failed: %d %s", rec.Code, rec.Body.String())
	}

	var stored float64
	if err := srv.db.QueryRow(`SELECT final_score FROM submission_question_grades WHERE submission_id = ? AND question_id = ?`, subID, qid).Scan(&stored); err != nil {
		t.Fatalf("query stored score: %v", err)
	}
	if stored != 12.25 {
		t.Fatalf("expected stored final_score clamped to 12.25, got %v", stored)
	}

	// 再次仅更新评语确认，不应因历史分数 12.3 > 12.25 返回 409
	req2 := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/submissions/%d/confirm", subID), strings.NewReader(`{"question_scores":[],"teacher_comment":"second"}`))
	req2.Header.Set("Authorization", "Bearer "+tok)
	req2.Header.Set("Content-Type", "application/json")
	rec2 := httptest.NewRecorder()
	srv.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("second confirm should succeed (200), got %d %s", rec2.Code, rec2.Body.String())
	}
}

func TestRound35AppendModeResetsPriorityFields(t *testing.T) {
	srv := newTestServer(t)
	tok, prof := registerUser(t, srv, "r35_append", "R35 教师", "Pass123456!")

	res, err := srv.db.Exec(
		`INSERT INTO assignments (owner_id, title, course_name, total_score, roster_json) VALUES (?, '追加页测试', '计组', 20, '[]')`,
		prof.ID,
	)
	if err != nil {
		t.Fatalf("insert assignment: %v", err)
	}
	aid, _ := res.LastInsertId()

	ownerJSON := fmt.Sprintf("[%d]", prof.ID)
	res, err = srv.db.Exec(
		`INSERT INTO image_assets (sha256, original_filename, original_size_bytes, archive_size_bytes, width, height, archive_path, ocr_path, preview_path, thumb_path, allowed_owner_ids_json)
		 VALUES ('sha_p1', 'p1.png', 100, 100, 10, 10, 'p1.png', 'p1.png', 'p1.png', 'p1.png', ?)`,
		ownerJSON,
	)
	if err != nil {
		t.Fatalf("insert asset1: %v", err)
	}
	img1, _ := res.LastInsertId()

	res, err = srv.db.Exec(
		`INSERT INTO image_assets (sha256, original_filename, original_size_bytes, archive_size_bytes, width, height, archive_path, ocr_path, preview_path, thumb_path, allowed_owner_ids_json)
		 VALUES ('sha_p2', 'p2.png', 100, 100, 10, 10, 'p2.png', 'p2.png', 'p2.png', 'p2.png', ?)`,
		ownerJSON,
	)
	if err != nil {
		t.Fatalf("insert asset2: %v", err)
	}
	img2, _ := res.LastInsertId()

	res, err = srv.db.Exec(
		`INSERT INTO submissions (assignment_id, student_no, student_name, page_image_ids_json, review_status, priority_score, priority_tags_json, ai_draft_total)
		 VALUES (?, '20263502', '王华', ?, ?, 95.0, '["OCR识别失败"]', 0.0)`,
		aid, fmt.Sprintf("[%d]", img1), model.StatusOCRFailed,
	)
	if err != nil {
		t.Fatalf("insert submission: %v", err)
	}
	subID, _ := res.LastInsertId()

	body := fmt.Sprintf(`{"student_no":"20263502","student_name":"王华","page_image_ids":[%d],"mode":"append"}`, img2)
	req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/assignments/%d/submissions", aid), strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("append submission failed: %d %s", rec.Code, rec.Body.String())
	}

	var pScore float64
	var pTags string
	if err := srv.db.QueryRow(`SELECT priority_score, priority_tags_json FROM submissions WHERE id = ?`, subID).Scan(&pScore, &pTags); err != nil {
		t.Fatalf("query submission priority: %v", err)
	}
	if pScore != 0.0 || pTags != "[]" {
		t.Fatalf("expected append mode to reset priority to (0.0, '[]'), got (%v, %q)", pScore, pTags)
	}
}

func TestRound35OversizedUploadReturns413(t *testing.T) {
	srv := newTestServer(t)
	srv.cfg.MaxUploadMB = 1
	tok, _ := registerUser(t, srv, "r35_size", "R35 教师", "Pass123456!")

	makeMultipart := func(payloadSize int) (*bytes.Buffer, string) {
		var buf bytes.Buffer
		w := multipart.NewWriter(&buf)
		fw, err := w.CreateFormFile("file", "big.png")
		if err != nil {
			t.Fatalf("create form file: %v", err)
		}
		if _, err := fw.Write(bytes.Repeat([]byte("A"), payloadSize)); err != nil {
			t.Fatalf("write payload: %v", err)
		}
		_ = w.Close()
		return &buf, w.FormDataContentType()
	}

	// 略大于 1MB 但小于 2MB（穿过 ParseMultipartForm 的 +1MB 缓冲，命中 rawBytes > maxUpload）
	overSize := int(srv.cfg.MaxUploadBytes()) + 4096

	buf1, ct1 := makeMultipart(overSize)
	req1 := httptest.NewRequest(http.MethodPost, "/api/images/upload", buf1)
	req1.Header.Set("Authorization", "Bearer "+tok)
	req1.Header.Set("Content-Type", ct1)
	rec1 := httptest.NewRecorder()
	srv.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 on /api/uploads/images, got %d %s", rec1.Code, rec1.Body.String())
	}

	buf2, ct2 := makeMultipart(overSize)
	req2 := httptest.NewRequest(http.MethodPost, "/api/questions/reverse-rubric", buf2)
	req2.Header.Set("Authorization", "Bearer "+tok)
	req2.Header.Set("Content-Type", ct2)
	rec2 := httptest.NewRecorder()
	srv.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 on /api/rubric/reverse-from-image, got %d %s", rec2.Code, rec2.Body.String())
	}
}

func TestRound35RegradeOutOfRangePageReturns400(t *testing.T) {
	srv := newTestServer(t)
	tok, prof := registerUser(t, srv, "r35_page", "R35 教师", "Pass123456!")

	res, err := srv.db.Exec(
		`INSERT INTO assignments (owner_id, title, course_name, total_score, roster_json) VALUES (?, '页码越界测试', '计组', 20, '[]')`,
		prof.ID,
	)
	if err != nil {
		t.Fatalf("insert assignment: %v", err)
	}
	aid, _ := res.LastInsertId()

	res, err = srv.db.Exec(
		`INSERT INTO assignment_questions (assignment_id, order_index, question_no, title, capability_tier, max_score, verifier_params_json, checklist_items_json, rubric_flags_json)
		 VALUES (?, 1, '第 1 题', '简答题', 'L1_TEXT', 20, '{}', '[]', '{}')`,
		aid,
	)
	if err != nil {
		t.Fatalf("insert question: %v", err)
	}
	qid, _ := res.LastInsertId()

	res, err = srv.db.Exec(
		`INSERT INTO submissions (assignment_id, student_no, student_name, page_image_ids_json, review_status, ai_draft_total)
		 VALUES (?, '20263503', '赵六', '[999]', ?, 10.0)`,
		aid, model.StatusAIDraft,
	)
	if err != nil {
		t.Fatalf("insert submission: %v", err)
	}
	subID, _ := res.LastInsertId()

	res, err = srv.db.Exec(
		`INSERT INTO submission_question_grades (submission_id, question_id, ai_draft_score, verifier_diff_json, checklist_state_json)
		 VALUES (?, ?, 10.0, '{}', '[]')`,
		subID, qid,
	)
	if err != nil {
		t.Fatalf("insert grade: %v", err)
	}
	gid, _ := res.LastInsertId()

	req := httptest.NewRequest(
		http.MethodPost,
		fmt.Sprintf("/api/submissions/%d/grades/%d/regrade", subID, gid),
		strings.NewReader(`{"page_index":5}`),
	)
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 Bad Request for out-of-range page_index, got %d %s", rec.Code, rec.Body.String())
	}
}

func TestRound35AssignmentMutationLockMutuallyExcludesGrading(t *testing.T) {
	const aid int64 = 935001
	const subID int64 = 935002

	if !service.TryStartAssignmentMutation(aid) {
		t.Fatalf("expected TryStartAssignmentMutation to succeed when idle")
	}
	if service.TryStartGradeProgress(aid, 3) {
		service.FinishGradeProgress(aid)
		service.FinishAssignmentMutation(aid)
		t.Fatalf("expected TryStartGradeProgress to fail while mutation lock is held")
	}
	if service.TryStartSubmissionRegrade(aid, subID) {
		service.FinishSubmissionRegrade(aid, subID)
		service.FinishAssignmentMutation(aid)
		t.Fatalf("expected TryStartSubmissionRegrade to fail while mutation lock is held")
	}
	service.FinishAssignmentMutation(aid)

	// 释放变更锁后，批量批改锁可正常获取，且批改期间变更锁应被拒绝
	if !service.TryStartGradeProgress(aid, 3) {
		t.Fatalf("expected TryStartGradeProgress to succeed after mutation finished")
	}
	if service.TryStartAssignmentMutation(aid) {
		service.FinishAssignmentMutation(aid)
		service.FinishGradeProgress(aid)
		t.Fatalf("expected TryStartAssignmentMutation to fail while grading is running")
	}
	service.FinishGradeProgress(aid)
}
