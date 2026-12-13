package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"smartgrader/backend/internal/model"
)

func TestAnalyzeChecklistNormalizesItems(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"checklist_items\": [{\"label\": \"采分点A\", \"desc\": \"d1\", \"points\": 3, \"mode\": \"l1_semantic\"}, {\"label\": \"采分点B\", \"desc\": \"\", \"points\": 1, \"mode\": \"bogus\"}], \"note\": \"按标准答案拆分\"}"}}]}`))
	}))
	defer srv.Close()
	client := NewLLMClient(LLMConfig{Mode: LLMModeLocal, BaseURL: srv.URL + "/v1", ModelName: "mmpro"}, srv.Client())

	items, note, degraded := client.AnalyzeChecklist(context.Background(), RubricAnalysisInput{
		QuestionNo: "第1题", Title: "CISC 与 RISC 对比", CapabilityTier: model.TierL1Text, MaxScore: 20,
	})
	if degraded {
		t.Fatalf("expected non-degraded analysis")
	}
	if note != "按标准答案拆分" {
		t.Fatalf("unexpected note: %q", note)
	}
	if len(items) != 2 {
		t.Fatalf("expected 2 items, got %+v", items)
	}
	// 合计 4 分 → 按比例归一到满分 20：15 / 5
	if items[0].Points != 15 || items[1].Points != 5 {
		t.Fatalf("expected points scaled to 15/5, got %v / %v", items[0].Points, items[1].Points)
	}
	if items[0].ID != "a1" || items[1].ID != "a2" {
		t.Fatalf("expected stable ids a1/a2, got %v / %v", items[0].ID, items[1].ID)
	}
	// 非法 mode → 题型缺省 l1_semantic
	if items[1].Mode != "l1_semantic" {
		t.Fatalf("expected mode fallback l1_semantic, got %q", items[1].Mode)
	}
}

func TestAnalyzeChecklistDegradedPreset(t *testing.T) {
	client := NewLLMClient(LLMConfig{Mode: LLMModeLocal, BaseURL: "http://127.0.0.1:59999/v1", ModelName: "mmpro"}, nil)
	items, note, degraded := client.AnalyzeChecklist(context.Background(), RubricAnalysisInput{
		Title: "图 3.13 存储器扩展", CapabilityTier: model.TierL3CircuitDrawing, MaxScore: 25,
	})
	if !degraded {
		t.Fatalf("expected degraded on unreachable endpoint")
	}
	// L3 预置清单 5 项兜底
	if len(items) != 5 {
		t.Fatalf("expected 5 preset items, got %+v", items)
	}
	if note == "" {
		t.Fatalf("expected fallback note")
	}
}

func makeLargeTestPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: byte(x % 256), G: byte(y % 256), B: 120, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func TestAnalyzeChecklistPromptOverrideAndFallback(t *testing.T) {
	var capturedPayloads []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var p map[string]any
		_ = json.Unmarshal(b, &p)
		capturedPayloads = append(capturedPayloads, p)
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"checklist_items\":[{\"label\":\"要点1\",\"desc\":\"说明\",\"points\":10,\"mode\":\"l1_semantic\"}],\"note\":\"ok\"}"}}]}`))
	}))
	defer srv.Close()

	// 1. Custom AnalyzeRubricPrompt is appended as teacher override while preserving immutable JSON schema footer
	customClient := NewLLMClient(LLMConfig{
		Mode:                LLMModeLocal,
		BaseURL:             srv.URL + "/v1",
		ModelName:           "mmpro",
		AnalyzeRubricPrompt: "  CUSTOM-ANALYZE-SYSTEM-PROMPT  ",
	}, srv.Client())
	_, _, degraded := customClient.AnalyzeChecklist(context.Background(), RubricAnalysisInput{
		QuestionNo: "Q1", Title: "Cache 映射", CapabilityTier: model.TierL1Text, MaxScore: 10,
	})
	if degraded {
		t.Fatalf("expected non-degraded response")
	}
	if len(capturedPayloads) != 1 {
		t.Fatalf("expected 1 request, got %d", len(capturedPayloads))
	}
	msgs := capturedPayloads[0]["messages"].([]any)
	sysMsg := msgs[0].(map[string]any)
	sysContent, _ := sysMsg["content"].(string)
	if sysMsg["role"] != "system" || !strings.Contains(sysContent, "CUSTOM-ANALYZE-SYSTEM-PROMPT") {
		t.Fatalf("expected custom prompt included in system message: %+v", sysMsg)
	}
	if !strings.Contains(sysContent, analyzeChecklistJSONFooter) {
		t.Fatalf("expected immutable JSON schema footer preserved with custom prompt: %q", sysContent)
	}

	// 2. Empty/whitespace AnalyzeRubricPrompt falls back cleanly to default base prompt + JSON schema footer
	defaultClient := NewLLMClient(LLMConfig{
		Mode:                LLMModeLocal,
		BaseURL:             srv.URL + "/v1",
		ModelName:           "mmpro",
		AnalyzeRubricPrompt: "   ",
	}, srv.Client())
	_, _, degraded = defaultClient.AnalyzeChecklist(context.Background(), RubricAnalysisInput{
		QuestionNo: "Q1", Title: "Cache 映射", CapabilityTier: model.TierL1Text, MaxScore: 10,
	})
	if degraded {
		t.Fatalf("expected non-degraded response")
	}
	msgs2 := capturedPayloads[1]["messages"].([]any)
	sysMsg2 := msgs2[0].(map[string]any)
	sysContent2, _ := sysMsg2["content"].(string)
	if !strings.Contains(sysContent2, analyzeChecklistBasePrompt) || !strings.Contains(sysContent2, analyzeChecklistJSONFooter) {
		t.Fatalf("expected fallback to default system prompt with JSON schema, got %q", sysContent2)
	}
	if strings.Contains(sysContent2, "CUSTOM-ANALYZE-SYSTEM-PROMPT") {
		t.Fatalf("unexpected custom prompt in default fallback: %q", sysContent2)
	}
}

func TestAnalyzeChecklistMultimodalImageDirectAndPrepareVisionJPEG(t *testing.T) {
	var callCount int
	var captured map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callCount++
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &captured)
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"checklist_items\":[{\"label\":\"器件\",\"desc\":\"8片\",\"points\":25,\"mode\":\"ai_precheck\"}],\"note\":\"ok\"}"}}]}`))
	}))
	defer srv.Close()

	client := NewLLMClient(LLMConfig{Mode: LLMModeLocal, BaseURL: srv.URL + "/v1", ModelName: "mmpro"}, srv.Client())
	pngBytes := makeLargeTestPNG(t, 2000, 1000)

	items, _, degraded := client.AnalyzeChecklist(context.Background(), RubricAnalysisInput{
		QuestionNo:     "第4题",
		Title:          "存储器字位扩展图",
		CapabilityTier: model.TierL3CircuitDrawing,
		MaxScore:       25,
		StandardAnswer: "8片16K×4位分组连接",
		ImageBytes:     pngBytes,
	})
	if degraded || len(items) != 1 || items[0].Points != 25 {
		t.Fatalf("unexpected result: degraded=%v items=%+v", degraded, items)
	}
	if callCount != 1 {
		t.Fatalf("expected exactly 1 multimodal LLM request (no OCR), got %d", callCount)
	}

	msgs := captured["messages"].([]any)
	userMsg := msgs[1].(map[string]any)
	parts, ok := userMsg["content"].([]any)
	if !ok || len(parts) != 2 {
		t.Fatalf("expected 2 multimodal content parts, got %#v", userMsg["content"])
	}
	textPart := parts[0].(map[string]any)["text"].(string)
	if !strings.Contains(textPart, "存储器字位扩展图") || !strings.Contains(textPart, "8片16K×4位分组连接") {
		t.Fatalf("expected title and standard answer in user text, got %q", textPart)
	}
	imgURL := parts[1].(map[string]any)["image_url"].(map[string]any)["url"].(string)
	const prefix = "data:image/jpeg;base64,"
	if !strings.HasPrefix(imgURL, prefix) {
		t.Fatalf("expected jpeg data URL, got %q", imgURL[:min(len(imgURL), 40)])
	}
	decodedJPEG, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(imgURL, prefix))
	if err != nil {
		t.Fatalf("decode base64 jpeg: %v", err)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(decodedJPEG))
	if err != nil {
		t.Fatalf("expected valid JPEG bytes from PrepareVisionJPEG: %v", err)
	}
	if cfg.Width > 1536 || cfg.Height > 1536 {
		t.Fatalf("expected image resized to <=1536 long edge, got %dx%d", cfg.Width, cfg.Height)
	}
}

func TestAnalyzeChecklistNormalizationWithZeroAndNegativePoints(t *testing.T) {
	cases := []struct {
		name     string
		maxScore float64
		body     string
	}{
		{
			name:     "partial zero item [10, 10, 0] -> MaxScore 20",
			maxScore: 20,
			body:     `{"choices":[{"message":{"content":"{\"checklist_items\":[{\"label\":\"A\",\"points\":10},{\"label\":\"B\",\"points\":10},{\"label\":\"C\",\"points\":0}]}"}}]}`,
		},
		{
			name:     "all zero/negative items -> MaxScore 25",
			maxScore: 25,
			body:     `{"choices":[{"message":{"content":"{\"checklist_items\":[{\"label\":\"A\",\"points\":0},{\"label\":\"B\",\"points\":-3},{\"label\":\"C\",\"points\":0}]}"}}]}`,
		},
		{
			name:     "rounding overshoot guard [100, 0.1, 0.1, 0.1] -> MaxScore 1.0",
			maxScore: 1.0,
			body:     `{"choices":[{"message":{"content":"{\"checklist_items\":[{\"label\":\"A\",\"points\":100},{\"label\":\"B\",\"points\":0.1},{\"label\":\"C\",\"points\":0.1},{\"label\":\"D\",\"points\":0.1}]}"}}]}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			client := NewLLMClient(LLMConfig{Mode: LLMModeLocal, BaseURL: srv.URL + "/v1", ModelName: "mmpro"}, srv.Client())
			items, _, degraded := client.AnalyzeChecklist(context.Background(), RubricAnalysisInput{
				Title: "Test", CapabilityTier: model.TierL1Text, MaxScore: tc.maxScore,
			})
			if degraded {
				t.Fatalf("expected non-degraded")
			}
			sum := 0.0
			for _, it := range items {
				if it.Points <= 0 {
					t.Fatalf("expected every item Points > 0, got %+v", items)
				}
				sum += it.Points
			}
			expected := math.Round(tc.maxScore*10) / 10
			if math.Abs(math.Round(sum*10)/10-expected) > 1e-6 {
				t.Fatalf("sum = %v, want %v (items=%+v)", sum, expected, items)
			}
		})
	}
}