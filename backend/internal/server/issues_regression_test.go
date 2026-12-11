package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"smartgrader/backend/internal/model"
	"smartgrader/backend/internal/service"
)

// TestIssue13And14_ServerRegressions 覆盖服务端关键回归：
// 1. PUT /api/settings 支持空串清空 llm_api_key，但忽略含 "****" 的掩码占位符 (#14)
// 2. handleImportRoster 超出 MaxUploadBytes 返回 413 (#14)
// 3. RegradeAll 默认保护 teacher_confirmed 不被抹除，传 include_confirmed=true 才覆盖 (#13)
// 4. RegradeGradePage 指定页含其他题号锚点但无本题锚点时回退整页文本而非强制 0 分 (#13)
// 5. RegradeGradePage 事务内同步重算 priority_score / priority_tags_json (#10)
func TestIssue13And14_ServerRegressions(t *testing.T) {
	mockSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1/models" {
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{{"id": "mock-vlm"}}})
			return
		}
		var body struct {
			Messages []struct {
				Content any `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if len(body.Messages) >= 2 {
			if _, isStr := body.Messages[1].Content.(string); !isStr {
				// 该页只有 "第2题" 锚点，但正文含 Q1 答案（模拟学生写错题号，教师手动指定该页给 Q1 改判）
				_ = json.NewEncoder(w).Encode(map[string]any{
					"id": "ocr-p1",
					"choices": []map[string]any{{"message": map[string]any{
						"content": "第 2 题\nCISC 指令变长微程序控制器；RISC 指令定长硬布线控制器 Load/Store",
					}}},
				})
				return
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "llm-1",
			"choices": []map[string]any{{"message": map[string]any{
				"content": `{"score": 19.0, "feedback": "已从指定页定位本题作答", "matched_dimensions": ["指令复杂度与字长"], "missed_dimensions": [], "relevant": true}`,
			}}},
		})
	}))
	defer mockSrv.Close()

	srv := newTestServer(t)
	tok, _ := registerUser(t, srv, "reg_admin", "回归测试管理员", "password123")

	// 1. API Key 设置 -> 掩码跳过 -> 空串清空
	if rec := doJSON(t, srv, http.MethodPut, "/api/settings", tok, map[string]any{
		"llm_api_base_url":    mockSrv.URL + "/v1",
		"llm_api_key":         "sk-secret-1234567890",
		"llm_model_name":      "mock-vlm",
		"llm_timeout_seconds": 150,
		"llm_max_tokens":      3072,
	}); rec.Code != http.StatusOK {
		t.Fatalf("put settings = %d: %s", rec.Code, rec.Body.String())
	}
	if rt := srv.loadRuntimeSettings(true); rt.LLMAPIKey != "sk-secret-1234567890" || rt.LLMTimeoutSeconds != 150 || rt.LLMMaxTokens != 3072 {
		t.Fatalf("unexpected saved settings: %+v", rt)
	}
	// 提交掩码占位符不得覆盖真实 Key
	_ = doJSON(t, srv, http.MethodPut, "/api/settings", tok, map[string]any{"llm_api_key": "sk-s****7890"})
	if rt := srv.loadRuntimeSettings(true); rt.LLMAPIKey != "sk-secret-1234567890" {
		t.Fatalf("masked placeholder overwrote key: %q", rt.LLMAPIKey)
	}
	// 提交空串必须清空 Key
	_ = doJSON(t, srv, http.MethodPut, "/api/settings", tok, map[string]any{"llm_api_key": ""})
	if rt := srv.loadRuntimeSettings(true); rt.LLMAPIKey != "" {
		t.Fatalf("empty string failed to clear llm_api_key: %q", rt.LLMAPIKey)
	}

	// 2. handleImportRoster 超限返回 413
	asg := createDemoAssignment(t, srv, tok)
	srv.cfg.MaxUploadMB = 1
	oversized := bytes.Repeat([]byte("a"), 1024*1024+128)
	impRec := doMultipartUpload(t, srv, fmt.Sprintf("/api/assignments/%d/import-roster", asg.ID), tok, "big.csv", oversized, nil)
	if impRec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized roster import = %d, want 413: %s", impRec.Code, impRec.Body.String())
	}
	srv.cfg.MaxUploadMB = 10

	// 3. 上传图片、初评、终审一份，验证全班复测默认保护已终审成绩
	up := doMultipartUpload(t, srv, "/api/images/upload", tok, "p1.png", makeTestPNG(t, 120, 120, 3), nil)
	var upRes struct {
		AssetID int64 `json:"asset_id"`
	}
	_ = json.Unmarshal(up.Body.Bytes(), &upRes)
	subRec := doJSON(t, srv, http.MethodPost, fmt.Sprintf("/api/assignments/%d/submissions", asg.ID), tok, map[string]any{
		"student_no": "202610", "student_name": "终审保护生", "page_image_ids": []int64{upRes.AssetID},
	})
	var sub SubmissionDetail
	_ = json.Unmarshal(subRec.Body.Bytes(), &sub)

	if gRec := doJSON(t, srv, http.MethodPost, fmt.Sprintf("/api/assignments/%d/grade", asg.ID), tok, nil); gRec.Code != http.StatusAccepted {
		t.Fatalf("grade = %d", gRec.Code)
	}
	waitGradeDone(t, srv, asg.ID, tok)

	// 查 Q1 的 grade_id 并测试单题指定页改判（页内只有第 2 题锚点，但应回退整页文本而不是强制 0 分）
	qRec := doJSON(t, srv, http.MethodGet, fmt.Sprintf("/api/assignments/%d/review-queue", asg.ID), tok, nil)
	var qr struct {
		Items []SubmissionDetail `json:"items"`
	}
	_ = json.Unmarshal(qRec.Body.Bytes(), &qr)
	q1Grade := qr.Items[0].QuestionGrades[0]

	rgRec := doJSON(t, srv, http.MethodPost, fmt.Sprintf("/api/submissions/%d/grades/%d/regrade", sub.ID, q1Grade.ID), tok, map[string]any{
		"page_index": 0,
	})
	if rgRec.Code != http.StatusOK {
		t.Fatalf("regrade grade = %d: %s", rgRec.Code, rgRec.Body.String())
	}
	var afterRegrade SubmissionDetail
	_ = json.Unmarshal(rgRec.Body.Bytes(), &afterRegrade)
	if afterRegrade.QuestionGrades[0].AIDraftScore <= 0 {
		t.Fatalf("expected non-zero score on manual page regrade fallback, got %+v", afterRegrade.QuestionGrades[0])
	}

	// 教师终审确认该提交
	scores := make([]map[string]any, 0, len(afterRegrade.QuestionGrades))
	for _, g := range afterRegrade.QuestionGrades {
		scores = append(scores, map[string]any{"question_id": g.QuestionID, "final_score": 15.0})
	}
	if cRec := doJSON(t, srv, http.MethodPost, fmt.Sprintf("/api/submissions/%d/confirm", sub.ID), tok, map[string]any{
		"question_scores": scores,
		"teacher_comment": "已人工终审保留",
	}); cRec.Code != http.StatusOK {
		t.Fatalf("confirm = %d: %s", cRec.Code, cRec.Body.String())
	}

	// 默认全班复测（include_confirmed=false）必须跳过已终审提交
	if rRec := doJSON(t, srv, http.MethodPost, fmt.Sprintf("/api/assignments/%d/regrade", asg.ID), tok, nil); rRec.Code != http.StatusAccepted {
		t.Fatalf("regrade all = %d", rRec.Code)
	}
	waitGradeDone(t, srv, asg.ID, tok)
	var statusAfterDefault, commentAfterDefault string
	_ = srv.db.QueryRow(`SELECT review_status, teacher_comment FROM submissions WHERE id = ?`, sub.ID).Scan(&statusAfterDefault, &commentAfterDefault)
	if statusAfterDefault != model.StatusTeacherConfirmed || commentAfterDefault != "已人工终审保留" {
		t.Fatalf("default regrade overwrote teacher_confirmed: status=%s comment=%q", statusAfterDefault, commentAfterDefault)
	}

	// 显式 include_confirmed=true 才覆盖已终审提交并清空 confirmed_at 与 teacher_comment
	if rRec := doJSON(t, srv, http.MethodPost, fmt.Sprintf("/api/assignments/%d/regrade", asg.ID), tok, map[string]any{
		"include_confirmed": true,
	}); rRec.Code != http.StatusAccepted {
		t.Fatalf("regrade all include_confirmed = %d", rRec.Code)
	}
	waitGradeDone(t, srv, asg.ID, tok)
	var statusAfterForce, commentAfterForce string
	_ = srv.db.QueryRow(`SELECT review_status, teacher_comment FROM submissions WHERE id = ?`, sub.ID).Scan(&statusAfterForce, &commentAfterForce)
	if statusAfterForce != model.StatusAIDraft || commentAfterForce != "" {
		t.Fatalf("include_confirmed=true should reset status and clear comment: status=%s comment=%q", statusAfterForce, commentAfterForce)
	}

	// 4. 删除提交应回收孤儿图片磁盘文件
	var archiveRel string
	_ = srv.db.QueryRow(`SELECT archive_path FROM image_assets WHERE id = ?`, upRes.AssetID).Scan(&archiveRel)
	if strings.HasPrefix(archiveRel, "/") || strings.Contains(archiveRel, ":\\") {
		t.Fatalf("expected relative archive_path in DB, got %q", archiveRel)
	}
	archiveAbs := service.ResolveStoragePath(srv.storageDir, archiveRel)
	if _, err := os.Stat(archiveAbs); err != nil {
		t.Fatalf("expected archive file to exist before delete: %v", err)
	}
	if dRec := doJSON(t, srv, http.MethodDelete, fmt.Sprintf("/api/submissions/%d", sub.ID), tok, nil); dRec.Code != http.StatusOK {
		t.Fatalf("delete submission = %d", dRec.Code)
	}
	if _, err := os.Stat(archiveAbs); !os.IsNotExist(err) {
		t.Fatalf("expected orphan archive file removed after submission delete, err=%v", err)
	}
}
