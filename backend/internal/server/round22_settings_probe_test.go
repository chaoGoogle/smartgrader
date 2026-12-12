package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"smartgrader/backend/internal/model"
)

func TestApplyProbeOverrides_ClearsEmptyURLAndDropsSavedSecretOnHostChange(t *testing.T) {
	srv := &Server{}
	base := model.RuntimeSettings{
		LLMAPIBaseURL: "https://api.example.com/v1",
		LLMAPIKey:     "sk-secret-123456",
	}

	// 1. 显式传入空 URL 时应覆盖为空串（由后续 ValidateOutboundURL 拒绝），不能沿用旧 URL
	reqEmpty := httptest.NewRequest(http.MethodPost, "/api/settings/test-llm", strings.NewReader(`{"llm_api_base_url":""}`))
	outEmpty, err := srv.applyProbeOverrides(reqEmpty, base)
	if err != nil {
		t.Fatalf("applyProbeOverrides 返回意外错误: %v", err)
	}
	if outEmpty.LLMAPIBaseURL != "" {
		t.Fatalf("显式清空 llm_api_base_url 后应为空串，实际 %q", outEmpty.LLMAPIBaseURL)
	}

	// 2. 切换不同目标主机且携带脱敏占位符时，不得把旧主机密钥转发给新主机
	reqOtherHost := httptest.NewRequest(
		http.MethodPost,
		"/api/settings/test-llm",
		strings.NewReader(`{"llm_api_base_url":"http://127.0.0.1:1234/v1","llm_api_key":"sk-s****3456"}`),
	)
	outOther, err := srv.applyProbeOverrides(reqOtherHost, base)
	if err != nil {
		t.Fatalf("applyProbeOverrides 返回意外错误: %v", err)
	}
	if outOther.LLMAPIKey != "" {
		t.Fatalf("切换主机后不应携带旧主机密钥，实际 %q", outOther.LLMAPIKey)
	}
}
