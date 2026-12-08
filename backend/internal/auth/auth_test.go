package auth

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestPasswordHashAndVerify(t *testing.T) {
	hash, err := HashPassword("StrongPass#2026")
	if err != nil {
		t.Fatalf("HashPassword error: %v", err)
	}
	if !VerifyPassword("StrongPass#2026", hash) {
		t.Fatal("VerifyPassword failed for correct password")
	}
	if VerifyPassword("WrongPass", hash) {
		t.Fatal("VerifyPassword succeeded for wrong password")
	}
	if VerifyPassword("", hash) {
		t.Fatal("VerifyPassword succeeded for empty password")
	}
}

func TestJWTCreateAndDecode(t *testing.T) {
	secret := "super-secret-jwt-key-for-testing-32bytes"
	tok, err := CreateAccessToken(42, "admin", secret, 60)
	if err != nil {
		t.Fatalf("CreateAccessToken error: %v", err)
	}

	uid, role, err := DecodeAccessToken(tok, secret)
	if err != nil {
		t.Fatalf("DecodeAccessToken error: %v", err)
	}
	if uid != 42 || role != "admin" {
		t.Fatalf("got (uid=%d, role=%q), want (42, admin)", uid, role)
	}

	if _, _, err := DecodeAccessToken(tok, "wrong-secret"); err == nil {
		t.Fatal("expected error with wrong secret")
	}

	// Expired token
	expTok, err := CreateAccessToken(7, "teacher", secret, -5)
	if err != nil {
		t.Fatalf("CreateAccessToken expired error: %v", err)
	}
	if _, _, err := DecodeAccessToken(expTok, secret); err == nil {
		t.Fatal("expected error for expired token")
	}
}

func TestCookieAndExtractToken(t *testing.T) {
	rec := httptest.NewRecorder()
	SetSessionCookie(rec, "cookie-jwt-val", 3600)
	res := rec.Result()
	cookies := res.Cookies()
	if len(cookies) != 1 || cookies[0].Name != CookieName || cookies[0].Value != "cookie-jwt-val" || !cookies[0].HttpOnly {
		t.Fatalf("unexpected cookie: %+v", cookies)
	}

	// Cookie takes precedence over Bearer header
	req := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
	req.AddCookie(&http.Cookie{Name: CookieName, Value: "from-cookie"})
	req.Header.Set("Authorization", "Bearer from-header")
	if got := ExtractToken(req); got != "from-cookie" {
		t.Fatalf("ExtractToken with cookie+header = %q, want from-cookie", got)
	}

	// Fallback to Authorization: Bearer
	req2 := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
	req2.Header.Set("Authorization", "Bearer from-header")
	if got := ExtractToken(req2); got != "from-header" {
		t.Fatalf("ExtractToken with header only = %q, want from-header", got)
	}
}

func TestRateLimiter(t *testing.T) {
	rl := NewRateLimiter(3, 50*time.Millisecond)
	for i := 0; i < 3; i++ {
		if !rl.Allow("user1") {
			t.Fatalf("attempt %d should be allowed", i+1)
		}
	}
	if rl.Allow("user1") {
		t.Fatal("4th attempt should be rate-limited")
	}
	if !rl.Allow("user2") {
		t.Fatal("different key should be allowed")
	}
	rl.Reset()
	if !rl.Allow("user1") {
		t.Fatal("should be allowed after Reset()")
	}
}

func TestValidateUsername(t *testing.T) {
	valid := []string{"teacher1", "alice_01", "prof@univ.edu.cn", "a-b+c.d"}
	for _, u := range valid {
		if !ValidateUsername(u) {
			t.Errorf("ValidateUsername(%q) = false, want true", u)
		}
	}
	invalid := []string{"ab", "", "bad user", "user/name", "中文用户"}
	for _, u := range invalid {
		if ValidateUsername(u) {
			t.Errorf("ValidateUsername(%q) = true, want false", u)
		}
	}
}
