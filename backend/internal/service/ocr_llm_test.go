package service

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"smartgrader/backend/internal/model"
)

// stubRoundTripper records request bodies and replies with a canned chat payload.
type stubRoundTripper struct {
	body string
	seen []string
}

func (s *stubRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	b, _ := io.ReadAll(r.Body)
	s.seen = append(s.seen, string(b))
	return &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader(s.body)),
		Header:     make(http.Header),
		Request:    r,
	}, nil
}

func TestOcrClientSystemPromptOverride(t *testing.T) {
	st := &stubRoundTripper{body: `{"id":"x","choices":[{"message":{"content":"ok"}}]}`}
	client := NewOCRClient(OCRConfig{
		Mode:         ModeOpenAIVision,
		BaseURL:      "http://localhost:1234/v1",
		ModelName:    "mmpro",
		SystemPrompt: "CUSTOM-OCR-PROMPT",
	}, &http.Client{Transport: st})
	if _, err := client.ParseImageBytes(context.Background(), []byte("mock-bytes"), "202601"); err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(st.seen) == 0 || !strings.Contains(st.seen[0], "CUSTOM-OCR-PROMPT") {
		t.Fatalf("system prompt not forwarded: %v", st.seen)
	}
	if strings.Contains(st.seen[0], OpenAIVisionSystemPrompt) {
		t.Fatalf("default prompt should be overridden by config")
	}
}

func TestOcrClientSystemPromptExactReplacementAndFallback(t *testing.T) {
	// 1. Non-empty SystemPrompt with whitespace is trimmed and completely replaces OpenAIVisionSystemPrompt
	st := &stubRoundTripper{body: `{"id":"x","choices":[{"message":{"content":"ok"}}]}`}
	custom := NewOCRClient(OCRConfig{
		Mode:         ModeOpenAIVision,
		BaseURL:      "http://localhost:1234/v1",
		ModelName:    "mmpro",
		SystemPrompt: "  ONLY-THIS-OCR-PROMPT  ",
	}, &http.Client{Transport: st})
	if _, err := custom.ParseImageBytes(context.Background(), []byte("mock-bytes"), "202601"); err != nil {
		t.Fatalf("parse custom: %v", err)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(st.seen[0]), &payload); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	msgs := payload["messages"].([]any)
	sysMsg := msgs[0].(map[string]any)
	if sysMsg["role"] != "system" || sysMsg["content"] != "ONLY-THIS-OCR-PROMPT" {
		t.Fatalf("expected exact custom system prompt, got %+v", sysMsg)
	}
	if strings.Contains(sysMsg["content"].(string), "中文手写与印刷体 OCR") {
		t.Fatalf("default OCR prompt leaked into custom system message")
	}

	// 2. Empty/whitespace SystemPrompt falls back to OpenAIVisionSystemPrompt
	st2 := &stubRoundTripper{body: `{"id":"y","choices":[{"message":{"content":"ok"}}]}`}
	fallback := NewOCRClient(OCRConfig{
		Mode:         ModeOpenAIVision,
		BaseURL:      "http://localhost:1234/v1",
		ModelName:    "mmpro",
		SystemPrompt: "   ",
	}, &http.Client{Transport: st2})
	if _, err := fallback.ParseImageBytes(context.Background(), []byte("mock-bytes"), "202601"); err != nil {
		t.Fatalf("parse fallback: %v", err)
	}
	var payload2 map[string]any
	if err := json.Unmarshal([]byte(st2.seen[0]), &payload2); err != nil {
		t.Fatalf("unmarshal payload2: %v", err)
	}
	msgs2 := payload2["messages"].([]any)
	sysMsg2 := msgs2[0].(map[string]any)
	if sysMsg2["role"] != "system" || sysMsg2["content"] != OpenAIVisionSystemPrompt {
		t.Fatalf("expected OpenAIVisionSystemPrompt fallback, got %+v", sysMsg2)
	}
}

func TestGradeL2FreeformFallsBackToLLM(t *testing.T) {
	st := &stubRoundTripper{body: `{"choices":[{"message":{"content":"{\"score\": 16, \"feedback\": \"semantic ok\"}"}}]}`}
	llm := NewLLMClient(
		LLMConfig{Mode: LLMModeLocal, BaseURL: "http://localhost:1234/v1", ModelName: "mmpro"},
		&http.Client{Transport: st},
	)
	q := &model.AssignmentQuestion{Title: "识别竖式和公式", MaxScore: 20}
	freeform := "3.17 [x×y] 原 = 1.10001111\nX×Y = -0.10001111\n3.18 [x×y] 补 = 1.11000100"
	out := gradeL2BinaryVertical(context.Background(), q, freeform, llm)
	if out.Score != 16 {
		t.Fatalf("fallback score = %v, want 16", out.Score)
	}
	if fb, _ := out.Diff["llm_fallback"].(bool); !fb {
		t.Fatalf("diff llm_fallback missing: %+v", out.Diff)
	}
}

func TestGradeL2StructuredStepsStayDeterministic(t *testing.T) {
	st := &stubRoundTripper{body: `{}`}
	llm := NewLLMClient(
		LLMConfig{Mode: LLMModeLocal, BaseURL: "http://localhost:1234/v1", ModelName: "mmpro"},
		&http.Client{Transport: st},
	)
	q := &model.AssignmentQuestion{
		Title:          "原码一位乘",
		MaxScore:       30,
		VerifierParams: map[string]any{"x": "+0.1101", "y": "+0.1011"},
	}
	text := "第1轮: y=1 +X 001101 -> 右移 000110 | 1101 | 1(丢)\n" +
		"第2轮: y=1 +X 010011 -> 右移 001001 | 1110 | 1(丢)\n" +
		"第3轮: y=0 +0 001011 -> 右移 000101 | 1111 | 0(丢)\n" +
		"第4轮: y=1 +X 010010 -> 右移 001001 | 0111 | 1(丢)\n" +
		"符号位 = X0 ⊕ Y0 = 0 ⊕ 0 = 0；X·Y = +0.10010111"
	out := gradeL2BinaryVertical(context.Background(), q, text, llm)
	if len(st.seen) != 0 {
		t.Fatalf("deterministic path must not call LLM, got %d calls", len(st.seen))
	}
	if out.Score <= 0 {
		t.Fatalf("verifier score = %v, want > 0", out.Score)
	}
}
