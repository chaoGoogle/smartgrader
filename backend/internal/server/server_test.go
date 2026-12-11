package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"smartgrader/backend/internal/config"
	"smartgrader/backend/internal/db"
	"smartgrader/backend/internal/model"
	"smartgrader/backend/internal/service"
)

func newTestServer(t *testing.T) *Server {
	t.Helper()
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "test.db")
	storageDir := filepath.Join(tmpDir, "storage")

	cfg := &config.Config{
		DatabaseURL:                "sqlite:///" + filepath.ToSlash(dbPath),
		StorageDir:                 storageDir,
		JWTSecretKey:               "test-secret-key-0123456789abcdef0123456789abcdef",
		JWTExpireMinutes:           60,
		CORSAllowOrigins:           "http://localhost:5173",
		MaxUploadMB:                10,
		MaxImagePixels:             40_000_000,
		GradingConcurrency:         2,
		// 指向不可达端点强制回罐头转写：测试不依赖本机是否开着 LM Studio，保持确定性。
		LLMAPIBaseURL:              "http://127.0.0.1:59999/v1",
		LLMModelName:               "mmpro",
		LLMTimeoutSeconds:          10,
		AllowMockOCR:               true,
		MandatoryHumanReviewLocked: true,
	}

	conn, err := db.Open(cfg.DatabaseURL)
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	return New(cfg, conn)
}

func waitGradeDone(t *testing.T, srv *Server, assignmentID int64, tok string) service.GradeProgress {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		rec := doJSON(t, srv, http.MethodGet, fmt.Sprintf("/api/assignments/%d/grade-progress", assignmentID), tok, nil)
		if rec.Code == http.StatusOK {
			var p service.GradeProgress
			if json.Unmarshal(rec.Body.Bytes(), &p) == nil && !p.Running {
				return p
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for grade-progress on assignment %d", assignmentID)
	return service.GradeProgress{}
}

func makeTestPNG(t *testing.T, w, h int, seed byte) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{
				R: byte((x + int(seed)) % 256),
				G: byte((y + int(seed)*3) % 256),
				B: byte((x + y + int(seed)*7) % 256),
				A: 255,
			})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func doJSON(t *testing.T, srv *Server, method, path, token string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		reader = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, path, reader)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec
}

func doMultipartUpload(t *testing.T, srv *Server, path, token, filename string, fileBytes []byte, extraFields map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range extraFields {
		if err := mw.WriteField(k, v); err != nil {
			t.Fatalf("write field %s: %v", k, err)
		}
	}
	part, err := mw.CreateFormFile("file", filename)
	if err != nil {
		t.Fatalf("create form file: %v", err)
	}
	if _, err := part.Write(fileBytes); err != nil {
		t.Fatalf("write file bytes: %v", err)
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("close multipart: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, path, &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec
}

func registerUser(t *testing.T, srv *Server, username, displayName, password string) (string, TeacherProfile) {
	t.Helper()
	rec := doJSON(t, srv, http.MethodPost, "/api/auth/register", "", map[string]string{
		"username":     username,
		"display_name": displayName,
		"password":     password,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("register %s failed (%d): %s", username, rec.Code, rec.Body.String())
	}
	var resp struct {
		User        TeacherProfile `json:"user"`
		AccessToken string         `json:"access_token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode register resp: %v", err)
	}
	return resp.AccessToken, resp.User
}

func TestAuthAndGuestFlow(t *testing.T) {
	srv := newTestServer(t)

	// Health check
	rec := doJSON(t, srv, http.MethodGet, "/api/health", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("health status = %d", rec.Code)
	}
	var health map[string]string
	_ = json.Unmarshal(rec.Body.Bytes(), &health)
	if health["status"] != "ok" || health["engine"] != "go" {
		t.Fatalf("unexpected health: %+v", health)
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("missing nosniff header")
	}

	// Unauthenticated /me -> 401
	rec = doJSON(t, srv, http.MethodGet, "/api/auth/me", "", nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauth /me, got %d", rec.Code)
	}

	// Register first user -> admin
	adminTok, adminUser := registerUser(t, srv, "admin_one", "管理员甲", "password123")
	if adminUser.Role != "admin" {
		t.Fatalf("first registered user role = %q, want admin", adminUser.Role)
	}

	// Duplicate username -> 409
	rec = doJSON(t, srv, http.MethodPost, "/api/auth/register", "", map[string]string{
		"username":     "admin_one",
		"display_name": "重复",
		"password":     "password123",
	})
	if rec.Code != http.StatusConflict {
		t.Fatalf("duplicate register = %d, want 409", rec.Code)
	}

	// Register second user -> teacher
	_, teacherUser := registerUser(t, srv, "teacher_two", "教师乙", "password123")
	if teacherUser.Role != "teacher" {
		t.Fatalf("second registered user role = %q, want teacher", teacherUser.Role)
	}

	// Login with valid & invalid password
	rec = doJSON(t, srv, http.MethodPost, "/api/auth/login", "", map[string]string{
		"username": "admin_one",
		"password": "wrong-password",
	})
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong password = %d, want 401", rec.Code)
	}

	rec = doJSON(t, srv, http.MethodPost, "/api/auth/login", "", map[string]string{
		"username": "admin_one",
		"password": "password123",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("valid login = %d, want 200", rec.Code)
	}
	if len(rec.Result().Cookies()) == 0 {
		t.Fatalf("expected session cookie on login")
	}

	// /api/auth/me returns TeacherProfile directly
	rec = doJSON(t, srv, http.MethodGet, "/api/auth/me", adminTok, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("/me status = %d", rec.Code)
	}
	var me TeacherProfile
	if err := json.Unmarshal(rec.Body.Bytes(), &me); err != nil {
		t.Fatalf("decode /me: %v", err)
	}
	if me.ID != adminUser.ID || me.Username != "admin_one" || me.Role != "admin" {
		t.Fatalf("unexpected /me: %+v", me)
	}

	// Guest idempotency
	g1 := doJSON(t, srv, http.MethodPost, "/api/auth/guest", "", nil)
	g2 := doJSON(t, srv, http.MethodPost, "/api/auth/guest", "", nil)
	if g1.Code != http.StatusOK || g2.Code != http.StatusOK {
		t.Fatalf("guest status: %d / %d", g1.Code, g2.Code)
	}
	var gr1, gr2 struct {
		User TeacherProfile `json:"user"`
	}
	_ = json.Unmarshal(g1.Body.Bytes(), &gr1)
	_ = json.Unmarshal(g2.Body.Bytes(), &gr2)
	if gr1.User.ID != gr2.User.ID || gr1.User.Username != "teacher" || gr1.User.DisplayName != "默认教师" {
		t.Fatalf("guest not idempotent: %+v vs %+v", gr1.User, gr2.User)
	}
}

func TestSettingsAdminAndSecretPreservation(t *testing.T) {
	srv := newTestServer(t)
	adminTok, _ := registerUser(t, srv, "cfg_admin", "配置管理员", "password123")
	teacherTok, _ := registerUser(t, srv, "cfg_teacher", "普通教师", "password123")

	// Teacher can GET settings but cannot PUT or test
	rec := doJSON(t, srv, http.MethodGet, "/api/settings", teacherTok, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("teacher GET settings = %d", rec.Code)
	}
	rec = doJSON(t, srv, http.MethodPut, "/api/settings", teacherTok, map[string]any{
		"llm_api_base_url": "http://127.0.0.1:9000",
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("teacher PUT settings = %d, want 403", rec.Code)
	}
	rec = doJSON(t, srv, http.MethodPost, "/api/settings/test-ocr", teacherTok, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("teacher test-ocr = %d, want 403", rec.Code)
	}

	// Admin updates URL with leading/trailing spaces + real secrets
	rec = doJSON(t, srv, http.MethodPut, "/api/settings", adminTok, map[string]any{
		"llm_api_base_url":      "  http://127.0.0.1:1234/v1  ",
		"llm_api_key":           "sk-live-secret-1234",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("admin PUT settings = %d: %s", rec.Code, rec.Body.String())
	}
	var masked model.RuntimeSettings
	_ = json.Unmarshal(rec.Body.Bytes(), &masked)
	if masked.LLMAPIBaseURL != "http://127.0.0.1:1234/v1" {
		t.Fatalf("URL not normalized: %q", masked.LLMAPIBaseURL)
	}
	if masked.LLMAPIKey != "sk-l****1234" {
		t.Fatalf("LLM key not masked properly: %q", masked.LLMAPIKey)
	}
	if !masked.MandatoryHumanReviewLocked || len(masked.VerifierPlugins) != 4 {
		t.Fatalf("expected locked human review & 4 plugins, got %+v", masked)
	}

	// Admin saves again with masked placeholders -> real secrets must be preserved
	rec = doJSON(t, srv, http.MethodPut, "/api/settings", adminTok, map[string]any{
		"llm_api_key": "sk-l****1234",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("admin second PUT settings = %d", rec.Code)
	}
	unmasked := srv.loadRuntimeSettings(true)
	if unmasked.LLMAPIKey != "sk-live-secret-1234" {
		t.Fatalf("secrets were clobbered: llm=%q", unmasked.LLMAPIKey)
	}

	// SSRF metadata URL rejected
	rec = doJSON(t, srv, http.MethodPut, "/api/settings", adminTok, map[string]any{
		"llm_api_base_url": "http://169.254.169.254/latest/meta-data",
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("SSRF URL should be 400, got %d", rec.Code)
	}

	// Test OCR & LLM connectivity in mock mode
	rec = doJSON(t, srv, http.MethodPost, "/api/settings/test-ocr", adminTok, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("test-ocr = %d: %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, srv, http.MethodPost, "/api/settings/test-llm", adminTok, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("test-llm = %d: %s", rec.Code, rec.Body.String())
	}
}

// createDemoAssignment 通过公开 API 创建 4 题（L1/L1-Diagram/L2/L3）示例任务。
func TestSettingsOcrPromptRoundtrip(t *testing.T) {
	srv := newTestServer(t)
	tok, _ := registerUser(t, srv, "prompt_admin", "提示词管理员", "password123")

	rec := doJSON(t, srv, http.MethodPut, "/api/settings", tok, map[string]any{
		"ocr_prompt": "  自定义转写提示词  ",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT settings = %d: %s", rec.Code, rec.Body.String())
	}
	var masked model.RuntimeSettings
	_ = json.Unmarshal(rec.Body.Bytes(), &masked)
	if masked.OcrPrompt != "自定义转写提示词" {
		t.Fatalf("ocr_prompt not persisted trimmed: %q", masked.OcrPrompt)
	}

	rec = doJSON(t, srv, http.MethodGet, "/api/settings", tok, nil)
	var got model.RuntimeSettings
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	if got.OcrPrompt != "自定义转写提示词" {
		t.Fatalf("GET settings ocr_prompt = %q", got.OcrPrompt)
	}
}

func TestRegradeAllEndpoint(t *testing.T) {
	srv := newTestServer(t)
	tok, _ := registerUser(t, srv, "regrade_admin", "复测管理员", "password123")
	asg := createDemoAssignment(t, srv, tok)

	// 上传一份提交并初评
	up := doMultipartUpload(t, srv, "/api/images/upload", tok, "page.png", makeTestPNG(t, 40, 30, 7), nil)
	var upRes struct {
		AssetID int64 `json:"asset_id"`
	}
	if err := json.Unmarshal(up.Body.Bytes(), &upRes); err != nil || upRes.AssetID == 0 {
		t.Fatalf("upload failed: %s", up.Body.String())
	}
	subRes := doJSON(t, srv, http.MethodPost, fmt.Sprintf("/api/assignments/%d/submissions", asg.ID), tok, map[string]any{
		"student_no": "202601", "student_name": "张小明", "page_image_ids": []int64{upRes.AssetID},
	})
	if subRes.Code != http.StatusOK {
		t.Fatalf("upsert submission = %d: %s", subRes.Code, subRes.Body.String())
	}
	gradeRec := doJSON(t, srv, http.MethodPost, fmt.Sprintf("/api/assignments/%d/grade", asg.ID), tok, nil)
	if gradeRec.Code != http.StatusAccepted {
		t.Fatalf("grade = %d: %s", gradeRec.Code, gradeRec.Body.String())
	}
	waitGradeDone(t, srv, asg.ID, tok)

	// 改题目要求（标准答案）后一键复测
	qList := doJSON(t, srv, http.MethodGet, fmt.Sprintf("/api/assignments/%d", asg.ID), tok, nil)
	var det struct {
		Questions []struct {
			ID int64 `json:"id"`
		} `json:"questions"`
	}
	_ = json.Unmarshal(qList.Body.Bytes(), &det)
	if len(det.Questions) == 0 {
		t.Fatalf("no questions seeded")
	}
	qid := det.Questions[0].ID
	// 取题目当前字段后 PATCH 加标准答案
	getQ := doJSON(t, srv, http.MethodGet, fmt.Sprintf("/api/assignments/%d", asg.ID), tok, nil)
	_ = getQ
	patch := doJSON(t, srv, http.MethodPut, fmt.Sprintf("/api/questions/%d", qid), tok, map[string]any{
		"order_index": 1, "question_no": "第1题", "title": "简答", "capability_tier": "L1_TEXT",
		"max_score": 20, "reference_image_id": nil, "diagram_as_scoring_point": true,
		"verifier_plugin": nil, "verifier_params_json": map[string]any{}, "checklist_items_json": []any{},
		"custom_prompt": "", "standard_answer": "CISC 变长、微程序；RISC 定长、硬布线",
	})
	if patch.Code != http.StatusOK {
		t.Fatalf("patch question = %d: %s", patch.Code, patch.Body.String())
	}

	rec := doJSON(t, srv, http.MethodPost, fmt.Sprintf("/api/assignments/%d/regrade", asg.ID), tok, nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("regrade = %d: %s", rec.Code, rec.Body.String())
	}
	p := waitGradeDone(t, srv, asg.ID, tok)
	if p.Succeeded < 1 {
		t.Fatalf("unexpected regrade progress: %+v", p)
	}
}

// TestRegradeSubmissionEndpoint 验证单份一键 AI 复测路由：按最新题目要求重判该份并返回得分点明细。
func TestRegradeSubmissionEndpoint(t *testing.T) {
	srv := newTestServer(t)
	tok, _ := registerUser(t, srv, "sub_regrade_admin", "单份复测管理员", "password123")
	asg := createDemoAssignment(t, srv, tok)

	up := doMultipartUpload(t, srv, "/api/images/upload", tok, "page.png", makeTestPNG(t, 40, 30, 7), nil)
	var upRes struct {
		AssetID int64 `json:"asset_id"`
	}
	if err := json.Unmarshal(up.Body.Bytes(), &upRes); err != nil || upRes.AssetID == 0 {
		t.Fatalf("upload failed: %s", up.Body.String())
	}
	subRec := doJSON(t, srv, http.MethodPost, fmt.Sprintf("/api/assignments/%d/submissions", asg.ID), tok, map[string]any{
		"student_no": "202602", "student_name": "李小红", "page_image_ids": []int64{upRes.AssetID},
	})
	if subRec.Code != http.StatusOK {
		t.Fatalf("upsert submission = %d: %s", subRec.Code, subRec.Body.String())
	}
	var sub struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(subRec.Body.Bytes(), &sub); err != nil || sub.ID == 0 {
		t.Fatalf("decode submission: %s", subRec.Body.String())
	}

	gradeRec := doJSON(t, srv, http.MethodPost, fmt.Sprintf("/api/assignments/%d/grade", asg.ID), tok, nil)
	if gradeRec.Code != http.StatusAccepted {
		t.Fatalf("grade = %d: %s", gradeRec.Code, gradeRec.Body.String())
	}
	waitGradeDone(t, srv, asg.ID, tok)

	rec := doJSON(t, srv, http.MethodPost, fmt.Sprintf("/api/submissions/%d/regrade", sub.ID), tok, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("regrade submission = %d: %s", rec.Code, rec.Body.String())
	}
	var detail struct {
		ID             int64 `json:"id"`
		QuestionGrades []struct {
			QuestionNo     string         `json:"question_no"`
			VerifierDiff   map[string]any `json:"verifier_diff_json"`
		} `json:"question_grades"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatalf("decode regrade response: %s", rec.Body.String())
	}
	if detail.ID != sub.ID || len(detail.QuestionGrades) == 0 {
		t.Fatalf("unexpected regrade detail: %+v", detail)
	}
	// L1 简答在 mock 转写下应命中多个维度，得分点明细必须存在
	found := false
	for _, g := range detail.QuestionGrades {
		if pts, ok := g.VerifierDiff["score_points"]; ok && len(pts.([]any)) > 0 {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected score_points in regraded question grades")
	}
}

// TestImportRosterEndpoint 验证 Excel/CSV 名单解析路由：上传文件返回去重名单草案（不落库）。
func TestImportRosterEndpoint(t *testing.T) {
	srv := newTestServer(t)
	tok, _ := registerUser(t, srv, "roster_admin", "名单管理员", "password123")
	asg := createDemoAssignment(t, srv, tok)

	rec := doMultipartUpload(
		t, srv, fmt.Sprintf("/api/assignments/%d/import-roster", asg.ID), tok,
		"roster.csv", []byte("学号,姓名\n202601,张小明\n202602,王雨桐\n202601,重复\n"), nil,
	)
	if rec.Code != http.StatusOK {
		t.Fatalf("import-roster = %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		RosterJSON []struct {
			StudentNo   string `json:"student_no"`
			StudentName string `json:"student_name"`
		} `json:"roster_json"`
		Count int `json:"count"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode import-roster: %s", rec.Body.String())
	}
	if resp.Count != 2 || resp.RosterJSON[0].StudentNo != "202601" || resp.RosterJSON[1].StudentName != "王雨桐" {
		t.Fatalf("unexpected roster response: %+v", resp)
	}

	// 草案不落库：任务名单仍为空
	getRec := doJSON(t, srv, http.MethodGet, fmt.Sprintf("/api/assignments/%d", asg.ID), tok, nil)
	var det struct {
		RosterCount int `json:"roster_count"`
	}
	if err := json.Unmarshal(getRec.Body.Bytes(), &det); err != nil {
		t.Fatalf("decode assignment: %s", getRec.Body.String())
	}
	if det.RosterCount != 0 {
		t.Fatalf("expected roster untouched by parse-only endpoint, got %d", det.RosterCount)
	}
}

// TestAnalyzeRubricEndpoint 验证一键 AI 分析采分点路由：返回清单草案（不可达端点降级预置）；
// 标题/标准答案/参考图全空时 400。
func TestAnalyzeRubricEndpoint(t *testing.T) {
	srv := newTestServer(t)
	tok, _ := registerUser(t, srv, "analyze_admin", "分析管理员", "password123")
	asg := createDemoAssignment(t, srv, tok)
	_ = asg

	rec := doJSON(t, srv, http.MethodPost, "/api/questions/analyze-rubric", tok, map[string]any{
		"question_no": "第1题", "title": "CISC 与 RISC 对比", "capability_tier": "L1_TEXT",
		"max_score": 20, "custom_prompt": "", "standard_answer": "CISC 变长、微程序；RISC 定长、硬布线",
		"reference_image_id": nil, "checklist_items_json": []any{},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("analyze-rubric = %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		ChecklistItems []struct {
			ID     string  `json:"id"`
			Label  string  `json:"label"`
			Points float64 `json:"points"`
			Mode   string  `json:"mode"`
		} `json:"checklist_items"`
		Note     string `json:"note"`
		Degraded bool   `json:"degraded"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode analyze-rubric: %s", rec.Body.String())
	}
	// 测试服务器端点不可达 → 降级 L1 预置 4 项清单
	if !resp.Degraded || len(resp.ChecklistItems) != 4 {
		t.Fatalf("expected degraded 4-item preset, got %+v", resp)
	}
	if resp.Note == "" {
		t.Fatalf("expected fallback note")
	}

	// 标题/标准答案/参考图全空 → 400
	bad := doJSON(t, srv, http.MethodPost, "/api/questions/analyze-rubric", tok, map[string]any{
		"question_no": "第1题", "title": "  ", "capability_tier": "L1_TEXT",
		"max_score": 20, "custom_prompt": "", "standard_answer": "",
		"reference_image_id": nil, "checklist_items_json": []any{},
	})
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on empty content, got %d: %s", bad.Code, bad.Body.String())
	}
}

func createDemoAssignment(t *testing.T, srv *Server, tok string) AssignmentSummary {
	t.Helper()
	rec := doJSON(t, srv, http.MethodPost, "/api/assignments", tok, map[string]any{
		"title":       "计组期中手写大题（第 2–5 章）",
		"course_name": "计算机组成原理 (408)",
		"total_score": 100,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("create demo assignment = %d: %s", rec.Code, rec.Body.String())
	}
	var created AssignmentSummary
	_ = json.Unmarshal(rec.Body.Bytes(), &created)

	presets := []struct {
		orderIndex int
		questionNo string
		tier       string
		maxScore   float64
	}{
		{1, "第 1 题（简答）", model.TierL1Text, 20},
		{2, "第 2 题（Cache）", model.TierL1DiagramCalc, 25},
		{3, "第 3 题（原码乘）", model.TierL2BinaryVertical, 30},
		{4, "第 4 题（图 3.13）", model.TierL3CircuitDrawing, 25},
	}
	for _, p := range presets {
		draft := service.ReverseEngineerRubricFromTier(p.tier)
		payload := map[string]any{
			"order_index":              p.orderIndex,
			"question_no":              p.questionNo,
			"title":                    draft["suggested_title"],
			"capability_tier":          p.tier,
			"max_score":                p.maxScore,
			"diagram_as_scoring_point": draft["diagram_as_scoring_point"],
			"verifier_params_json":     draft["verifier_params"],
			"checklist_items_json":     draft["checklist_items"],
			"custom_prompt":            "",
		"standard_answer":          "CISC 变长、微程序控制器；RISC 定长、硬布线控制器",
		}
		if plugin, ok := draft["verifier_plugin"].(string); ok && plugin != "" {
			payload["verifier_plugin"] = plugin
		}
		qRec := doJSON(t, srv, http.MethodPost,
			fmt.Sprintf("/api/assignments/%d/questions", created.ID), tok, payload)
		if qRec.Code != http.StatusOK {
			t.Fatalf("create demo question %s = %d: %s", p.questionNo, qRec.Code, qRec.Body.String())
		}
	}

	listRec := doJSON(t, srv, http.MethodGet, "/api/assignments", tok, nil)
	var list []AssignmentSummary
	_ = json.Unmarshal(listRec.Body.Bytes(), &list)
	for _, a := range list {
		if a.ID == created.ID {
			return a
		}
	}
	t.Fatalf("created demo assignment %d not found in list", created.ID)
	return AssignmentSummary{}
}

func TestFullGradingWorkflowAndReviewGate(t *testing.T) {
	srv := newTestServer(t)
	tokA, _ := registerUser(t, srv, "teacher_a", "老师A", "password123")
	tokB, _ := registerUser(t, srv, "teacher_b", "老师B", "password123")

	// 1. 通过公开 API 创建 4 题任务（原 seed-408-demo 端点已移除）
	seeded := createDemoAssignment(t, srv, tokA)
	if seeded.QuestionCount != 4 || seeded.SubmittedCount != 0 {
		t.Fatalf("unexpected seeded summary: %+v", seeded)
	}

	// 2. Upload image & verify SHA-256 deduplication + ETag/304 + IDOR guard
	imgBytes := makeTestPNG(t, 240, 320, 7)
	u1 := doMultipartUpload(t, srv, "/api/images/upload", tokA, "page1.png", imgBytes, nil)
	if u1.Code != http.StatusOK {
		t.Fatalf("upload 1 = %d: %s", u1.Code, u1.Body.String())
	}
	var up1 map[string]any
	_ = json.Unmarshal(u1.Body.Bytes(), &up1)
	if up1["deduplicated"] != false {
		t.Fatalf("first upload should not be deduplicated")
	}
	assetID := int64(up1["asset_id"].(float64))

	u2 := doMultipartUpload(t, srv, "/api/images/upload", tokA, "page1_dup.png", imgBytes, nil)
	if u2.Code != http.StatusOK {
		t.Fatalf("upload 2 = %d", u2.Code)
	}
	var up2 map[string]any
	_ = json.Unmarshal(u2.Body.Bytes(), &up2)
	if up2["deduplicated"] != true || int64(up2["asset_id"].(float64)) != assetID {
		t.Fatalf("second upload should deduplicate to asset %d, got %+v", assetID, up2)
	}

	// Image serving with ETag + 304 + cross-tenant 403
	imgRec := doJSON(t, srv, http.MethodGet, fmt.Sprintf("/api/images/%d/preview", assetID), tokA, nil)
	if imgRec.Code != http.StatusOK || imgRec.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatalf("serve image = %d ct=%s", imgRec.Code, imgRec.Header().Get("Content-Type"))
	}
	etag := imgRec.Header().Get("ETag")
	if etag == "" {
		t.Fatalf("expected ETag header")
	}
	req304 := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/images/%d/preview", assetID), nil)
	req304.Header.Set("Authorization", "Bearer "+tokA)
	req304.Header.Set("If-None-Match", etag)
	rec304 := httptest.NewRecorder()
	srv.ServeHTTP(rec304, req304)
	if rec304.Code != http.StatusNotModified {
		t.Fatalf("expected 304, got %d", rec304.Code)
	}

	// Teacher B cannot access Teacher A's image (IDOR guard)
	imgForbidden := doJSON(t, srv, http.MethodGet, fmt.Sprintf("/api/images/%d/preview", assetID), tokB, nil)
	if imgForbidden.Code != http.StatusForbidden {
		t.Fatalf("cross-tenant image = %d, want 403", imgForbidden.Code)
	}

	// 3. Reverse rubric endpoint
	revRec := doMultipartUpload(t, srv, "/api/questions/reverse-rubric", tokA, "ref.png", makeTestPNG(t, 120, 100, 19), map[string]string{
		"capability_tier": model.TierL3CircuitDrawing,
	})
	if revRec.Code != http.StatusOK {
		t.Fatalf("reverse-rubric = %d: %s", revRec.Code, revRec.Body.String())
	}
	var revResp map[string]any
	_ = json.Unmarshal(revRec.Body.Bytes(), &revResp)
	if revResp["reference_image_id"] == nil || revResp["draft"] == nil {
		t.Fatalf("unexpected reverse-rubric resp: %+v", revResp)
	}

	// 4. Create 2 student submissions (one with uploaded image, one without)
	s1Rec := doJSON(t, srv, http.MethodPost, fmt.Sprintf("/api/assignments/%d/submissions", seeded.ID), tokA, map[string]any{
		"student_no":     "202601",
		"student_name":   "张小明",
		"page_image_ids": []int64{assetID},
	})
	if s1Rec.Code != http.StatusOK {
		t.Fatalf("create sub 1 = %d: %s", s1Rec.Code, s1Rec.Body.String())
	}
	var sub1 SubmissionDetail
	_ = json.Unmarshal(s1Rec.Body.Bytes(), &sub1)

	s2Rec := doJSON(t, srv, http.MethodPost, fmt.Sprintf("/api/assignments/%d/submissions", seeded.ID), tokA, map[string]any{
		"student_no":   "202629",
		"student_name": "王雨桐",
	})
	if s2Rec.Code != http.StatusOK {
		t.Fatalf("create sub 2 = %d: %s", s2Rec.Code, s2Rec.Body.String())
	}

	// Confirming pending_ocr submission must be rejected (400)
	badConfirm := doJSON(t, srv, http.MethodPost, fmt.Sprintf("/api/submissions/%d/confirm", sub1.ID), tokA, map[string]any{
		"question_scores": []any{},
		"teacher_comment": "premature",
	})
	if badConfirm.Code != http.StatusBadRequest {
		t.Fatalf("confirm pending_ocr = %d, want 400", badConfirm.Code)
	}

	// 5. Trigger grading (async 202 + poll progress)
	gradeRec := doJSON(t, srv, http.MethodPost, fmt.Sprintf("/api/assignments/%d/grade", seeded.ID), tokA, nil)
	if gradeRec.Code != http.StatusAccepted {
		t.Fatalf("grade = %d: %s", gradeRec.Code, gradeRec.Body.String())
	}
	gp := waitGradeDone(t, srv, seeded.ID, tokA)
	if gp.Succeeded != 2 {
		t.Fatalf("expected 2 graded submissions, got progress: %+v", gp)
	}

	// 6. Review queue + cropped diagram
	qRec := doJSON(t, srv, http.MethodGet, fmt.Sprintf("/api/assignments/%d/review-queue", seeded.ID), tokA, nil)
	if qRec.Code != http.StatusOK {
		t.Fatalf("review-queue = %d", qRec.Code)
	}
	var queueResp struct {
		Summary AssignmentSummary  `json:"summary"`
		Items   []SubmissionDetail `json:"items"`
	}
	_ = json.Unmarshal(qRec.Body.Bytes(), &queueResp)
	if len(queueResp.Items) != 2 {
		t.Fatalf("queue items = %d, want 2", len(queueResp.Items))
	}

	// Find cropped diagram URL for sub1's L3 question
	var cropURL string
	for _, it := range queueResp.Items {
		if it.ID == sub1.ID {
			for _, g := range it.QuestionGrades {
				if g.CroppedDiagramURL != nil {
					cropURL = *g.CroppedDiagramURL
				}
			}
		}
	}
	if cropURL == "" {
		t.Fatalf("expected cropped_diagram_url on sub1 L3 grade")
	}
	cropRec := doJSON(t, srv, http.MethodGet, cropURL, tokA, nil)
	if cropRec.Code != http.StatusOK || cropRec.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatalf("cropped diagram = %d ct=%s", cropRec.Code, cropRec.Header().Get("Content-Type"))
	}
	// Cross-tenant cropped diagram -> 403
	if doJSON(t, srv, http.MethodGet, cropURL, tokB, nil).Code != http.StatusForbidden {
		t.Fatalf("cross-tenant cropped diagram should be 403")
	}

	// 7. Export draft (200) vs official (409 locked)
	draftExp := doJSON(t, srv, http.MethodGet, fmt.Sprintf("/api/assignments/%d/export?official=false", seeded.ID), tokA, nil)
	if draftExp.Code != http.StatusOK || len(draftExp.Body.Bytes()) < 100 {
		t.Fatalf("draft export failed: %d len=%d", draftExp.Code, len(draftExp.Body.Bytes()))
	}
	offLocked := doJSON(t, srv, http.MethodGet, fmt.Sprintf("/api/assignments/%d/export?official=true", seeded.ID), tokA, nil)
	if offLocked.Code != http.StatusConflict {
		t.Fatalf("official export before confirm = %d, want 409", offLocked.Code)
	}

	// 8. Out-of-range confirm score rejected (400), then valid confirm for both submissions
	firstItem := queueResp.Items[0]
	badScoreRec := doJSON(t, srv, http.MethodPost, fmt.Sprintf("/api/submissions/%d/confirm", firstItem.ID), tokA, map[string]any{
		"question_scores": []map[string]any{
			{"question_id": firstItem.QuestionGrades[0].QuestionID, "final_score": 999.0},
		},
		"teacher_comment": "too high",
	})
	if badScoreRec.Code != http.StatusBadRequest {
		t.Fatalf("out-of-range score = %d, want 400", badScoreRec.Code)
	}

	for _, item := range queueResp.Items {
		scores := make([]map[string]any, 0, len(item.QuestionGrades))
		for _, g := range item.QuestionGrades {
			scores = append(scores, map[string]any{
				"question_id": g.QuestionID,
				"final_score": g.MaxScore - 2.0,
			})
		}
		cRec := doJSON(t, srv, http.MethodPost, fmt.Sprintf("/api/submissions/%d/confirm", item.ID), tokA, map[string]any{
			"question_scores": scores,
			"teacher_comment": "已人工核验",
		})
		if cRec.Code != http.StatusOK {
			t.Fatalf("confirm sub %d = %d: %s", item.ID, cRec.Code, cRec.Body.String())
		}
	}

	// 9. Analytics + Official Export now succeeds (200)
	anaRec := doJSON(t, srv, http.MethodGet, fmt.Sprintf("/api/assignments/%d/analytics", seeded.ID), tokA, nil)
	if anaRec.Code != http.StatusOK {
		t.Fatalf("analytics = %d: %s", anaRec.Code, anaRec.Body.String())
	}
	var ana AnalyticsResponse
	_ = json.Unmarshal(anaRec.Body.Bytes(), &ana)
	if !ana.Summary.CanPublishOfficial || ana.ConfirmedAvgScore <= 0 || len(ana.QuestionStats) != 4 || len(ana.StudentRows) != 2 {
		t.Fatalf("unexpected analytics: %+v", ana)
	}

	offOK := doJSON(t, srv, http.MethodGet, fmt.Sprintf("/api/assignments/%d/export?official=true", seeded.ID), tokA, nil)
	if offOK.Code != http.StatusOK || len(offOK.Body.Bytes()) < 100 {
		t.Fatalf("official export after confirm = %d len=%d", offOK.Code, len(offOK.Body.Bytes()))
	}
}

func TestCRUDDeleteQuestionRecalculationAndTenantIsolation(t *testing.T) {
	srv := newTestServer(t)
	tokA, _ := registerUser(t, srv, "crud_a", "教师A", "password123")
	tokB, _ := registerUser(t, srv, "crud_b", "教师B", "password123")

	// Create assignment
	cRec := doJSON(t, srv, http.MethodPost, "/api/assignments", tokA, map[string]any{
		"title":       "期中测试",
		"course_name": "计组",
		"total_score": 50.0,
		"roster_json": []map[string]string{
			{"student_no": "202601", "student_name": "张小明"},
			{"student_no": "202602", "student_name": "李华"},
		},
	})
	if cRec.Code != http.StatusOK {
		t.Fatalf("create assignment = %d: %s", cRec.Code, cRec.Body.String())
	}
	var asg AssignmentSummary
	_ = json.Unmarshal(cRec.Body.Bytes(), &asg)

	// Patch assignment
	pRec := doJSON(t, srv, http.MethodPatch, fmt.Sprintf("/api/assignments/%d", asg.ID), tokA, map[string]any{
		"title": "期中测试（修订版）",
	})
	if pRec.Code != http.StatusOK {
		t.Fatalf("patch assignment = %d", pRec.Code)
	}

	// Cross-tenant GET & PATCH -> 403
	if doJSON(t, srv, http.MethodGet, fmt.Sprintf("/api/assignments/%d", asg.ID), tokB, nil).Code != http.StatusForbidden {
		t.Fatalf("cross-tenant GET assignment should be 403")
	}
	if doJSON(t, srv, http.MethodPatch, fmt.Sprintf("/api/assignments/%d", asg.ID), tokB, map[string]any{"title": "hack"}).Code != http.StatusForbidden {
		t.Fatalf("cross-tenant PATCH assignment should be 403")
	}

	// Add 2 questions
	q1Rec := doJSON(t, srv, http.MethodPost, fmt.Sprintf("/api/assignments/%d/questions", asg.ID), tokA, map[string]any{
		"order_index":     1,
		"question_no":     "Q1",
		"title":           "CISC vs RISC",
		"capability_tier": model.TierL1Text,
		"max_score":       20.0,
	})
	if q1Rec.Code != http.StatusOK {
		t.Fatalf("create Q1 = %d: %s", q1Rec.Code, q1Rec.Body.String())
	}
	var q1 QuestionItem
	_ = json.Unmarshal(q1Rec.Body.Bytes(), &q1)

	q2Rec := doJSON(t, srv, http.MethodPost, fmt.Sprintf("/api/assignments/%d/questions", asg.ID), tokA, map[string]any{
		"order_index":     2,
		"question_no":     "Q2",
		"title":           "Cache 映射",
		"capability_tier": model.TierL1DiagramCalc,
		"max_score":       30.0,
	})
	if q2Rec.Code != http.StatusOK {
		t.Fatalf("create Q2 = %d: %s", q2Rec.Code, q2Rec.Body.String())
	}
	var q2 QuestionItem
	_ = json.Unmarshal(q2Rec.Body.Bytes(), &q2)

	// Create submission, grade, and confirm
	sRec := doJSON(t, srv, http.MethodPost, fmt.Sprintf("/api/assignments/%d/submissions", asg.ID), tokA, map[string]any{
		"student_no":   "202601",
		"student_name": "张小明",
	})
	if sRec.Code != http.StatusOK {
		t.Fatalf("create sub = %d", sRec.Code)
	}
	var sub SubmissionDetail
	_ = json.Unmarshal(sRec.Body.Bytes(), &sub)

	if doJSON(t, srv, http.MethodPost, fmt.Sprintf("/api/assignments/%d/grade", asg.ID), tokA, nil).Code != http.StatusAccepted {
		t.Fatalf("grade failed")
	}
	waitGradeDone(t, srv, asg.ID, tokA)
	confirmRec := doJSON(t, srv, http.MethodPost, fmt.Sprintf("/api/submissions/%d/confirm", sub.ID), tokA, map[string]any{
		"question_scores": []map[string]any{
			{"question_id": q1.ID, "final_score": 15.0},
			{"question_id": q2.ID, "final_score": 25.0},
		},
		"teacher_comment": "不错",
	})
	if confirmRec.Code != http.StatusOK {
		t.Fatalf("confirm = %d: %s", confirmRec.Code, confirmRec.Body.String())
	}

	// Delete Q2 -> submission final_total MUST recalculate from 40.0 to 15.0!
	delQRec := doJSON(t, srv, http.MethodDelete, fmt.Sprintf("/api/questions/%d", q2.ID), tokA, nil)
	if delQRec.Code != http.StatusOK {
		t.Fatalf("delete Q2 = %d: %s", delQRec.Code, delQRec.Body.String())
	}

	queueRec := doJSON(t, srv, http.MethodGet, fmt.Sprintf("/api/assignments/%d/review-queue", asg.ID), tokA, nil)
	var qr struct {
		Items []SubmissionDetail `json:"items"`
	}
	_ = json.Unmarshal(queueRec.Body.Bytes(), &qr)
	if len(qr.Items) != 1 || qr.Items[0].FinalTotal == nil {
		t.Fatalf("unexpected queue after delete question: %+v", qr.Items)
	}
	if math.Abs(*qr.Items[0].FinalTotal-15.0) > 1e-6 {
		t.Fatalf("final_total not recalculated after deleting Q2: got %.2f, want 15.0", *qr.Items[0].FinalTotal)
	}
	if len(qr.Items[0].QuestionGrades) != 1 {
		t.Fatalf("expected 1 remaining question grade, got %d", len(qr.Items[0].QuestionGrades))
	}
	if math.Abs(qr.Items[0].AIDraftTotal-qr.Items[0].QuestionGrades[0].AIDraftScore) > 1e-6 {
		t.Fatalf("ai_draft_total not recalculated: got %.2f, want %.2f", qr.Items[0].AIDraftTotal, qr.Items[0].QuestionGrades[0].AIDraftScore)
	}

	// Cross-tenant delete submission -> 403; owner delete submission -> 200
	if doJSON(t, srv, http.MethodDelete, fmt.Sprintf("/api/submissions/%d", sub.ID), tokB, nil).Code != http.StatusForbidden {
		t.Fatalf("cross-tenant delete submission should be 403")
	}
	if doJSON(t, srv, http.MethodDelete, fmt.Sprintf("/api/submissions/%d", sub.ID), tokA, nil).Code != http.StatusOK {
		t.Fatalf("owner delete submission failed")
	}

	// Delete assignment
	if doJSON(t, srv, http.MethodDelete, fmt.Sprintf("/api/assignments/%d", asg.ID), tokB, nil).Code != http.StatusForbidden {
		t.Fatalf("cross-tenant delete assignment should be 403")
	}
	if doJSON(t, srv, http.MethodDelete, fmt.Sprintf("/api/assignments/%d", asg.ID), tokA, nil).Code != http.StatusOK {
		t.Fatalf("owner delete assignment failed")
	}
	if doJSON(t, srv, http.MethodGet, fmt.Sprintf("/api/assignments/%d", asg.ID), tokA, nil).Code != http.StatusNotFound {
		t.Fatalf("deleted assignment should return 404")
	}
}

func TestRegradeGradePageAndConcurrencyGuards(t *testing.T) {
	var capturedOCRSystem string
	mockVision := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var body struct {
			Messages []struct {
				Role    string `json:"role"`
				Content any    `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if len(body.Messages) >= 2 {
			if _, isStr := body.Messages[1].Content.(string); !isStr {
				if sys, ok := body.Messages[0].Content.(string); ok {
					if strings.Contains(sys, "手绘电路图多模态视觉预检") {
						w.Header().Set("Content-Type", "application/json")
						_ = json.NewEncoder(w).Encode(map[string]any{
							"id": "vlm-l3-1",
							"choices": []map[string]any{{"message": map[string]any{
								"content": `{"items": [{"id": "c1", "checked": true, "reason": "VLM 识别出 8 片芯片"}]}`,
							}}},
						})
						return
					}
					capturedOCRSystem = sys
				}
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"id": "ocr-regrade-1",
					"choices": []map[string]any{{"message": map[string]any{
						"content": "第 1 题\nCISC 变长微程序；RISC 定长硬布线\n第 4 题\n8 片 16K×4 芯片与 2/4 译码器",
					}}},
				})
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "llm-regrade-1",
			"choices": []map[string]any{{"message": map[string]any{
				"content": `{"score": 18.0, "feedback": "完整", "matched_dimensions": ["指令复杂度与字长"], "missed_dimensions": [], "relevant": true}`,
			}}},
		})
	}))
	defer mockVision.Close()

	srv := newTestServer(t)
	tokA, _ := registerUser(t, srv, "rg_admin", "改判管理员", "password123")
	tokB, _ := registerUser(t, srv, "rg_other", "其他老师", "password123")

	// 设置自定义 ocr_prompt 与模拟大模型端点
	putRes := doJSON(t, srv, http.MethodPut, "/api/settings", tokA, map[string]any{
		"llm_api_base_url": mockVision.URL + "/v1",
		"llm_model_name":   "mmpro",
		"ocr_prompt":       "CUSTOM_REGRADE_OCR_PROMPT",
	})
	if putRes.Code != http.StatusOK {
		t.Fatalf("put settings = %d: %s", putRes.Code, putRes.Body.String())
	}

	asg := createDemoAssignment(t, srv, tokA)
	u1 := doMultipartUpload(t, srv, "/api/images/upload", tokA, "p1.png", makeTestPNG(t, 200, 200, 5), nil)
	u2 := doMultipartUpload(t, srv, "/api/images/upload", tokA, "p2.png", makeTestPNG(t, 200, 200, 9), nil)
	var up1, up2 struct {
		AssetID int64 `json:"asset_id"`
	}
	_ = json.Unmarshal(u1.Body.Bytes(), &up1)
	_ = json.Unmarshal(u2.Body.Bytes(), &up2)

	subRec := doJSON(t, srv, http.MethodPost, fmt.Sprintf("/api/assignments/%d/submissions", asg.ID), tokA, map[string]any{
		"student_no": "202699", "student_name": "改判测试生", "page_image_ids": []int64{up1.AssetID, up2.AssetID},
	})
	if subRec.Code != http.StatusOK {
		t.Fatalf("create sub = %d: %s", subRec.Code, subRec.Body.String())
	}
	var sub SubmissionDetail
	_ = json.Unmarshal(subRec.Body.Bytes(), &sub)

	if gRec := doJSON(t, srv, http.MethodPost, fmt.Sprintf("/api/assignments/%d/grade", asg.ID), tokA, nil); gRec.Code != http.StatusAccepted {
		t.Fatalf("grade = %d: %s", gRec.Code, gRec.Body.String())
	}
	waitGradeDone(t, srv, asg.ID, tokA)
	qRec := doJSON(t, srv, http.MethodGet, fmt.Sprintf("/api/assignments/%d/review-queue", asg.ID), tokA, nil)
	var qr struct {
		Items []SubmissionDetail `json:"items"`
	}
	_ = json.Unmarshal(qRec.Body.Bytes(), &qr)
	if len(qr.Items) != 1 || len(qr.Items[0].QuestionGrades) != 4 {
		t.Fatalf("unexpected queue: %+v", qr)
	}

	// 验证每题得分点之和 == ai_draft_score 且 ∈ [0, max_score]
	for _, g := range qr.Items[0].QuestionGrades {
		if g.AIDraftScore < 0 || g.AIDraftScore > g.MaxScore+1e-6 {
			t.Fatalf("score out of bounds for %s: %v / %v", g.QuestionNo, g.AIDraftScore, g.MaxScore)
		}
		if rawPts, ok := g.VerifierDiffJSON["score_points"].([]any); ok && len(rawPts) > 0 {
			sumEarned := 0.0
			for _, item := range rawPts {
				m := item.(map[string]any)
				sumEarned += m["earned_points"].(float64)
			}
			if math.Abs(round1(sumEarned)-g.AIDraftScore) > 1e-6 {
				t.Fatalf("question %s sum(earned_points)=%v != ai_draft_score=%v", g.QuestionNo, sumEarned, g.AIDraftScore)
			}
		}
	}

	l3Grade := qr.Items[0].QuestionGrades[3]

	// 跨租户改判必须 403
	if code := doJSON(t, srv, http.MethodPost,
		fmt.Sprintf("/api/submissions/%d/grades/%d/regrade", sub.ID, l3Grade.ID),
		tokB, map[string]any{"page_index": 1}).Code; code != http.StatusForbidden {
		t.Fatalf("cross-tenant regrade grade = %d, want 403", code)
	}

	// 正在批量初评时，单份复测与逐题改判均返回 409 Conflict
	service.StartGradeProgress(asg.ID, 1)
	if code := doJSON(t, srv, http.MethodPost, fmt.Sprintf("/api/submissions/%d/regrade", sub.ID), tokA, nil).Code; code != http.StatusConflict {
		service.FinishGradeProgress(asg.ID)
		t.Fatalf("regrade submission during active grading = %d, want 409", code)
	}
	if code := doJSON(t, srv, http.MethodPost,
		fmt.Sprintf("/api/submissions/%d/grades/%d/regrade", sub.ID, l3Grade.ID),
		tokA, map[string]any{"page_index": 1}).Code; code != http.StatusConflict {
		service.FinishGradeProgress(asg.ID)
		t.Fatalf("regrade grade during active grading = %d, want 409", code)
	}
	service.FinishGradeProgress(asg.ID)

	// 执行 L3 逐题指定第 2 页改判（传 force_ocr=true 绕过缓存验证自定义 ocr_prompt 透传）、保存裁切图可访问 200、更新 question_page_index=1
	capturedOCRSystem = ""
	rgRec := doJSON(t, srv, http.MethodPost,
		fmt.Sprintf("/api/submissions/%d/grades/%d/regrade", sub.ID, l3Grade.ID),
		tokA, map[string]any{"page_index": 1, "force_ocr": true})
	if rgRec.Code != http.StatusOK {
		t.Fatalf("regrade grade = %d: %s", rgRec.Code, rgRec.Body.String())
	}
	if capturedOCRSystem != "CUSTOM_REGRADE_OCR_PROMPT" {
		t.Fatalf("RegradeGradePage ignored RuntimeSettings.OcrPrompt: got %q", capturedOCRSystem)
	}
	var updated SubmissionDetail
	_ = json.Unmarshal(rgRec.Body.Bytes(), &updated)
	updatedL3 := updated.QuestionGrades[3]
	if updatedL3.QuestionPageIndex == nil || *updatedL3.QuestionPageIndex != 1 {
		t.Fatalf("expected question_page_index=1, got %v", updatedL3.QuestionPageIndex)
	}
	if updatedL3.CroppedDiagramURL == nil || !strings.Contains(*updatedL3.CroppedDiagramURL, "/cropped-diagram") {
		t.Fatalf("expected cropped_diagram_url after L3 regrade, got %v", updatedL3.CroppedDiagramURL)
	}
	cropGet := doJSON(t, srv, http.MethodGet, *updatedL3.CroppedDiagramURL, tokA, nil)
	if cropGet.Code != http.StatusOK {
		t.Fatalf("cropped diagram GET after regrade = %d: %s", cropGet.Code, cropGet.Body.String())
	}
}
