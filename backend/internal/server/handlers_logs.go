package server

import (
	"net/http"
	"strconv"
	"strings"

	"smartgrader/backend/internal/applog"
)

func (s *Server) handleGetLogs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var sinceID int64
	if raw := strings.TrimSpace(q.Get("since_id")); raw != "" {
		if v, err := strconv.ParseInt(raw, 10, 64); err == nil && v >= 0 {
			sinceID = v
		}
	}
	limit := 200
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v > 0 && v <= 1000 {
			limit = v
		}
	}
	level := strings.TrimSpace(q.Get("level"))
	entries, lastID := applog.Default().List(sinceID, level, limit)
	writeJSON(w, http.StatusOK, map[string]any{
		"entries": entries,
		"last_id": lastID,
	})
}

func (s *Server) handleClearLogs(w http.ResponseWriter, _ *http.Request) {
	applog.Default().Clear()
	applog.Info("server", "管理员已清空运行日志")
	entries, lastID := applog.Default().List(0, "", 10)
	writeJSON(w, http.StatusOK, map[string]any{
		"entries": entries,
		"last_id": lastID,
	})
}
