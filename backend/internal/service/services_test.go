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
		if _, err := os.Stat(p); err != nil {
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
	cropOut := filepath.Join(storageDir, "crops", "test_crop.jpg")
	gotPath, err := CropDiagramROI(asset1.ArchivePath, []float64{50, 50, 200, 150}, cropOut)
	if err != nil || gotPath != cropOut {
		t.Fatalf("CropDiagramROI failed: path=%s err=%v", gotPath, err)
	}
	if _, err := os.Stat(cropOut); err != nil {
		t.Fatalf("cropped file missing: %v", err)
	}

	fallbackCrop := filepath.Join(storageDir, "crops", "fallback.jpg")
	if _, err := CropDiagramROI(asset1.ArchivePath, nil, fallbackCrop); err != nil {
		t.Fatalf("CropDiagramROI fallback failed: %v", err)
	}
}

func TestOCRClientMockAndOpenAIVision(t *testing.T) {
	ctx := context.Background()

	// 1. ModeMock standard & "29" suffix variant
	mockClient := NewOCRClient(OCRConfig{Mode: ModeMock}, nil)
	hc := mockClient.HealthCheck(ctx)
	if ok, _ := hc["ok"].(bool); !ok {
		t.Fatalf("mock health check should be ok=true")
	}
	resStd, err := mockClient.ParseImageBytes(ctx, []byte("mock"), "20230001")
	if err != nil || len(resStd.Pages) != 1 || len(resStd.Pages[0].ParsingResList) != 4 {
		t.Fatalf("unexpected mock response: err=%v resp=%+v", err, resStd)
	}
	if !strings.Contains(resStd.Pages[0].ParsingResList[0].BlockContent, "CISC") {
		t.Fatalf("expected CISC in standard mock response")
	}
	res29, err := mockClient.ParseImageBytes(ctx, []byte("mock"), "20230029")
	if err != nil {
		t.Fatalf("mock 29 failed: %v", err)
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

	// 1. Mock mode
	mockLLM := NewLLMClient(LLMConfig{Mode: LLMModeMock}, nil)
	if ok, _ := mockLLM.HealthCheck(ctx)["ok"].(bool); !ok {
		t.Fatalf("expected mock LLM health check ok=true")
	}
	score, fb, degraded := mockLLM.RefineL1Text(ctx, "CISC vs RISC", "严格检查寄存器", "学生作答", 15.0, 20.0, "基准反馈")
	if degraded || score != 15.0 || fb != "基准反馈" {
		t.Fatalf("unexpected mock refinement: score=%v fb=%q degraded=%v", score, fb, degraded)
	}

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
						"content": "```json\n{\"score\": 18.5, \"feedback\": \"语义覆盖完整，仅寄存器略简略\"}\n```",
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

	score, fb, degraded = localLLM.RefineL1Text(ctx, "CISC vs RISC", "重点核查硬布线控制器", "RISC采用硬布线", 15.0, 20.0, "基准反馈")
	if degraded {
		t.Fatalf("expected degraded=false on valid response")
	}
	if score != 18.5 || !strings.Contains(fb, "语义覆盖完整") {
		t.Fatalf("unexpected refined result: score=%v fb=%q", score, fb)
	}
	if !strings.Contains(capturedPrompt, "重点核查硬布线控制器") {
		t.Fatalf("expected custom_prompt to be forwarded in user prompt, got %q", capturedPrompt)
	}

	// 3. Fallback on server error
	force500 = true
	score, fb, degraded = localLLM.RefineL1Text(ctx, "CISC vs RISC", "", "RISC", 14.0, 20.0, "基准反馈")
	if !degraded || score != 14.0 || fb != "基准反馈" {
		t.Fatalf("expected graceful degradation to baseline, got score=%v fb=%q degraded=%v", score, fb, degraded)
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
	cfg.PaddleOCRVLMockMode = true
	cfg.LLMMockMode = true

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
