package service

import (
	"context"
	"math"
	"strings"

	"smartgrader/backend/internal/model"
	"smartgrader/backend/internal/verifiers"
)

// 流水线执行阶段常量，持久化于 analysis_profile.pipeline_stage。
const (
	PipelineStageRegex       = "stage1_regex"
	PipelineStageLLMExtract  = "stage2_llm_extract"
	PipelineStageLLMFallback = "stage3_llm_fallback"
	PipelineStageDirectLLM   = "direct_llm"
	PipelineStageL3Visual    = "l3_visual"
)

// normalizeErrorTags 统一委派给 verifiers.NormalizeErrorTags，完成中英文错因标签规范化与去重。
func normalizeErrorTags(tags []string) []string {
	return verifiers.NormalizeErrorTags(tags)
}

// mergeMissingFields 仅将 llmFields 中正则未抽取到的键补填进 dst，不覆盖正则已有结果，返回新增字段数。
func mergeMissingFields(dst, llmFields map[string]any) int {
	added := 0
	for k, v := range llmFields {
		if _, exists := dst[k]; !exists {
			dst[k] = v
			added++
		}
	}
	return added
}

// fallbackToSpecializedL1 在抽取全空、半提取且 LLM 补抽失败或验算器返回错误时，
// 优雅降级到专项 L1 语义判分并标注真实策略画像、pipeline_stage 与 fallback_reason。
func fallbackToSpecializedL1(ac AnalysisContext, reason string, pluginID string, ocrTruncated bool) gradeOutcome {
	out := gradeL1TextWithClassification(ac.Ctx, ac.Question, ac.Text, ac.LLMClient, ac.Classification)
	if out.Diff == nil {
		out.Diff = map[string]any{}
	}
	out.Diff["verifier_fallback_reason"] = reason
	out.Diff["fallback_reason"] = reason
	if ocrTruncated {
		out.Diff["ocr_truncated"] = true
		out.OCRTruncated = true
	}
	out.ActualStrategyID = specializedL1LLMAnalyzer{}.ID()
	out.ActualMode = specializedL1LLMAnalyzer{}.Mode()
	out.VerifierFallbackReason = reason
	out.PipelineStage = PipelineStageLLMFallback
	out.VerifierPlugin = pluginID
	return out
}

// buildHybridVerifierOutcome 将验算器报告转换为统一的 gradeOutcome，写入流水线阶段与插件标识。
func buildHybridVerifierOutcome(
	strategyID string,
	pluginID string,
	stage string,
	ocrTruncated bool,
	report map[string]any,
	defaultAttnReason string,
) gradeOutcome {
	if report == nil {
		report = map[string]any{}
	}
	passed, _ := report["passed"].(bool)
	suggestedScore := safeFloat(report["suggested_score"], 0)
	summary, _ := report["summary"].(string)
	attnReason, _ := report["attention_reason"].(string)
	needsAttn := !passed
	if !passed && attnReason == "" {
		attnReason = defaultAttnReason
	}
	if ocrTruncated {
		report["ocr_truncated"] = true
		needsAttn = true
		truncMsg := "学生作答过长发生 OCR 截断，请人工核对原文"
		if strings.TrimSpace(attnReason) == "" {
			attnReason = truncMsg
		} else if !strings.Contains(attnReason, truncMsg) {
			attnReason = attnReason + "；" + truncMsg
		}
	}
	if rawTags := asStringSlice(report["error_tags"]); len(rawTags) > 0 {
		report["error_tags"] = normalizeErrorTags(rawTags)
	}
	return gradeOutcome{
		Score:            suggestedScore,
		NeedsAttention:   needsAttn,
		AttentionReason:  attnReason,
		Feedback:         summary,
		Diff:             report,
		ActualStrategyID: strategyID,
		ActualMode:       AnalysisModeHybridExtractVerify,
		PipelineStage:    stage,
		VerifierPlugin:   pluginID,
		OCRTruncated:     ocrTruncated,
	}
}

// hybridVerifyConfig 定义通用 3 阶段混合校验流水线的题型配置。
type hybridVerifyConfig struct {
	StrategyID        string
	PluginID          string
	DefaultAttnReason string
	EmptyFallbackMsg  string
	ExtractRegex      func(text string) map[string]any
	IsIncomplete      func(fields map[string]any, params map[string]any) bool
	ExtractLLM        func(ctx context.Context, client *LLMClient, q *model.AssignmentQuestion, text string) (map[string]any, bool, bool)
	// MinRequiredCheck 在 Stage-2 结束后校验字段是否满足最低可验算要求；返回 false 与原因时触发 Stage-3 降级。
	MinRequiredCheck func(fields map[string]any, params map[string]any) (bool, string)
	// BuildPayload 可选自定义验算载荷构造函数；为 nil 时默认合并 VerifierParams + fields + max_score。
	BuildPayload func(ac AnalysisContext, fields map[string]any) map[string]any
}

// runHybridVerifyPipeline 通用 3 阶段混合校验流水线：
//   - Stage 1 (`stage1_regex`)：零开销正则/结构化抽取；
//   - Stage 2 (`stage2_llm_extract`)：当 Stage-1 提取不全且 LLM 可用时触发轻量结构化补抽并记录 OCR 截断状态；
//   - Stage 3 (`stage3_llm_fallback`)：全空、半提取且 LLM 补抽失败导致仍缺必答字段、或验算器报错时，
//     优雅降级至 L1 语义批改并记录清晰的 fallback_reason，避免半残字段硬送验算器误判极低分。
func runHybridVerifyPipeline(ac AnalysisContext, cfg hybridVerifyConfig) gradeOutcome {
	fields := make(map[string]any)
	if cfg.ExtractRegex != nil {
		if extracted := cfg.ExtractRegex(ac.Text); extracted != nil {
			fields = extracted
		}
	}

	var params map[string]any
	if ac.Question != nil {
		params = ac.Question.VerifierParams
	}

	stage := PipelineStageRegex
	incomplete := cfg.IsIncomplete != nil && cfg.IsIncomplete(fields, params)
	llmAttempted := false
	llmSucceeded := false
	ocrTruncated := false

	// Stage 2：正则提取不完整时触发 LLM 结构化补抽
	if incomplete && ac.LLMClient != nil && cfg.ExtractLLM != nil {
		llmAttempted = true
		llmFields, ok, truncated := cfg.ExtractLLM(ac.Ctx, ac.LLMClient, ac.Question, ac.Text)
		if truncated {
			ocrTruncated = true
		}
		if ok && len(llmFields) > 0 {
			llmSucceeded = true
			if mergeMissingFields(fields, llmFields) > 0 {
				stage = PipelineStageLLMExtract
			}
		}
	}

	// Stage 3 降级条件 1：完全未抽取到可验算字段
	if len(fields) == 0 {
		reason := cfg.EmptyFallbackMsg
		if strings.TrimSpace(reason) == "" {
			reason = "学生作答中未抽取到可验算字段，已降级 L1 语义批改"
		}
		return fallbackToSpecializedL1(ac, reason, cfg.PluginID, ocrTruncated)
	}

	// Stage 3 降级条件 2：半提取 + LLM 结构化补抽失败（或仍缺必答字段），严禁硬送验算器错判低分
	stillIncomplete := cfg.IsIncomplete != nil && cfg.IsIncomplete(fields, params)
	if llmAttempted && !llmSucceeded && stillIncomplete {
		return fallbackToSpecializedL1(
			ac,
			"正则仅部分提取且 LLM 结构化补抽失败，已优雅降级至 L1 语义批改",
			cfg.PluginID,
			ocrTruncated,
		)
	}
	if cfg.MinRequiredCheck != nil {
		if ok, missingReason := cfg.MinRequiredCheck(fields, params); !ok {
			if strings.TrimSpace(missingReason) == "" {
				missingReason = "未满足确定性验算必答字段要求，已降级 L1 语义批改"
			}
			return fallbackToSpecializedL1(ac, missingReason, cfg.PluginID, ocrTruncated)
		}
	}

	// 组装验算器载荷
	var payload map[string]any
	if cfg.BuildPayload != nil {
		payload = cfg.BuildPayload(ac, fields)
	} else {
		payload = make(map[string]any, len(params)+len(fields)+2)
		for k, v := range params {
			payload[k] = v
		}
		for k, v := range fields {
			payload[k] = v
		}
		if ac.Question != nil {
			payload["max_score"] = ac.Question.MaxScore
		}
	}

	// 调用确定性验算器；报错时优雅降级 L1
	report, err := verifiers.Verify(cfg.PluginID, payload)
	if err != nil {
		return fallbackToSpecializedL1(ac, err.Error(), cfg.PluginID, ocrTruncated)
	}
	return buildHybridVerifierOutcome(cfg.StrategyID, cfg.PluginID, stage, ocrTruncated, report, cfg.DefaultAttnReason)
}

// computeGradingConfidence 综合流水线阶段、OCR 存疑率、截断状态、LLM 不确定性与是否降级计算批改置信度 [0.05, 0.99]。
func computeGradingConfidence(out *gradeOutcome, stage string, ocrTruncated bool, fallbackReason string) float64 {
	var conf float64
	switch stage {
	case PipelineStageRegex:
		conf = 0.95
	case PipelineStageLLMExtract:
		conf = 0.88
	case PipelineStageDirectLLM:
		conf = 0.78
	case PipelineStageLLMFallback:
		conf = 0.68
	case PipelineStageL3Visual:
		conf = 0.70
	default:
		conf = 0.75
	}

	if out != nil && out.Diff != nil {
		if unc, ok := out.Diff["ocr_uncertain"].(bool); ok && unc {
			conf -= 0.15
		}
		if llmUnc, ok := out.Diff["llm_uncertain"].(bool); ok && llmUnc {
			conf -= 0.15
		}
		if rel, ok := out.Diff["relevance_passed"].(bool); ok && !rel {
			conf -= 0.20
		}
		if _, hasMissing := out.Diff["missing_verifier_params"]; hasMissing {
			conf -= 0.15
		}
		// 统计确定性检查项中的 ocr_uncertain 占比并按比例折减置信度
		if checks, ok := out.Diff["checks"].([]any); ok && len(checks) > 0 {
			uncertainCnt := 0
			for _, item := range checks {
				if m, ok := item.(map[string]any); ok {
					if st, _ := m["status"].(string); st == "ocr_uncertain" {
						uncertainCnt++
					}
				}
			}
			if uncertainCnt > 0 {
				ratio := float64(uncertainCnt) / float64(len(checks))
				conf -= 0.25 * ratio
			}
		}
		if steps, ok := out.Diff["step_diffs"].([]any); ok && len(steps) > 0 {
			uncertainCnt := 0
			for _, item := range steps {
				if m, ok := item.(map[string]any); ok {
					if st, _ := m["status"].(string); st == "ocr_uncertain" {
						uncertainCnt++
					}
				}
			}
			if uncertainCnt > 0 {
				ratio := float64(uncertainCnt) / float64(len(steps))
				conf -= 0.25 * ratio
			}
		}
	}

	if ocrTruncated {
		conf -= 0.15
	}
	if strings.TrimSpace(fallbackReason) != "" && stage != PipelineStageLLMFallback {
		conf -= 0.10
	}
	if conf < 0.05 {
		conf = 0.05
	}
	if conf > 0.99 {
		conf = 0.99
	}
	return math.Round(conf*100) / 100
}

// resolvePipelineStage 推导实际执行的流水线阶段，确保 analysis_profile.pipeline_stage 始终有标准值。
func resolvePipelineStage(out *gradeOutcome, actualMode AnalysisMode, fallbackReason string) string {
	if out != nil && strings.TrimSpace(out.PipelineStage) != "" {
		return strings.TrimSpace(out.PipelineStage)
	}
	if strings.TrimSpace(fallbackReason) != "" {
		return PipelineStageLLMFallback
	}
	switch actualMode {
	case AnalysisModeDiagramVisualCheck:
		return PipelineStageL3Visual
	case AnalysisModeDeterministicVerifier:
		return PipelineStageRegex
	case AnalysisModeHybridExtractVerify:
		return PipelineStageRegex
	default:
		return PipelineStageDirectLLM
	}
}

// attachAnalysisProfile 将题型分类结果与策略分析器实际执行元信息统一写入 outcome.Diff，
// 持久化全部标准字段（co_question_type、analysis_mode、classification_source、classification_confidence、
// grading_confidence、pipeline_stage、fallback_reason、verifier_plugin、ocr_truncated）并保持向后兼容。
func attachAnalysisProfile(out *gradeOutcome, cls ClassificationResult, strategyID string, mode AnalysisMode) {
	if out == nil {
		return
	}
	if out.Diff == nil {
		out.Diff = map[string]any{}
	}
	actualStrategy := strategyID
	if strings.TrimSpace(out.ActualStrategyID) != "" {
		actualStrategy = strings.TrimSpace(out.ActualStrategyID)
	}
	actualMode := mode
	if strings.TrimSpace(string(out.ActualMode)) != "" {
		actualMode = out.ActualMode
	}
	fallbackReason := strings.TrimSpace(out.VerifierFallbackReason)
	if fallbackReason == "" {
		if raw, ok := out.Diff["fallback_reason"].(string); ok && strings.TrimSpace(raw) != "" {
			fallbackReason = strings.TrimSpace(raw)
		} else if raw, ok := out.Diff["verifier_fallback_reason"].(string); ok {
			fallbackReason = strings.TrimSpace(raw)
		}
	}
	ocrTruncated := out.OCRTruncated
	if !ocrTruncated {
		if v, ok := out.Diff["ocr_truncated"].(bool); ok && v {
			ocrTruncated = true
		}
	}
	verifierPlugin := strings.TrimSpace(out.VerifierPlugin)
	if verifierPlugin == "" {
		if p, ok := out.Diff["plugin_id"].(string); ok {
			verifierPlugin = strings.TrimSpace(p)
		}
	}
	pipelineStage := resolvePipelineStage(out, actualMode, fallbackReason)
	gradingConf := computeGradingConfidence(out, pipelineStage, ocrTruncated, fallbackReason)

	rules := cls.MatchedRules
	if rules == nil {
		rules = []string{}
	}
	profile := map[string]any{
		"co_question_type":          string(cls.QuestionType),
		"analysis_mode":             string(actualMode),
		"mode":                      string(actualMode), // 向后兼容旧前端与历史测试
		"strategy_id":               actualStrategy,
		"classification_source":     cls.Source,
		"classification_confidence": cls.Confidence,
		"confidence":                cls.Confidence, // 向后兼容旧字段
		"grading_confidence":        gradingConf,
		"pipeline_stage":            pipelineStage,
		"fallback_reason":           fallbackReason,
		"verifier_plugin":           verifierPlugin,
		"ocr_truncated":             ocrTruncated,
		"matched_rules":             rules,
		"prompt_profile":            coPromptProfileName(cls.QuestionType),
	}
	if fallbackReason != "" {
		profile["verifier_fallback_reason"] = fallbackReason
		out.Diff["verifier_fallback_reason"] = fallbackReason
		out.Diff["fallback_reason"] = fallbackReason
	}
	if ocrTruncated {
		out.Diff["ocr_truncated"] = true
	}
	if rawTags := asStringSlice(out.Diff["error_tags"]); len(rawTags) > 0 {
		out.Diff["error_tags"] = normalizeErrorTags(rawTags)
	}
	out.Diff["co_question_type"] = string(cls.QuestionType)
	out.Diff["analysis_profile"] = profile
}
