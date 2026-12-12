package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestRound2ClientIPIgnoresUntrustedXFF(t *testing.T) {
	reqExternal := httptest.NewRequest(http.MethodPost, "/api/auth/login", nil)
	reqExternal.RemoteAddr = "203.0.113.5:54321"
	reqExternal.Header.Set("X-Forwarded-For", "198.51.100.99, 10.0.0.1")
	if got := clientIP(reqExternal); got != "203.0.113.5" {
		t.Fatalf("external client should ignore X-Forwarded-For, got %q", got)
	}

	reqLoopback := httptest.NewRequest(http.MethodPost, "/api/auth/login", nil)
	reqLoopback.RemoteAddr = "127.0.0.1:54321"
	reqLoopback.Header.Set("X-Forwarded-For", "198.51.100.42, 127.0.0.1")
	if got := clientIP(reqLoopback); got != "198.51.100.42" {
		t.Fatalf("loopback proxy should honor X-Forwarded-For, got %q", got)
	}

	reqLoopbackV6 := httptest.NewRequest(http.MethodPost, "/api/auth/login", nil)
	reqLoopbackV6.RemoteAddr = "[::1]:54321"
	reqLoopbackV6.Header.Set("X-Forwarded-For", "198.51.100.77")
	if got := clientIP(reqLoopbackV6); got != "198.51.100.77" {
		t.Fatalf("IPv6 loopback proxy should honor X-Forwarded-For, got %q", got)
	}
}

func TestRound2UpdateQuestionCleansOldReferenceImage(t *testing.T) {
	ts := newTestServer(t)
	token, user := registerUser(t, ts, "r2_teacher1", "测试教师", "Passw0rd123")

	rec := doJSON(t, ts, http.MethodPost, "/api/assignments", token, map[string]any{
		"title":       "第2轮回归测试作业",
		"course_name": "计组",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("create assignment status=%d body=%s", rec.Code, rec.Body.String())
	}
	var created struct {
		ID int64 `json:"id"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &created)

	// 插入一张旧参考图资产及磁盘文件
	oldFile := filepath.Join(ts.storageDir, "assets", "oldref", "preview.jpg")
	if err := os.MkdirAll(filepath.Dir(oldFile), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(oldFile, []byte("old-ref"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	res, err := ts.db.Exec(
		`INSERT INTO image_assets (sha256, original_filename, original_size_bytes, archive_size_bytes, width, height, archive_path, ocr_path, preview_path, thumb_path, allowed_owner_ids_json)
		 VALUES ('oldrefhash123', 'old.jpg', 7, 7, 100, 100, '', '', 'assets/oldref/preview.jpg', '', ?)`,
		fmt.Sprintf("[%d]", user.ID),
	)
	if err != nil {
		t.Fatalf("insert asset: %v", err)
	}
	oldAssetID, _ := res.LastInsertId()

	recQ := doJSON(t, ts, http.MethodPost, fmt.Sprintf("/api/assignments/%d/questions", created.ID), token, map[string]any{
		"order_index":        1,
		"question_no":        "1",
		"title":              "测试题",
		"capability_tier":    "L1_DIAGRAM_CALC",
		"max_score":          10,
		"reference_image_id": oldAssetID,
	})
	if recQ.Code != http.StatusOK {
		t.Fatalf("create question status=%d body=%s", recQ.Code, recQ.Body.String())
	}
	var qCreated struct {
		ID int64 `json:"id"`
	}
	_ = json.Unmarshal(recQ.Body.Bytes(), &qCreated)

	// 更新题目并清空 reference_image_id，验证旧参考图被自动回收
	recUpd := doJSON(t, ts, http.MethodPut, fmt.Sprintf("/api/questions/%d", qCreated.ID), token, map[string]any{
		"order_index":        1,
		"question_no":        "1",
		"title":              "测试题-已清空参考图",
		"capability_tier":    "L1_DIAGRAM_CALC",
		"max_score":          10,
		"reference_image_id": nil,
	})
	if recUpd.Code != http.StatusOK {
		t.Fatalf("update question status=%d body=%s", recUpd.Code, recUpd.Body.String())
	}

	var cnt int
	_ = ts.db.QueryRow(`SELECT COUNT(*) FROM image_assets WHERE id = ?`, oldAssetID).Scan(&cnt)
	if cnt != 0 {
		t.Fatalf("expected old reference image asset to be deleted, count=%d", cnt)
	}
	if _, err := os.Stat(oldFile); !os.IsNotExist(err) {
		t.Fatalf("expected old reference image file to be removed, stat err=%v", err)
	}
}

func TestRound2RegradeSubmissionRejectsInvalidJSON(t *testing.T) {
	ts := newTestServer(t)
	token, _ := registerUser(t, ts, "r2_teacher2", "测试教师2", "Passw0rd123")

	rec := doJSON(t, ts, http.MethodPost, "/api/assignments", token, map[string]any{
		"title": "JSON校验测试",
	})
	var created struct {
		ID int64 `json:"id"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &created)

	res, err := ts.db.Exec(
		`INSERT INTO submissions (assignment_id, student_no, student_name, page_image_ids_json, review_status)
		 VALUES (?, '2024001', '张三', '[]', 'PENDING')`, created.ID,
	)
	if err != nil {
		t.Fatalf("insert submission: %v", err)
	}
	subID, _ := res.LastInsertId()

	req := httptest.NewRequest(
		http.MethodPost,
		fmt.Sprintf("/api/submissions/%d/regrade", subID),
		bytes.NewBufferString("{invalid-json"),
	)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	ts.Handler().ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on malformed JSON, got %d body=%s", w.Code, w.Body.String())
	}
}
