package server

import (
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"mime"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"smartgrader/backend/internal/auth"
	"smartgrader/backend/internal/config"
	"smartgrader/backend/internal/model"
)

type ctxKeyUser struct{}

// TeacherProfile is the public user profile returned in auth APIs.
type TeacherProfile struct {
	ID          int64  `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	Role        string `json:"role"`
}

func toTeacherProfile(u *model.TeacherUser) TeacherProfile {
	return TeacherProfile{
		ID:          u.ID,
		Username:    u.Username,
		DisplayName: u.DisplayName,
		Role:        u.Role,
	}
}

// Server holds HTTP routing, config, DB connection, and rate limiters for SmartGrader.
type Server struct {
	cfg        *config.Config
	db         *sql.DB
	storageDir string
	spaDir     string
	authRL     *auth.RateLimiter
	handler    http.Handler
}

// New constructs a configured SmartGrader HTTP Server.
func New(cfg *config.Config, conn *sql.DB) *Server {
	if cfg == nil {
		cfg = config.Load()
	}
	storageDir, err := cfg.EnsureDirectories()
	if err != nil {
		storageDir = cfg.StorageDir
	}

	spaDir := resolveSPADir()

	s := &Server{
		cfg:        cfg,
		db:         conn,
		storageDir: storageDir,
		spaDir:     spaDir,
		authRL:     auth.NewRateLimiter(20, time.Minute),
	}
	s.handler = s.buildHandler()
	return s
}

func resolveSPADir() string {
	candidates := []string{
		filepath.Join("..", "frontend", "dist"),
		filepath.Join("frontend", "dist"),
	}
	for _, c := range candidates {
		if info, err := os.Stat(c); err == nil && info.IsDir() {
			if abs, err := filepath.Abs(c); err == nil {
				return abs
			}
			return c
		}
	}
	return ""
}

// Handler returns the root http.Handler (useful for http.Server and httptest).
func (s *Server) Handler() http.Handler {
	return s.handler
}

// ServeHTTP delegates to the built middleware + mux handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.handler.ServeHTTP(w, r)
}

func (s *Server) buildHandler() http.Handler {
	mux := http.NewServeMux()

	// Health & Auth
	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("POST /api/auth/register", s.handleRegister)
	mux.HandleFunc("POST /api/auth/login", s.handleLogin)
	mux.HandleFunc("POST /api/auth/logout", s.handleLogout)
	mux.HandleFunc("POST /api/auth/guest", s.handleGuest)
	mux.HandleFunc("GET /api/auth/me", s.requireAuth(s.handleMe))

	// Settings & Runtime Logs
	mux.HandleFunc("GET /api/settings", s.requireAuth(s.handleGetSettings))
	mux.HandleFunc("PUT /api/settings", s.requireAdmin(s.handlePutSettings))
	mux.HandleFunc("GET /api/settings/ai-status", s.requireAuth(s.handleAIStatus))
	mux.HandleFunc("POST /api/settings/test-ocr", s.requireAdmin(s.handleTestOCR))
	mux.HandleFunc("POST /api/settings/test-llm", s.requireAdmin(s.handleTestLLM))
	mux.HandleFunc("GET /api/logs", s.requireAuth(s.handleGetLogs))
	mux.HandleFunc("DELETE /api/logs", s.requireAdmin(s.handleClearLogs))

	// Assignments & Questions
	mux.HandleFunc("GET /api/assignments", s.requireAuth(s.handleListAssignments))
	mux.HandleFunc("POST /api/assignments", s.requireAuth(s.handleCreateAssignment))
	mux.HandleFunc("GET /api/assignments/{assignment_id}", s.requireAuth(s.handleGetAssignment))
	mux.HandleFunc("PATCH /api/assignments/{assignment_id}", s.requireAuth(s.handlePatchAssignment))
	mux.HandleFunc("POST /api/assignments/{assignment_id}/import-roster", s.requireAuth(s.handleImportRoster))
	mux.HandleFunc("DELETE /api/assignments/{assignment_id}", s.requireAuth(s.handleDeleteAssignment))

	mux.HandleFunc("POST /api/assignments/{assignment_id}/questions", s.requireAuth(s.handleCreateQuestion))
	mux.HandleFunc("PUT /api/questions/{question_id}", s.requireAuth(s.handleUpdateQuestion))
	mux.HandleFunc("DELETE /api/questions/{question_id}", s.requireAuth(s.handleDeleteQuestion))
	mux.HandleFunc("POST /api/questions/reverse-rubric", s.requireAuth(s.handleReverseRubric))
	mux.HandleFunc("POST /api/questions/analyze-rubric", s.requireAuth(s.handleAnalyzeRubric))

	// Images, Submissions, Grading, Review, Analytics & Export
	mux.HandleFunc("POST /api/images/upload", s.requireAuth(s.handleUploadImage))
	mux.HandleFunc("GET /api/images/{asset_id}/{variant}", s.requireAuth(s.handleServeImage))
	mux.HandleFunc("GET /api/grades/{grade_id}/cropped-diagram", s.requireAuth(s.handleServeCroppedDiagram))

	mux.HandleFunc("POST /api/assignments/{assignment_id}/submissions", s.requireAuth(s.handleUpsertSubmission))
	mux.HandleFunc("DELETE /api/submissions/{submission_id}", s.requireAuth(s.handleDeleteSubmission))
	mux.HandleFunc("POST /api/assignments/{assignment_id}/grade", s.requireAuth(s.handleGradeAssignment))
	mux.HandleFunc("POST /api/assignments/{assignment_id}/regrade", s.requireAuth(s.handleRegradeAll))
	mux.HandleFunc("GET /api/assignments/{assignment_id}/grade-progress", s.requireAuth(s.handleGradeProgress))
	mux.HandleFunc("GET /api/assignments/{assignment_id}/review-queue", s.requireAuth(s.handleReviewQueue))
	mux.HandleFunc("POST /api/submissions/{submission_id}/confirm", s.requireAuth(s.handleConfirmSubmission))
	mux.HandleFunc("POST /api/submissions/{submission_id}/grades/{grade_id}/regrade", s.requireAuth(s.handleRegradeGrade))
	mux.HandleFunc("POST /api/submissions/{submission_id}/regrade", s.requireAuth(s.handleRegradeSubmission))
	mux.HandleFunc("GET /api/assignments/{assignment_id}/analytics", s.requireAuth(s.handleAnalytics))
	mux.HandleFunc("GET /api/assignments/{assignment_id}/export", s.requireAuth(s.handleExportExcel))

	// Fallback: static SPA or 404 for unknown /api/ paths
	mux.HandleFunc("/", s.handleSPAFallback)

	return s.securityAndCORSMiddleware(mux)
}

func (s *Server) securityAndCORSMiddleware(next http.Handler) http.Handler {
	allowedOrigins := make(map[string]struct{})
	allowAll := false
	for _, o := range s.cfg.CORSOriginsList() {
		if o == "*" {
			allowAll = true
		}
		allowedOrigins[o] = struct{}{}
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		w.Header().Set("Cross-Origin-Opener-Policy", "same-origin")

		origin := strings.TrimSpace(r.Header.Get("Origin"))
		if origin != "" {
			if _, ok := allowedOrigins[origin]; ok || allowAll {
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Set("Vary", "Origin")
				w.Header().Set("Access-Control-Allow-Credentials", "true")
				w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
				w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-Requested-With")
			}
		}

		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		next.ServeHTTP(w, r)
	})
}

func serveEmbeddedGzipFile(w http.ResponseWriter, r *http.Request, efs fs.FS, logicalName string) bool {
	gzName := logicalName + ".gz"
	gzBytes, err := fs.ReadFile(efs, gzName)
	if err != nil {
		return false
	}
	contentType := mime.TypeByExtension(filepath.Ext(logicalName))
	if contentType == "" {
		if strings.HasSuffix(logicalName, ".html") {
			contentType = "text/html; charset=utf-8"
		} else {
			contentType = "application/octet-stream"
		}
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Vary", "Accept-Encoding")
	if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		w.Header().Set("Content-Encoding", "gzip")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(gzBytes)
		return true
	}
	gr, err := gzip.NewReader(bytes.NewReader(gzBytes))
	if err != nil {
		return false
	}
	defer gr.Close()
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, gr)
	return true
}

func (s *Server) handleSPAFallback(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/api" {
		writeError(w, http.StatusNotFound, "接口不存在")
		return
	}

	if efs := embeddedSPAFS(); efs != nil {
		cleaned := strings.TrimPrefix(filepath.ToSlash(filepath.Clean(r.URL.Path)), "/")
		if cleaned != "" && cleaned != "." && !strings.HasPrefix(cleaned, "..") {
			if info, err := fs.Stat(efs, cleaned); err == nil && !info.IsDir() {
				http.FileServer(http.FS(efs)).ServeHTTP(w, r)
				return
			}
			if serveEmbeddedGzipFile(w, r, efs, cleaned) {
				return
			}
		}
		if serveEmbeddedGzipFile(w, r, efs, "index.html") {
			return
		}
		if data, err := fs.ReadFile(efs, "index.html"); err == nil {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(data)
			return
		}
	}

	if s.spaDir == "" {
		writeError(w, http.StatusNotFound, "Not Found")
		return
	}

	cleaned := filepath.Clean(strings.TrimPrefix(r.URL.Path, "/"))
	if cleaned != "." && cleaned != "" && !strings.HasPrefix(cleaned, "..") {
		candidate := filepath.Join(s.spaDir, cleaned)
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			http.ServeFile(w, r, candidate)
			return
		}
	}

	indexPath := filepath.Join(s.spaDir, "index.html")
	if _, err := os.Stat(indexPath); err == nil {
		http.ServeFile(w, r, indexPath)
		return
	}
	writeError(w, http.StatusNotFound, "Not Found")
}

// Auth middleware & context helpers

func (s *Server) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, err := s.authenticateRequest(r)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "未登录或会话已过期，请重新登录")
			return
		}
		ctx := context.WithValue(r.Context(), ctxKeyUser{}, user)
		next(w, r.WithContext(ctx))
	}
}

func (s *Server) requireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return s.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		user := currentUser(r)
		if user == nil || user.Role != "admin" {
			writeError(w, http.StatusForbidden, "需要系统管理员权限")
			return
		}
		next(w, r)
	})
}

func currentUser(r *http.Request) *model.TeacherUser {
	u, _ := r.Context().Value(ctxKeyUser{}).(*model.TeacherUser)
	return u
}

func (s *Server) authenticateRequest(r *http.Request) (*model.TeacherUser, error) {
	tok := auth.ExtractToken(r)
	if tok == "" {
		return nil, errors.New("missing token")
	}
	uid, _, err := auth.DecodeAccessToken(tok, s.cfg.JWTSecretKey)
	if err != nil {
		return nil, err
	}
	user, err := s.findUserByID(uid)
	if err != nil || user == nil || !user.IsActive {
		return nil, errors.New("inactive or missing user")
	}
	return user, nil
}

func (s *Server) setSessionCookie(w http.ResponseWriter, token string) {
	auth.SetSessionCookieWithOptions(w, token, s.cfg.JWTExpireMinutes*60, s.cfg.CookieSecure)
}

// JSON & request parsing helpers

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(payload)
}

func writeError(w http.ResponseWriter, status int, detail string) {
	writeJSON(w, status, map[string]string{"detail": detail})
}

func decodeJSON(r *http.Request, dst any) error {
	defer r.Body.Close()
	const maxJSONBodyBytes = 4 * 1024 * 1024
	body, err := io.ReadAll(io.LimitReader(r.Body, maxJSONBodyBytes+1))
	if err != nil {
		return fmt.Errorf("读取请求体失败：%w", err)
	}
	if len(body) > maxJSONBodyBytes {
		return errors.New("请求体超过最大限制（4MB）")
	}
	if len(strings.TrimSpace(string(body))) == 0 {
		return errors.New("请求体不能为空")
	}
	if err := json.Unmarshal(body, dst); err != nil {
		return fmt.Errorf("JSON 格式无效：%w", err)
	}
	return nil
}

func parsePathID(r *http.Request, name string) (int64, error) {
	raw := r.PathValue(name)
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		return 0, fmt.Errorf("无效的路径参数 %s", name)
	}
	return id, nil
}

func clientIP(r *http.Request) string {
	if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
		if idx := strings.IndexByte(xff, ','); idx > 0 {
			return strings.TrimSpace(xff[:idx])
		}
		return xff
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil && host != "" {
		return host
	}
	return r.RemoteAddr
}

func round1(v float64) float64 {
	return math.Round(v*10) / 10
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}

func containsInt64(list []int64, target int64) bool {
	for _, v := range list {
		if v == target {
			return true
		}
	}
	return false
}
