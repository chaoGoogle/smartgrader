package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"smartgrader/backend/internal/model"
	"smartgrader/backend/internal/verifiers"
)

func TestRound36CacheTagDoesNotMisMatchCacheBlockIndex(t *testing.T) {
	q := &model.AssignmentQuestion{
		Title:          "直接映射 Cache 地址划分",
		MaxScore:       20,
		CapabilityTier: model.TierL1DiagramCalc,
		VerifierParams: map[string]any{
			"main_mem_kb":        1024,
			"cache_kb":           16,
			"block_bytes":        16,
			"include_valid_bit":  true,
			"max_score":          20,
		},
	}
	// Cache字块标记 出现在 主存字块标记 之前，旧版 reCacheTag 会把 10 误认为 tag_bits
	ocrText := "Cache字块标记 10位，主存字块标记 6位，块内地址 4位，标记阵列每行 7位，总容量 138240b"
	out := gradeL1DiagramCalc(context.Background(), q, ocrText, nil)
	if out.Diff == nil {
		t.Fatalf("expected non-nil diff report")
	}
	// 正确解析后，actual 必须为 Tag=6, Index=10, Offset=4（而不是被 Cache字块标记 误匹配成 Tag=10）
	raw, _ := json.Marshal(out.Diff)
	if !strings.Contains(string(raw), "Tag=6, Index=10, Offset=4") {
		t.Fatalf("expected Tag=6, Index=10, Offset=4 in diff report, got: %s", string(raw))
	}
}

func TestRound36DecimalBoothAndSubscriptedRestoringDivRegex(t *testing.T) {
	pair := reBinPair.FindStringSubmatch("第1步：00.0110 | 10101")
	if len(pair) != 3 || pair[1] != "00.0110" || pair[2] != "10101" {
		t.Fatalf("reBinPair failed to preserve decimal double-sign bits: %v", pair)
	}
	single := reBinSingle.FindStringSubmatch("第2步 部分积 11.0111")
	if len(single) != 2 || single[1] != "11.0111" {
		t.Fatalf("reBinSingle failed to preserve decimal double-sign bits: %v", single)
	}

	q1 := reDivQBit.FindStringSubmatch("第1步：q1 = 0, r1 = 11011")
	if len(q1) != 2 || q1[1] != "0" {
		t.Fatalf("reDivQBit misparsed subscripted q1: %v", q1)
	}
	r1 := reDivRem.FindStringSubmatch("第1步：q1 = 0, r1 = 11011")
	if len(r1) != 2 || r1[1] != "11011" {
		t.Fatalf("reDivRem misparsed subscripted r1: %v", r1)
	}
	r0 := reDivRem.FindStringSubmatch("r0 = 1.1110")
	if len(r0) != 2 || r0[1] != "1.1110" {
		t.Fatalf("reDivRem misparsed decimal r0: %v", r0)
	}
}

func TestRound36ExtractL2VerticalStepsFiltersMalformedFields(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		resp := map[string]any{
			"choices": []map[string]any{
				{
					"message": map[string]any{
						"content": `{
							"steps": [
								{"step": "第1步", "after_step_p": "00.0110"},
								{"step": 1, "after_step_p": "00.0110", "after_step_q": ["10101"], "unexpected_obj": {"a": 1}}
							],
							"final_product": "-0.01111"
						}`,
					},
				},
			},
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer ts.Close()

	client := NewLLMClient(LLMConfig{
		Mode:      LLMModeLocal,
		BaseURL:   ts.URL,
		ModelName:  "test-model",
	}, ts.Client())
	ext, ok := client.ExtractL2VerticalSteps(context.Background(), "booth_mul", &model.AssignmentQuestion{Title: "Booth 乘法"}, "第1步 ...")
	if !ok || ext == nil {
		t.Fatalf("expected ExtractL2VerticalSteps to succeed")
	}
	if len(ext.Steps) != 1 {
		t.Fatalf("expected invalid non-numeric step to be skipped, got %d steps: %+v", len(ext.Steps), ext.Steps)
	}
	if _, hasBadField := ext.Steps[0]["after_step_q"]; hasBadField {
		t.Fatalf("expected array field after_step_q to be omitted, got %+v", ext.Steps[0])
	}
	if _, hasExtra := ext.Steps[0]["unexpected_obj"]; hasExtra {
		t.Fatalf("expected unknown field unexpected_obj to be omitted, got %+v", ext.Steps[0])
	}

	// 验证清洗后的 steps 可以无错进入 verifiers.Verify 反序列化
	_, err := verifiers.Verify("booth_mul", map[string]any{
		"x":         "0.1101",
		"y":         "-0.1011",
		"steps":         ext.Steps,
		"final_product": ext.FinalProduct,
		"max_score":     20,
	})
	if err != nil {
		t.Fatalf("verifiers.Verify failed on cleaned steps: %v", err)
	}
}

func TestRound36GradeL2BinaryVerticalPreservesAttentionReason(t *testing.T) {
	plugin := "sign_mag_mul"
	q := &model.AssignmentQuestion{
		Title:           "原码一位乘",
		MaxScore:        30,
		CapabilityTier:  model.TierL2BinaryVertical,
		VerifierPlugin:  &plugin,
		VerifierParams:  map[string]any{"x": "0.1101", "y": "-0.1011", "max_score": 30},
	}
	// 空 OCR 文本导致零有效步骤，sign_mag_mul 返回 attention_reason 且 indErrors=0
	out := gradeL2BinaryVertical(context.Background(), q, "", nil)
	if !out.NeedsAttention {
		t.Fatalf("expected NeedsAttention=true for empty OCR")
	}
	if strings.Contains(out.AttentionReason, "0 处错位") {
		t.Fatalf("expected verifier attention_reason to be preserved instead of '0 处错位', got %q", out.AttentionReason)
	}
}
