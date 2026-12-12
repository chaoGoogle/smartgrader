package server

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"

	"smartgrader/backend/internal/auth"
	"smartgrader/backend/internal/model"
)

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{
		"status":  "ok",
		"service": "smartgrader",
		"engine":  "go",
	})
}

type registerRequest struct {
	Username    string `json:"username"`
	Password    string `json:"password"`
	DisplayName string `json:"display_name"`
}

func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	var req registerRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	username := strings.TrimSpace(req.Username)
	displayName := strings.TrimSpace(req.DisplayName)
	password := req.Password

	if !auth.ValidateUsername(username) {
		writeError(w, http.StatusBadRequest, "用户名需为 3~64 位字母、数字或 _@.-+ 字符")
		return
	}
	if strings.EqualFold(username, "teacher") {
		writeError(w, http.StatusConflict, "该用户名为系统保留账号，请更换其他用户名")
		return
	}
	if len(password) < 8 {
		writeError(w, http.StatusBadRequest, "密码长度至少需要 8 位")
		return
	}
	if len([]byte(password)) > 72 {
		writeError(w, http.StatusBadRequest, "密码长度不能超过 72 字节")
		return
	}
	if displayName == "" {
		writeError(w, http.StatusBadRequest, "显示名称不能为空")
		return
	}

	ip := clientIP(r)
	rlKey := "reg:" + ip + ":" + strings.ToLower(username)
	if !s.authRL.Allow("reg:ip:"+ip) || !s.authRL.Allow(rlKey) {
		writeError(w, http.StatusTooManyRequests, "请求过于频繁，请稍后再试")
		return
	}

	existing, err := s.findUserByUsername(username)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "查询用户失败")
		return
	}
	if existing != nil {
		writeError(w, http.StatusConflict, "用户名已存在")
		return
	}

	hash, err := auth.HashPassword(password)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "密码加密失败")
		return
	}

	// 在单条原子 INSERT 中判定是否为首位注册用户，避免并发注册竞态产生多名管理员
	var (
		uid  int64
		role string
	)
	err = s.db.QueryRow(
		`INSERT INTO teacher_users (username, display_name, password_hash, role, is_active, created_at)
		 VALUES (?, ?, ?, CASE WHEN EXISTS (SELECT 1 FROM teacher_users) THEN 'teacher' ELSE 'admin' END, 1, CURRENT_TIMESTAMP)
		 RETURNING id, role`,
		username, displayName, hash,
	).Scan(&uid, &role)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			writeError(w, http.StatusConflict, "用户名已存在")
			return
		}
		writeError(w, http.StatusInternalServerError, "创建用户失败")
		return
	}
	user := &model.TeacherUser{
		ID:          uid,
		Username:    username,
		DisplayName: displayName,
		Role:        role,
		IsActive:    true,
	}

	tok, err := auth.CreateAccessToken(user.ID, user.Role, s.cfg.JWTSecretKey, s.cfg.JWTExpireMinutes)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "签发会话令牌失败")
		return
	}
	s.setSessionCookie(w, tok)

	writeJSON(w, http.StatusOK, map[string]any{
		"user":         toTeacherProfile(user),
		"access_token": tok,
	})
}

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	username := strings.TrimSpace(req.Username)
	ip := clientIP(r)
	rlKey := "login:" + ip + ":" + strings.ToLower(username)
	if !s.authRL.Allow("login:ip:"+ip) || !s.authRL.Allow(rlKey) {
		writeError(w, http.StatusTooManyRequests, "登录尝试过于频繁，请稍后再试")
		return
	}

	user, err := s.findUserByUsername(username)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "查询用户失败")
		return
	}
	if user == nil || !auth.VerifyPassword(req.Password, user.PasswordHash) {
		writeError(w, http.StatusUnauthorized, "用户名或密码错误")
		return
	}
	if !user.IsActive {
		writeError(w, http.StatusForbidden, "账号已被停用")
		return
	}

	tok, err := auth.CreateAccessToken(user.ID, user.Role, s.cfg.JWTSecretKey, s.cfg.JWTExpireMinutes)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "签发会话令牌失败")
		return
	}
	s.setSessionCookie(w, tok)

	writeJSON(w, http.StatusOK, map[string]any{
		"user":         toTeacherProfile(user),
		"access_token": tok,
	})
}

func (s *Server) handleLogout(w http.ResponseWriter, _ *http.Request) {
	auth.ClearSessionCookieWithOptions(w, s.cfg.CookieSecure)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleGuest(w http.ResponseWriter, r *http.Request) {
	const guestUsername = "teacher"
	const guestDisplayName = "默认教师"

	ip := clientIP(r)
	if !s.authRL.Allow("guest:ip:" + ip) {
		writeError(w, http.StatusTooManyRequests, "请求过于频繁，请稍后再试")
		return
	}

	user, err := s.findUserByUsername(guestUsername)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "查询默认教师账号失败")
		return
	}

	if user == nil {
		// 本地单机免密教师工作台默认授予管理员权限，避免库中存在其他管理员时访客被锁死在引擎设置页外。
		role := "admin"
		// 使用高熵随机口令初始化默认教师账号，禁止硬编码默认密码登录
		randBuf := make([]byte, 32)
		if _, err := rand.Read(randBuf); err != nil {
			writeError(w, http.StatusInternalServerError, "初始化默认教师账号失败")
			return
		}
		hash, err := auth.HashPassword(hex.EncodeToString(randBuf))
		if err != nil {
			writeError(w, http.StatusInternalServerError, "初始化默认教师账号失败")
			return
		}
		res, err := s.db.Exec(
			`INSERT INTO teacher_users (username, display_name, password_hash, role, is_active, created_at)
			 VALUES (?, ?, ?, ?, 1, CURRENT_TIMESTAMP)`,
			guestUsername, guestDisplayName, hash, role,
		)
		if err != nil {
			// Handle concurrent guest creation race.
			user, err = s.findUserByUsername(guestUsername)
			if err != nil || user == nil {
				writeError(w, http.StatusInternalServerError, "创建默认教师账号失败")
				return
			}
		} else {
			uid, _ := res.LastInsertId()
			user = &model.TeacherUser{
				ID:          uid,
				Username:    guestUsername,
				DisplayName: guestDisplayName,
				Role:        role,
				IsActive:    true,
			}
		}
	}

	if !user.IsActive {
		writeError(w, http.StatusForbidden, "默认教师账号已被停用，请使用管理员账号登录")
		return
	}

	tok, err := auth.CreateAccessToken(user.ID, user.Role, s.cfg.JWTSecretKey, s.cfg.JWTExpireMinutes)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "签发访客令牌失败")
		return
	}
	s.setSessionCookie(w, tok)

	writeJSON(w, http.StatusOK, map[string]any{
		"user":         toTeacherProfile(user),
		"access_token": tok,
		"is_admin":     user.Role == "admin",
	})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	user := currentUser(r)
	writeJSON(w, http.StatusOK, toTeacherProfile(user))
}

func (s *Server) findUserByID(id int64) (*model.TeacherUser, error) {
	row := s.db.QueryRow(
		`SELECT id, username, display_name, password_hash, role, is_active FROM teacher_users WHERE id = ?`,
		id,
	)
	return scanTeacherUser(row)
}

func (s *Server) findUserByUsername(username string) (*model.TeacherUser, error) {
	row := s.db.QueryRow(
		`SELECT id, username, display_name, password_hash, role, is_active FROM teacher_users WHERE username = ?`,
		username,
	)
	return scanTeacherUser(row)
}

func scanTeacherUser(row *sql.Row) (*model.TeacherUser, error) {
	var u model.TeacherUser
	var active int
	err := row.Scan(&u.ID, &u.Username, &u.DisplayName, &u.PasswordHash, &u.Role, &active)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	u.IsActive = active != 0
	return &u, nil
}
