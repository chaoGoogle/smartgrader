package auth

import (
	"fmt"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func TestRound29DecodeAccessTokenRejectsEmptySecretMissingExpAndNonPositiveUID(t *testing.T) {
	tok, err := CreateAccessToken(42, "teacher", "secret-123", 60)
	if err != nil {
		t.Fatalf("CreateAccessToken: %v", err)
	}
	if _, _, err := DecodeAccessToken(tok, "   "); err == nil {
		t.Fatal("expected DecodeAccessToken to reject empty/whitespace secret")
	}

	// Token without exp must be rejected
	noExpTok, err := jwt.NewWithClaims(jwt.SigningMethodHS256, tokenClaims{
		Role: "teacher",
		RegisteredClaims: jwt.RegisteredClaims{
			Subject: "42",
		},
	}).SignedString([]byte("secret-123"))
	if err != nil {
		t.Fatalf("sign no-exp token: %v", err)
	}
	if _, _, err := DecodeAccessToken(noExpTok, "secret-123"); err == nil {
		t.Fatal("expected DecodeAccessToken to reject token without exp")
	}

	// Token with uid <= 0 must be rejected
	zeroUIDTok, err := CreateAccessToken(0, "admin", "secret-123", 60)
	if err != nil {
		t.Fatalf("CreateAccessToken(0): %v", err)
	}
	if _, _, err := DecodeAccessToken(zeroUIDTok, "secret-123"); err == nil {
		t.Fatal("expected DecodeAccessToken to reject uid=0")
	}
}

func TestRound29RateLimiterEnforcesStrictCap(t *testing.T) {
	rl := NewRateLimiter(5, time.Minute)
	rl.maxTrackedKeys = 16

	for i := 0; i < 16; i++ {
		if !rl.Allow(fmt.Sprintf("k-%d", i)) {
			t.Fatalf("expected key %d within cap to be allowed", i)
		}
	}
	// New unseen key above cap must be rejected (fail-closed) and not grow map
	if rl.Allow("overflow-key") {
		t.Fatal("expected unseen key above maxTrackedKeys cap to be denied")
	}
	if got := len(rl.records); got > rl.maxTrackedKeys {
		t.Fatalf("expected len(records) <= %d, got %d", rl.maxTrackedKeys, got)
	}
	// Existing tracked key still works within its quota
	if !rl.Allow("k-0") {
		t.Fatal("expected existing key within quota to still be allowed")
	}
}
