package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"smartgrader/backend/internal/applog"
)

func registerTokenForLogsTest(t *testing.T, srv *Server, username, password, displayName string) string {
	t.Helper()
	rec := doJSON(t, srv, http.MethodPost, "/api/auth/register", "", map[string]any{
		"username":     username,
		"password":     password,
		"display_name": displayName,
	})
	if rec.Code != http.StatusOK && rec.Code != http.StatusCreated {
		t.Fatalf("register %s = %d: %s", username, rec.Code, rec.Body.String())
	}
	var resp struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || resp.AccessToken == "" {
		t.Fatalf("decode token: %v (%s)", err, rec.Body.String())
	}
	return resp.AccessToken
}

func TestLogsAPIAndInlineProbeOverride(t *testing.T) {
	srv := newTestServer(t)
	adminTok := registerTokenForLogsTest(t, srv, "logs_admin", "密码123456", "管理员")
	teacherTok := registerTokenForLogsTest(t, srv, "logs_teacher", "密码123456", "普通教师")

	applog.Info("server", "unit test log entry", "detail-ok")

	// Authenticated users can read logs.
	rec := doJSON(t, srv, http.MethodGet, "/api/logs?limit=50", teacherTok, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/logs = %d: %s", rec.Code, rec.Body.String())
	}
	var logsResp struct {
		Entries []applog.Entry `json:"entries"`
		LastID  int64          `json:"last_id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &logsResp); err != nil {
		t.Fatalf("decode logs: %v", err)
	}
	if len(logsResp.Entries) == 0 || logsResp.LastID == 0 {
		t.Fatalf("expected non-empty logs, got %+v", logsResp)
	}

	// Non-admin cannot clear logs.
	rec = doJSON(t, srv, http.MethodDelete, "/api/logs", teacherTok, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("teacher DELETE /api/logs = %d, want 403", rec.Code)
	}

	// Admin can clear logs.
	rec = doJSON(t, srv, http.MethodDelete, "/api/logs", adminTok, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin DELETE /api/logs = %d: %s", rec.Code, rec.Body.String())
	}

	// Inline override test: saved settings still point to unreachable 59999,
	// but POST /api/settings/test-llm with live mock LM Studio URL succeeds without saving first!
	mockLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{{"id": "local-lmstudio-model"}},
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer mockLM.Close()

	rec = doJSON(t, srv, http.MethodPost, "/api/settings/test-llm", adminTok, map[string]any{
		"llm_api_base_url": mockLM.URL, // bare URL without /v1!
		"llm_model_name":   "local-lmstudio-model",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/settings/test-llm override = %d: %s", rec.Code, rec.Body.String())
	}
	var probe struct {
		OK           bool     `json:"ok"`
		Models       []string `json:"models"`
		ModelMatched bool     `json:"model_matched"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &probe); err != nil {
		t.Fatalf("decode probe: %v", err)
	}
	if !probe.OK || !probe.ModelMatched || len(probe.Models) != 1 || probe.Models[0] != "local-lmstudio-model" {
		t.Fatalf("unexpected probe result: %+v", probe)
	}
}
