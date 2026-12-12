package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"smartgrader/backend/internal/model"
)

// TestRound6DeleteQuestionPreservesOCRFailedPriority 验证删除题目时不会覆盖 ocr_failed 答卷的高优先级与标签（#167）。
func TestRound6DeleteQuestionPreservesOCRFailedPriority(t *testing.T) {
	ts := newTestServer(t)
	token, _ := registerUser(t, ts, "r6_teacher", "第六轮教师", "Teacher@123456")

	// 创建作业并添加一道题目
	rec := doJSON(t, ts, http.MethodPost, "/api/assignments", token, map[string]any{
		"title":       "第6轮删除题回归作业",
		"course_name": "计组408",
		"total_score": 100,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("create assignment failed: %d %s", rec.Code, rec.Body.String())
	}
	var asg AssignmentSummary
	_ = json.Unmarshal(rec.Body.Bytes(), &asg)

	qRec := doJSON(t, ts, http.MethodPost, fmt.Sprintf("/api/assignments/%d/questions", asg.ID), token, map[string]any{
		"question_no":     "1",
		"title":           "待删题目",
		"capability_tier": model.TierL3CircuitDrawing,
		"max_score":       20,
	})
	if qRec.Code != http.StatusOK {
		t.Fatalf("create question failed: %d %s", qRec.Code, qRec.Body.String())
	}
	var q QuestionItem
	_ = json.Unmarshal(qRec.Body.Bytes(), &q)

	// 插入一条 ocr_failed 状态且带有 priority_score=100、priority_tags=['OCR失败'] 的答卷
	res, err := ts.db.Exec(
		`INSERT INTO submissions (
			assignment_id, student_no, student_name, page_image_ids_json,
			review_status, priority_score, priority_tags_json, ai_draft_total,
			final_total, teacher_comment
		) VALUES (?, '2026001', '张三', '[]', ?, 100.0, '["OCR失败"]', 0.0, NULL, '')`,
		asg.ID, model.StatusOCRFailed,
	)
	if err != nil {
		t.Fatalf("insert ocr_failed submission failed: %v", err)
	}
	subID, _ := res.LastInsertId()

	// 删除题目
	delRec := doJSON(t, ts, http.MethodDelete, fmt.Sprintf("/api/questions/%d", q.ID), token, nil)
	if delRec.Code != http.StatusOK {
		t.Fatalf("delete question failed: %d %s", delRec.Code, delRec.Body.String())
	}

	var priority float64
	var tagsRaw string
	if err := ts.db.QueryRow(`SELECT priority_score, priority_tags_json FROM submissions WHERE id = ?`, subID).Scan(&priority, &tagsRaw); err != nil {
		t.Fatalf("query submission failed: %v", err)
	}
	if priority != 100.0 || !strings.Contains(tagsRaw, "OCR失败") {
		t.Fatalf("expected ocr_failed priority=100 & tag preserved, got priority=%.1f tags=%s", priority, tagsRaw)
	}
}

// TestRound6ValidateChecklistItemIDUniqueness 验证采分点 ID 裁剪、显式重复拒绝与自动编号防碰撞（#168）。
func TestRound6ValidateChecklistItemIDUniqueness(t *testing.T) {
	ts := newTestServer(t)

	// 1. 显式重复 ID（含前后空白）应返回 400
	dupReq := questionPayloadRequest{
		QuestionNo:     "1",
		Title:          "重复ID测试",
		CapabilityTier: model.TierL3CircuitDrawing,
		MaxScore:       10,
		ChecklistItemsJSON: []model.ChecklistItem{
			{ID: " c1 ", Label: "采分点A", Points: 5},
			{ID: "c1", Label: "采分点B", Points: 5},
		},
	}
	if status, _ := ts.validateQuestionPayload(&dupReq, 1); status != http.StatusBadRequest {
		t.Fatalf("expected 400 for duplicate checklist ID, got %d", status)
	}

	// 2. 第一项显式占用 c2、第二项留空时，自动分配不得与 c2 冲突
	autoReq := questionPayloadRequest{
		QuestionNo:     "2",
		Title:          "自动防碰撞测试",
		CapabilityTier: model.TierL3CircuitDrawing,
		MaxScore:       10,
		ChecklistItemsJSON: []model.ChecklistItem{
			{ID: " c1 ", Label: "采分点A", Points: 4},
			{ID: "c2", Label: "采分点B", Points: 3},
			{ID: "", Label: "采分点C", Points: 3},
		},
	}
	if status, msg := ts.validateQuestionPayload(&autoReq, 1); status != 0 {
		t.Fatalf("unexpected validation error: %d %s", status, msg)
	}
	if autoReq.ChecklistItemsJSON[0].ID != "c1" {
		t.Fatalf("expected trimmed ID 'c1', got %q", autoReq.ChecklistItemsJSON[0].ID)
	}
	if autoReq.ChecklistItemsJSON[2].ID != "c3" {
		t.Fatalf("expected auto-assigned ID 'c3' skipping c1/c2, got %q", autoReq.ChecklistItemsJSON[2].ID)
	}
}

// TestRound6SanitizeASCIIFilename 验证 Content-Disposition ASCII 回退名过滤双引号、控制符与非 ASCII（#169）。
func TestRound6SanitizeASCIIFilename(t *testing.T) {
	got := sanitizeASCIIFilename("计组成绩单_\"最终版\"\r\n.xlsx")
	if strings.ContainsAny(got, "\"\r\n;") {
		t.Fatalf("unsafe characters leaked into ASCII fallback: %q", got)
	}
	if got != "smartgrader_export.xlsx" && !strings.HasSuffix(got, ".xlsx") {
		t.Fatalf("unexpected fallback filename: %q", got)
	}

	pureCN := sanitizeASCIIFilename("作业成绩单.xlsx")
	if pureCN != "smartgrader_export.xlsx" {
		t.Fatalf("expected fallback 'smartgrader_export.xlsx' for pure CJK name, got %q", pureCN)
	}

	ascii := sanitizeASCIIFilename("report_2026.xlsx")
	if ascii != "report_2026.xlsx" {
		t.Fatalf("expected ascii filename preserved, got %q", ascii)
	}
}

// TestRound6ApplyProbeOverridesTimeout 验证连通性测试支持未保存超时覆盖与限幅（#170）。
func TestRound6ApplyProbeOverridesTimeout(t *testing.T) {
	ts := newTestServer(t)
	base := model.RuntimeSettings{
		LLMAPIBaseURL:     "http://127.0.0.1:8080/v1",
		LLMTimeoutSeconds: 60,
	}

	req := httptest.NewRequest(http.MethodPost, "/api/settings/test-llm", bytes.NewBufferString(`{"llm_timeout_seconds": 180}`))
	got, err := ts.applyProbeOverrides(req, base)
	if err != nil {
		t.Fatalf("applyProbeOverrides failed: %v", err)
	}
	if got.LLMTimeoutSeconds != 180 {
		t.Fatalf("expected timeout 180, got %.1f", got.LLMTimeoutSeconds)
	}

	// 过小值应限幅至 10
	reqLow := httptest.NewRequest(http.MethodPost, "/api/settings/test-llm", bytes.NewBufferString(`{"llm_timeout_seconds": 2}`))
	gotLow, err := ts.applyProbeOverrides(reqLow, base)
	if err != nil {
		t.Fatalf("applyProbeOverrides low failed: %v", err)
	}
	if gotLow.LLMTimeoutSeconds != 10 {
		t.Fatalf("expected clamped timeout 10, got %.1f", gotLow.LLMTimeoutSeconds)
	}
}
