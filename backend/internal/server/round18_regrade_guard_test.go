package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"smartgrader/backend/internal/model"
)

func TestHandleRegradeGrade_BlocksOCRFailedAndPendingOCR(t *testing.T) {
	srv := newTestServer(t)

	regRec := doJSON(t, srv, http.MethodPost, "/api/auth/register", "", map[string]string{
		"username":     "r18teacher",
		"password":     "Pass123456!",
		"display_name": "测试教师",
	})
	if regRec.Code != http.StatusCreated && regRec.Code != http.StatusOK {
		t.Fatalf("注册教师失败: status=%d body=%s", regRec.Code, regRec.Body.String())
	}
	var authResp struct {
		AccessToken string `json:"access_token"`
		User        struct {
			ID int64 `json:"id"`
		} `json:"user"`
	}
	if err := json.Unmarshal(regRec.Body.Bytes(), &authResp); err != nil || authResp.AccessToken == "" {
		t.Fatalf("解析注册响应失败: err=%v body=%s", err, regRec.Body.String())
	}

	res, err := srv.db.Exec(`INSERT INTO assignments (title, owner_id) VALUES ('测试作业', ?)`, authResp.User.ID)
	if err != nil {
		t.Fatalf("创建作业失败: %v", err)
	}
	assignmentID, _ := res.LastInsertId()
	qRes, err := srv.db.Exec(`INSERT INTO assignment_questions (assignment_id, question_no, title, capability_tier, max_score) VALUES (?, '1', '题1', 'L1_TEXT', 10)`, assignmentID)
	if err != nil {
		t.Fatalf("创建题目失败: %v", err)
	}
	qID, _ := qRes.LastInsertId()

	for _, st := range []string{model.StatusOCRFailed, model.StatusPendingOCR} {
		sRes, err := srv.db.Exec(
			`INSERT INTO submissions (assignment_id, student_no, student_name, review_status) VALUES (?, ?, '学生', ?)`,
			assignmentID, "S-"+st, st,
		)
		if err != nil {
			t.Fatalf("插入提交失败(%s): %v", st, err)
		}
		subID, _ := sRes.LastInsertId()
		gRes, err := srv.db.Exec(
			`INSERT INTO submission_question_grades (submission_id, question_id, extracted_content_json, verifier_diff_json, checklist_state_json, ai_draft_score) VALUES (?, ?, '{}', '{"ocr_failed":true}', '[]', 0)`,
			subID, qID,
		)
		if err != nil {
			t.Fatalf("插入评分占位行失败(%s): %v", st, err)
		}
		gradeID, _ := gRes.LastInsertId()

		rec := doJSON(
			t, srv, http.MethodPost,
			fmt.Sprintf("/api/submissions/%d/grades/%d/regrade", subID, gradeID),
			authResp.AccessToken,
			map[string]any{"page_index": 0, "force_ocr": true},
		)
		if rec.Code != http.StatusConflict {
			t.Fatalf("状态 %s 发起单题改判应返回 409 Conflict，实际 status=%d body=%s", st, rec.Code, rec.Body.String())
		}
	}
}
