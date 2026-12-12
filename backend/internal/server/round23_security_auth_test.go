package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"smartgrader/backend/internal/config"
)

func TestClientIP_RightToLeftXFF(t *testing.T) {
	tests := []struct {
		name       string
		remoteAddr string
		xff        string
		want       string
	}{
		{
			name:       "spoofed leftmost IP ignored",
			remoteAddr: "127.0.0.1:54321",
			xff:        "1.1.1.1, 203.0.113.9",
			want:       "203.0.113.9",
		},
		{
			name:       "leading comma ignored",
			remoteAddr: "127.0.0.1:54321",
			xff:        ", 203.0.113.9",
			want:       "203.0.113.9",
		},
		{
			name:       "trailing trusted loopback skipped",
			remoteAddr: "127.0.0.1:54321",
			xff:        "8.8.8.8, 198.51.100.42, 127.0.0.1, ::1",
			want:       "198.51.100.42",
		},
		{
			name:       "untrusted remote ignores XFF",
			remoteAddr: "198.51.100.7:1234",
			xff:        "203.0.113.9",
			want:       "198.51.100.7",
		},
		{
			name:       "all invalid XFF falls back to remote host",
			remoteAddr: "127.0.0.1:54321",
			xff:        "not-an-ip, also-bad",
			want:       "127.0.0.1",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
			req.RemoteAddr = tc.remoteAddr
			if tc.xff != "" {
				req.Header.Set("X-Forwarded-For", tc.xff)
			}
			if got := clientIP(req); got != tc.want {
				t.Fatalf("clientIP() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestSecurityAndCORSMiddleware_WildcardNoCredentials(t *testing.T) {
	srv := &Server{
		cfg: &config.Config{
			CORSAllowOrigins: "*,https://allowed.example.com",
		},
	}
	handler := srv.securityAndCORSMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	// 1. 任意未列出的 Origin 命中通配符：必须返回字面量 "*" 且不得开启 Allow-Credentials
	reqAny := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	reqAny.Header.Set("Origin", "https://evil.example.com")
	recAny := httptest.NewRecorder()
	handler.ServeHTTP(recAny, reqAny)

	if got := recAny.Header().Get("Access-Control-Allow-Origin"); got != "*" {
		t.Fatalf("wildcard CORS Allow-Origin = %q, want %q", got, "*")
	}
	if got := recAny.Header().Get("Access-Control-Allow-Credentials"); got != "" {
		t.Fatalf("wildcard CORS 不应返回 Allow-Credentials，实际 %q", got)
	}

	// 2. 显式白名单 Origin：回显 Origin 并允许凭据
	reqAllowed := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	reqAllowed.Header.Set("Origin", "https://allowed.example.com")
	recAllowed := httptest.NewRecorder()
	handler.ServeHTTP(recAllowed, reqAllowed)

	if got := recAllowed.Header().Get("Access-Control-Allow-Origin"); got != "https://allowed.example.com" {
		t.Fatalf("explicit CORS Allow-Origin = %q, want %q", got, "https://allowed.example.com")
	}
	if got := recAllowed.Header().Get("Access-Control-Allow-Credentials"); got != "true" {
		t.Fatalf("explicit CORS Allow-Credentials = %q, want %q", got, "true")
	}
}

func TestHandleRegister_ConcurrentFirstUserSingleAdmin(t *testing.T) {
	srv := newTestServer(t)

	// 清空种子/默认用户，模拟全新系统首次并发注册
	if _, err := srv.db.Exec(`DELETE FROM teacher_users`); err != nil {
		t.Fatalf("清空 teacher_users 失败: %v", err)
	}

	const n = 5
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		admins  int
		teachers int
	)

	start := make(chan struct{})
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			body := fmt.Sprintf(`{"username":"teacher_%d","display_name":"教师%d","password":"Password123!"}`, idx, idx)
			req := httptest.NewRequest(http.MethodPost, "/api/auth/register", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			srv.handleRegister(rec, req)
			if rec.Code != http.StatusOK && rec.Code != http.StatusCreated {
				t.Errorf("并发注册 #%d 失败: status=%d body=%s", idx, rec.Code, rec.Body.String())
				return
			}
			var resp struct {
				User struct {
					Role string `json:"role"`
				} `json:"user"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
				t.Errorf("解析注册响应失败: %v", err)
				return
			}
			mu.Lock()
			if resp.User.Role == "admin" {
				admins++
			} else if resp.User.Role == "teacher" {
				teachers++
			}
			mu.Unlock()
		}(i)
	}
	close(start)
	wg.Wait()

	if admins != 1 || teachers != n-1 {
		t.Fatalf("并发首次注册应仅产生 1 名管理员与 %d 名普通教师，实际 admin=%d teacher=%d", n-1, admins, teachers)
	}
}
