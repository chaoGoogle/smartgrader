package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNormalizeOpenAIBaseURL(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"http://127.0.0.1:1234", "http://127.0.0.1:1234/v1"},
		{"http://127.0.0.1:1234/", "http://127.0.0.1:1234/v1"},
		{"http://127.0.0.1:1234/v1", "http://127.0.0.1:1234/v1"},
		{"http://127.0.0.1:1234/v1/", "http://127.0.0.1:1234/v1"},
		{"http://127.0.0.1:1234/v1/chat/completions", "http://127.0.0.1:1234/v1"},
		{"http://127.0.0.1:1234/v1/models", "http://127.0.0.1:1234/v1"},
		{"https://api.example.com/custom/v2/", "https://api.example.com/custom/v2"},
	}
	for _, tc := range cases {
		if got := NormalizeOpenAIBaseURL(tc.in); got != tc.want {
			t.Errorf("NormalizeOpenAIBaseURL(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestProxyBypassForLocalAndLAN(t *testing.T) {
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:7890")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:7890")

	localURLs := []string{
		"http://127.0.0.1:1234/v1/models",
		"http://localhost:1234/v1/models",
		"http://[::1]:1234/v1/models",
		"http://192.168.1.50:1234/v1/models",
		"http://10.0.0.8:1234/v1/models",
	}
	for _, raw := range localURLs {
		req, _ := http.NewRequest(http.MethodGet, raw, nil)
		p, err := proxyFuncBypassLocal(req)
		if err != nil {
			t.Fatalf("proxyFuncBypassLocal(%q) err: %v", raw, err)
		}
		if p != nil {
			t.Errorf("expected nil proxy for local/LAN %q, got %v", raw, p)
		}
	}

	remoteReq, _ := http.NewRequest(http.MethodGet, "https://api.openai.com/v1/models", nil)
	p, err := proxyFuncBypassLocal(remoteReq)
	if err != nil {
		t.Fatalf("remote proxy err: %v", err)
	}
	if p == nil || !strings.Contains(p.String(), "7890") {
		t.Errorf("expected configured proxy for public host, got %v", p)
	}
}

func TestLLMClientAutoDiscoversModelAndHealthDiagnostics(t *testing.T) {
	var seenModel string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{{"id": "qwen2.5-vl-7b-instruct"}},
			})
		case "/v1/chat/completions":
			var body struct {
				Model string `json:"model"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			seenModel = body.Model
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{
					{"message": map[string]any{"content": `{"score":8,"feedback":"ok","relevant":true}`}},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// Note: pass bare srv.URL (without /v1) and empty ModelName!
	client := NewLLMClient(LLMConfig{BaseURL: srv.URL, ModelName: ""}, srv.Client())
	if client.Config.ModelsURL() != srv.URL+"/v1/models" {
		t.Fatalf("ModelsURL = %q, want %q", client.Config.ModelsURL(), srv.URL+"/v1/models")
	}

	health := client.HealthCheck(context.Background())
	if ok, _ := health["ok"].(bool); !ok {
		t.Fatalf("expected HealthCheck ok=true, got %+v", health)
	}

	res := client.RefineL1Text(context.Background(), "题1", "", "标准答案", "学生作答", 5, 10, "base", nil)
	if res.Degraded {
		t.Fatalf("expected non-degraded LLM call")
	}
	if seenModel != "qwen2.5-vl-7b-instruct" {
		t.Fatalf("expected auto-discovered model 'qwen2.5-vl-7b-instruct', got %q", seenModel)
	}
}
