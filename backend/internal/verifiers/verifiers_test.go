package verifiers

import (
	"testing"
)

func TestListPlugins(t *testing.T) {
	plugins := ListPlugins()
	if len(plugins) != 10 {
		t.Fatalf("expected 10 plugins, got %d", len(plugins))
	}
	expected := []string{"sign_mag_mul", "booth_mul", "restoring_div", "cache_direct_map", "ieee754_float", "pipeline_perf", "cache_set_assoc", "memory_expansion", "virtual_mem_paging", "isa_addressing"}
	for i, id := range expected {
		if plugins[i].PluginID != id || !plugins[i].Enabled {
			t.Errorf("plugin[%d] = %+v, want id=%s enabled=true", i, plugins[i], id)
		}
	}
}

func TestSignMagMulExactAndCarryOverAndError(t *testing.T) {
	// X = +0.1101, Y = +0.1011
	// Round 1 (y4=1, +X): 000000 + 001101 = 001101 -> shift: 000110 | 1101
	// Round 2 (y3=1, +X): 000110 + 001101 = 010011 -> shift: 001001 | 1110
	// Round 3 (y2=0, +0): 001001 + 000000 = 001001 -> shift: 000100 | 1111
	// Round 4 (y1=1, +X): 000100 + 001101 = 010001 -> shift: 001000 | 1111
	// Product = +0.10001111

	// 1. Exact match via Router
	exactParams := map[string]any{
		"x": "+0.1101",
		"y": "+0.1011",
		"steps": []map[string]any{
			{"step": 1, "operation": "+X", "shifted_partial_product": "000110", "shifted_multiplier_low": "1101"},
			{"step": 2, "operation": "+X", "shifted_partial_product": "001001", "shifted_multiplier_low": "1110"},
			{"step": 3, "operation": "+0", "shifted_partial_product": "000100", "shifted_multiplier_low": "1111"},
			{"step": 4, "operation": "+X", "shifted_partial_product": "001000", "shifted_multiplier_low": "1111"},
		},
		"final_sign_bit": "0",
		"final_product":  "+0.10001111",
	}
	res, err := Verify("sign_mag_mul", exactParams)
	if err != nil {
		t.Fatalf("Verify sign_mag_mul exact error: %v", err)
	}
	if res["passed"] != true || res["needs_attention"] != false {
		t.Fatalf("expected passed=true, needs_attention=false, got %+v", res)
	}
	if res["total_score"] != 30.0 {
		t.Fatalf("expected total_score=30.0, got %v", res["total_score"])
	}

	// 2. Round 2 has 1-bit independent error (001011 instead of 001001), Round 3 & 4 follow carry-over accurately!
	// Round 3 carry-over: 001011 + 0 = 001011 -> shift: 000101 | 1110 (wait: q from round 2 was 1110, so q3 = 1 + 111 = 1111)
	// Round 4 carry-over: 000101 + 001101 = 010010 -> shift: 001001 | 0111
	carryParams := map[string]any{
		"x": "+0.1101",
		"y": "+0.1011",
		"steps": []map[string]any{
			{"step": 1, "operation": "+X", "shifted_partial_product": "000110", "shifted_multiplier_low": "1101"},
			{"step": 2, "operation": "+X", "shifted_partial_product": "001011", "shifted_multiplier_low": "1110"},
			{"step": 3, "operation": "+0", "shifted_partial_product": "000101", "shifted_multiplier_low": "1111"},
			{"step": 4, "operation": "+X", "shifted_partial_product": "001001", "shifted_multiplier_low": "0111"},
		},
		"final_sign_bit": "0",
		"final_product":  "+0.10010111",
	}
	res2, err := Verify("sign_mag_mul", carryParams)
	if err != nil {
		t.Fatalf("Verify sign_mag_mul carry-over error: %v", err)
	}
	// 第 40 轮修复：最终乘积与末轮连带结果一致时应触发 carry_over_exempt（不扣分、不计独立错误）
	if res2["total_independent_errors"].(float64) != 1 {
		t.Fatalf("expected 1 independent error (step 2 only), got %v", res2["total_independent_errors"])
	}
	if res2["total_carry_over_exemptions"].(float64) != 3 {
		t.Fatalf("expected 3 carry-over exemptions (step 3 + step 4 + final_product), got %v", res2["total_carry_over_exemptions"])
	}
	// 30 - 5.5 (step 2) = 24.5
	if res2["total_score"].(float64) != 24.5 {
		t.Fatalf("expected total_score=24.5, got %v", res2["total_score"])
	}
	prodCheck := res2["product_check"].(map[string]any)
	if prodCheck["status"] != string(StatusCarryOverExempt) || prodCheck["deducted"] != false {
		t.Fatalf("expected product_check carry_over_exempt & deducted=false, got %+v", prodCheck)
	}
	if prodCheck["weight_points"].(float64) != 5.3 || prodCheck["earned_points"].(float64) != 5.3 {
		t.Fatalf("expected product_check weight=5.3 earned=5.3, got %+v", prodCheck)
	}
	if res2["needs_attention"] != true {
		t.Fatal("expected needs_attention=true")
	}
	diffs := res2["step_diffs"].([]any)
	if diffs[1].(map[string]any)["status"] != string(StatusIndependentError) {
		t.Errorf("step 2 status = %v, want independent_error", diffs[1].(map[string]any)["status"])
	}
	if diffs[2].(map[string]any)["status"] != string(StatusCarryOverExempt) {
		t.Errorf("step 3 status = %v, want carry_over_exempt", diffs[2].(map[string]any)["status"])
	}
	if diffs[3].(map[string]any)["status"] != string(StatusCarryOverExempt) {
		t.Errorf("step 4 status = %v, want carry_over_exempt", diffs[3].(map[string]any)["status"])
	}
}

func TestBoothMulVerifier(t *testing.T) {
	// First run with empty steps to verify standard expected steps, then pass exact steps.
	baseRep, err := VerifyBoothMul(BoothMulRequest{
		X:                       "-0.1101",
		Y:                       "+0.1011",
		MaxScore:                30.0,
		AllowCarryOverTolerance: true,
	})
	if err != nil {
		t.Fatalf("VerifyBoothMul base error: %v", err)
	}
	if len(baseRep.StepDiffs) != 5 {
		t.Fatalf("expected 5 Booth steps for 4-bit y, got %d", len(baseRep.StepDiffs))
	}

	steps := make([]BoothStepInput, 0, len(baseRep.StepDiffs))
	for _, sd := range baseRep.StepDiffs {
		q := sd.ExpectedQ
		steps = append(steps, BoothStepInput{
			Step:       sd.Step,
			AfterStepP: sd.ExpectedP,
			AfterStepQ: &q,
		})
	}
	exactRep, err := VerifyBoothMul(BoothMulRequest{
		X:                       "-0.1101",
		Y:                       "+0.1011",
		MaxScore:                30.0,
		AllowCarryOverTolerance: true,
		Steps:                   steps,
	})
	if err != nil {
		t.Fatalf("VerifyBoothMul exact error: %v", err)
	}
	if !exactRep.Passed || exactRep.TotalScore != 30.0 {
		t.Fatalf("expected Booth exact pass with 30.0, got passed=%v score=%v", exactRep.Passed, exactRep.TotalScore)
	}
}

func TestRestoringDivVerifier(t *testing.T) {
	// X = +0.1011 (11/16), Y = +0.1101 (13/16) -> 11/13 ≈ 0.1101_2
	res, err := Verify("restoring_div", map[string]any{
		"x":              "+0.1011",
		"y":              "+0.1101",
		"mode":           "non_restoring",
		"final_quotient": "+0.1101",
		"steps": []map[string]any{
			{"step": 0, "quotient_bit": "0"},
			{"step": 1, "quotient_bit": "1"},
			{"step": 2, "quotient_bit": "1"},
			{"step": 3, "quotient_bit": "0"},
			{"step": 4, "quotient_bit": "1"},
		},
	})
	if err != nil {
		t.Fatalf("Verify restoring_div error: %v", err)
	}
	if res["passed"] != true || res["total_score"].(float64) != 25.0 {
		t.Fatalf("expected passed=true score=25, got %+v", res)
	}

	// Overflow |X| >= |Y| must return an error
	if _, err := Verify("restoring_div", map[string]any{"x": "+0.1101", "y": "+0.1011"}); err == nil {
		t.Fatal("expected error when |X| >= |Y|")
	}
}

func TestCacheDirectMapVerifier(t *testing.T) {
	// Textbook Q18: 32-bit addr, 32-bit word, 4 words/block (16B -> 4b offset),
	// 4K words -> 1024 lines (10b index), 18b tag, write-back -> 20b/line, total = 148K位 (18.5KB).
	exactRes, err := Verify("cache_direct_map", map[string]any{
		"student_boxes": []map[string]any{
			{"label": "主存字块标记", "bits": 18},
			{"label": "Cache字块标记", "bits": 10},
			{"label": "字块内地址", "bits": 4},
		},
		"student_tag_entry_bits": 20,
		"student_total_capacity": "18.5KB",
	})
	if err != nil {
		t.Fatalf("Verify cache_direct_map exact error: %v", err)
	}
	if exactRes["passed"] != true || exactRes["total_score"].(float64) != 25.0 {
		t.Fatalf("expected exact pass 25.0, got %+v", exactRes)
	}
	if exactRes["expected_tag_bits"].(float64) != 18 ||
		exactRes["expected_index_bits"].(float64) != 10 ||
		exactRes["expected_offset_bits"].(float64) != 4 {
		t.Fatalf("unexpected bit widths: %+v", exactRes)
	}

	// Missed dirty bit (19 bits/line -> 147K位) triggers carry-over tolerance
	carryRes, err := Verify("cache_direct_map", map[string]any{
		"student_boxes": []map[string]any{
			{"label": "Tag", "bits": 18},
			{"label": "Index", "bits": 10},
			{"label": "Offset", "bits": 4},
		},
		"student_tag_entry_bits": 19,
		"student_total_capacity": "147K位",
	})
	if err != nil {
		t.Fatalf("Verify cache_direct_map carry-over error: %v", err)
	}
	if carryRes["total_independent_errors"].(float64) != 1 || carryRes["total_carry_over_exemptions"].(float64) != 1 {
		t.Fatalf("expected 1 independent error + 1 carry-over exemption, got %+v", carryRes)
	}
	// 第 40 轮修复：总容量触发连带免扣（Deducted: false）不再扣除 1/3 权重，25 - 4 (missed dirty bit) = 21.0
	if carryRes["total_score"].(float64) != 21.0 {
		t.Fatalf("expected score=21.0, got %v", carryRes["total_score"])
	}
}

// OCR 丢失一行不应整题扣分：缺失轮次在 assume_missing_is_ocr_uncertain=true 时不扣分，但转人工确认。
func TestSignMagMulOCRLostStepDoesNotZero(t *testing.T) {
	base := map[string]any{
		"x": "+0.1101",
		"y": "+0.1011",
		"steps": []map[string]any{
			{"step": 1, "operation": "+X", "shifted_partial_product": "000110", "shifted_multiplier_low": "1101"},
			{"step": 2, "operation": "+X", "shifted_partial_product": "001001", "shifted_multiplier_low": "1110"},
			{"step": 3, "operation": "+0", "shifted_partial_product": "000100", "shifted_multiplier_low": "1111"},
			// 第 4 轮 OCR 未识别，故意缺失
		},
		"final_sign_bit": "0",
		"final_product":  "+0.10001111",
	}

	strict, err := Verify("sign_mag_mul", cloneParams(base))
	if err != nil {
		t.Fatalf("strict verify error: %v", err)
	}
	if strict["suggested_score"].(float64) != 24.5 {
		t.Fatalf("strict missing step should deduct 5.5, got %v", strict["suggested_score"])
	}

	params := cloneParams(base)
	params["assume_missing_is_ocr_uncertain"] = true
	lenient, err := Verify("sign_mag_mul", params)
	if err != nil {
		t.Fatalf("lenient verify error: %v", err)
	}
	if lenient["total_ocr_uncertain"].(float64) != 1 {
		t.Fatalf("expected 1 ocr_uncertain step, got %v", lenient["total_ocr_uncertain"])
	}
	if lenient["suggested_score"].(float64) != 30.0 {
		t.Fatalf("ocr-lost step must not deduct, got %v", lenient["suggested_score"])
	}
	if lenient["needs_attention"] != true {
		t.Fatalf("ocr-lost step must require human review")
	}
}

func cloneParams(src map[string]any) map[string]any {
	out := make(map[string]any, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

func TestVerifiersScaledWeightsAndZeroFloor(t *testing.T) {
	// 1. Cache Direct Map: DiagramAsScoringPoint=false, all wrong => 0.0 (not 5.0!), scaled weights sum to MaxScore
	cacheAllWrong, err := Verify("cache_direct_map", map[string]any{
		"diagram_as_scoring_point": false,
		"max_score":                25.0,
		"student_tag_bits":         1,
		"student_index_bits":       1,
		"student_offset_bits":      1,
		"student_tag_entry_bits":   1,
		"student_total_capacity":   "1位",
	})
	if err != nil {
		t.Fatalf("cache all wrong error: %v", err)
	}
	if cacheAllWrong["total_score"].(float64) != 0.0 {
		t.Fatalf("cache all wrong with DiagramAsScoringPoint=false must be 0.0, got %v", cacheAllWrong["total_score"])
	}
	// Custom MaxScore = 20.0, all right => 20.0
	cacheScaledRight, err := Verify("cache_direct_map", map[string]any{
		"diagram_as_scoring_point": false,
		"max_score":                20.0,
		"student_tag_bits":         18,
		"student_index_bits":       10,
		"student_offset_bits":      4,
		"student_tag_entry_bits":   20,
		"student_total_capacity":   "18.5KB",
	})
	if err != nil {
		t.Fatalf("cache scaled right error: %v", err)
	}
	if cacheScaledRight["total_score"].(float64) != 20.0 {
		t.Fatalf("cache scaled right must be 20.0, got %v", cacheScaledRight["total_score"])
	}

	// 2. SignMagMul: all missing => 0.0 even when MaxScore=40.0
	smAllWrong, err := Verify("sign_mag_mul", map[string]any{
		"x":         "+0.1101",
		"y":         "+0.1011",
		"max_score": 40.0,
	})
	if err != nil {
		t.Fatalf("sign_mag_mul all wrong error: %v", err)
	}
	if smAllWrong["total_score"].(float64) != 0.0 {
		t.Fatalf("sign_mag_mul all wrong must be 0.0, got %v", smAllWrong["total_score"])
	}

	// 3. BoothMul: all missing => 0.0, scaled weight_points sum to MaxScore=20.0
	boothAllWrong, err := Verify("booth_mul", map[string]any{
		"x":         "-0.1101",
		"y":         "+0.1011",
		"max_score": 20.0,
	})
	if err != nil {
		t.Fatalf("booth_mul all wrong error: %v", err)
	}
	if boothAllWrong["total_score"].(float64) != 0.0 {
		t.Fatalf("booth_mul all wrong must be 0.0, got %v", boothAllWrong["total_score"])
	}
	bDiffs := boothAllWrong["step_diffs"].([]any)
	bSum := 0.0
	for _, sd := range bDiffs {
		bSum += sd.(map[string]any)["weight_points"].(float64)
	}
	if bSum != 20.0 {
		t.Fatalf("booth_mul weight_points sum = %v, want 20.0", bSum)
	}

	// 4. RestoringDiv: all missing => 0.0 (not 25.0!)
	divAllWrong, err := Verify("restoring_div", map[string]any{
		"x":         "+0.1011",
		"y":         "+0.1101",
		"mode":      "non_restoring",
		"max_score": 25.0,
	})
	if err != nil {
		t.Fatalf("restoring_div all wrong error: %v", err)
	}
	if divAllWrong["total_score"].(float64) != 0.0 {
		t.Fatalf("restoring_div all missing must be 0.0, got %v", divAllWrong["total_score"])
	}
}
