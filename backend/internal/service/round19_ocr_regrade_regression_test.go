package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestOCRResolveModelName_SkipsLeadingWhitespaceEntries(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/models") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"id":"   "},{"id":" qwen3-vl-local "}]}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	client := NewOCRClient(OCRConfig{
		BaseURL:        srv.URL,
		ModelName:      "",
		TimeoutSeconds: 5,
	}, srv.Client())

	got := client.resolveModelName(context.Background())
	if got != "qwen3-vl-local" {
		t.Fatalf("期望跳过空白项后选中 qwen3-vl-local，实际 %q", got)
	}
}

func TestOCRPostOpenAIVision_ReturnsContextCanceledDuringBackoff(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":"busy"}`))
		go func() {
			time.Sleep(15 * time.Millisecond)
			cancel()
		}()
	}))
	defer srv.Close()

	client := NewOCRClient(OCRConfig{
		BaseURL:          srv.URL,
		ModelName:        "test-vlm",
		TimeoutSeconds:   5,
		MaxRetries:       2,
		RetryBackoffBase: 500 * time.Millisecond,
	}, srv.Client())

	_, err := client.ParseImageBytes(ctx, []byte("stub"), "2025001")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("重试退避期间取消上下文应返回 context.Canceled，实际 %v", err)
	}
}

func TestLLMExtractL2VerticalSteps_RestoringDivPromptUsesZeroBasedSteps(t *testing.T) {
	var capturedSystemPrompt string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		for _, m := range req.Messages {
			if m.Role == "system" {
				capturedSystemPrompt = m.Content
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"steps\":[{\"step\":0,\"quotient_bit\":\"0\",\"remainder\":\"11110\"}],\"final_quotient\":\"+0.1101\"}"}}]}`))
	}))
	defer srv.Close()

	llm := NewLLMClient(LLMConfig{
		BaseURL:     srv.URL,
		ModelName:      "test-llm",
		TimeoutSeconds: 5,
	}, srv.Client())

	ext, ok := llm.ExtractL2VerticalSteps(context.Background(), "restoring_div", nil, "商位 0 余数 11110")
	if !ok || ext == nil || len(ext.Steps) != 1 {
		t.Fatalf("期望成功抽取恢复余数除法步骤，实际 ok=%v ext=%+v", ok, ext)
	}
	if !strings.Contains(capturedSystemPrompt, `"step": 0`) {
		t.Fatalf("restoring_div 抽取提示词必须明确从 step=0 开始，实际: %s", capturedSystemPrompt)
	}
}
