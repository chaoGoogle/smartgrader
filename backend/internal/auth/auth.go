package auth

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"
)

// CookieName is the HTTP-only session cookie name used by the frontend.
const CookieName = "smartgrader_session"

var usernameRe = regexp.MustCompile(`^[a-zA-Z0-9_@.\-+]{3,64}$`)

// ValidateUsername checks whether u matches ^[a-zA-Z0-9_@.\-+]{3,64}$.
func ValidateUsername(u string) bool {
	return usernameRe.MatchString(u)
}

// HashPassword hashes a plaintext password with bcrypt.
func HashPassword(password string) (string, error) {
	if password == "" {
		return "", errors.New("password cannot be empty")
	}
	hashed, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", err
	}
	return string(hashed), nil
}

// VerifyPassword compares a plaintext password with a bcrypt hash in constant time.
func VerifyPassword(password, hash string) bool {
	if password == "" || hash == "" {
		return false
	}
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
}

type tokenClaims struct {
	Role string `json:"role"`
	jwt.RegisteredClaims
}

// CreateAccessToken mints an HS256 JWT carrying userID (sub) and role.
func CreateAccessToken(userID int64, role, secret string, expireMinutes int) (string, error) {
	if strings.TrimSpace(secret) == "" {
		return "", errors.New("jwt secret cannot be empty")
	}
	now := time.Now().UTC()
	exp := now.Add(time.Duration(expireMinutes) * time.Minute)
	claims := tokenClaims{
		Role: role,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   strconv.FormatInt(userID, 10),
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(exp),
		},
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return tok.SignedString([]byte(secret))
}

// DecodeAccessToken validates an HS256 JWT and returns (userID, role, nil).
func DecodeAccessToken(tokenStr, secret string) (int64, string, error) {
	if strings.TrimSpace(tokenStr) == "" {
		return 0, "", errors.New("empty token")
	}
	if strings.TrimSpace(secret) == "" {
		return 0, "", errors.New("empty secret")
	}
	claims := &tokenClaims{}
	parsed, err := jwt.ParseWithClaims(
		tokenStr,
		claims,
		func(t *jwt.Token) (any, error) {
			if t.Method == nil || t.Method.Alg() != jwt.SigningMethodHS256.Alg() {
				return nil, fmt.Errorf("unexpected signing method: %v", t.Header["alg"])
			}
			return []byte(secret), nil
		},
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithExpirationRequired(),
	)
	if err != nil || !parsed.Valid {
		return 0, "", fmt.Errorf("invalid token: %w", err)
	}
	uid, err := strconv.ParseInt(claims.Subject, 10, 64)
	if err != nil || uid <= 0 {
		return 0, "", fmt.Errorf("invalid subject in token: %w", err)
	}
	return uid, claims.Role, nil
}

// SetSessionCookie writes the HttpOnly SameSite=Lax session cookie onto w.
func SetSessionCookie(w http.ResponseWriter, token string, maxAgeSec int) {
	SetSessionCookieWithOptions(w, token, maxAgeSec, false)
}

// SetSessionCookieWithOptions writes the HttpOnly SameSite=Lax session cookie with configurable Secure flag.
func SetSessionCookieWithOptions(w http.ResponseWriter, token string, maxAgeSec int, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Value:    token,
		Path:     "/",
		MaxAge:   maxAgeSec,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
}

// ClearSessionCookie expires the session cookie immediately.
func ClearSessionCookie(w http.ResponseWriter) {
	ClearSessionCookieWithOptions(w, false)
}

// ClearSessionCookieWithOptions expires the session cookie immediately with configurable Secure flag.
func ClearSessionCookieWithOptions(w http.ResponseWriter, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		Expires:  time.Unix(0, 0),
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
}

// ExtractToken reads the JWT from the session Cookie first, falling back to Authorization: Bearer.
func ExtractToken(r *http.Request) string {
	if c, err := r.Cookie(CookieName); err == nil {
		if tok := strings.TrimSpace(c.Value); tok != "" {
			return tok
		}
	}
	authHeader := r.Header.Get("Authorization")
	if len(authHeader) > 7 && strings.EqualFold(authHeader[:7], "Bearer ") {
		if tok := strings.TrimSpace(authHeader[7:]); tok != "" {
			return tok
		}
	}
	return ""
}

// RateLimiter is a mutex-protected sliding-window rate limiter keyed by client/username.
type RateLimiter struct {
	mu             sync.Mutex
	maxAttempts    int
	window         time.Duration
	maxTrackedKeys int
	lastCleanup    time.Time
	records        map[string][]time.Time
}

// NewRateLimiter creates a sliding-window RateLimiter allowing maxAttempts per window.
func NewRateLimiter(maxAttempts int, window time.Duration) *RateLimiter {
	if maxAttempts <= 0 {
		maxAttempts = 10
	}
	if window <= 0 {
		window = time.Minute
	}
	return &RateLimiter{
		maxAttempts:    maxAttempts,
		window:         window,
		maxTrackedKeys: 10_000,
		records:        make(map[string][]time.Time),
	}
}

// Allow records an attempt for key and reports whether it is within the allowed quota.
func (rl *RateLimiter) Allow(key string) bool {
	rl.mu.Lock()
	defer rl.mu.Unlock()

	now := time.Now()
	cutoff := now.Add(-rl.window)

	if len(rl.records) >= rl.maxTrackedKeys {
		if rl.lastCleanup.IsZero() || now.Sub(rl.lastCleanup) >= time.Second {
			for k, ts := range rl.records {
				if len(ts) == 0 || ts[len(ts)-1].Before(cutoff) {
					delete(rl.records, k)
				}
			}
			rl.lastCleanup = now
		}
		if _, exists := rl.records[key]; !exists && len(rl.records) >= rl.maxTrackedKeys {
			// 达到活跃键上限时直接拒绝新键，防止随机键洪泛导致内存无界膨胀与频繁全表扫描
			return false
		}
	}

	ts := rl.records[key]
	pruned := ts[:0]
	for _, t := range ts {
		if !t.Before(cutoff) {
			pruned = append(pruned, t)
		}
	}
	if len(pruned) >= rl.maxAttempts {
		rl.records[key] = pruned
		return false
	}
	pruned = append(pruned, now)
	rl.records[key] = pruned
	return true
}

// Reset clears all tracked keys from the rate limiter.
func (rl *RateLimiter) Reset() {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	rl.records = make(map[string][]time.Time)
}

// ResetKey clears tracked attempts for a single key.
func (rl *RateLimiter) ResetKey(key string) {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	delete(rl.records, key)
}
