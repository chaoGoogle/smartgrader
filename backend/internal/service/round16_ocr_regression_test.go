package service

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestStripThinkBlocksUnicodeCaseExpansionNoPanic(t *testing.T) {
	prefix := strings.Repeat("İ", 32)
	got1 := stripThinkBlocks(prefix + "</think>1. 正确答案")
	if got1 != "1. 正确答案" {
		t.Fatalf("unexpected stripThinkBlocks result after </think>: %q", got1)
	}
	got2 := stripThinkBlocks(prefix + "答案内容<THINK>未闭合推理")
	if got2 != prefix+"答案内容" {
		t.Fatalf("unexpected stripThinkBlocks result before <THINK>: %q", got2)
	}
}

func TestOCRConfigWithDefaultsGuardsNaNAndInfTimeout(t *testing.T) {
	c1 := (OCRConfig{TimeoutSeconds: math.NaN()}).withDefaults()
	if c1.TimeoutSeconds != 120.0 {
		t.Fatalf("expected NaN TimeoutSeconds to default to 120, got %v", c1.TimeoutSeconds)
	}
	c2 := (OCRConfig{TimeoutSeconds: math.Inf(1)}).withDefaults()
	if c2.TimeoutSeconds != 120.0 {
		t.Fatalf("expected +Inf TimeoutSeconds to default to 120, got %v", c2.TimeoutSeconds)
	}
	c3 := (OCRConfig{TimeoutSeconds: 9999.0}).withDefaults()
	if c3.TimeoutSeconds != 600.0 {
		t.Fatalf("expected oversized TimeoutSeconds to clamp to 600, got %v", c3.TimeoutSeconds)
	}
}

func TestOCRClientRetriesTransientEmptyResponse(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&calls, 1)
		w.Header().Set("Content-Type", "application/json")
		if n == 1 {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "ocr-empty-1",
				"choices": []map[string]any{
					{"finish_reason": "stop", "message": map[string]any{"content": "<think>only thinking</think>"}},
				},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "ocr-ok-2",
			"choices": []map[string]any{
				{"finish_reason": "stop", "message": map[string]any{"content": "1. 原码一位乘\r2. 最终结果"}},
			},
		})
	}))
	defer srv.Close()

	client := NewOCRClient(OCRConfig{
		BaseURL:          srv.URL,
		ModelName:        "test-vlm",
		MaxRetries:       1,
		RetryBackoffBase: 5 * time.Millisecond,
	}, srv.Client())

	resp, err := client.ParseImageBytes(context.Background(), []byte("stub-bytes"), "")
	if err != nil {
		t.Fatalf("expected retry to succeed after transient empty OCR, got err: %v", err)
	}
	if atomic.LoadInt32(&calls) != 2 {
		t.Fatalf("expected 2 attempts, got %d", calls)
	}
	if len(resp.Pages) != 1 || resp.Pages[0].MarkdownText != "1. 原码一位乘\n2. 最终结果" {
		t.Fatalf("unexpected OCR markdown text: %+v", resp.Pages)
	}
}

func TestOCRHealthCheckIgnoresWhitespaceModelIDs(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{
				{"id": "   "},
				{"id": " qwen3-vl "},
			},
		})
	}))
	defer srv.Close()

	client := NewOCRClient(OCRConfig{
		BaseURL:        srv.URL,
		ModelName:      "qwen3-vl",
		TimeoutSeconds: 5,
	}, srv.Client())

	res := client.HealthCheck(context.Background())
	if ok, _ := res["ok"].(bool); !ok {
		t.Fatalf("expected HealthCheck ok=true for trimmed model ID, got %+v", res)
	}
	models, _ := res["models"].([]string)
	if len(models) != 1 || models[0] != "qwen3-vl" {
		t.Fatalf("expected 1 trimmed model, got %+v", models)
	}
}
