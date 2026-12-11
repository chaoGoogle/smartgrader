package server

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"smartgrader/backend/internal/model"
)

func TestSettingsAnalyzeRubricPromptRoundtripAndClear(t *testing.T) {
	srv := newTestServer(t)
	tok, _ := registerUser(t, srv, "rubric_prompt_admin", "提示词管理员", "password123")

	// Save non-empty analyze_rubric_prompt (trimmed)
	rec := doJSON(t, srv, http.MethodPut, "/api/settings", tok, map[string]any{
		"analyze_rubric_prompt": "  自定义 AI 分析采分点系统提示词  ",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT settings = %d: %s", rec.Code, rec.Body.String())
	}
	var saved model.RuntimeSettings
	_ = json.Unmarshal(rec.Body.Bytes(), &saved)
	if saved.AnalyzeRubricPrompt != "自定义 AI 分析采分点系统提示词" {
		t.Fatalf("PUT analyze_rubric_prompt = %q", saved.AnalyzeRubricPrompt)
	}

	// GET confirms persistence
	getRec := doJSON(t, srv, http.MethodGet, "/api/settings", tok, nil)
	var got model.RuntimeSettings
	_ = json.Unmarshal(getRec.Body.Bytes(), &got)
	if got.AnalyzeRubricPrompt != "自定义 AI 分析采分点系统提示词" {
		t.Fatalf("GET analyze_rubric_prompt = %q", got.AnalyzeRubricPrompt)
	}

	// Clear back to empty string -> falls back to default
	clrRec := doJSON(t, srv, http.MethodPut, "/api/settings", tok, map[string]any{
		"analyze_rubric_prompt": "   ",
	})
	if clrRec.Code != http.StatusOK {
		t.Fatalf("clear settings = %d: %s", clrRec.Code, clrRec.Body.String())
	}
	var cleared model.RuntimeSettings
	_ = json.Unmarshal(clrRec.Body.Bytes(), &cleared)
	if cleared.AnalyzeRubricPrompt != "" {
		t.Fatalf("expected cleared analyze_rubric_prompt to be empty, got %q", cleared.AnalyzeRubricPrompt)
	}
}

func TestReverseRubricDoesNotInvokeOCR(t *testing.T) {
	var modelCalls int
	stubModel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		modelCalls++
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"should not be called"}}]}`))
	}))
	defer stubModel.Close()

	srv := newTestServer(t)
	tok, _ := registerUser(t, srv, "rev_no_ocr", "管理员", "password123")
	putRec := doJSON(t, srv, http.MethodPut, "/api/settings", tok, map[string]any{
		"llm_api_base_url": stubModel.URL + "/v1",
	})
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT settings = %d: %s", putRec.Code, putRec.Body.String())
	}

	revRec := doMultipartUpload(t, srv, "/api/questions/reverse-rubric", tok, "ref.png", makeTestPNG(t, 120, 90, 5), map[string]string{
		"capability_tier": model.TierL3CircuitDrawing,
	})
	if revRec.Code != http.StatusOK {
		t.Fatalf("reverse-rubric = %d: %s", revRec.Code, revRec.Body.String())
	}
	if modelCalls != 0 {
		t.Fatalf("reverse-rubric must NOT invoke OCR/LLM endpoint, got %d calls", modelCalls)
	}
	var resp map[string]any
	_ = json.Unmarshal(revRec.Body.Bytes(), &resp)
	if resp["reference_image_id"] == nil || resp["reference_image_url"] == nil {
		t.Fatalf("missing image metadata in response: %+v", resp)
	}
	if _, hasOCR := resp["ocr_text"]; hasOCR {
		t.Fatalf("reverse-rubric must not emit ocr_text: %+v", resp)
	}
}

func TestAnalyzeRubricEndpointPromptOverrideImageDirectAndAuthz(t *testing.T) {
	type capturedReq struct {
		Path string
		Body map[string]any
	}
	var recorded []capturedReq
	stubModel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(b, &body)
		recorded = append(recorded, capturedReq{Path: r.URL.Path, Body: body})
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"checklist_items\":[{\"label\":\"译码器与片选\",\"desc\":\"2/4译码器\",\"points\":10,\"mode\":\"ai_precheck\"},{\"label\":\"地址数据线\",\"desc\":\"A0~A13\",\"points\":0,\"mode\":\"human_visual\"}],\"note\":\"直传参考图推导\"}"}}]}`))
	}))
	defer stubModel.Close()

	srv := newTestServer(t)
	tokA, _ := registerUser(t, srv, "analyze_owner", "教师A", "password123")
	tokB, _ := registerUser(t, srv, "analyze_other", "教师B", "password123")

	// Upload reference image owned by Teacher A
	upRec := doMultipartUpload(t, srv, "/api/images/upload", tokA, "ref_circuit.png", makeTestPNG(t, 320, 240, 11), nil)
	if upRec.Code != http.StatusOK {
		t.Fatalf("upload ref = %d: %s", upRec.Code, upRec.Body.String())
	}
	var upResp struct {
		AssetID int64 `json:"asset_id"`
	}
	_ = json.Unmarshal(upRec.Body.Bytes(), &upResp)

	// Invalid / non-existent reference_image_id -> 400
	badIDRec := doJSON(t, srv, http.MethodPost, "/api/questions/analyze-rubric", tokA, map[string]any{
		"question_no": "第4题", "title": "存储扩展", "capability_tier": model.TierL3CircuitDrawing,
		"max_score": 20, "reference_image_id": 999999,
	})
	if badIDRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for missing reference_image_id, got %d: %s", badIDRec.Code, badIDRec.Body.String())
	}

	// Cross-tenant reference_image_id -> 400
	crossRec := doJSON(t, srv, http.MethodPost, "/api/questions/analyze-rubric", tokB, map[string]any{
		"question_no": "第4题", "title": "存储扩展", "capability_tier": model.TierL3CircuitDrawing,
		"max_score": 20, "reference_image_id": upResp.AssetID,
	})
	if crossRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for cross-tenant reference_image_id, got %d: %s", crossRec.Code, crossRec.Body.String())
	}

	// Configure custom analyze_rubric_prompt & ocr_prompt
	setRec := doJSON(t, srv, http.MethodPut, "/api/settings", tokA, map[string]any{
		"llm_api_base_url":      stubModel.URL + "/v1",
		"ocr_prompt":            "SHOULD-NOT-BE-USED-FOR-ANALYZE",
		"analyze_rubric_prompt": "CUSTOM-RUBRIC-PROMPT-ONLY",
	})
	if setRec.Code != http.StatusOK {
		t.Fatalf("PUT settings = %d: %s", setRec.Code, setRec.Body.String())
	}

	// Trigger analyze-rubric with reference_image_id -> 1 multimodal LLM request, 0 OCR requests
	anRec := doJSON(t, srv, http.MethodPost, "/api/questions/analyze-rubric", tokA, map[string]any{
		"question_no":        "第4题",
		"title":              "图 3.13 存储器扩展",
		"capability_tier":    model.TierL3CircuitDrawing,
		"max_score":          20,
		"standard_answer":    "8片16K×4位分4组",
		"reference_image_id": upResp.AssetID,
	})
	if anRec.Code != http.StatusOK {
		t.Fatalf("analyze-rubric = %d: %s", anRec.Code, anRec.Body.String())
	}
	var anResp struct {
		ChecklistItems []model.ChecklistItem `json:"checklist_items"`
		Degraded       bool                  `json:"degraded"`
	}
	_ = json.Unmarshal(anRec.Body.Bytes(), &anResp)
	if anResp.Degraded || len(anResp.ChecklistItems) != 2 {
		t.Fatalf("unexpected analyze response: %+v", anResp)
	}
	sum := 0.0
	for _, it := range anResp.ChecklistItems {
		if it.Points <= 0 {
			t.Fatalf("expected positive normalized points, got %+v", anResp.ChecklistItems)
		}
		sum += it.Points
	}
	if math.Abs(sum-20.0) > 1e-6 {
		t.Fatalf("expected normalized sum 20.0, got %v", sum)
	}

	if len(recorded) != 1 {
		t.Fatalf("expected exactly 1 LLM request (zero OCR requests), got %d", len(recorded))
	}
	msgs := recorded[0].Body["messages"].([]any)
	sysContent := msgs[0].(map[string]any)["content"].(string)
	if sysContent != "CUSTOM-RUBRIC-PROMPT-ONLY" {
		t.Fatalf("expected custom prompt exact match, got %q", sysContent)
	}
	if strings.Contains(sysContent, "命题与阅卷助手") {
		t.Fatalf("default prompt leaked into custom system prompt: %q", sysContent)
	}
	userParts, ok := msgs[1].(map[string]any)["content"].([]any)
	if !ok || len(userParts) != 2 {
		t.Fatalf("expected multimodal user content with image, got %#v", msgs[1])
	}
	imgURL := userParts[1].(map[string]any)["image_url"].(map[string]any)["url"].(string)
	if !strings.HasPrefix(imgURL, "data:image/jpeg;base64,") {
		t.Fatalf("expected JPEG data URI, got %q", imgURL[:min(len(imgURL), 30)])
	}

	// Clear analyze_rubric_prompt -> next analyze-rubric falls back to built-in prompt
	clrRec := doJSON(t, srv, http.MethodPut, "/api/settings", tokA, map[string]any{
		"analyze_rubric_prompt": "",
	})
	if clrRec.Code != http.StatusOK {
		t.Fatalf("clear settings = %d: %s", clrRec.Code, clrRec.Body.String())
	}
	anRec2 := doJSON(t, srv, http.MethodPost, "/api/questions/analyze-rubric", tokA, map[string]any{
		"question_no":     "第4题",
		"title":           "图 3.13 存储器扩展",
		"capability_tier": model.TierL3CircuitDrawing,
		"max_score":       20,
	})
	if anRec2.Code != http.StatusOK {
		t.Fatalf("analyze-rubric 2 = %d: %s", anRec2.Code, anRec2.Body.String())
	}
	if len(recorded) != 2 {
		t.Fatalf("expected 2 total LLM requests, got %d", len(recorded))
	}
	msgs2 := recorded[1].Body["messages"].([]any)
	sysContent2 := msgs2[0].(map[string]any)["content"].(string)
	if !strings.Contains(sysContent2, "命题与阅卷助手") || strings.Contains(sysContent2, "CUSTOM-RUBRIC-PROMPT-ONLY") {
		t.Fatalf("expected fallback to built-in default prompt, got %q", sysContent2)
	}
}

func TestQuestionPayloadValidationChecklistAndMaxScore(t *testing.T) {
	srv := newTestServer(t)
	tok, _ := registerUser(t, srv, "q_val_teacher", "校验教师", "password123")

	asgRec := doJSON(t, srv, http.MethodPost, "/api/assignments", tok, map[string]any{
		"title": "校验测试作业", "course_name": "计组", "total_score": 100,
	})
	if asgRec.Code != http.StatusOK {
		t.Fatalf("create assignment = %d: %s", asgRec.Code, asgRec.Body.String())
	}
	var asg AssignmentSummary
	_ = json.Unmarshal(asgRec.Body.Bytes(), &asg)
	qEndpoint := fmt.Sprintf("/api/assignments/%d/questions", asg.ID)

	badPayloads := []struct {
		name    string
		payload map[string]any
	}{
		{
			name: "max_score <= 0",
			payload: map[string]any{
				"question_no": "Q1", "title": "T", "capability_tier": model.TierL1Text, "max_score": 0,
			},
		},
		{
			name: "max_score > 1000",
			payload: map[string]any{
				"question_no": "Q1", "title": "T", "capability_tier": model.TierL1Text, "max_score": 1001,
			},
		},
		{
			name: "empty checklist label",
			payload: map[string]any{
				"question_no": "Q1", "title": "T", "capability_tier": model.TierL1Text, "max_score": 20,
				"checklist_items_json": []map[string]any{
					{"label": "   ", "points": 10, "mode": "l1_semantic"},
				},
			},
		},
		{
			name: "negative checklist points",
			payload: map[string]any{
				"question_no": "Q1", "title": "T", "capability_tier": model.TierL1Text, "max_score": 20,
				"checklist_items_json": []map[string]any{
					{"label": "要点1", "points": -5, "mode": "l1_semantic"},
				},
			},
		},
		{
			name: "invalid checklist mode",
			payload: map[string]any{
				"question_no": "Q1", "title": "T", "capability_tier": model.TierL1Text, "max_score": 20,
				"checklist_items_json": []map[string]any{
					{"label": "要点1", "points": 10, "mode": "invalid_mode"},
				},
			},
		},
		{
			name: "checklist points sum exceeds max_score",
			payload: map[string]any{
				"question_no": "Q1", "title": "T", "capability_tier": model.TierL1Text, "max_score": 20,
				"checklist_items_json": []map[string]any{
					{"label": "要点1", "points": 12, "mode": "l1_semantic"},
					{"label": "要点2", "points": 10, "mode": "l1_semantic"},
				},
			},
		},
	}

	for _, tc := range badPayloads {
		t.Run(tc.name, func(t *testing.T) {
			rec := doJSON(t, srv, http.MethodPost, qEndpoint, tok, tc.payload)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("expected 400 for %s, got %d: %s", tc.name, rec.Code, rec.Body.String())
			}
		})
	}

	// Valid creation with empty mode defaults cleanly based on capability_tier
	okRec := doJSON(t, srv, http.MethodPost, qEndpoint, tok, map[string]any{
		"question_no": "Q1", "title": "竖式计算", "capability_tier": model.TierL2BinaryVertical, "max_score": 20,
		"checklist_items_json": []map[string]any{
			{"label": "步骤1", "points": 10, "mode": ""},
			{"label": "步骤2", "points": 10, "mode": "code_verify"},
		},
	})
	if okRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for valid question, got %d: %s", okRec.Code, okRec.Body.String())
	}
	var created QuestionItem
	_ = json.Unmarshal(okRec.Body.Bytes(), &created)
	if len(created.ChecklistItemsJSON) != 2 || created.ChecklistItemsJSON[0].Mode != "code_verify" {
		t.Fatalf("expected defaulted mode code_verify, got %+v", created.ChecklistItemsJSON)
	}

	// PUT update also rejects sum > max_score
	badPut := doJSON(t, srv, http.MethodPut, fmt.Sprintf("/api/questions/%d", created.ID), tok, map[string]any{
		"question_no": "Q1", "title": "竖式计算", "capability_tier": model.TierL2BinaryVertical, "max_score": 15,
		"checklist_items_json": []map[string]any{
			{"label": "步骤1", "points": 10, "mode": "code_verify"},
			{"label": "步骤2", "points": 10, "mode": "code_verify"},
		},
	})
	if badPut.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on PUT sum > max_score, got %d: %s", badPut.Code, badPut.Body.String())
	}
}
