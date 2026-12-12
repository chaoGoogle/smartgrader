package server

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestRound3RegisterOverlongPasswordReturns400(t *testing.T) {
	ts := newTestServer(t)
	rec := doJSON(t, ts, http.MethodPost, "/api/auth/register", "", map[string]any{
		"username":     "longpass_user",
		"password":     strings.Repeat("a", 80),
		"display_name": "超长密码测试",
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for >72-byte password, got %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestRound3LoginPerIPRateLimitBlocksUsernameSpray(t *testing.T) {
	ts := newTestServer(t)
	hit429 := false
	for i := 0; i < 25; i++ {
		rec := doJSON(t, ts, http.MethodPost, "/api/auth/login", "", map[string]any{
			"username": fmt.Sprintf("spray_user_%d", i),
			"password": "WrongPassword123",
		})
		if rec.Code == http.StatusTooManyRequests {
			hit429 = true
			break
		}
	}
	if !hit429 {
		t.Fatal("expected per-IP rate limit to block rotating-username credential stuffing")
	}
}

func TestRound3LogoutClearsSecureCookieWhenConfigured(t *testing.T) {
	ts := newTestServer(t)
	ts.cfg.CookieSecure = true
	rec := doJSON(t, ts, http.MethodPost, "/api/auth/logout", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("logout status=%d", rec.Code)
	}
	cookies := rec.Result().Cookies()
	if len(cookies) == 0 || !cookies[0].Secure || cookies[0].MaxAge >= 0 {
		t.Fatalf("expected Secure cleared cookie, got %+v", cookies)
	}
}
