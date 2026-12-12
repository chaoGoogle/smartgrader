package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestRound29ClientIPMergesMultipleXFFAndCanonicalizesIPv6(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/api/auth/login", nil)
	req.RemoteAddr = "[::1]:54321"
	req.Header.Add("X-Forwarded-For", "198.51.100.1")
	req.Header.Add("X-Forwarded-For", "2001:0db8:0000:0000:0000:0000:0000:0001")
	if got := clientIP(req); got != "2001:db8::1" {
		t.Fatalf("expected canonicalized IPv6 2001:db8::1 from rightmost XFF header, got %q", got)
	}

	req2 := httptest.NewRequest(http.MethodPost, "/api/auth/login", nil)
	req2.RemoteAddr = "127.0.0.1:40000"
	req2.Header.Add("X-Forwarded-For", "::ffff:203.0.113.9")
	if got := clientIP(req2); got != "203.0.113.9" {
		t.Fatalf("expected IPv4-mapped IPv6 normalized to 203.0.113.9, got %q", got)
	}
}

func TestRound29SettingsClearSecretOnOriginOrSchemeChangeAndProtectCorruptedRow(t *testing.T) {
	srv := newTestServer(t)
	tok, _ := registerUser(t, srv, "r29_admin", "R29 管理员", "Pass123456!")

	// Save initial HTTPS endpoint + API secret
	putBody := `{"llm_api_base_url":"https://api.example.com/v1","llm_api_key":"sk-super-secret-12345","llm_model_name":"qwen-vl"}`
	req := httptest.NewRequest(http.MethodPut, "/api/settings", strings.NewReader(putBody))
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("initial PUT /api/settings failed: %d %s", rec.Code, rec.Body.String())
	}

	// Downgrading HTTPS -> HTTP in probe must clear saved secret
	probeReq := httptest.NewRequest(http.MethodPost, "/api/settings/test-llm", strings.NewReader(`{"llm_api_base_url":"http://api.example.com/v1"}`))
	overridden, err := srv.applyProbeOverrides(probeReq, srv.loadRuntimeSettings(true))
	if err != nil {
		t.Fatalf("applyProbeOverrides: %v", err)
	}
	if overridden.LLMAPIKey != "" {
		t.Fatalf("expected HTTPS->HTTP downgrade in probe to clear LLMAPIKey, got %q", overridden.LLMAPIKey)
	}

	// Changing host in PUT /api/settings with masked secret must clear saved secret
	putBody2 := `{"llm_api_base_url":"https://evil.example.org/v1","llm_api_key":"sk-s****2345"}`
	req2 := httptest.NewRequest(http.MethodPut, "/api/settings", strings.NewReader(putBody2))
	req2.Header.Set("Authorization", "Bearer "+tok)
	req2.Header.Set("Content-Type", "application/json")
	rec2 := httptest.NewRecorder()
	srv.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("second PUT /api/settings failed: %d %s", rec2.Code, rec2.Body.String())
	}
	if got := srv.loadRuntimeSettings(true).LLMAPIKey; got != "" {
		t.Fatalf("expected host change in PUT /api/settings to clear LLMAPIKey, got %q", got)
	}

	// Concurrent partial updates must not lose fields
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		r := httptest.NewRequest(http.MethodPut, "/api/settings", strings.NewReader(`{"ocr_prompt":"custom-ocr-prompt"}`))
		r.Header.Set("Authorization", "Bearer "+tok)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, r)
	}()
	go func() {
		defer wg.Done()
		r := httptest.NewRequest(http.MethodPut, "/api/settings", strings.NewReader(`{"analyze_rubric_prompt":"custom-rubric-prompt"}`))
		r.Header.Set("Authorization", "Bearer "+tok)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, r)
	}()
	wg.Wait()
	rtAfter := srv.loadRuntimeSettings(true)
	if rtAfter.OcrPrompt != "custom-ocr-prompt" || rtAfter.AnalyzeRubricPrompt != "custom-rubric-prompt" {
		t.Fatalf("expected both concurrent setting updates preserved, got ocr=%q rubric=%q", rtAfter.OcrPrompt, rtAfter.AnalyzeRubricPrompt)
	}

	// Corrupted JSON row in system_settings must return 500 rather than silently wiping persisted row
	if _, err := srv.db.Exec(`UPDATE system_settings SET value_json = '{corrupt' WHERE key = ?`, settingsKeyEngineConfig); err != nil {
		t.Fatalf("corrupt system_settings: %v", err)
	}
	req3 := httptest.NewRequest(http.MethodPut, "/api/settings", strings.NewReader(`{"llm_model_name":"new-model"}`))
	req3.Header.Set("Authorization", "Bearer "+tok)
	req3.Header.Set("Content-Type", "application/json")
	rec3 := httptest.NewRecorder()
	srv.ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 on corrupted system_settings row, got %d %s", rec3.Code, rec3.Body.String())
	}
}

func TestRound29RegisterRejectsReservedTeacherAndGuestUsesRandomPasswordWithRateLimit(t *testing.T) {
	srv := newTestServer(t)

	// Registering reserved "teacher" (any case) must return 409
	body, _ := json.Marshal(map[string]string{
		"username":     "Teacher",
		"display_name": "伪造默认教师",
		"password":     "Pass123456!",
	})
	req := httptest.NewRequest(http.MethodPost, "/api/auth/register", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 when registering reserved username 'Teacher', got %d %s", rec.Code, rec.Body.String())
	}

	// Guest login creates teacher with high-entropy random password (not hardcoded default)
	gReq := httptest.NewRequest(http.MethodPost, "/api/auth/guest", nil)
	gReq.RemoteAddr = "198.51.100.77:12345"
	gRec := httptest.NewRecorder()
	srv.ServeHTTP(gRec, gReq)
	if gRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for /api/auth/guest, got %d %s", gRec.Code, gRec.Body.String())
	}

	// Hardcoded old guest password must NOT log in as teacher
	loginBody, _ := json.Marshal(map[string]string{
		"username": "teacher",
		"password": "guest-teacher-default-pass",
	})
	lReq := httptest.NewRequest(http.MethodPost, "/api/auth/login", bytes.NewReader(loginBody))
	lReq.RemoteAddr = "198.51.100.78:12345"
	lReq.Header.Set("Content-Type", "application/json")
	lRec := httptest.NewRecorder()
	srv.ServeHTTP(lRec, lReq)
	if lRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for old hardcoded guest password, got %d %s", lRec.Code, lRec.Body.String())
	}

	// Repeated /api/auth/guest calls from same IP must eventually hit 429 rate limit
	hit429 := false
	for i := 0; i < 25; i++ {
		r := httptest.NewRequest(http.MethodPost, "/api/auth/guest", nil)
		r.RemoteAddr = "198.51.100.77:12345"
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, r)
		if w.Code == http.StatusTooManyRequests {
			hit429 = true
			break
		}
	}
	if !hit429 {
		t.Fatal("expected /api/auth/guest to enforce rate limit and return 429")
	}
}
