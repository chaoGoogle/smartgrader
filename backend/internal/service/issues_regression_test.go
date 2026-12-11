package service

import (
	"context"
	"encoding/json"
	"image/color"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/xuri/excelize/v2"

	"smartgrader/backend/internal/config"
	"smartgrader/backend/internal/db"
	"smartgrader/backend/internal/model"
	"smartgrader/backend/internal/verifiers"
)

// TestIssue1_OCRFailureMarksOCRFailedWithoutMockFallback 验证生产路径（AllowMockOCR=false）下
// OCR 全部页失败时绝不静默注入 Mock 假答卷，而是将提交标为 ocr_failed 且不写假转写。
func TestIssue1_OCRFailureMarksOCRFailedWithoutMockFallback(t *testing.T) {
	ctx := context.Background()
	conn, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer conn.Close()

	storageDir := t.TempDir()
	asset, _, err := IngestImage(conn, 1, storageDir, makeTestPNG(t, 200, 200, color.RGBA{R: 255, G: 255, B: 255, A: 255}), "blank.png", 10*1024*1024)
	if err != nil {
		t.Fatalf("ingest: %v", err)
	}
	res, _ := conn.Exec(`INSERT INTO assignments (title, course_name, total_score) VALUES ('测试', '计组', 20)`)
	aid, _ := res.LastInsertId()
	_, _ = conn.Exec(`INSERT INTO assignment_questions (assignment_id, order_index, question_no, title, capability_tier, max_score) VALUES (?, 1, 'Q1', 'CISC 与 RISC 对比', 'L1_TEXT', 20)`, aid)
	pagesJSON, _ := json.Marshal([]int64{asset.ID})
	sRes, _ := conn.Exec(`INSERT INTO submissions (assignment_id, student_no, student_name, page_image_ids_json) VALUES (?, '202601', '张三', ?)`, aid, string(pagesJSON))
	subID, _ := sRes.LastInsertId()

	cfg := config.Load()
	cfg.StorageDir = storageDir
	cfg.AllowMockOCR = false
	cfg.LLMAPIBaseURL = "http://127.0.0.1:59998/v1"
	cfg.LLMModelName = "test-vlm"

	ocrCli := NewOCRClient(OCRConfig{
		BaseURL:           cfg.LLMAPIBaseURL,
		ModelName:         cfg.LLMModelName,
		TimeoutSeconds:    2,
		MaxRetries:        0,
		AllowMockFallback: false,
	}, nil)

	graded, err := GradeAssignmentConcurrently(ctx, conn, cfg, storageDir, aid, nil, ocrCli, nil)
	if err == nil || graded != 0 {
		t.Fatalf("expected OCR failure with graded=0, got graded=%d err=%v", graded, err)
	}

	var status string
	var draftTotal float64
	if err := conn.QueryRow(`SELECT review_status, ai_draft_total FROM submissions WHERE id = ?`, subID).Scan(&status, &draftTotal); err != nil {
		t.Fatalf("query sub: %v", err)
	}
	if status != model.StatusOCRFailed {
		t.Fatalf("expected review_status=ocr_failed, got %q", status)
	}
	if draftTotal != 0 {
		t.Fatalf("expected ai_draft_total=0 on ocr_failed, got %v", draftTotal)
	}

	var extractedRaw string
	if err := conn.QueryRow(`SELECT extracted_content_json FROM submission_question_grades WHERE submission_id = ?`, subID).Scan(&extractedRaw); err != nil {
		t.Fatalf("query grade: %v", err)
	}
	if strings.Contains(extractedRaw, "CISC") || !strings.Contains(extractedRaw, "ocr_error") {
		t.Fatalf("must not write fake mock transcript, must record ocr_error: %s", extractedRaw)
	}
}

// TestIssue2_TitleRelevantAndLLMOverride 验证 LLM 判定 relevant=true 时不被字面 2-gram 误杀，
// 且 titleRelevant 纳入 item.Desc 并过滤停用词。
func TestIssue2_TitleRelevantAndLLMOverride(t *testing.T) {
	q := &model.AssignmentQuestion{
		Title:          "说明以下原因并计算结果",
		CapabilityTier: model.TierL1Text,
		ChecklistItems: []model.ChecklistItem{
			{ID: "a1", Label: "要点1", Desc: "局部性原理与命中率提升", Points: 10, Mode: "l1_semantic"},
		},
	}
	// 仅命中停用词 "计算" / "说明" / "原因" 不应误放过
	if titleRelevant(q, "计算并说明以下原因") {
		t.Fatalf("stopwords alone should not pass titleRelevant")
	}
	// 命中 item.Desc 中的 "局部性" 应通过
	if !titleRelevant(q, "程序具有时间局部性和空间局部性") {
		t.Fatalf("expected item.Desc keywords to pass titleRelevant")
	}
	// 当 LLM 已判定 llm_relevant=true 时，shouldApplyTitleRelevanceGate 必须返回 false
	out := gradeOutcome{
		Score: 10,
		Diff:  map[string]any{"llm_relevant": true, "relevance_passed": true},
	}
	if shouldApplyTitleRelevanceGate(q, out) {
		t.Fatalf("shouldApplyTitleRelevanceGate must not override llm_relevant=true")
	}
}

// TestIssue3_QuestionSplitMarkdownChineseSubNoAndParagraphs 验证 Markdown/中文题号/括号/子题号/空行切段。
func TestIssue3_QuestionSplitMarkdownChineseSubNoAndParagraphs(t *testing.T) {
	// 1. Markdown + 中文题号 + 括号 + 方括号
	qs := []model.AssignmentQuestion{
		{QuestionNo: "1"},
		{QuestionNo: "2"},
		{QuestionNo: "3"},
		{QuestionNo: "4"},
	}
	mdText := "### **第一题**\nCISC 与 RISC 对比\n\n**（二）**\nCache 映射地址\n\n【3】\n原码一位乘\n\n(4)\n存储器扩展"
	slices := splitQuestionTexts(qs, []ParsingBlock{{BlockContent: mdText}}, mdText)
	for i, want := range []string{"CISC", "Cache", "原码", "存储器"} {
		if !slices[i].Matched || !strings.Contains(slices[i].Text, want) {
			t.Fatalf("Q%d split failed: matched=%v text=%q want=%q", i+1, slices[i].Matched, slices[i].Text, want)
		}
	}

	// 2. 子题号 3.1 / 3.2 不碰撞
	subQs := []model.AssignmentQuestion{
		{QuestionNo: "3.1"},
		{QuestionNo: "3.2"},
	}
	subText := "3.1 缓存组相联计算结果 148K位\n3.2 替换策略选择 LRU"
	subSlices := splitQuestionTexts(subQs, []ParsingBlock{{BlockContent: subText}}, subText)
	if !subSlices[0].Matched || !strings.Contains(subSlices[0].Text, "148K") || strings.Contains(subSlices[0].Text, "LRU") {
		t.Fatalf("sub-question 3.1 collided: %+v", subSlices[0])
	}
	if !subSlices[1].Matched || !strings.Contains(subSlices[1].Text, "LRU") {
		t.Fatalf("sub-question 3.2 failed: %+v", subSlices[1])
	}

	// 3. 零锚点单块多题按空行段落拆分，不再全部塌缩到第 1 题
	noAnchor := "第一段关于指令集的回答\n\n第二段关于 Cache 容量的回答"
	paraSlices := splitQuestionTexts(qs[:2], []ParsingBlock{{BlockContent: noAnchor}}, noAnchor)
	if !strings.Contains(paraSlices[0].Text, "第一段") || !strings.Contains(paraSlices[1].Text, "第二段") {
		t.Fatalf("zero-anchor paragraph split failed: q0=%q q1=%q", paraSlices[0].Text, paraSlices[1].Text)
	}
}

// TestIssue4_StripThinkBlocksAndExtractLastValidJSON 验证 <think> 剥离与含 LaTeX 的 JSON 提取。
func TestIssue4_StripThinkBlocksAndExtractLastValidJSON(t *testing.T) {
	rawOCR := "<think>让我仔细看图，这里有 \\frac{1}{2} 的草稿</think>\n1. RISC 定长指令\n2. Cache 148K位"
	cleaned := extractOpenAIMessageText(rawOCR)
	if strings.Contains(cleaned, "<think>") || strings.Contains(cleaned, "草稿") {
		t.Fatalf("think block not stripped: %q", cleaned)
	}
	if !strings.Contains(cleaned, "RISC 定长指令") {
		t.Fatalf("actual content lost: %q", cleaned)
	}

	// 未闭合 <think> 尾部保护与孤立 </think> 前缀保护
	if got := stripThinkBlocks("思考过程...</think>最终正文"); got != "最终正文" {
		t.Fatalf("orphan </think> failed: %q", got)
	}
	if got := stripThinkBlocks("<think>截断的思考过程未闭合"); got != "" {
		t.Fatalf("unclosed <think> should strip to empty, got %q", got)
	}

	// LLM 输出包含思考块与 LaTeX 花括号，末尾是合法 JSON
	rawLLM := "<think>根据公式 \\frac{1}{2}，先给个草稿 {bad json}</think>\n综合分析如下：\n{\"score\": 18.5, \"feedback\": \"准确\", \"relevant\": true}"
	parsed, err := extractJSONObject(rawLLM)
	if err != nil {
		t.Fatalf("extractJSONObject failed: %v", err)
	}
	if safeFloat(parsed["score"], 0) != 18.5 {
		t.Fatalf("unexpected score: %+v", parsed)
	}
}

// TestIssue5_CacheRegexAndLLMStructuredExtraction 验证 Cache 右侧等号提取、同义标签及 LLM 结构化抽取对接确定性验算器。
func TestIssue5_CacheRegexAndLLMStructuredExtraction(t *testing.T) {
	// 1. 正则修复：等号右侧最终结果 + 空格 + 同义标签（主存标记/块内偏移）
	cacheText := "主存标记 18位，Cache行号 10位，块内偏移 4位。标记项 = 18 + 1 + 1 = 20 位，总容量 = 128K位 + 20K位 = 148K位。"
	qCache := &model.AssignmentQuestion{
		CapabilityTier:        model.TierL1DiagramCalc,
		MaxScore:              25,
		DiagramAsScoringPoint: true,
		VerifierParams: map[string]any{
			"main_memory_bytes":     "4GB",
			"cache_data_bytes":      "16KB",
			"block_size_bytes":      16,
			"write_policy":          "write_back",
			"has_valid_bit":         true,
			"replacement_algo_bits": 0,
		},
	}
	out := gradeL1DiagramCalc(context.Background(), qCache, cacheText, nil)
	if out.Score != 25 {
		t.Fatalf("expected full score 25 from fixed Cache regex, got %v (diff=%+v)", out.Score, out.Diff)
	}

	// 2. 多行手写 L2 竖式通过 LLM 结构化抽取对接确定性 Go 验算器
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{
				"content": `{"steps":[` +
					`{"step":1,"operation":"+X","sum_after_add":"001101","shifted_partial_product":"000110","shifted_multiplier_low":"1101"},` +
					`{"step":2,"operation":"+X","sum_after_add":"010011","shifted_partial_product":"001001","shifted_multiplier_low":"1110"},` +
					`{"step":3,"operation":"+0","sum_after_add":"001001","shifted_partial_product":"000100","shifted_multiplier_low":"1111"},` +
					`{"step":4,"operation":"+X","sum_after_add":"010001","shifted_partial_product":"001000","shifted_multiplier_low":"1111"}` +
					`],"final_sign_bit":"0","final_product":"+0.10001111"}`,
			}}},
		})
	}))
	defer srv.Close()

	plugin := verifiers.SignMagMulPluginID
	qL2 := &model.AssignmentQuestion{
		Title:          "原码一位乘",
		CapabilityTier: model.TierL2BinaryVertical,
		MaxScore:       30,
		VerifierPlugin: &plugin,
		VerifierParams: map[string]any{"x": "+0.1101", "y": "+0.1011", "guard_bits": 2},
	}
	llmCli := NewLLMClient(LLMConfig{BaseURL: srv.URL + "/v1", ModelName: "test-llm"}, nil)
	// 手写多行无 "|" 分隔符，正则无法匹配，必须走 LLM 结构化抽取 + Go 确定性验算
	handwrittenL2 := "先算 00.0000 加 00.1101 得 00.1101 右移\n再加一次右移\n最后乘积 +0.10010111"
	l2Out := gradeL2BinaryVertical(context.Background(), qL2, handwrittenL2, llmCli)
	if l2Out.Score != 30 || l2Out.Diff["plugin_id"] != verifiers.SignMagMulPluginID {
		t.Fatalf("expected deterministic verifier score 30 via LLM extraction, got score=%v diff=%+v", l2Out.Score, l2Out.Diff)
	}
}

// TestIssue6_L3MultimodalVLMPrecheck 验证 L3 画图题调用多模态 VLM 核查裁切手绘图且保留 human_visual 未勾选。
func TestIssue6_L3MultimodalVLMPrecheck(t *testing.T) {
	var sawImageParts int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Content any `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if len(body.Messages) >= 2 {
			if parts, ok := body.Messages[1].Content.([]any); ok {
				for _, p := range parts {
					if m, ok := p.(map[string]any); ok && m["type"] == "image_url" {
						atomic.AddInt32(&sawImageParts, 1)
					}
				}
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{
				"content": `{"items":[{"id":"c1","checked":true,"reason":"VLM清晰看到8片芯片"},{"id":"c2","checked":false,"reason":"未画出译码器"}]}`,
			}}},
		})
	}))
	defer srv.Close()

	conn, _ := db.Open(":memory:")
	defer conn.Close()
	storageDir := t.TempDir()
	studentAsset, _, _ := IngestImage(conn, 1, storageDir, makeTestPNG(t, 200, 200, color.RGBA{R: 200, G: 200, B: 200, A: 255}), "stu.png", 10*1024*1024)
	refAsset, _, _ := IngestImage(conn, 1, storageDir, makeTestPNG(t, 200, 200, color.RGBA{R: 180, G: 180, B: 180, A: 255}), "ref.png", 10*1024*1024)

	refID := refAsset.ID
	q := &model.AssignmentQuestion{
		ID:               4,
		Title:            "存储器扩展电路图",
		CapabilityTier:   model.TierL3CircuitDrawing,
		MaxScore:         25,
		ReferenceImageID: &refID,
		ChecklistItems: []model.ChecklistItem{
			{ID: "c1", Label: "芯片数量", Desc: "8片16K×4", Points: 5, Mode: "ai_precheck"},
			{ID: "c2", Label: "译码器", Desc: "2/4译码器", Points: 5, Mode: "ai_precheck"},
			{ID: "c3", Label: "连线", Desc: "片选线连线", Points: 15, Mode: "human_visual"},
		},
	}
	llmCli := NewLLMClient(LLMConfig{BaseURL: srv.URL + "/v1", ModelName: "test-vlm"}, nil)
	out := gradeL3CircuitDrawing(context.Background(), conn, llmCli, q, "", studentAsset, nil, 0, 0, storageDir, 1)

	if atomic.LoadInt32(&sawImageParts) != 2 {
		t.Fatalf("expected 2 images (student crop + reference) sent to VLM, got %d", sawImageParts)
	}
	if out.Diff["vlm_visual_precheck"] != true {
		t.Fatalf("expected vlm_visual_precheck=true, got %+v", out.Diff)
	}
	if out.Score != 5.0 {
		t.Fatalf("expected draft score 5.0 (c1 checked, c2 unchecked, c3 human_visual unchecked), got %v", out.Score)
	}
	if out.CroppedDiagramPath == nil || filepath.IsAbs(*out.CroppedDiagramPath) {
		t.Fatalf("expected portable relative cropped_diagram_path, got %v", out.CroppedDiagramPath)
	}
}

// TestIssue9_LLMRetriesAndMaxTokens 验证 LLM 请求携带 max_tokens、5xx 退避重试与 JSON 纠错重试。
func TestIssue9_LLMRetriesAndMaxTokens(t *testing.T) {
	var calls int32
	var sawMaxTokens float64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&calls, 1)
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if mt, ok := body["max_tokens"].(float64); ok {
			sawMaxTokens = mt
		}
		if n == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("transient 500"))
			return
		}
		if n == 2 {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{{"message": map[string]any{"content": "这不是 JSON"}}},
			})
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": `{"score": 19, "feedback": "重试成功", "relevant": true}`}}},
		})
	}))
	defer srv.Close()

	cli := NewLLMClient(LLMConfig{
		BaseURL:          srv.URL + "/v1",
		ModelName:        "local-llm",
		MaxTokens:        1024,
		MaxRetries:       2,
		RetryBackoffBase: 5,
	}, nil)
	res := cli.RefineL1Text(context.Background(), "题", "", "", "答", 10, 20, "base", nil)
	if res.Degraded || res.Score != 19 {
		t.Fatalf("expected retry success with score 19, got %+v", res)
	}
	if atomic.LoadInt32(&calls) != 3 {
		t.Fatalf("expected 3 attempts (500 -> invalid JSON -> valid JSON), got %d", calls)
	}
	if sawMaxTokens != 1024 {
		t.Fatalf("expected max_tokens=1024, got %v", sawMaxTokens)
	}
	if config.DefaultLLMTimeoutSeconds < 120 {
		t.Fatalf("expected DefaultLLMTimeoutSeconds >= 120, got %v", config.DefaultLLMTimeoutSeconds)
	}
}

// TestIssue11_OCRCacheAndModelsProbeCache 验证 /models 探针缓存与 ocr_cache 复用。
func TestIssue11_OCRCacheAndModelsProbeCache(t *testing.T) {
	var modelsHits int32
	var ocrHits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1/models" {
			atomic.AddInt32(&modelsHits, 1)
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{{"id": "auto-vlm"}}})
			return
		}
		atomic.AddInt32(&ocrHits, 1)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":      "ocr-1",
			"choices": []map[string]any{{"message": map[string]any{"content": "1. CISC 变长微程序，RISC 定长硬布线"}}},
		})
	}))
	defer srv.Close()

	conn, _ := db.Open(":memory:")
	defer conn.Close()
	storageDir := t.TempDir()
	asset, _, _ := IngestImage(conn, 1, storageDir, makeTestPNG(t, 120, 120, color.RGBA{R: 255, G: 255, B: 255, A: 255}), "p.png", 10*1024*1024)

	cli := NewOCRClient(OCRConfig{BaseURL: srv.URL + "/v1", ModelName: ""}, nil)
	ctx := context.Background()

	// 第一次 OCR：命中 /models 1 次 + /chat/completions 1 次并写入 ocr_cache
	if _, err := parseSubmissionPageImage(ctx, conn, storageDir, cli, asset, "01", true); err != nil {
		t.Fatalf("first ocr failed: %v", err)
	}
	// 第二次 OCR（useCache=true）：命中缓存，不调用 /chat/completions 且不重复探测 /models
	if _, err := parseSubmissionPageImage(ctx, conn, storageDir, cli, asset, "01", true); err != nil {
		t.Fatalf("cached ocr failed: %v", err)
	}
	if atomic.LoadInt32(&ocrHits) != 1 {
		t.Fatalf("expected 1 live OCR hit due to ocr_cache, got %d", ocrHits)
	}
	// 第三次 OCR（useCache=false, forceOCR）：绕过缓存，但仍复用 /models 缓存
	if _, err := parseSubmissionPageImage(ctx, conn, storageDir, cli, asset, "01", false); err != nil {
		t.Fatalf("forced ocr failed: %v", err)
	}
	if atomic.LoadInt32(&ocrHits) != 2 {
		t.Fatalf("expected 2 live OCR hits after forceOCR, got %d", ocrHits)
	}
	if atomic.LoadInt32(&modelsHits) != 1 {
		t.Fatalf("expected /models probed only once (cached), got %d", modelsHits)
	}
}

// TestIssue8_13_14_LocksConfirmedProtectionExcelMissingAndImageOpts 验证原子进度锁、已终审保护、缺交名单导出与图像配置项。
func TestIssue8_13_14_LocksConfirmedProtectionExcelMissingAndImageOpts(t *testing.T) {
	// Issue #8: TryStartGradeProgress 原子互斥
	if !TryStartGradeProgress(99901, 5) {
		t.Fatalf("first TryStartGradeProgress should succeed")
	}
	if TryStartGradeProgress(99901, 5) {
		t.Fatalf("concurrent TryStartGradeProgress must fail while running")
	}
	FinishGradeProgress(99901)
	if !TryStartGradeProgress(99901, 5) {
		t.Fatalf("TryStartGradeProgress should succeed after FinishGradeProgress")
	}
	FinishGradeProgress(99901)

	// Issue #14: ImageIngestOptions 生效（像素上限 + 边长缩放）
	conn, _ := db.Open(":memory:")
	defer conn.Close()
	storageDir := t.TempDir()
	bigImg := makeTestPNG(t, 400, 300, color.RGBA{R: 100, G: 120, B: 140, A: 255})
	if _, _, err := IngestImageWithOptions(conn, 1, storageDir, bigImg, "too_many_px.png", 10*1024*1024, ImageIngestOptions{
		MaxImagePixels: 1000,
	}); err == nil {
		t.Fatalf("expected MaxImagePixels rejection")
	}
	scaled, _, err := IngestImageWithOptions(conn, 1, storageDir, bigImg, "scaled.png", 10*1024*1024, ImageIngestOptions{
		MaxImagePixels: 40_000_000,
		ArchiveMaxEdge: 100,
		OCRMaxEdge:     80,
		PreviewMaxEdge: 60,
		ThumbMaxEdge:   32,
	})
	if err != nil {
		t.Fatalf("IngestImageWithOptions failed: %v", err)
	}
	if scaled.Width != 100 {
		t.Fatalf("expected ArchiveMaxEdge=100 to scale width to 100, got %d", scaled.Width)
	}

	// Issue #14: ExportAssignmentExcel 包含缺交名单与正确的 pending_ocr 状态文案
	rosterJSON, _ := json.Marshal([]model.RosterEntry{
		{StudentNo: "202601", StudentName: "已交生"},
		{StudentNo: "202602", StudentName: "缺交生", Note: "请假"},
	})
	aRes, _ := conn.Exec(`INSERT INTO assignments (title, course_name, total_score, roster_json) VALUES ('期中作业', '计组', 20, ?)`, string(rosterJSON))
	aid, _ := aRes.LastInsertId()
	_, _ = conn.Exec(`INSERT INTO assignment_questions (assignment_id, order_index, question_no, title, capability_tier, max_score) VALUES (?, 1, 'Q1', '简答', 'L1_TEXT', 20)`, aid)
	_, _ = conn.Exec(`INSERT INTO submissions (assignment_id, student_no, student_name, review_status) VALUES (?, '202601', '已交生', 'pending_ocr')`, aid)

	xlsxBytes, _, err := ExportAssignmentExcel(conn, aid, false)
	if err != nil {
		t.Fatalf("ExportAssignmentExcel failed: %v", err)
	}
	f, err := excelize.OpenReader(strings.NewReader(string(xlsxBytes)))
	if err != nil {
		t.Fatalf("open xlsx: %v", err)
	}
	defer f.Close()
	statusCell, _ := f.GetCellValue("成绩总表", "F4")
	if statusCell != "待批改(未OCR)" {
		t.Fatalf("expected pending_ocr label '待批改(未OCR)', got %q", statusCell)
	}
	missingName, _ := f.GetCellValue("缺交名单", "B2")
	if missingName != "缺交生" {
		t.Fatalf("expected missing student '缺交生' in 缺交名单 sheet, got %q", missingName)
	}

	// Issue #14: CleanupOrphanImages 删除无引用磁盘文件
	archiveAbs := ResolveStoragePath(storageDir, scaled.ArchivePath)
	if _, err := os.Stat(archiveAbs); err != nil {
		t.Fatalf("expected archive file before cleanup: %v", err)
	}
	removed := CleanupOrphanImages(conn, storageDir, []int64{scaled.ID}, nil)
	if removed == 0 {
		t.Fatalf("expected orphan asset to be cleaned up")
	}
	if _, err := os.Stat(archiveAbs); !os.IsNotExist(err) {
		t.Fatalf("expected archive file removed after cleanup, got err=%v", err)
	}
}
