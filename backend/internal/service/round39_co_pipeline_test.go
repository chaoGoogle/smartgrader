package service

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"smartgrader/backend/internal/config"
	"smartgrader/backend/internal/db"
	"smartgrader/backend/internal/model"
	"smartgrader/backend/internal/verifiers"
)

func strPtr39(s string) *string { return &s }

// TestRound39ClassifierSetAssocGuardWeightsPluginsAndTaxonomy 验证分类器排他守卫、词库修正、新插件映射与错因词表。
func TestRound39ClassifierSetAssocGuardWeightsPluginsAndTaxonomy(t *testing.T) {
	// 1. 组相联含大量共享词（块内地址、回写法、脏位、标记阵列、Cache）绝不倒挂为直接映射
	qSetAssoc := &model.AssignmentQuestion{
		Title:          "4路组相联 Cache 地址划分：求块内地址、标记阵列、回写法脏位与总容量",
		CapabilityTier: model.TierL1DiagramCalc,
	}
	resSA := ClassifyCOQuestion(qSetAssoc)
	if resSA.QuestionType != COTypeCacheSetAssoc {
		t.Fatalf("期望判定为 cache_set_assoc，实际 %+v", resSA)
	}

	// 2. 全相联/set-associative 即使同时提到直接映射对比词也绝不判为 direct_map
	qFullAssoc := &model.AssignmentQuestion{
		Title:          "全相联 Cache 回写法含脏位与标记阵列、主存字块标记计算",
		CapabilityTier: model.TierL1DiagramCalc,
	}
	if resFA := ClassifyCOQuestion(qFullAssoc); resFA.QuestionType == COTypeCacheDirectMap {
		t.Fatalf("命中全相联时绝不得判为 cache_direct_map: %+v", resFA)
	}

	// 3. 纯分数 "2/4"、"3/8" 不再误命中主存扩展；"2/4译码" / "3-8译码" 可命中
	qFrac := &model.AssignmentQuestion{
		Title:          "求概率 2/4 与 3/8 的期望值",
		CapabilityTier: model.TierL1Text,
	}
	if resF := ClassifyCOQuestion(qFrac); resF.QuestionType == COTypeMemoryExpansion {
		t.Fatalf("纯分数 2/4 与 3/8 不应误判为主存扩展: %+v", resF)
	}
	qDec := &model.AssignmentQuestion{
		Title:          "采用 2/4译码 与 3-8译码 实现芯片片选",
		CapabilityTier: model.TierL1Text,
	}
	if resD := ClassifyCOQuestion(qDec); resD.QuestionType != COTypeMemoryExpansion {
		t.Fatalf("包含 2/4译码/3-8译码 应判为 memory_expansion，实际 %+v", resD)
	}

	// 4. 仅含 "CPI"（降权至 2.0 < 3.0 阈值）不应误吸非流水线题
	qOnlyCPI := &model.AssignmentQuestion{
		Title:          "某单周期处理器主频 2GHz，求程序平均 CPI 与执行时间",
		CapabilityTier: model.TierL1Text,
	}
	if resCPI := ClassifyCOQuestion(qOnlyCPI); resCPI.QuestionType == COTypePipelineHazard {
		t.Fatalf("仅含 CPI 不应误吸为 pipeline_hazard: %+v", resCPI)
	}

	// 5. 显式插件 cache_set_assoc / memory_expansion（含大小写与空白）
	if res := ClassifyCOQuestion(&model.AssignmentQuestion{VerifierPlugin: strPtr39("  CACHE_SET_ASSOC ")}); res.QuestionType != COTypeCacheSetAssoc || res.Source != "verifier_plugin" {
		t.Fatalf("cache_set_assoc 插件分类异常: %+v", res)
	}
	if res := ClassifyCOQuestion(&model.AssignmentQuestion{VerifierPlugin: strPtr39(" Memory_Expansion ")}); res.QuestionType != COTypeMemoryExpansion || res.Source != "verifier_plugin" {
		t.Fatalf("memory_expansion 插件分类异常: %+v", res)
	}

	// 6. COErrorTaxonomy 覆盖全部题型且返回独立切片副本
	allTypes := []COQuestionType{
		COTypeBinaryVertical, COTypeIEEE754Float, COTypeCacheDirectMap,
		COTypeCacheSetAssoc, COTypeMemoryExpansion, COTypeHammingECC,
		COTypePipelineHazard, COTypeISAAddressing, COTypeDatapathControl,
		COTypeCircuitTiming, COTypeConceptCompare, COTypeGeneral,
	}
	for _, ct := range allTypes {
		tags := COErrorTaxonomy(ct)
		if len(tags) < 3 {
			t.Fatalf("题型 %s 错因词表过短: %+v", ct, tags)
		}
		orig := tags[0]
		tags[0] = "MUTATED"
		if COErrorTaxonomy(ct)[0] != orig {
			t.Fatalf("COErrorTaxonomy(%s) 未返回副本", ct)
		}
	}
}

// TestRound39IEEE754AndPipelineExtractionAndThreeStagePipeline 验证 IEEE 754、流水线、组相联、主存扩展的正则抽取与三级管线。
func TestRound39IEEE754AndPipelineExtractionAndThreeStagePipeline(t *testing.T) {
	// 1. IEEE 754 键名对齐与 student_decimal 抽取
	ieeeFields := extractIEEE754Fields("符号位 S=1，阶码 E=10000010，尾数 M=10011000000000000000000，十六进制=0xC14C0000，十进制真值≈-12.75")
	if ieeeFields["student_sign_bit"] != "1" ||
		ieeeFields["student_exponent_bits"] != "10000010" ||
		ieeeFields["student_mantissa_bits"] != "10011000000000000000000" ||
		ieeeFields["student_hex"] != "C14C0000" ||
		ieeeFields["student_decimal"] != "-12.75" {
		t.Fatalf("extractIEEE754Fields 键名或值不符: %+v", ieeeFields)
	}

	// 2. pipeline_perf 词边界保护 + [=:：≈] 支持 + 原始字符串透传
	pipeFields := extractPipelinePerfFields("Cache=64，Stage=5，时钟周期=20ns，总时间：280ns，TP≈10/280，S=50/14，E≈71.4%，CPI:1.4")
	if pipeFields["student_clock_cycle_ns"] != "20ns" ||
		pipeFields["student_total_time_ns"] != "280ns" ||
		pipeFields["student_throughput"] != "10/280" ||
		pipeFields["student_speedup"] != "50/14" ||
		pipeFields["student_efficiency"] != "71.4%" ||
		pipeFields["student_cpi"] != "1.4" {
		t.Fatalf("extractPipelinePerfFields 抽取异常: %+v", pipeFields)
	}
	// 验证词边界：Cache=64 / Bytes=12 不应误触发 E / S
	pipeNoise := extractPipelinePerfFields("Cache=64 Bytes=12 STEP=3")
	if len(pipeNoise) != 0 {
		t.Fatalf("带词边界的 pipeline_perf 正则不应误匹配 Cache/Bytes/STEP: %+v", pipeNoise)
	}

	// 3. IEEE 754 三级管线：正则缺尾数 -> LLM 结构化补抽 -> 确定性验算通过
	llmCalls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		llmCalls++
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"student_mantissa_bits\":\"10011000000000000000000\",\"student_hex\":\"C14C0000\"}"}}]}`))
	}))
	defer srv.Close()
	llmCli := NewLLMClient(LLMConfig{BaseURL: srv.URL + "/v1", ModelName: "test-llm"}, srv.Client())

	qIEEE := &model.AssignmentQuestion{
		ID:             3901,
		QuestionNo:     "第1题",
		Title:          "将 -12.75 转为 IEEE 754 单精度浮点数",
		CapabilityTier: model.TierL1Text,
		MaxScore:       10,
		VerifierPlugin: strPtr39("  IEEE754_FLOAT "),
		VerifierParams: map[string]any{"precision": "single", "direction": "dec_to_ieee", "input_value": "-12.75"},
	}
	outIEEE := gradeSingleQuestion(AnalysisContext{
		Ctx:           context.Background(),
		LLMClient:     llmCli,
		Question:      qIEEE,
		Text:          "符号位 S=1，阶码 E=10000010", // 故意缺失尾数和十六进制，触发二级 LLM 补抽
		RegionMatched: true,
	})
	if llmCalls != 1 {
		t.Fatalf("期望不完整抽取触发 1 次 LLM 补抽，实际 %d 次", llmCalls)
	}
	if outIEEE.Score != 10 {
		t.Fatalf("期望 IEEE 754 补抽后验算满分 10，实际 %v (diff=%+v)", outIEEE.Score, outIEEE.Diff)
	}
	profIEEE, _ := outIEEE.Diff["analysis_profile"].(map[string]any)
	if profIEEE["strategy_id"] != "ieee754_float_verifier" || profIEEE["mode"] != string(AnalysisModeHybridExtractVerify) {
		t.Fatalf("analysis_profile 失真: %+v", profIEEE)
	}

	// 4. 抽取全空 -> 优雅降级 gradeL1Text 且 analysis_profile 不失真
	outEmptyFields := gradeSingleQuestion(AnalysisContext{
		Ctx:           context.Background(),
		Question:      qIEEE,
		Text:          "我认为这是一道关于浮点数表示方法的概念题", // 抽不出任何可验算字段，无 LLM
		RegionMatched: true,
	})
	profFallback, _ := outEmptyFields.Diff["analysis_profile"].(map[string]any)
	if profFallback["strategy_id"] != "specialized_l1_llm" || profFallback["mode"] != string(AnalysisModeSpecializedLLM) {
		t.Fatalf("全空降级时 analysis_profile 应真实记录 specialized_l1_llm，实际: %+v", profFallback)
	}
	if fbReason, _ := profFallback["verifier_fallback_reason"].(string); fbReason == "" {
		t.Fatalf("全空降级时应写入 verifier_fallback_reason，实际: %+v", profFallback)
	}

	// 5. cache_set_assoc 与 memory_expansion 正则字段严格对齐 + 验算器未注册时优雅降级
	saFields := extractCacheSetAssocFields("主存标记 20 位，组号 8 位，块内偏移 4 位，标记项 = 20+1+1 = 22 位，总容量 = 150K位，命中次数=6次，命中率=75%")
	if saFields["student_tag_bits"] != 20 ||
		saFields["student_set_index_bits"] != 8 ||
		saFields["student_offset_bits"] != 4 ||
		saFields["student_tag_entry_bits"] != 22 ||
		saFields["student_total_capacity"] != "150K位" ||
		saFields["student_hit_count"] != 6 ||
		saFields["student_hit_rate"] != "75%" {
		t.Fatalf("extractCacheSetAssocFields 字段名或值不符: %+v", saFields)
	}

	memFields := extractMemoryExpansionFields("字扩展组数=4组，位扩展每组片数=2片，总片数=8片，片内地址线=14位，总地址线=16位，采用2/4译码器，各组地址范围 0000H-3FFFH、4000H-7FFFH")
	if memFields["student_word_groups"] != 4 ||
		memFields["student_bit_chips_per_group"] != 2 ||
		memFields["student_total_chips"] != 8 ||
		memFields["student_chip_addr_lines"] != 14 ||
		memFields["student_total_addr_lines"] != 16 ||
		memFields["student_decoder_inputs"] != 2 {
		t.Fatalf("extractMemoryExpansionFields 字段名或值不符: %+v", memFields)
	}
	ranges, _ := memFields["student_group_ranges"].([]string)
	if len(ranges) != 2 || ranges[0] != "0000H-3FFFH" || ranges[1] != "4000H-7FFFH" {
		t.Fatalf("student_group_ranges 抽取异常: %+v", ranges)
	}

	// 验证 cache_set_assoc / memory_expansion 验算报错（例如插件尚未注册或参数错误）时优雅降级不崩且 analysis_profile 不失真
	qSA := &model.AssignmentQuestion{
		ID:             3902,
		QuestionNo:     "第2题",
		Title:          "4路组相联 Cache 地址划分与总容量",
		CapabilityTier: model.TierL1DiagramCalc,
		MaxScore:       10,
		VerifierPlugin: strPtr39("cache_set_assoc"),
	}
	outSA := gradeSingleQuestion(AnalysisContext{
		Ctx:           context.Background(),
		Question:      qSA,
		Text:          "组相联 Cache：主存标记 20 位，组号 8 位，块内偏移 4 位",
		RegionMatched: true,
	})
	profSA, _ := outSA.Diff["analysis_profile"].(map[string]any)
	if profSA == nil {
		t.Fatalf("cache_set_assoc 输出缺少 analysis_profile")
	}
	// 如果 verifiers 中尚未注册 cache_set_assoc，必须优雅降级为 specialized_l1_llm 并记录原因
	if _, verifyErr := verifiers.Verify("cache_set_assoc", map[string]any{}); verifyErr != nil {
		if profSA["strategy_id"] != "specialized_l1_llm" || profSA["verifier_fallback_reason"] == "" {
			t.Fatalf("cache_set_assoc 验算报错时应优雅降级并写 verifier_fallback_reason: %+v", profSA)
		}
	}
}

// TestRound39RoutingPriorityCaseInsensitivePluginAndSetAssocGuard 验证显式插件优先于 Tier 兜底与组相联守卫。
func TestRound39RoutingPriorityCaseInsensitivePluginAndSetAssocGuard(t *testing.T) {
	// 1. TierL3CircuitDrawing + 显式 memory_expansion 插件 -> 显式插件优先于 L3 Tier 兜底
	qMemL3 := &model.AssignmentQuestion{
		Title:          "主存扩展连接",
		CapabilityTier: model.TierL3CircuitDrawing,
		VerifierPlugin: strPtr39(" MEMORY_EXPANSION "),
	}
	var matchedAnalyzer QuestionAnalyzer
	for _, a := range DefaultAnalyzerRegistry().analyzers {
		if a.Supports(AnalysisContext{Question: qMemL3}) {
			matchedAnalyzer = a
			break
		}
	}
	if matchedAnalyzer == nil || matchedAnalyzer.ID() != "memory_expansion_verifier" {
		t.Fatalf("显式 memory_expansion 插件应优先于 l3_diagram_visual，实际命中 %v", matchedAnalyzer)
	}

	// 2. cacheDirectMapAnalyzer.Supports 与 shouldUseCacheVerifier 对显式组相联返回 false
	qMisbound := &model.AssignmentQuestion{
		Title:          "4路组相联 Cache 地址划分",
		CapabilityTier: model.TierL1DiagramCalc,
		VerifierPlugin: strPtr39("cache_direct_map"),
	}
	if (cacheDirectMapAnalyzer{}).Supports(AnalysisContext{Question: qMisbound}) {
		t.Fatalf("cacheDirectMapAnalyzer.Supports 遇到显式组相联必须返回 false")
	}
	if shouldUseCacheVerifier(qMisbound) {
		t.Fatalf("shouldUseCacheVerifier 遇到显式组相联必须返回 false")
	}
}

// TestRound39PromptsScorePointsNilGuardAndReconcile 验证提示词契约、nil 守卫、载荷优先分发、12 维上限与对账规则。
func TestRound39PromptsScorePointsNilGuardAndReconcile(t *testing.T) {
	// 1. co_prompts.go 包含 error_tags 与 dimension_scores，并兼容 matched/missed
	prompt := buildL1RefineSystemPrompt(COTypeIEEE754Float)
	for _, token := range []string{"error_tags", "dimension_scores", "hit|partial|miss", "earned_points", "matched_dimensions", "missed_dimensions", "阶码偏置计算错误"} {
		if !strings.Contains(prompt, token) {
			t.Fatalf("buildL1RefineSystemPrompt 缺少关键契约词 %q", token)
		}
	}

	// 2. annotateScorePoints 对 q == nil 不 panic
	outNilQ := gradeOutcome{Diff: map[string]any{"checks": []any{}}}
	annotateScorePoints(nil, &outNilQ, "test")

	// 3. 优先按 Diff 载荷结构（checks）分发，即使 Tier 为 L3
	qL3WithChecks := &model.AssignmentQuestion{
		Title:          "主存扩展参数验算",
		CapabilityTier: model.TierL3CircuitDrawing,
		MaxScore:       10,
	}
	outChecks := gradeOutcome{
		Score: 10,
		Diff: map[string]any{
			"checks": []any{
				map[string]any{"field_name": "decimal_value", "status": "exact_match", "weight_points": 4.0, "earned_points": 4.0, "message": "正确"},
				map[string]any{"field_name": "set_index_bits", "status": "exact_match", "weight_points": 3.0, "earned_points": 3.0, "message": "正确"},
				map[string]any{"field_name": "word_groups", "status": "exact_match", "weight_points": 3.0, "earned_points": 3.0, "message": "正确"},
			},
		},
	}
	annotateScorePoints(qL3WithChecks, &outChecks, "")
	sps, ok := outChecks.Diff["score_points"].([]ScorePoint)
	if !ok || len(sps) != 3 {
		t.Fatalf("应优先按 checks 生成 3 条得分点，实际: %+v", outChecks.Diff["score_points"])
	}
	if sps[0].Label != "十进制真值" || sps[1].Label != "组号位宽 (Set Index)" || sps[2].Label != "字扩展组数" {
		t.Fatalf("中文标签映射异常: %+v", sps)
	}

	// 4. deriveDimensionsFromRubricText 维度上限提升至 12
	qManyDims := &model.AssignmentQuestion{
		Title:          "综合题",
		StandardAnswer: "第一项要点\n第二项要点\n第三项要点\n第四项要点\n第五项要点\n第六项要点\n第七项要点\n第八项要点\n第九项要点\n第十项要点\n第十一项要点\n第十二项要点\n第十三项要点",
		CapabilityTier: model.TierL1Text,
	}
	dims := deriveDimensionsFromRubricText(qManyDims)
	if len(dims) != 12 {
		t.Fatalf("期望推导 12 个维度（上限 12），实际 %d", len(dims))
	}

	// 5. reconcileOutcomeScorePoints：发生分数截断或未归属分差强制 NeedsAttention=true 且总 Points 不超 MaxScore
	qRec := &model.AssignmentQuestion{
		Title:          "CISC 与 RISC 对比",
		CapabilityTier: model.TierL1Text,
		MaxScore:       10,
	}
	// 5a. 超满分截断
	outClamp := gradeOutcome{Score: 15.0, NeedsAttention: false, Diff: map[string]any{}}
	reconcileOutcomeScorePoints(qRec, &outClamp)
	if outClamp.Score != 10.0 || !outClamp.NeedsAttention || outClamp.AttentionReason == "" {
		t.Fatalf("超满分截断应强制 NeedsAttention=true 并记录原因: %+v", outClamp)
	}
	// 5b. 未归属分差
	outUnattr := gradeOutcome{
		Score:          8.0,
		NeedsAttention: false,
		Diff: map[string]any{
			"score_points": []ScorePoint{
				{Label: "维度A", Points: 5.0, EarnedPoints: 5.0, Status: ScorePointHit},
				{Label: "维度B", Points: 5.0, EarnedPoints: 0.0, Status: ScorePointMiss},
			},
		},
	}
	reconcileOutcomeScorePoints(qRec, &outUnattr)
	if !outUnattr.NeedsAttention || !strings.Contains(outUnattr.AttentionReason, "未归属分差") {
		t.Fatalf("未归属分差应强制 NeedsAttention=true 并记录原因: %+v", outUnattr)
	}
	reconciledPts := outUnattr.Diff["score_points"].([]ScorePoint)
	sumPts, sumEarned := 0.0, 0.0
	for _, sp := range reconciledPts {
		if sp.EarnedPoints > sp.Points+1e-6 {
			t.Fatalf("单条采分点 EarnedPoints 不得大于 Points: %+v", sp)
		}
		sumPts += sp.Points
		sumEarned += sp.EarnedPoints
	}
	if round1Service(sumPts) > qRec.MaxScore+1e-6 {
		t.Fatalf("对账后总 Points (%v) 不得超过 MaxScore (%v): %+v", sumPts, qRec.MaxScore, reconciledPts)
	}
	if math.Abs(round1Service(sumEarned)-8.0) > 1e-6 {
		t.Fatalf("对账后总 EarnedPoints (%v) 应等于 out.Score (8.0)", sumEarned)
	}
}

// TestRound39GradingEngineBoothProductAndL2MissingParams 验证 Booth 乘积透传与 L2 缺参降级。
func TestRound39GradingEngineBoothProductAndL2MissingParams(t *testing.T) {
	// 1. Booth 乘正则抽取最终乘积并透传到 payload["final_product"]
	qBooth := &model.AssignmentQuestion{
		Title:          "Booth 补码一位乘",
		CapabilityTier: model.TierL2BinaryVertical,
		MaxScore:       30,
		VerifierPlugin: strPtr39(verifiers.BoothMulPluginID),
		VerifierParams: map[string]any{"x": "-0.1101", "y": "+0.1011"},
	}
	boothText := "第1步 11.0011 | 01011\n第2步 11.1001 | 10101\n第3步 00.0011 | 01010\n第4步 11.1011 | 00101\n第5步 11.0111 | 00101\n[X·Y]补 = 11.01110001"
	outBooth := gradeL2BinaryVertical(context.Background(), qBooth, boothText, nil)
	if outBooth.Diff["product_check"] == nil {
		t.Fatalf("Booth 乘正则抽取最终乘积应透传至 payload[final_product] 并产出 product_check: %+v", outBooth.Diff)
	}

	// 2. L2 缺参（缺 x/y）不再回退硬编码演示值，而是降级 gradeL2LLMFallback 并标注 missing_verifier_params + NeedsAttention
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"score\": 20, \"feedback\": \"语义初评\", \"relevant\": true, \"uncertain\": false, \"matched_dimensions\": [\"过程\"], \"missed_dimensions\": []}"}}]}`))
	}))
	defer srv.Close()
	llmCli := NewLLMClient(LLMConfig{BaseURL: srv.URL + "/v1", ModelName: "test-llm"}, srv.Client())

	qMissingXY := &model.AssignmentQuestion{
		Title:          "原码一位乘竖式",
		CapabilityTier: model.TierL2BinaryVertical,
		MaxScore:       30,
		VerifierPlugin: strPtr39(verifiers.SignMagMulPluginID),
		VerifierParams: map[string]any{}, // 故意缺少 x 和 y
	}
	validSteps := "第1轮: +X 001101 -> 右移 000110 | 1101\n符号位 = 0；X·Y = +0.10001111"
	outMissing := gradeL2BinaryVertical(context.Background(), qMissingXY, validSteps, llmCli)
	if v, _ := outMissing.Diff["missing_verifier_params"].(bool); !v {
		t.Fatalf("L2 缺参时必须在 Diff 中标注 missing_verifier_params=true: %+v", outMissing.Diff)
	}
	if !outMissing.NeedsAttention {
		t.Fatalf("L2 缺参时必须设 NeedsAttention=true")
	}
	if _, hasPlugin := outMissing.Diff["plugin_id"]; hasPlugin {
		t.Fatalf("L2 缺参时绝不得用硬编码演示值跑确定性验算器: %+v", outMissing.Diff)
	}
}

// TestRound39LLMClientTolerantBoolErrorTagsTruncationAndExtractors 验证 llm_client.go 各项增强。
func TestRound39LLMClientTolerantBoolErrorTagsTruncationAndExtractors(t *testing.T) {
	// 1. RefineL1TextWithCOType：宽容布尔 + 缺省 relevant=true + error_tags + dimension_scores + OCRTruncated
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"score\": 7.5, \"feedback\": \"部分正确\", \"uncertain\": \"true\", \"matched_dimensions\": [\"符号位\"], \"missed_dimensions\": [\"阶码\"], \"dimension_scores\": [{\"label\": \"符号位\", \"status\": \"hit\", \"earned_points\": 2}, {\"label\": \"阶码\", \"status\": \"partial\", \"earned_points\": 2.5}], \"error_tags\": [\"阶码偏置计算错误\", \"阶码偏置计算错误\"]}"}}]}`))
	}))
	defer srv.Close()
	cli := NewLLMClient(LLMConfig{BaseURL: srv.URL + "/v1", ModelName: "test-llm"}, srv.Client())

	longText := strings.Repeat("符号位与阶码推导", 400) // > 2000 runes
	res := cli.RefineL1TextWithCOType(context.Background(), COTypeIEEE754Float, "IEEE 754 转换", "", "", longText, 0, 10, "", nil)
	if !res.Relevant {
		t.Fatalf("缺省 relevant 应默认为 true")
	}
	if !res.Uncertain {
		t.Fatalf("字符串 \"true\" 应通过 parseTolerantBool 解析为 true")
	}
	if len(res.ErrorTags) != 1 || res.ErrorTags[0] != "阶码偏置计算错误" {
		t.Fatalf("error_tags 去重解析异常: %+v", res.ErrorTags)
	}
	if len(res.DimensionScores) != 2 || res.DimensionScores[1].Status != ScorePointPartial || res.DimensionScores[1].EarnedPoints != 2.5 {
		t.Fatalf("dimension_scores 解析异常: %+v", res.DimensionScores)
	}
	if !res.OCRTruncated {
		t.Fatalf("超过 2000 rune 应标记 OCRTruncated=true")
	}

	// 验证上游 applyLLMRefinementWithCOType 将 ocr_truncated 写入 Diff 并强制转人工
	q := &model.AssignmentQuestion{Title: "IEEE 754 转换", MaxScore: 10, CapabilityTier: model.TierL1Text}
	refinedOut := gradeL1TextWithClassification(context.Background(), q, longText, cli, ClassificationResult{QuestionType: COTypeIEEE754Float, Source: "explicit_flag"})
	if v, _ := refinedOut.Diff["ocr_truncated"].(bool); !v || !refinedOut.NeedsAttention {
		t.Fatalf("OCR 截断应写入 ocr_truncated=true 并转人工: %+v", refinedOut)
	}

	// 2. ExtractL2VerticalSteps 遇 float64 二进制串标记 OCRUncertain
	srvL2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"steps\":[{\"step\":1,\"after_step_p\":101,\"after_step_q\":\"0101\"}],\"final_product\":0.101}"}}]}`))
	}))
	defer srvL2.Close()
	cliL2 := NewLLMClient(LLMConfig{BaseURL: srvL2.URL + "/v1", ModelName: "test-llm"}, srvL2.Client())
	extL2, ok := cliL2.ExtractL2VerticalSteps(context.Background(), verifiers.BoothMulPluginID, q, "第1步 00101 | 0101")
	if !ok || extL2 == nil || !extL2.OCRUncertain {
		t.Fatalf("float64 二进制串应标记 ext.OCRUncertain=true: ok=%v ext=%+v", ok, extL2)
	}
	if v, _ := extL2.Steps[0]["ocr_uncertain"].(bool); !v {
		t.Fatalf("对应 step 应标记 ocr_uncertain=true: %+v", extL2.Steps[0])
	}

	// 3. 四个新增轻量结构化抽取方法的白名单清洗
	srvExt := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"student_sign_bit\":\"1\",\"student_hex\":\"0xc14c0000h\",\"student_clock_cycle_ns\":\"20ns\",\"student_tag_bits\":20,\"student_set_index_bits\":0,\"student_offset_bits\":0,\"student_word_groups\":4,\"student_group_ranges\":[\"0000H-3FFFH\",\"\"],\"evil_injected_key\":\"hack\"}"}}]}`))
	}))
	defer srvExt.Close()
	cliExt := NewLLMClient(LLMConfig{BaseURL: srvExt.URL + "/v1", ModelName: "test-llm"}, srvExt.Client())

	fIEEE, ok := cliExt.ExtractIEEE754(context.Background(), q, "S=1 C14C0000")
	if !ok || fIEEE["student_hex"] != "C14C0000" || fIEEE["evil_injected_key"] != nil {
		t.Fatalf("ExtractIEEE754 白名单清洗异常: %+v", fIEEE)
	}
	fPipe, ok := cliExt.ExtractPipelinePerf(context.Background(), q, "周期 20ns")
	if !ok || fPipe["student_clock_cycle_ns"] != "20ns" || fPipe["evil_injected_key"] != nil {
		t.Fatalf("ExtractPipelinePerf 白名单清洗异常: %+v", fPipe)
	}
	fSA, ok := cliExt.ExtractCacheSetAssoc(context.Background(), q, "Tag=20")
	if !ok || fSA["student_tag_bits"] != 20 || fSA["student_set_index_bits"] != 0 || fSA["student_offset_bits"] != nil || fSA["evil_injected_key"] != nil {
		t.Fatalf("ExtractCacheSetAssoc 白名单清洗异常: %+v", fSA)
	}
	fMem, ok := cliExt.ExtractMemoryExpansion(context.Background(), q, "4组")
	if !ok || fMem["student_word_groups"] != 4 || fMem["evil_injected_key"] != nil {
		t.Fatalf("ExtractMemoryExpansion 白名单清洗异常: %+v", fMem)
	}
}

// TestRound39RegradeSplitContinuationPartialOCRAndClearTeacherComment 验证逐题改判的跨页续写、部分页 OCR 告警保留与清理教师评语。
func TestRound39RegradeSplitContinuationPartialOCRAndClearTeacherComment(t *testing.T) {
	conn, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer conn.Close()

	resA, err := conn.Exec(`INSERT INTO assignments (title) VALUES ('计组第39轮测试作业')`)
	if err != nil {
		t.Fatalf("insert assignment: %v", err)
	}
	asgID, _ := resA.LastInsertId()

	resQ1, err := conn.Exec(
		`INSERT INTO assignment_questions (assignment_id, order_index, question_no, title, capability_tier, max_score, standard_answer)
		 VALUES (?, 0, '第1题', 'CISC 与 RISC 对比', ?, 20, '指令长度 控制器 访存方式 寄存器')`,
		asgID, model.TierL1Text,
	)
	if err != nil {
		t.Fatalf("insert q1: %v", err)
	}
	q1ID, _ := resQ1.LastInsertId()

	resQ2, err := conn.Exec(
		`INSERT INTO assignment_questions (assignment_id, order_index, question_no, title, capability_tier, max_score, standard_answer)
		 VALUES (?, 1, '第2题', '海明码纠错', ?, 10, '校验位 奇偶校验')`,
		asgID, model.TierL1Text,
	)
	if err != nil {
		t.Fatalf("insert q2: %v", err)
	}
	q2ID, _ := resQ2.LastInsertId()

	// 创建两页图片资产并预置 OCR 缓存：第 1 页含第 1 题前半段，第 2 页为无锚点续写
	resImg1, err := conn.Exec(
		`INSERT INTO image_assets (sha256, original_filename, original_size_bytes, archive_size_bytes, width, height, archive_path, ocr_path, preview_path, thumb_path)
		 VALUES ('sha-r39-p1', 'p1.jpg', 100, 100, 1000, 1400, 'p1.jpg', 'p1.jpg', 'p1.jpg', 'p1.jpg')`,
	)
	if err != nil {
		t.Fatalf("insert img1: %v", err)
	}
	img1ID, _ := resImg1.LastInsertId()
	resImg2, err := conn.Exec(
		`INSERT INTO image_assets (sha256, original_filename, original_size_bytes, archive_size_bytes, width, height, archive_path, ocr_path, preview_path, thumb_path)
		 VALUES ('sha-r39-p2', 'p2.jpg', 100, 100, 1000, 1400, 'p2.jpg', 'p2.jpg', 'p2.jpg', 'p2.jpg')`,
	)
	if err != nil {
		t.Fatalf("insert img2: %v", err)
	}
	img2ID, _ := resImg2.LastInsertId()

	cfg := &config.Config{
		LLMAPIBaseURL: "http://127.0.0.1:1/v1", // 不可达，验证缓存命中 + 规则判分
		LLMModelName:  "cached-vlm",
		StorageDir:    t.TempDir(),
	}
	promptHash := ComputeOCRPromptHash("")
	SaveCachedOCR(conn, img1ID, "cached-vlm", promptHash, &LayoutParsingResponse{
		LogID: "log-p1",
		Pages: []LayoutParsingPage{{
			Width:        1000,
			Height:       1400,
			MarkdownText: "第1题 CISC 指令变长、微程序控制器",
			ParsingResList: []ParsingBlock{
				{BlockContent: "第1题 CISC 指令变长、微程序控制器", BlockBBox: []float64{0, 0, 1000, 700}},
			},
		}},
	})
	SaveCachedOCR(conn, img2ID, "cached-vlm", promptHash, &LayoutParsingResponse{
		LogID: "log-p2",
		Pages: []LayoutParsingPage{{
			Width:        1000,
			Height:       1400,
			MarkdownText: "RISC 采用 Load/Store 访存方式且通用寄存器数量更多",
			ParsingResList: []ParsingBlock{
				{BlockContent: "RISC 采用 Load/Store 访存方式且通用寄存器数量更多", BlockBBox: []float64{0, 0, 1000, 700}},
			},
		}},
	})

	pageJSON, _ := json.Marshal([]int64{img1ID, img2ID})
	resSub, err := conn.Exec(
		`INSERT INTO submissions (assignment_id, student_no, student_name, page_image_ids_json, review_status, teacher_comment)
		 VALUES (?, '20250039', '王小明', ?, ?, '终审旧评语')`,
		asgID, string(pageJSON), model.StatusTeacherConfirmed,
	)
	if err != nil {
		t.Fatalf("insert submission: %v", err)
	}
	subID, _ := resSub.LastInsertId()

	resG1, err := conn.Exec(
		`INSERT INTO submission_question_grades (submission_id, question_id, verifier_diff_json, ai_draft_score, needs_attention, attention_reason)
		 VALUES (?, ?, '{}', 0, 1, '旧待核对')`,
		subID, q1ID,
	)
	if err != nil {
		t.Fatalf("insert g1: %v", err)
	}
	g1ID, _ := resG1.LastInsertId()
	// 同提交第 2 题带有 partial_ocr_failed_pages 标记
	if _, err := conn.Exec(
		`INSERT INTO submission_question_grades (submission_id, question_id, verifier_diff_json, ai_draft_score, needs_attention, attention_reason)
		 VALUES (?, ?, '{"partial_ocr_failed_pages":[3]}', 0, 1, '第3页OCR失败')`,
		subID, q2ID,
	); err != nil {
		t.Fatalf("insert g2: %v", err)
	}

	err = RegradeGradePageWithOptions(
		context.Background(),
		conn,
		cfg,
		cfg.StorageDir,
		model.Submission{
			ID:           subID,
			AssignmentID: asgID,
			StudentNo:    "20250039",
			ReviewStatus: model.StatusTeacherConfirmed,
		},
		g1ID,
		0,
		nil,
		false,
	)
	if err != nil {
		t.Fatalf("RegradeGradePageWithOptions 失败: %v", err)
	}

	// 1. 验证跨页无锚点续写已合并入第 1 题 extracted_content_json
	var extractedRaw string
	if err := conn.QueryRow(`SELECT extracted_content_json FROM submission_question_grades WHERE id = ?`, g1ID).Scan(&extractedRaw); err != nil {
		t.Fatalf("query extracted_content_json: %v", err)
	}
	if !strings.Contains(extractedRaw, "指令变长") || !strings.Contains(extractedRaw, "通用寄存器") {
		t.Fatalf("期望跨页无锚点续写合并到第 1 题文本中，实际: %s", extractedRaw)
	}

	// 2. 验证 priority_score 保留 partial_ocr_failed_pages 的 +80.0 权重与标签，且 teacher_comment 已清空
	var reviewStatus, teacherComment, tagsRaw string
	var priorityScore float64
	if err := conn.QueryRow(
		`SELECT review_status, teacher_comment, priority_score, priority_tags_json FROM submissions WHERE id = ?`, subID,
	).Scan(&reviewStatus, &teacherComment, &priorityScore, &tagsRaw); err != nil {
		t.Fatalf("query submission: %v", err)
	}
	if reviewStatus != model.StatusAIDraft {
		t.Fatalf("期望 review_status 重置为 ai_draft，实际 %q", reviewStatus)
	}
	if teacherComment != "" {
		t.Fatalf("已终审提交重置为 ai_draft 时必须清理 teacher_comment，实际 %q", teacherComment)
	}
	if priorityScore < 80.0 {
		t.Fatalf("重算 priority_score 应保留 partial_ocr_failed_pages 的 +80.0 权重，实际 %v", priorityScore)
	}
	if !strings.Contains(tagsRaw, "部分页OCR失败(第3页)") {
		t.Fatalf("priority_tags_json 应保留部分页 OCR 失败标签，实际 %s", tagsRaw)
	}
}
