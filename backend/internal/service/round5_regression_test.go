package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"smartgrader/backend/internal/model"
)

func TestRound5_FindEvidenceSnippetUnicodeCaseLengthChangeNoPanic(t *testing.T) {
	// 土耳其语 İ (2字节) -> strings.ToLower 后变为 i + U+0307 (3字节)，bestIdx 可能超过原串 len(text)
	text := strings.Repeat("İ", 40) + " cache"
	got := findEvidenceSnippet(text, []string{"cache"})
	if !strings.Contains(strings.ToLower(got), "cache") {
		t.Fatalf("expected snippet containing 'cache', got %q", got)
	}
}

func TestRound5_LLMResolveModelNameCacheIsolatedByAPIKey(t *testing.T) {
	modelProbeMu.Lock()
	modelProbeCache = map[string]modelProbeCacheEntry{}
	modelProbeMu.Unlock()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		if auth == "Bearer key-one" {
			_, _ = w.Write([]byte(`{"data":[{"id":"model-one"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"model-two"}]}`))
	}))
	defer srv.Close()

	c1 := NewLLMClient(LLMConfig{BaseURL: srv.URL + "/v1", APIKey: "key-one"}, srv.Client())
	c2 := NewLLMClient(LLMConfig{BaseURL: srv.URL + "/v1", APIKey: "key-two"}, srv.Client())

	if m := c1.resolveModelName(context.Background()); m != "model-one" {
		t.Fatalf("expected model-one for key-one, got %q", m)
	}
	if m := c2.resolveModelName(context.Background()); m != "model-two" {
		t.Fatalf("expected model-two for key-two, got %q", m)
	}
}

func TestRound5_GradeL2LLMFallbackSetsAttentionReasonAndUncertain(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"score\":20,\"feedback\":\"步骤模糊\",\"relevant\":true,\"uncertain\":true,\"matched_dimensions\":[],\"missed_dimensions\":[]}"}}]}`))
	}))
	defer srv.Close()

	client := NewLLMClient(LLMConfig{BaseURL: srv.URL + "/v1", ModelName: "mock"}, srv.Client())
	q := &model.AssignmentQuestion{Title: "原码一位乘", MaxScore: 20}
	out, ok := gradeL2LLMFallback(context.Background(), q, "模糊作答", client)
	if !ok {
		t.Fatalf("expected gradeL2LLMFallback ok=true")
	}
	if !out.NeedsAttention {
		t.Fatalf("expected NeedsAttention=true when uncertain=true")
	}
	if strings.TrimSpace(out.AttentionReason) == "" {
		t.Fatalf("expected non-empty AttentionReason when NeedsAttention=true")
	}
}

func TestRound5_ParseRestoringDivPrecompiledRegex(t *testing.T) {
	steps, finalQ := parseRestoringDiv("第1步 1 | 0101\n第2步 商位=0 余数=1010\n最终商=+0.1011")
	if len(steps) != 2 {
		t.Fatalf("expected 2 steps, got %d", len(steps))
	}
	if finalQ != "+0.1011" {
		t.Fatalf("expected finalQ=+0.1011, got %q", finalQ)
	}
}
