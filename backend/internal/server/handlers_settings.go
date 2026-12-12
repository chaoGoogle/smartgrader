package server

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"

	"smartgrader/backend/internal/applog"
	"smartgrader/backend/internal/model"
	"smartgrader/backend/internal/security"
	"smartgrader/backend/internal/service"
	"smartgrader/backend/internal/verifiers"
)

const settingsKeyEngineConfig = "engine_config"

type storedEngineConfig struct {
	OcrPrompt                *string  `json:"ocr_prompt,omitempty"`
	AnalyzeRubricPrompt      *string  `json:"analyze_rubric_prompt,omitempty"`
	LLMAPIBaseURL            *string  `json:"llm_api_base_url,omitempty"`
	LLMAPIKey                *string  `json:"llm_api_key,omitempty"`
	LLMModelName             *string  `json:"llm_model_name,omitempty"`
	LLMTimeoutSeconds        *float64 `json:"llm_timeout_seconds,omitempty"`
	LLMMaxTokens             *int     `json:"llm_max_tokens,omitempty"`
	ImageLosslessSlimEnabled *bool    `json:"image_lossless_slim_enabled,omitempty"`
}

// sameSecretOrigin 判断新旧接口地址是否属于同一协议与主机，防止跨主机或 HTTPS 降级 HTTP 时泄露旧凭证。
func sameSecretOrigin(oldRaw, newRaw string) bool {
	oldTrim := strings.TrimSpace(oldRaw)
	newTrim := strings.TrimSpace(newRaw)
	uOld, errOld := url.Parse(oldTrim)
	uNew, errNew := url.Parse(newTrim)
	if errOld != nil || errNew != nil || uOld.Scheme == "" || uOld.Host == "" || uNew.Scheme == "" || uNew.Host == "" {
		return strings.EqualFold(oldTrim, newTrim)
	}
	return strings.EqualFold(uOld.Scheme, uNew.Scheme) && strings.EqualFold(uOld.Host, uNew.Host)
}

func (s *Server) loadRuntimeSettingsChecked(includeSecrets bool) (model.RuntimeSettings, error) {
	rt := model.RuntimeSettings{
		LLMAPIBaseURL:              s.cfg.LLMAPIBaseURL,
		LLMAPIKey:                  s.cfg.LLMAPIKey,
		LLMModelName:               s.cfg.LLMModelName,
		LLMTimeoutSeconds:          s.cfg.LLMTimeoutSeconds,
		LLMMaxTokens:               s.cfg.LLMMaxTokens,
		ImageLosslessSlimEnabled:   true,
		MandatoryHumanReviewLocked: true,
	}

	var raw string
	err := s.db.QueryRow(`SELECT value_json FROM system_settings WHERE key = ?`, settingsKeyEngineConfig).Scan(&raw)
	if err == nil {
		if strings.TrimSpace(raw) != "" {
			var saved storedEngineConfig
			if uErr := json.Unmarshal([]byte(raw), &saved); uErr != nil {
				return rt, uErr
			}
			if saved.OcrPrompt != nil {
				rt.OcrPrompt = *saved.OcrPrompt
			}
			if saved.AnalyzeRubricPrompt != nil {
				rt.AnalyzeRubricPrompt = *saved.AnalyzeRubricPrompt
			}
			if saved.LLMAPIBaseURL != nil {
				rt.LLMAPIBaseURL = *saved.LLMAPIBaseURL
			}
			if saved.LLMAPIKey != nil {
				rt.LLMAPIKey = *saved.LLMAPIKey
			}
			if saved.LLMModelName != nil {
				rt.LLMModelName = *saved.LLMModelName
			}
			if saved.LLMTimeoutSeconds != nil && *saved.LLMTimeoutSeconds > 0 {
				rt.LLMTimeoutSeconds = *saved.LLMTimeoutSeconds
			}
			if saved.LLMMaxTokens != nil && *saved.LLMMaxTokens > 0 {
				rt.LLMMaxTokens = *saved.LLMMaxTokens
			}
			if saved.ImageLosslessSlimEnabled != nil {
				rt.ImageLosslessSlimEnabled = *saved.ImageLosslessSlimEnabled
			}
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return rt, err
	}

	rt.MandatoryHumanReviewLocked = true

	plugins := verifiers.ListPlugins()
	rt.VerifierPlugins = make([]model.VerifierPluginMeta, 0, len(plugins))
	for _, p := range plugins {
		rt.VerifierPlugins = append(rt.VerifierPlugins, model.VerifierPluginMeta{
			PluginID: p.PluginID,
			Name:     p.Name,
			Enabled:  p.Enabled,
		})
	}

	if !includeSecrets {
		rt.LLMAPIKey = security.MaskSecret(rt.LLMAPIKey)
	}
	return rt, nil
}

func (s *Server) loadRuntimeSettings(includeSecrets bool) model.RuntimeSettings {
	rt, _ := s.loadRuntimeSettingsChecked(includeSecrets)
	return rt
}

func (s *Server) handleGetSettings(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.loadRuntimeSettings(false))
}

func (s *Server) handlePutSettings(w http.ResponseWriter, r *http.Request) {
	var req storedEngineConfig
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()

	cur, err := s.loadRuntimeSettingsChecked(true)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取当前引擎设置失败")
		return
	}

	origBaseURL := cur.LLMAPIBaseURL
	originChanged := false
	if req.LLMAPIBaseURL != nil {
		canonical, err := security.ValidateOutboundURL(*req.LLMAPIBaseURL, "大模型服务地址")
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		originChanged = !sameSecretOrigin(origBaseURL, canonical)
		cur.LLMAPIBaseURL = canonical
	}

	if req.LLMAPIKey != nil && !strings.Contains(*req.LLMAPIKey, "****") {
		cur.LLMAPIKey = strings.TrimSpace(*req.LLMAPIKey)
	} else if originChanged {
		// 切换目标主机或降级协议时，清空旧地址已保存的凭证，避免误发到新目标
		cur.LLMAPIKey = ""
	}

	if req.OcrPrompt != nil {
		cur.OcrPrompt = strings.TrimSpace(*req.OcrPrompt)
	}
	if req.AnalyzeRubricPrompt != nil {
		cur.AnalyzeRubricPrompt = strings.TrimSpace(*req.AnalyzeRubricPrompt)
	}
	if req.LLMModelName != nil {
		cur.LLMModelName = strings.TrimSpace(*req.LLMModelName)
	}
	if req.LLMTimeoutSeconds != nil {
		t := *req.LLMTimeoutSeconds
		if math.IsNaN(t) || math.IsInf(t, 0) {
			writeError(w, http.StatusBadRequest, "大模型超时时间必须为有效数值")
			return
		}
		if t < 10 {
			t = 10
		} else if t > 600 {
			t = 600
		}
		cur.LLMTimeoutSeconds = t
	}
	if req.LLMMaxTokens != nil {
		mt := *req.LLMMaxTokens
		if mt < 256 {
			mt = 256
		} else if mt > 32768 {
			mt = 32768
		}
		cur.LLMMaxTokens = mt
	}
	if req.ImageLosslessSlimEnabled != nil {
		cur.ImageLosslessSlimEnabled = *req.ImageLosslessSlimEnabled
	}

	toStore := map[string]any{
		"ocr_prompt":                    cur.OcrPrompt,
		"analyze_rubric_prompt":         cur.AnalyzeRubricPrompt,
		"llm_api_base_url":              cur.LLMAPIBaseURL,
		"llm_api_key":                   cur.LLMAPIKey,
		"llm_model_name":                cur.LLMModelName,
		"llm_timeout_seconds":           cur.LLMTimeoutSeconds,
		"llm_max_tokens":                cur.LLMMaxTokens,
		"image_lossless_slim_enabled":   cur.ImageLosslessSlimEnabled,
		"mandatory_human_review_locked": true,
	}
	encoded, err := json.Marshal(toStore)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "序列化设置失败")
		return
	}

	_, err = s.db.Exec(
		`INSERT INTO system_settings (key, value_json, updated_at)
		 VALUES (?, ?, CURRENT_TIMESTAMP)
		 ON CONFLICT(key) DO UPDATE SET value_json = excluded.value_json, updated_at = CURRENT_TIMESTAMP`,
		settingsKeyEngineConfig, string(encoded),
	)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "保存设置失败")
		return
	}

	applog.Info("settings", "已保存引擎配置", "endpoint="+cur.LLMAPIBaseURL+" model="+cur.LLMModelName)
	writeJSON(w, http.StatusOK, s.loadRuntimeSettings(false))
}

// applyProbeOverrides allows POST /api/settings/test-ocr and test-llm to test
// unsaved form inputs immediately, while staying backward-compatible with empty bodies.
func (s *Server) applyProbeOverrides(r *http.Request, base model.RuntimeSettings) (model.RuntimeSettings, error) {
	if r == nil || r.Body == nil {
		return base, nil
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 64*1024))
	if err != nil || len(strings.TrimSpace(string(raw))) == 0 {
		return base, nil
	}
	var req storedEngineConfig
	if err := json.Unmarshal(raw, &req); err != nil {
		return base, err
	}
	origBaseURL := base.LLMAPIBaseURL
	originChanged := false
	if req.LLMAPIBaseURL != nil {
		trimmedURL := strings.TrimSpace(*req.LLMAPIBaseURL)
		base.LLMAPIBaseURL = trimmedURL
		originChanged = !sameSecretOrigin(origBaseURL, trimmedURL)
	}
	if req.LLMAPIKey != nil && !strings.Contains(*req.LLMAPIKey, "****") {
		base.LLMAPIKey = strings.TrimSpace(*req.LLMAPIKey)
	} else if originChanged {
		// 切换到不同目标主机或降级协议时禁止携带旧地址已保存的凭证
		base.LLMAPIKey = ""
	}
	if req.LLMModelName != nil {
		base.LLMModelName = strings.TrimSpace(*req.LLMModelName)
	}
	if req.LLMTimeoutSeconds != nil {
		t := *req.LLMTimeoutSeconds
		if math.IsNaN(t) || math.IsInf(t, 0) {
			return base, errors.New("大模型超时时间必须为有效数值")
		}
		if t < 10 {
			t = 10
		} else if t > 600 {
			t = 600
		}
		base.LLMTimeoutSeconds = t
	}
	return base, nil
}

func (s *Server) handleTestOCR(w http.ResponseWriter, r *http.Request) {
	rt, err := s.applyProbeOverrides(r, s.loadRuntimeSettings(true))
	if err != nil {
		writeError(w, http.StatusBadRequest, "请求参数解析失败")
		return
	}
	canonical, err := security.ValidateOutboundURL(rt.LLMAPIBaseURL, "OCR 服务地址")
	if err != nil {
		applog.Warn("ocr", "OCR 连通性测试地址校验失败", err.Error())
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	rt.LLMAPIBaseURL = canonical
	client := service.BuildOCRClientFromSettings(s.cfg, &rt)
	res := client.HealthCheck(r.Context())
	writeJSON(w, http.StatusOK, res)
}

// handleAIStatus probes the saved AI (LLM/OCR) service for any authenticated user
// so the frontend can check connectivity on startup and gate AI-only actions when unreachable.
func (s *Server) handleAIStatus(w http.ResponseWriter, r *http.Request) {
	rt := s.loadRuntimeSettings(true)
	canonical, err := security.ValidateOutboundURL(rt.LLMAPIBaseURL, "大模型服务地址")
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":       false,
			"endpoint": rt.LLMAPIBaseURL,
			"detail":   err.Error(),
		})
		return
	}
	rt.LLMAPIBaseURL = canonical
	client := service.BuildLLMClientFromSettings(s.cfg, &rt)
	res := client.HealthCheck(r.Context())
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleTestLLM(w http.ResponseWriter, r *http.Request) {
	rt, err := s.applyProbeOverrides(r, s.loadRuntimeSettings(true))
	if err != nil {
		writeError(w, http.StatusBadRequest, "请求参数解析失败")
		return
	}
	canonical, err := security.ValidateOutboundURL(rt.LLMAPIBaseURL, "大模型服务地址")
	if err != nil {
		applog.Warn("llm", "大模型连通性测试地址校验失败", err.Error())
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	rt.LLMAPIBaseURL = canonical
	client := service.BuildLLMClientFromSettings(s.cfg, &rt)
	res := client.HealthCheck(r.Context())
	writeJSON(w, http.StatusOK, res)
}
