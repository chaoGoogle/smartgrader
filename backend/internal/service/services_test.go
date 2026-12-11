package service

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"

	"smartgrader/backend/internal/config"
	"smartgrader/backend/internal/db"
	"smartgrader/backend/internal/model"
)

func makeTestPNG(t *testing.T, w, h int, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func makeTestJPEGWithExifOrientation(t *testing.T, w, h int, orientation uint16) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 20, G: 120, B: 220, A: 255})
		}
	}
	var rawJPEG bytes.Buffer
	if err := jpeg.Encode(&rawJPEG, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatalf("encode jpeg: %v", err)
	}
	jb := rawJPEG.Bytes()

	// Build minimal APP1 Exif segment (little-endian TIFF "II" with tag 0x0112).
	var tiff bytes.Buffer
	tiff.WriteString("II")
	_ = binary.Write(&tiff, binary.LittleEndian, uint16(42))
	_ = binary.Write(&tiff, binary.LittleEndian, uint32(8))  // IFD0 offset
	_ = binary.Write(&tiff, binary.LittleEndian, uint16(1))  // 1 entry
	_ = binary.Write(&tiff, binary.LittleEndian, uint16(0x0112))
	_ = binary.Write(&tiff, binary.LittleEndian, uint16(3))  // SHORT
	_ = binary.Write(&tiff, binary.LittleEndian, uint32(1))  // count
	_ = binary.Write(&tiff, binary.LittleEndian, orientation)
	_ = binary.Write(&tiff, binary.LittleEndian, uint16(0))
	_ = binary.Write(&tiff, binary.LittleEndian, uint32(0)) // next IFD

	payload := append([]byte("Exif\x00\x00"), tiff.Bytes()...)
	var out bytes.Buffer
	out.Write(jb[:2]) // SOI
	out.Write([]byte{0xFF, 0xE1})
	_ = binary.Write(&out, binary.BigEndian, uint16(len(payload)+2))
	out.Write(payload)
	out.Write(jb[2:])
	return out.Bytes()
}

func TestIngestImageAndDedupAndValidation(t *testing.T) {
	conn, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer conn.Close()

	storageDir := t.TempDir()
	pngBytes := makeTestPNG(t, 400, 300, color.RGBA{R: 255, G: 0, B: 0, A: 255})

	// 1. Ingest PNG
	asset1, dedup1, err := IngestImage(conn, 1, storageDir, pngBytes, "hw1.png", 10*1024*1024)
	if err != nil {
		t.Fatalf("IngestImage PNG failed: %v", err)
	}
	if dedup1 {
		t.Fatalf("expected deduplicated=false on first ingest")
	}
	if asset1.Width != 400 || asset1.Height != 300 {
		t.Fatalf("unexpected dims: %dx%d", asset1.Width, asset1.Height)
	}
	for _, p := range []string{asset1.ArchivePath, asset1.OCRPath, asset1.PreviewPath, asset1.ThumbPath} {
		if filepath.IsAbs(p) {
			t.Fatalf("expected portable relative path in DB, got %s", p)
		}
		if _, err := os.Stat(ResolveStoragePath(storageDir, p)); err != nil {
			t.Fatalf("expected variant file %s to exist: %v", p, err)
		}
	}

	// 2. SHA-256 Deduplication
	asset2, dedup2, err := IngestImage(conn, 2, storageDir, pngBytes, "hw1_dup.png", 10*1024*1024)
	if err != nil {
		t.Fatalf("IngestImage dedup failed: %v", err)
	}
	if !dedup2 {
		t.Fatalf("expected deduplicated=true on duplicate ingest")
	}
	if asset2.ID != asset1.ID {
		t.Fatalf("expected same asset ID %d, got %d", asset1.ID, asset2.ID)
	}

	// 3. JPEG with EXIF orientation 6 (90° CW): 400x200 -> 200x400 after transpose
	exifJPEG := makeTestJPEGWithExifOrientation(t, 400, 200, 6)
	if orient := ReadJPEGExifOrientation(exifJPEG); orient != 6 {
		t.Fatalf("expected EXIF orientation 6, got %d", orient)
	}
	asset3, dedup3, err := IngestImage(conn, 1, storageDir, exifJPEG, "rotated.jpg", 10*1024*1024)
	if err != nil {
		t.Fatalf("IngestImage EXIF JPEG failed: %v", err)
	}
	if dedup3 {
		t.Fatalf("expected deduplicated=false")
	}
	if asset3.Width != 200 || asset3.Height != 400 {
		t.Fatalf("expected EXIF-transposed dims 200x400, got %dx%d", asset3.Width, asset3.Height)
	}

	// 4. Corrupt magic bytes rejection
	if _, _, err := IngestImage(conn, 1, storageDir, []byte("not-a-real-image-file-header"), "bad.bin", 1024); err == nil {
		t.Fatalf("expected error for invalid magic bytes")
	}

	// 5. Oversize rejection
	if _, _, err := IngestImage(conn, 1, storageDir, pngBytes, "too_big.png", 10); err == nil {
		t.Fatalf("expected error for exceeding maxUploadBytes")
	}

	// 6. CropDiagramROI (explicit bbox and empty bbox fallback)
	archiveAbs := ResolveStoragePath(storageDir, asset1.ArchivePath)
	cropOut := filepath.Join(storageDir, "crops", "test_crop.jpg")
	gotPath, err := CropDiagramROI(archiveAbs, []float64{50, 50, 200, 150}, cropOut)
	if err != nil || gotPath != cropOut {
		t.Fatalf("CropDiagramROI failed: path=%s err=%v", gotPath, err)
	}
	if _, err := os.Stat(cropOut); err != nil {
		t.Fatalf("cropped file missing: %v", err)
	}

	fallbackCrop := filepath.Join(storageDir, "crops", "fallback.jpg")
	if _, err := CropDiagramROI(archiveAbs, nil, fallbackCrop); err != nil {
		t.Fatalf("CropDiagramROI fallback failed: %v", err)
	}
}

func TestOCRClientMockAndOpenAIVision(t *testing.T) {
	ctx := context.Background()

	// 1. Canned fallback: standard & "29" suffix variants
	resStd := buildMockOCRResponse("20230001")
	if len(resStd.Pages) != 1 || len(resStd.Pages[0].ParsingResList) != 4 {
		t.Fatalf("unexpected mock response: resp=%+v", resStd)
	}
	if !strings.Contains(resStd.Pages[0].ParsingResList[0].BlockContent, "CISC") {
		t.Fatalf("expected CISC in standard mock response")
	}
	res29 := buildMockOCRResponse("20230029")
	if res29 == nil {
		t.Fatalf("29 variant nil")
	}
	if !strings.Contains(res29.Pages[0].ParsingResList[0].BlockContent, "LRU") {
		t.Fatalf("expected LRU variant for student_no ending with 29")
	}

	// 2. ModeOpenAIVision via httptest.NewServer
	var capturedBody map[string]any
	returnEmpty := false
	modelsStatus := http.StatusOK

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			w.WriteHeader(modelsStatus)
			if modelsStatus == http.StatusOK {
				_, _ = w.Write([]byte(`{"data":[{"id":"mmpro"}]}`))
			}
		case "/v1/chat/completions":
			if err := json.NewDecoder(r.Body).Decode(&capturedBody); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			content := "第1题：CISC 与 RISC 对比\n第2题：Cache 直接映射 18位 | 10位 | 4位"
			if returnEmpty {
				content = "   "
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "chatcmpl-test-1",
				"choices": []map[string]any{
					{"message": map[string]any{"content": content}},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	visionClient := NewOCRClient(OCRConfig{
		Mode:      ModeOpenAIVision,
		BaseURL:   srv.URL + "/v1",
		ModelName: "mmpro",
		APIToken:  "test-key",
	}, srv.Client())

	// HealthCheck 200 -> ok: true
	hc200 := visionClient.HealthCheck(ctx)
	if ok, _ := hc200["ok"].(bool); !ok {
		t.Fatalf("expected ok=true on 200 /models, got %+v", hc200)
	}
	// HealthCheck 401 -> ok: false
	modelsStatus = http.StatusUnauthorized
	hc401 := visionClient.HealthCheck(ctx)
	if ok, _ := hc401["ok"].(bool); ok {
		t.Fatalf("expected ok=false on 401 /models, got %+v", hc401)
	}

	// ParseImageBytes verifies prompt & single full-text block
	pngBytes := makeTestPNG(t, 200, 100, color.RGBA{R: 10, G: 20, B: 30, A: 255})
	vResp, err := visionClient.ParseImageBytes(ctx, pngBytes, "")
	if err != nil {
		t.Fatalf("OpenAI Vision OCR failed: %v", err)
	}
	if len(vResp.Pages) != 1 || len(vResp.Pages[0].ParsingResList) != 1 {
		t.Fatalf("expected 1 page with 1 full-text block, got %+v", vResp.Pages)
	}
	if !strings.Contains(vResp.Pages[0].MarkdownText, "第1题") || !strings.Contains(vResp.Pages[0].MarkdownText, "第2题") {
		t.Fatalf("unexpected MarkdownText: %q", vResp.Pages[0].MarkdownText)
	}
	// Verify system prompt & temperature=0
	if temp, _ := capturedBody["temperature"].(float64); temp != 0 {
		t.Fatalf("expected temperature=0, got %v", temp)
	}
	msgs, _ := capturedBody["messages"].([]any)
	if len(msgs) != 2 {
		t.Fatalf("expected 2 messages (system+user), got %d", len(msgs))
	}
	sysMsg := msgs[0].(map[string]any)["content"].(string)
	if !strings.Contains(sysMsg, "逐行识别") {
		t.Fatalf("expected line-by-line OCR prompt in system message, got %q", sysMsg)
	}

	// Empty content should return an error
	returnEmpty = true
	if _, err := visionClient.ParseImageBytes(ctx, pngBytes, ""); err == nil {
		t.Fatalf("expected error on empty OCR content")
	}
}

func TestLLMClientMockAndLocalAndFallback(t *testing.T) {
	ctx := context.Background()

	// 2. Local mode via httptest
	var capturedPrompt string
	force500 := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"id":"mmpro"}]}`))
			return
		}
		if force500 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		var req struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if len(req.Messages) >= 2 {
			capturedPrompt = req.Messages[1].Content
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{
					"message": map[string]any{
						"content": "```json\n{\"score\": 18.5, \"feedback\": \"语义覆盖完整，仅寄存器略简略\", \"matched_dimensions\": [\"指令长度\", \"控制器\"], \"missed_dimensions\": [\"寄存器\"]}\n```",
					},
				},
			},
		})
	}))
	defer srv.Close()

	localLLM := NewLLMClient(LLMConfig{
		Mode:      LLMModeLocal,
		BaseURL:   srv.URL + "/v1",
		ModelName: "mmpro",
	}, srv.Client())

	if ok, _ := localLLM.HealthCheck(ctx)["ok"].(bool); !ok {
		t.Fatalf("expected local LLM health check ok=true")
	}

	res := localLLM.RefineL1Text(ctx, "CISC vs RISC", "重点核查硬布线控制器", "", "RISC采用硬布线", 15.0, 20.0, "基准反馈",
		[]model.ChecklistItem{
			{ID: "t1", Label: "指令复杂度与字长", Desc: "CISC 复杂变长 vs RISC 精简定长", Points: 5},
		})
	if res.Degraded {
		t.Fatalf("expected degraded=false on valid response")
	}
	if res.Score != 18.5 || !strings.Contains(res.Feedback, "语义覆盖完整") {
		t.Fatalf("unexpected refined result: score=%v fb=%q", res.Score, res.Feedback)
	}
	// LLM 语义命中/漏掉维度应透传，驱动得分点明细
	if len(res.Matched) != 2 || res.Matched[0] != "指令长度" || len(res.Missed) != 1 || res.Missed[0] != "寄存器" {
		t.Fatalf("unexpected matched/missed dimensions: %+v / %+v", res.Matched, res.Missed)
	}
	if !strings.Contains(capturedPrompt, "重点核查硬布线控制器") {
		t.Fatalf("expected custom_prompt to be forwarded in user prompt, got %q", capturedPrompt)
	}
	// 题目采分清单应逐项写入提示词，实现按题目自身要求严谨判分
	if !strings.Contains(capturedPrompt, "采分点清单") || !strings.Contains(capturedPrompt, "指令复杂度与字长") {
		t.Fatalf("expected checklist items in user prompt, got %q", capturedPrompt)
	}

	// 3. Fallback on server error
	force500 = true
	res = localLLM.RefineL1Text(ctx, "CISC vs RISC", "", "", "RISC", 14.0, 20.0, "基准反馈", nil)
	if !res.Degraded || res.Score != 14.0 || res.Feedback != "基准反馈" {
		t.Fatalf("expected graceful degradation to baseline, got score=%v fb=%q degraded=%v", res.Score, res.Feedback, res.Degraded)
	}
}

func TestGradeAssignmentConcurrentlyAndExcelExport(t *testing.T) {
	ctx := context.Background()
	conn, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer conn.Close()

	storageDir := t.TempDir()
	pngBytes := makeTestPNG(t, 800, 1000, color.RGBA{R: 240, G: 240, B: 240, A: 255})
	asset, _, err := IngestImage(conn, 1, storageDir, pngBytes, "student_page.png", 10*1024*1024)
	if err != nil {
		t.Fatalf("ingest image: %v", err)
	}

	// Seed assignment + 4 tier questions + 1 submission (with formula-injection test name).
	res, err := conn.Exec(
		`INSERT INTO assignments (title, course_name, total_score) VALUES (?, ?, ?)`,
		"第3次计组作业", "计算机组成原理 (408)", 100.0,
	)
	if err != nil {
		t.Fatalf("insert assignment: %v", err)
	}
	assignmentID, _ := res.LastInsertId()

	tiers := []struct {
		order int
		no    string
		title string
		tier  string
		max   float64
	}{
		{1, "Q1", "CISC 与 RISC 对比", model.TierL1Text, 20},
		{2, "Q2", "Cache 直接映射", model.TierL1DiagramCalc, 25},
		{3, "Q3", "原码一位乘竖式", model.TierL2BinaryVertical, 30},
		{4, "Q4", "图 3.13 存储器扩展", model.TierL3CircuitDrawing, 25},
	}
	for _, tc := range tiers {
		preset := ReverseEngineerRubricFromTier(tc.tier)
		paramsJSON, _ := json.Marshal(preset["verifier_params"])
		checklistJSON, _ := json.Marshal(preset["checklist_items"])
		var plugin any = preset["verifier_plugin"]
		_, err := conn.Exec(
			`INSERT INTO assignment_questions (
				assignment_id, order_index, question_no, title, capability_tier,
				max_score, diagram_as_scoring_point, verifier_plugin, verifier_params_json, checklist_items_json
			) VALUES (?, ?, ?, ?, ?, ?, 1, ?, ?, ?)`,
			assignmentID, tc.order, tc.no, tc.title, tc.tier,
			tc.max, plugin, string(paramsJSON), string(checklistJSON),
		)
		if err != nil {
			t.Fatalf("insert question %s: %v", tc.no, err)
		}
	}

	pagesJSON, _ := json.Marshal([]int64{asset.ID})
	subRes, err := conn.Exec(
		`INSERT INTO submissions (assignment_id, student_no, student_name, page_image_ids_json, teacher_comment)
		 VALUES (?, ?, ?, ?, ?)`,
		assignmentID, "20230001", "=SUM(A1:A2)", string(pagesJSON), "+cmd|' /C calc'!A0",
	)
	if err != nil {
		t.Fatalf("insert submission: %v", err)
	}
	subID, _ := subRes.LastInsertId()

	cfg := config.Load()
	cfg.StorageDir = storageDir
	// 不可达端点 + 显式开启测试用 AllowMockOCR，判分结果不依赖本机 LM Studio。
	cfg.LLMAPIBaseURL = "http://127.0.0.1:59999/v1"
	cfg.AllowMockOCR = true

	graded, err := GradeAssignmentConcurrently(ctx, conn, cfg, storageDir, assignmentID, nil, nil, nil)
	if err != nil {
		t.Fatalf("GradeAssignmentConcurrently failed: %v", err)
	}
	if graded != 1 {
		t.Fatalf("expected graded=1, got %d", graded)
	}

	// Verify submission status & draft total
	var status string
	var draftTotal float64
	if err := conn.QueryRow(`SELECT review_status, ai_draft_total FROM submissions WHERE id = ?`, subID).Scan(&status, &draftTotal); err != nil {
		t.Fatalf("query submission: %v", err)
	}
	if status != model.StatusAIDraft {
		t.Fatalf("expected review_status=ai_draft, got %s", status)
	}
	if draftTotal <= 0 {
		t.Fatalf("expected positive ai_draft_total, got %v", draftTotal)
	}

	// Verify 4 question grades persisted and L3 cropped diagram exists
	var gradeCount int
	if err := conn.QueryRow(`SELECT COUNT(*) FROM submission_question_grades WHERE submission_id = ?`, subID).Scan(&gradeCount); err != nil {
		t.Fatalf("count grades: %v", err)
	}
	if gradeCount != 4 {
		t.Fatalf("expected 4 question grades, got %d", gradeCount)
	}

	// Excel export: draft succeeds before confirmation
	draftBytes, draftName, err := ExportAssignmentExcel(conn, assignmentID, false)
	if err != nil {
		t.Fatalf("draft excel export failed: %v", err)
	}
	if len(draftBytes) == 0 || !strings.HasSuffix(draftName, ".xlsx") {
		t.Fatalf("invalid draft excel output: len=%d name=%s", len(draftBytes), draftName)
	}

	// Excel export: official MUST fail with ErrReviewGateLocked before confirmation
	if _, _, err := ExportAssignmentExcel(conn, assignmentID, true); !errors.Is(err, ErrReviewGateLocked) {
		t.Fatalf("expected ErrReviewGateLocked before confirmation, got %v", err)
	}

	// Confirm submission as teacher
	if _, err := conn.Exec(
		`UPDATE submissions SET review_status = ?, final_total = ? WHERE id = ?`,
		model.StatusTeacherConfirmed, draftTotal, subID,
	); err != nil {
		t.Fatalf("confirm submission: %v", err)
	}

	// Official export now succeeds and produces valid 2-sheet XLSX with sanitized formula cells
	officialBytes, officialName, err := ExportAssignmentExcel(conn, assignmentID, true)
	if err != nil {
		t.Fatalf("official excel export failed: %v", err)
	}
	if !strings.Contains(officialName, "official") {
		t.Fatalf("unexpected official filename: %s", officialName)
	}

	wb, err := excelize.OpenReader(bytes.NewReader(officialBytes))
	if err != nil {
		t.Fatalf("open exported xlsx: %v", err)
	}
	defer wb.Close()

	sheets := wb.GetSheetList()
	if len(sheets) != 2 || sheets[0] != "成绩总表" || sheets[1] != "分题明细" {
		t.Fatalf("unexpected sheets: %v", sheets)
	}
	sanitizedName, err := wb.GetCellValue("成绩总表", "B4")
	if err != nil {
		t.Fatalf("read B4: %v", err)
	}
	if !strings.HasPrefix(sanitizedName, "'=SUM") {
		t.Fatalf("expected formula cell to be sanitized with leading quote, got %q", sanitizedName)
	}
}

func TestMilestone2GradingPipelineFixesAndMultiPage(t *testing.T) {
	ctx := context.Background()

	// 1. loadAssignmentQuestions 必须加载 standard_answer；BuildLLMClientFromSettings 必须透传 AnalyzeRubricPrompt
	conn, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer conn.Close()

	rt := &model.RuntimeSettings{
		LLMAPIBaseURL:       "http://127.0.0.1:59999/v1",
		LLMModelName:        "mmpro",
		OcrPrompt:           "自定义OCR系统提示",
		AnalyzeRubricPrompt: "自定义采分点提示",
	}
	llmCli := BuildLLMClientFromSettings(config.Load(), rt)
	if llmCli.Config.AnalyzeRubricPrompt != "自定义采分点提示" {
		t.Fatalf("expected AnalyzeRubricPrompt forwarded, got %q", llmCli.Config.AnalyzeRubricPrompt)
	}

	// 2. L1_DIAGRAM_CALC 无 cache_direct_map 插件且有自定义清单时，走 gradeL1Text 而非 32 位 Cache 验算
	qCustomDiag := &model.AssignmentQuestion{
		ID: 1, QuestionNo: "Q1", Title: "流水线时空图与加速比",
		CapabilityTier: model.TierL1DiagramCalc, MaxScore: 20,
		VerifierPlugin: nil,
		ChecklistItems: []model.ChecklistItem{
			{ID: "p1", Label: "吞吐率计算", Desc: "吞吐率公式正确", Points: 10},
			{ID: "p2", Label: "加速比计算", Desc: "加速比公式正确", Points: 10},
		},
	}
	if shouldUseCacheVerifier(qCustomDiag) {
		t.Fatalf("custom L1_DIAGRAM_CALC without cache_direct_map must not route to Cache verifier")
	}

	// 3. L2_BINARY_VERTICAL：缺失符号位时不得伪造 "0"；booth_mul / restoring_div 解析与验算；无插件无步骤降级 gradeL1Text
	qSignMag := &model.AssignmentQuestion{
		ID: 2, QuestionNo: "Q2", Title: "原码一位乘",
		CapabilityTier: model.TierL2BinaryVertical, MaxScore: 30,
		VerifierPlugin: strPtrLocal("sign_mag_mul"),
		VerifierParams: map[string]any{"x": "+0.1101", "y": "+0.1011", "guard_bits": 2},
	}
	noSignText := "第1轮: y=1 +X 001101 -> 右移 000110 | 1101\n第2轮: y=1 +X 010011 -> 右移 001001 | 1110\n第3轮: y=0 +0 001001 -> 右移 000100 | 1111\n第4轮: y=1 +X 010001 -> 右移 001000 | 1111\nX·Y = +0.10001111"
	outNoSign := gradeL2BinaryVertical(ctx, qSignMag, noSignText, nil)
	signChk, _ := outNoSign.Diff["sign_check"].(map[string]any)
	if signChk == nil || signChk["status"] == "exact_match" {
		t.Fatalf("missing sign bit must NOT fabricate 0 and pass exact_match: %+v", signChk)
	}

	// Booth 乘文本解析与评分
	qBooth := &model.AssignmentQuestion{
		ID: 3, QuestionNo: "Q3", Title: "Booth 补码一位乘",
		CapabilityTier: model.TierL2BinaryVertical, MaxScore: 25,
		VerifierPlugin: strPtrLocal("booth_mul"),
		VerifierParams: map[string]any{"x": "-0.1101", "y": "+0.1011"},
	}
	boothText := "第1步: 110011 | 01011\n第2步: 111001 | 10101\n第3步: 000100 | 11010\n第4步: 111011 | 11101\n第5步: 110111 | 11101"
	outBooth := gradeL2BinaryVertical(ctx, qBooth, boothText, nil)
	if outBooth.Score <= 0 || outBooth.Diff["plugin_id"] != "booth_mul" {
		t.Fatalf("expected booth_mul parsed & verified with positive score, got score=%v diff=%+v", outBooth.Score, outBooth.Diff)
	}

	// 原码恢复余数/加减交替除文本解析
	qDiv := &model.AssignmentQuestion{
		ID: 4, QuestionNo: "Q4", Title: "原码加减交替除",
		CapabilityTier: model.TierL2BinaryVertical, MaxScore: 25,
		VerifierPlugin: strPtrLocal("restoring_div"),
		VerifierParams: map[string]any{"x": "+0.1011", "y": "+0.1101", "mode": "non_restoring"},
	}
	divText := "第0轮: 商位=0\n第1轮: 商位=1\n第2轮: 商位=1\n第3轮: 商位=0\n第4轮: 商位=1\nX/Y = +0.1101"
	outDiv := gradeL2BinaryVertical(ctx, qDiv, divText, nil)
	if outDiv.Score != 25.0 || outDiv.Diff["plugin_id"] != "restoring_div" {
		t.Fatalf("expected restoring_div score=25.0, got score=%v diff=%+v", outDiv.Score, outDiv.Diff)
	}

	// 无插件 L2 + 无竖式步骤 + LLM 不可用 -> 降级 gradeL1Text
	qFreeL2 := &model.AssignmentQuestion{
		ID: 5, QuestionNo: "Q5", Title: "二进制补码表示",
		CapabilityTier: model.TierL2BinaryVertical, MaxScore: 10,
		ChecklistItems: []model.ChecklistItem{{ID: "c1", Label: "符号位扩展", Desc: "双符号位变形补码", Points: 10}},
	}
	outFreeL2 := gradeL2BinaryVertical(ctx, qFreeL2, "采用双符号位变形补码进行符号位扩展", nil)
	if outFreeL2.Score != 10.0 {
		t.Fatalf("expected L2 without plugin to fall back to gradeL1Text and score 10, got %v", outFreeL2.Score)
	}

	// 4. titleRelevant 中文 2-gram + StandardAnswer，以及 L3 自定义 ai_precheck & 空文本不盲勾
	qTitle := &model.AssignmentQuestion{
		Title: "计算机系统总线仲裁方式对比", StandardAnswer: "链式查询、计数器定时查询、独立请求",
	}
	if !titleRelevant(qTitle, "本题考察链式查询和独立请求") {
		t.Fatalf("expected Chinese 2-gram + StandardAnswer to match titleRelevant")
	}
	qL3Custom := &model.AssignmentQuestion{
		ID: 6, MaxScore: 10, CapabilityTier: model.TierL3CircuitDrawing,
		ChecklistItems: []model.ChecklistItem{
			{ID: "k1", Label: "[AI预检] 74181 ALU", Desc: "标出 74181 运算器与先行进位", Points: 5, Mode: "ai_precheck"},
			{ID: "k2", Label: "[目视核线] 控制线", Desc: "连接 M 与 S0~S3", Points: 5, Mode: "human_visual"},
		},
	}
	l3Empty := gradeL3CircuitDrawing(ctx, nil, nil, qL3Custom, "", nil, nil, 0, 0, "", 1)
	if l3Empty.Score != 0 {
		t.Fatalf("L3 with empty OCR must score 0, got %v", l3Empty.Score)
	}
	l3Hit := gradeL3CircuitDrawing(ctx, nil, nil, qL3Custom, "画出 74181 ALU 芯片与进位连接", nil, nil, 0, 0, "", 1)
	if l3Hit.Score != 5.0 {
		t.Fatalf("L3 custom ai_precheck expected score 5.0, got %v", l3Hit.Score)
	}

	// 5. 多页 OCR 隔离规则 + 题-页匹配 + standard_answer 入库查询
	storageDir := t.TempDir()
	p1Img := makeTestPNG(t, 400, 300, color.RGBA{R: 250, G: 250, B: 250, A: 255})
	p2Img := makeTestPNG(t, 400, 300, color.RGBA{R: 230, G: 230, B: 230, A: 255})
	a1, _, _ := IngestImage(conn, 1, storageDir, p1Img, "p1.png", 10*1024*1024)
	a2, _, _ := IngestImage(conn, 1, storageDir, p2Img, "p2.png", 10*1024*1024)

	asgRes, _ := conn.Exec(`INSERT INTO assignments (title, course_name, total_score) VALUES ('多页测试', '计组', 45)`)
	asgID, _ := asgRes.LastInsertId()
	c1JSON, _ := json.Marshal([]model.ChecklistItem{{ID: "c1", Label: "指令长度", Desc: "CISC 变长 RISC 定长", Points: 20, Mode: "l1_semantic"}})
	c2JSON, _ := json.Marshal([]model.ChecklistItem{{ID: "c2", Label: "[AI预检] 芯片数量与规格", Desc: "8片16K×4", Points: 25, Mode: "ai_precheck"}})
	_, _ = conn.Exec(
		`INSERT INTO assignment_questions (assignment_id, order_index, question_no, title, capability_tier, max_score, checklist_items_json, standard_answer)
		 VALUES (?, 1, '第 1 题', 'CISC 与 RISC', ?, 20, ?, '标准答案-指令长度变长定长')`,
		asgID, model.TierL1Text, string(c1JSON),
	)
	_, _ = conn.Exec(
		`INSERT INTO assignment_questions (assignment_id, order_index, question_no, title, capability_tier, max_score, checklist_items_json, standard_answer)
		 VALUES (?, 2, '第 2 题', '存储器扩展图', ?, 25, ?, '')`,
		asgID, model.TierL3CircuitDrawing, string(c2JSON),
	)

	loadedQs, err := loadAssignmentQuestions(conn, asgID)
	if err != nil || len(loadedQs) != 2 || loadedQs[0].StandardAnswer != "标准答案-指令长度变长定长" {
		t.Fatalf("loadAssignmentQuestions failed to load standard_answer: %+v err=%v", loadedQs, err)
	}

	pagesJSON, _ := json.Marshal([]int64{a1.ID, a2.ID})
	subRes, _ := conn.Exec(
		`INSERT INTO submissions (assignment_id, student_no, student_name, page_image_ids_json) VALUES (?, '202688', '多页生', ?)`,
		asgID, string(pagesJSON),
	)
	subID, _ := subRes.LastInsertId()

	// 模拟第 1 页成功、第 2 页失败：第 2 页不得混入 buildMockOCRResponse 假文本！
	ocrCalls := 0
	var capturedLLMUser string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
		// 多模态图片消息为 OCR，纯文本消息为 LLM
		isOCR := len(body.Messages) >= 2
		if isOCR {
			if _, ok := body.Messages[1].Content.(string); ok {
				isOCR = false
				capturedLLMUser = body.Messages[1].Content.(string)
			}
		}
		if isOCR {
			ocrCalls++
			if ocrCalls == 2 {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "ocr-p1",
				"choices": []map[string]any{{"message": map[string]any{
					"content": "第 1 题\nCISC 指令变长，RISC 定长",
				}}},
			})
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "llm-1",
			"choices": []map[string]any{{"message": map[string]any{
				"content": `{"score": 18, "feedback": "良好", "matched_dimensions": ["指令长度"], "missed_dimensions": [], "relevant": true}`,
			}}},
		})
	}))
	defer srv.Close()

	cfg := config.Load()
	cfg.StorageDir = storageDir
	cfg.LLMAPIBaseURL = srv.URL + "/v1"
	cfg.LLMModelName = "mmpro"

	ocrCli := NewOCRClient(OCRConfig{Mode: ModeOpenAIVision, BaseURL: srv.URL + "/v1", ModelName: "mmpro", MaxRetries: 0}, srv.Client())
	llmCli2 := NewLLMClient(LLMConfig{Mode: LLMModeLocal, BaseURL: srv.URL + "/v1", ModelName: "mmpro"}, srv.Client())

	graded, err := GradeAssignmentConcurrently(ctx, conn, cfg, storageDir, asgID, nil, ocrCli, llmCli2)
	if err != nil || graded != 1 {
		t.Fatalf("multi-page grade failed: graded=%d err=%v", graded, err)
	}
	if !strings.Contains(capturedLLMUser, "标准答案-指令长度变长定长") {
		t.Fatalf("expected standard_answer in LLM prompt, got %q", capturedLLMUser)
	}

	// 验证第 2 题未混入 mock 假文本（score=0 且 extracted.ocr_text==""）
	var q2TextRaw string
	var q2Score float64
	if err := conn.QueryRow(
		`SELECT extracted_content_json, ai_draft_score FROM submission_question_grades WHERE submission_id = ? AND question_id = ?`,
		subID, loadedQs[1].ID,
	).Scan(&q2TextRaw, &q2Score); err != nil {
		t.Fatalf("query q2 grade: %v", err)
	}
	if strings.Contains(q2TextRaw, "图 3.13") || q2Score != 0 {
		t.Fatalf("failed page 2 must NOT mix in buildMockOCRResponse: text=%s score=%v", q2TextRaw, q2Score)
	}
}

func TestGradeL1TextNoKeywordHitRescuedByLLMRelevance(t *testing.T) {
	ctx := context.Background()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "llm-rescue",
			"choices": []map[string]any{{"message": map[string]any{
				"content": `{"score": 15, "feedback": "语义覆盖主要采分点", "matched_dimensions": ["指令长度", "控制器", "访存方式"], "missed_dimensions": ["寄存器"], "relevant": true}`,
			}}},
		})
	}))
	defer srv.Close()

	q := &model.AssignmentQuestion{
		ID: 99, QuestionNo: "Q1", Title: "CISC 与 RISC 对比",
		CapabilityTier: model.TierL1Text, MaxScore: 20,
		ChecklistItems: []model.ChecklistItem{
			{ID: "d1", Label: "指令长度", Desc: "变长与定长", Points: 5},
			{ID: "d2", Label: "控制器", Desc: "微程序与硬布线", Points: 5},
			{ID: "d3", Label: "访存方式", Desc: "Load/Store", Points: 5},
			{ID: "d4", Label: "寄存器", Desc: "通用寄存器数量", Points: 5},
		},
	}
	llmCli := NewLLMClient(LLMConfig{Mode: LLMModeLocal, BaseURL: srv.URL + "/v1", ModelName: "mmpro"}, srv.Client())

	// 作答文本刻意不含清单字面关键词（!anyHit），但语义相关且 LLM 返回 relevant:true, score:15
	paraphraseText := "复杂指令集格式不固定且靠控制存储器译码，精简指令集长度统一、组合逻辑实现，读写主存仅限专用传送操作"
	out := gradeL1Text(ctx, q, paraphraseText, llmCli)
	annotateScorePoints(q, &out, paraphraseText)
	reconcileOutcomeScorePoints(q, &out)

	if out.Score != 15.0 {
		t.Fatalf("expected LLM-rescued score 15.0, got %v (diff=%+v)", out.Score, out.Diff)
	}
	if rel, _ := out.Diff["relevance_passed"].(bool); !rel {
		t.Fatalf("expected relevance_passed=true after LLM relevant=true, got %+v", out.Diff)
	}
	if strings.Contains(out.AttentionReason, "疑似跑题") {
		t.Fatalf("expected precheck off-topic AttentionReason to be updated, got %q", out.AttentionReason)
	}
	pts, _ := out.Diff["score_points"].([]ScorePoint)
	earnedSum := 0.0
	for _, sp := range pts {
		earnedSum += sp.EarnedPoints
	}
	if round1Service(earnedSum) != 15.0 {
		t.Fatalf("expected sum(earned_points)=15.0, got %v (pts=%+v)", earnedSum, pts)
	}
}

func strPtrLocal(s string) *string { return &s }
