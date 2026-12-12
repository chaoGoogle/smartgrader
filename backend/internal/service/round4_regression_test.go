package service

import (
	"bytes"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"

	"smartgrader/backend/internal/db"
	"smartgrader/backend/internal/model"
)

func TestRound4_HTTPClientRedirectDowngradeAndBaseURLCase(t *testing.T) {
	// 验证大小写无关去除 /chat/completions 和 /models 后缀
	if got := NormalizeOpenAIBaseURL("https://api.example.com/v1/Chat/Completions/"); got != "https://api.example.com/v1" {
		t.Fatalf("NormalizeOpenAIBaseURL mixed case chat/completions got %q", got)
	}
	if got := NormalizeOpenAIBaseURL("https://api.example.com/v1/MODELS"); got != "https://api.example.com/v1" {
		t.Fatalf("NormalizeOpenAIBaseURL uppercase models got %q", got)
	}

	// 验证 HTTPS -> HTTP 降级重定向被拒绝
	client := NewOutboundHTTPClient(5 * time.Second)
	prevURL, _ := url.Parse("https://api.example.com/v1/chat/completions")
	nextURL, _ := url.Parse("http://api.example.com/v1/chat/completions")
	prevReq := &http.Request{URL: prevURL}
	nextReq := &http.Request{
		URL:      nextURL,
		Response: &http.Response{StatusCode: http.StatusTemporaryRedirect},
	}
	if err := client.CheckRedirect(nextReq, []*http.Request{prevReq}); err != http.ErrUseLastResponse {
		t.Fatalf("expected ErrUseLastResponse on HTTPS->HTTP downgrade, got %v", err)
	}

	// 验证同主机 HTTPS -> HTTPS 307 重定向仍放行
	nextHTTPS, _ := url.Parse("https://api.example.com/v2/chat/completions")
	nextHTTPSReq := &http.Request{
		URL:      nextHTTPS,
		Response: &http.Response{StatusCode: http.StatusTemporaryRedirect},
	}
	if err := client.CheckRedirect(nextHTTPSReq, []*http.Request{prevReq}); err != nil {
		t.Fatalf("expected nil on same-host HTTPS->HTTPS 307, got %v", err)
	}
}

func TestRound4_ShouldIgnoreWeakMarkerOverlappingStrongHitNoPanic(t *testing.T) {
	fullText := "第1题 1. 简述原理"
	strongHits := []markerHit{{start: 0, end: 10}}
	// pos 落在 strongHits[0].start 与 strongHits[0].end 之间，不应触发切片越界 panic
	if !shouldIgnoreWeakMarker(fullText, 5, strongHits) {
		t.Fatalf("expected weak marker inside strong marker span to be ignored")
	}
}

func TestRound4_ExportExcelUngradedDraftTotalNotZero(t *testing.T) {
	conn, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("db.Open failed: %v", err)
	}
	defer func() { _ = conn.Close() }()

	res, err := conn.Exec(`INSERT INTO assignments (title, course_name, total_score, roster_json) VALUES ('测试作业', '计算机组成原理', 10, '[]')`)
	if err != nil {
		t.Fatalf("insert assignment failed: %v", err)
	}
	assignmentID, _ := res.LastInsertId()

	if _, err := conn.Exec(
		`INSERT INTO assignment_questions (assignment_id, question_no, title, capability_tier, max_score, order_index)
		 VALUES (?, '第1题', '简答题', ?, 10, 1)`,
		assignmentID, model.TierL1Text,
	); err != nil {
		t.Fatalf("insert question failed: %v", err)
	}

	if _, err := conn.Exec(
		`INSERT INTO submissions (assignment_id, student_no, student_name, ai_draft_total, review_status)
		 VALUES (?, '2024001', '张三', 0, ?), (?, '2024002', '李四', 0, ?)`,
		assignmentID, model.StatusPendingOCR, assignmentID, model.StatusOCRFailed,
	); err != nil {
		t.Fatalf("insert submissions failed: %v", err)
	}

	raw, _, err := ExportAssignmentExcel(conn, assignmentID, false)
	if err != nil {
		t.Fatalf("ExportAssignmentExcel failed: %v", err)
	}
	f, err := excelize.OpenReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("open exported excel failed: %v", err)
	}
	defer func() { _ = f.Close() }()

	// 列布局：A=学号, B=姓名, C=第1题, D=AI初评草案
	v1, err := f.GetCellValue("成绩总表", "D4")
	if err != nil {
		t.Fatalf("get D4 failed: %v", err)
	}
	if v1 != "待批改" {
		t.Fatalf("expected D4='待批改' for pending_ocr, got %q", v1)
	}
	v2, err := f.GetCellValue("成绩总表", "D5")
	if err != nil {
		t.Fatalf("get D5 failed: %v", err)
	}
	if v2 != "OCR失败" {
		t.Fatalf("expected D5='OCR失败' for ocr_failed, got %q", v2)
	}
}

func TestRound4_ModelProbeCacheIsolationAndExpiryPrune(t *testing.T) {
	modelProbeMu.Lock()
	modelProbeCache = map[string]modelProbeCacheEntry{}
	modelProbeMu.Unlock()

	k1 := modelProbeCacheKey("https://api.example.com/v1/models", "token-alpha")
	k2 := modelProbeCacheKey("https://api.example.com/v1/models", "token-beta")
	if k1 == k2 {
		t.Fatalf("expected distinct cache keys for different API tokens")
	}

	setCachedModelProbe(k1, "model-a")
	setCachedModelProbe(k2, "model-b")
	if m, ok := getCachedModelProbe(k1); !ok || m != "model-a" {
		t.Fatalf("expected model-a for k1, got %q (%v)", m, ok)
	}
	if m, ok := getCachedModelProbe(k2); !ok || m != "model-b" {
		t.Fatalf("expected model-b for k2, got %q (%v)", m, ok)
	}

	// 写入 64 条已过期条目，再写入 1 条有效条目，验证过期条目被清理
	modelProbeMu.Lock()
	expiredAt := time.Now().Add(-time.Minute)
	for i := 0; i < 64; i++ {
		modelProbeCache["expired-"+string(rune('a'+i%26))+time.Duration(i).String()] = modelProbeCacheEntry{
			modelID:   "old",
			expiresAt: expiredAt,
		}
	}
	modelProbeMu.Unlock()

	setCachedModelProbe("fresh-key", "model-fresh")
	modelProbeMu.RLock()
	size := len(modelProbeCache)
	modelProbeMu.RUnlock()
	if size >= 64 {
		t.Fatalf("expected expired entries to be pruned, cache size=%d", size)
	}
}
