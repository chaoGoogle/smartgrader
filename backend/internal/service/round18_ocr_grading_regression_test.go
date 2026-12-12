package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"smartgrader/backend/internal/db"
	"smartgrader/backend/internal/model"
)

func TestPersistSubmissionGradesMultiPage_AutoPageNotPinnedAsManualBinding(t *testing.T) {
	dir := t.TempDir()
	conn, err := db.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	defer conn.Close()
	if err := db.Migrate(conn); err != nil {
		t.Fatalf("迁移测试库失败: %v", err)
	}

	// 插入教师、作业、两道题及一条答卷记录
	_, err = conn.Exec(`INSERT INTO teacher_users (id, username, password_hash, display_name) VALUES (1, 't1', 'x', '教师')`)
	if err != nil {
		t.Fatalf("插入用户失败: %v", err)
	}
	_, err = conn.Exec(`INSERT INTO assignments (id, title, owner_id) VALUES (1, '测试作业', 1)`)
	if err != nil {
		t.Fatalf("插入作业失败: %v", err)
	}
	_, err = conn.Exec(`INSERT INTO assignment_questions (id, assignment_id, question_no, title, capability_tier, max_score, standard_answer) VALUES
		(10, 1, '1', '冯诺依曼结构', 'L1_TEXT', 10, '运算器 控制器 存储器'),
		(11, 1, '2', 'Cache 映射', 'L1_TEXT', 10, '直接映射 组相联')`)
	if err != nil {
		t.Fatalf("插入题目失败: %v", err)
	}
	_, err = conn.Exec(`INSERT INTO submissions (id, assignment_id, student_no, student_name, review_status) VALUES (100, 1, '2025001', '张三', 'pending_ocr')`)
	if err != nil {
		t.Fatalf("插入答卷失败: %v", err)
	}
	// 模拟初评自动写入的 question_page_index=0（不含 regraded_page 标记）
	_, err = conn.Exec(`INSERT INTO submission_question_grades (submission_id, question_id, extracted_content_json, verifier_diff_json, checklist_state_json, ai_draft_score, question_page_index) VALUES
		(100, 10, '{}', '{"ocr_region_matched":true}', '[]', 8, 0),
		(100, 11, '{}', '{"ocr_region_matched":false}', '[]', 0, 0)`)
	if err != nil {
		t.Fatalf("插入旧评分行失败: %v", err)
	}

	sub := model.Submission{ID: 100, AssignmentID: 1, StudentNo: "2025001", StudentName: "张三", ReviewStatus: model.StatusPendingOCR}
	questions := []model.AssignmentQuestion{
		{ID: 10, AssignmentID: 1, QuestionNo: "1", Title: "冯诺依曼结构", CapabilityTier: model.TierL1Text, MaxScore: 10, StandardAnswer: "运算器 控制器 存储器"},
		{ID: 11, AssignmentID: 1, QuestionNo: "2", Title: "Cache 映射", CapabilityTier: model.TierL1Text, MaxScore: 10, StandardAnswer: "直接映射 组相联"},
	}
	pages := []ocrPageResult{
		{PageIndex: 0, OK: true, FullText: "第 1 题\n运算器、控制器、存储器"},
		{PageIndex: 1, OK: true, FullText: "第 2 题\n直接映射和组相联映射"},
	}

	if err := persistSubmissionGradesMultiPage(context.Background(), conn, sub, questions, pages, nil, dir); err != nil {
		t.Fatalf("多页评分持久化失败: %v", err)
	}

	var q2Page int
	if err := conn.QueryRow(`SELECT question_page_index FROM submission_question_grades WHERE submission_id = 100 AND question_id = 11`).Scan(&q2Page); err != nil {
		t.Fatalf("查询 Q2 页码失败: %v", err)
	}
	if q2Page != 1 {
		t.Fatalf("自动分配的旧页码 0 不应锁死 Q2，追加第 2 页后期望 question_page_index=1，实际 %d", q2Page)
	}

	// 再验证显式手动绑定（verifier_diff_json 含 regraded_page）会被保留
	_, err = conn.Exec(`UPDATE submission_question_grades SET question_page_index = 0, verifier_diff_json = '{"regraded_page":0}' WHERE submission_id = 100 AND question_id = 11`)
	if err != nil {
		t.Fatalf("模拟手动页码绑定失败: %v", err)
	}
	sub.ReviewStatus = model.StatusAIDraft
	if err := persistSubmissionGradesMultiPage(context.Background(), conn, sub, questions, pages, nil, dir); err != nil {
		t.Fatalf("手动绑定重评失败: %v", err)
	}
	var q2ManualPage int
	var q2DiffRaw string
	if err := conn.QueryRow(`SELECT question_page_index, verifier_diff_json FROM submission_question_grades WHERE submission_id = 100 AND question_id = 11`).Scan(&q2ManualPage, &q2DiffRaw); err != nil {
		t.Fatalf("查询手动绑定结果失败: %v", err)
	}
	if q2ManualPage != 0 {
		t.Fatalf("显式手动绑定页码应保留为 0，实际 %d", q2ManualPage)
	}
	var diff map[string]any
	if err := json.Unmarshal([]byte(q2DiffRaw), &diff); err != nil {
		t.Fatalf("解析 diff JSON 失败: %v", err)
	}
	if _, ok := diff["regraded_page"]; !ok {
		t.Fatalf("重评写回后应保留 regraded_page 标记，实际 diff=%s", q2DiffRaw)
	}
}

func TestOCRSubmissionPages_RespectsContextCancelAfterCacheHit(t *testing.T) {
	dir := t.TempDir()
	conn, err := db.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	defer conn.Close()
	if err := db.Migrate(conn); err != nil {
		t.Fatalf("迁移测试库失败: %v", err)
	}

	img2Path := filepath.Join(dir, "p2.jpg")
	if err := os.WriteFile(img2Path, []byte("fake-jpeg"), 0o600); err != nil {
		t.Fatalf("写入测试图片失败: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cancel()
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	client := NewOCRClient(OCRConfig{
		BaseURL:        srv.URL,
		ModelName:      "test-vlm",
		TimeoutSeconds: 5,
	}, srv.Client())
	promptHash := ComputeOCRPromptHash(client.Config.SystemPrompt)
	// 第 1 页预置 OCR 缓存命中
	SaveCachedOCR(conn, 1, "test-vlm", promptHash, &LayoutParsingResponse{
		LogID: "cached-p1",
		Pages: []LayoutParsingPage{{MarkdownText: "第 1 题 答案"}},
	})

	assets := []*model.ImageAsset{
		{ID: 1, OCRPath: "p1.jpg"},
		{ID: 2, OCRPath: "p2.jpg"},
	}

	_, err = ocrSubmissionPages(ctx, conn, dir, client, assets, "2025001", true)
	if err == nil {
		t.Fatalf("上下文取消时 ocrSubmissionPages 不应吞掉错误并返回 nil")
	}
}
