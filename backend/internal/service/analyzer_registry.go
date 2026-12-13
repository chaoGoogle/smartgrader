package service

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"smartgrader/backend/internal/model"
	"smartgrader/backend/internal/verifiers"
)

// AnalysisMode 标识单题所采用的批改分析策略模式。
type AnalysisMode string

const (
	AnalysisModeDeterministicVerifier AnalysisMode = "deterministic_verifier" // 纯确定性代码验算
	AnalysisModeHybridExtractVerify   AnalysisMode = "hybrid_extract_verify"  // 正则/LLM 结构化抽取 + 确定性验算
	AnalysisModeSpecializedLLM        AnalysisMode = "specialized_llm"        // 题型特化语义 LLM 判分
	AnalysisModeDiagramVisualCheck    AnalysisMode = "diagram_visual_check"   // 画图裁切 + VLM 预检 + 人工目视清单
)

// AnalysisContext 汇总单题判分所需的全部上下文信息，供批量批改与逐题改判共用。
type AnalysisContext struct {
	Ctx             context.Context
	Conn            *sql.DB
	LLMClient       *LLMClient
	Question        *model.AssignmentQuestion
	Text            string
	RegionMatched   bool
	Asset           *model.ImageAsset
	BBox            []float64
	PageW           int
	PageH           int
	StorageDir      string
	SubmissionID    int64
	PageIndex       int
	IsRegrade       bool
	FailedPageNums  []int
	FailedPageLabel string
	Classification  ClassificationResult
}

// normalizedPluginID 统一规范化题目的 VerifierPlugin（去首尾空白并转小写）。
func normalizedPluginID(q *model.AssignmentQuestion) string {
	if q == nil || q.VerifierPlugin == nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(*q.VerifierPlugin))
}

// QuestionAnalyzer 定义单个策略分析器的统一接口。
type QuestionAnalyzer interface {
	ID() string
	Mode() AnalysisMode
	Supports(ac AnalysisContext) bool
	Analyze(ac AnalysisContext) gradeOutcome
}

// AnalyzerRegistry 按注册顺序管理并分发计组各题型策略分析器。
type AnalyzerRegistry struct {
	analyzers []QuestionAnalyzer
}

// NewAnalyzerRegistry 创建一个空的策略注册表。
func NewAnalyzerRegistry() *AnalyzerRegistry {
	return &AnalyzerRegistry{analyzers: make([]QuestionAnalyzer, 0, 10)}
}

// Register 追加一个策略分析器到注册表末尾。
func (r *AnalyzerRegistry) Register(a QuestionAnalyzer) {
	if a == nil {
		return
	}
	r.analyzers = append(r.analyzers, a)
}

// Dispatch 按注册顺序查找首个支持当前题目的分析器并执行判分。
func (r *AnalyzerRegistry) Dispatch(ac AnalysisContext) (QuestionAnalyzer, gradeOutcome) {
	for _, a := range r.analyzers {
		if a.Supports(ac) {
			return a, a.Analyze(ac)
		}
	}
	fallback := specializedL1LLMAnalyzer{}
	return fallback, fallback.Analyze(ac)
}

var defaultAnalyzerRegistry = buildDefaultAnalyzerRegistry()

// DefaultAnalyzerRegistry 返回内置默认策略注册表（显式绑定插件分析器优先于泛化 Tier 兜底）。
func DefaultAnalyzerRegistry() *AnalyzerRegistry {
	return defaultAnalyzerRegistry
}

func buildDefaultAnalyzerRegistry() *AnalyzerRegistry {
	r := NewAnalyzerRegistry()
	// 1. 显式绑定确定性验算插件的分析器优先于泛化 Tier 兜底
	r.Register(ieee754VerifierAnalyzer{})
	r.Register(pipelinePerfVerifierAnalyzer{})
	r.Register(cacheSetAssocAnalyzer{})
	r.Register(memoryExpansionAnalyzer{})
	r.Register(cacheDirectMapAnalyzer{})
	// 2. 泛化 Tier 策略兜底
	r.Register(l3DiagramAnalyzer{})
	r.Register(l2BinaryVerticalAnalyzer{})
	r.Register(specializedL1LLMAnalyzer{})
	return r
}

// ---------- 内置策略分析器实现 ----------

type l3DiagramAnalyzer struct{}

func (l3DiagramAnalyzer) ID() string         { return "l3_diagram_visual" }
func (l3DiagramAnalyzer) Mode() AnalysisMode { return AnalysisModeDiagramVisualCheck }
func (l3DiagramAnalyzer) Supports(ac AnalysisContext) bool {
	return ac.Question != nil && ac.Question.CapabilityTier == model.TierL3CircuitDrawing
}
func (l3DiagramAnalyzer) Analyze(ac AnalysisContext) gradeOutcome {
	return gradeL3CircuitDrawingWithCOType(
		ac.Ctx, ac.Conn, ac.LLMClient, ac.Question, ac.Text,
		ac.Asset, ac.BBox, ac.PageW, ac.PageH, ac.StorageDir, ac.SubmissionID,
		ac.Classification.QuestionType,
	)
}

type l2BinaryVerticalAnalyzer struct{}

func (l2BinaryVerticalAnalyzer) ID() string         { return "l2_binary_vertical" }
func (l2BinaryVerticalAnalyzer) Mode() AnalysisMode { return AnalysisModeHybridExtractVerify }
func (l2BinaryVerticalAnalyzer) Supports(ac AnalysisContext) bool {
	if ac.Question == nil {
		return false
	}
	switch normalizedPluginID(ac.Question) {
	case verifiers.SignMagMulPluginID, verifiers.BoothMulPluginID, verifiers.RestoringDivPluginID:
		return true
	}
	return ac.Question.CapabilityTier == model.TierL2BinaryVertical
}
func (l2BinaryVerticalAnalyzer) Analyze(ac AnalysisContext) gradeOutcome {
	return gradeL2BinaryVerticalWithCOType(ac.Ctx, ac.Question, ac.Text, ac.LLMClient, ac.Classification.QuestionType)
}

type cacheDirectMapAnalyzer struct{}

func (cacheDirectMapAnalyzer) ID() string         { return "cache_direct_map_verifier" }
func (cacheDirectMapAnalyzer) Mode() AnalysisMode { return AnalysisModeHybridExtractVerify }
func (cacheDirectMapAnalyzer) Supports(ac AnalysisContext) bool {
	if ac.Question == nil {
		return false
	}
	// 显式组相联/全相联排他守卫：严禁误路由到直接映射验算器
	if isExplicitSetAssociative(ac.Question) {
		return false
	}
	if normalizedPluginID(ac.Question) == verifiers.CacheDirectMapPluginID {
		return true
	}
	return ac.Question.CapabilityTier == model.TierL1DiagramCalc && shouldUseCacheVerifier(ac.Question)
}
func (cacheDirectMapAnalyzer) Analyze(ac AnalysisContext) gradeOutcome {
	return gradeL1DiagramCalc(ac.Ctx, ac.Question, ac.Text, ac.LLMClient)
}

type specializedL1LLMAnalyzer struct{}

func (specializedL1LLMAnalyzer) ID() string         { return "specialized_l1_llm" }
func (specializedL1LLMAnalyzer) Mode() AnalysisMode { return AnalysisModeSpecializedLLM }
func (specializedL1LLMAnalyzer) Supports(AnalysisContext) bool {
	return true
}
func (specializedL1LLMAnalyzer) Analyze(ac AnalysisContext) gradeOutcome {
	return gradeL1TextWithClassification(ac.Ctx, ac.Question, ac.Text, ac.LLMClient, ac.Classification)
}

// ---------- 三级管线公共辅助（正则抽取 -> LLM 补抽 -> 优雅降级） ----------

// mergeMissingFields 仅将 llmFields 中正则未抽取到的键补填进 dst，不覆盖正则已有结果。
func mergeMissingFields(dst, llmFields map[string]any) {
	for k, v := range llmFields {
		if _, exists := dst[k]; !exists {
			dst[k] = v
		}
	}
}

// fallbackToSpecializedL1 在抽取全空或验算器返回错误时，优雅降级到专项 L1 语义判分并标注真实策略画像。
func fallbackToSpecializedL1(ac AnalysisContext, reason string) gradeOutcome {
	out := gradeL1TextWithClassification(ac.Ctx, ac.Question, ac.Text, ac.LLMClient, ac.Classification)
	if out.Diff == nil {
		out.Diff = map[string]any{}
	}
	out.Diff["verifier_fallback_reason"] = reason
	out.ActualStrategyID = specializedL1LLMAnalyzer{}.ID()
	out.ActualMode = specializedL1LLMAnalyzer{}.Mode()
	out.VerifierFallbackReason = reason
	return out
}

// buildHybridVerifierOutcome 将验算器报告转换为统一的 gradeOutcome。
func buildHybridVerifierOutcome(strategyID string, report map[string]any, defaultAttnReason string) gradeOutcome {
	passed, _ := report["passed"].(bool)
	suggestedScore := safeFloat(report["suggested_score"], 0)
	summary, _ := report["summary"].(string)
	attnReason, _ := report["attention_reason"].(string)
	if !passed && attnReason == "" {
		attnReason = defaultAttnReason
	}
	return gradeOutcome{
		Score:            suggestedScore,
		NeedsAttention:   !passed,
		AttentionReason:  attnReason,
		Feedback:         summary,
		Diff:             report,
		ActualStrategyID: strategyID,
		ActualMode:       AnalysisModeHybridExtractVerify,
	}
}

// ---------- IEEE 754 浮点数正则抽取与三级管线 ----------

var (
	reIEEE754Sign = regexp.MustCompile(`(?i)(?:符号位\s*S?|\bS\b)\s*[=：:≈]\s*([01])\b`)
	reIEEE754Exp  = regexp.MustCompile(`(?i)(?:阶码|移码|指数位|\bE\b)\s*[=：:≈]\s*([01]{4,12}|\d{1,4})\b`)
	reIEEE754Mant = regexp.MustCompile(`(?i)(?:尾数|小数部分|\bM\b)\s*[=：:≈]\s*(?:0\.)?([01]{4,52})`)
	reIEEE754Hex  = regexp.MustCompile(`(?i)(?:0x([0-9a-f]{8}(?:[0-9a-f]{8})?)\b|\b([0-9a-f]{8}(?:[0-9a-f]{8})?)h\b|(?:十六进制|机器码|编码)\s*[=：:≈]\s*(?:0x)?([0-9a-f]{8}(?:[0-9a-f]{8})?))`)
	reIEEE754Dec  = regexp.MustCompile(`(?i)(?:十进制真值|十进制|真值|十进制结果|数值)\s*[=：:≈]\s*([+-]?\d+(?:\.\d+)?(?:\s*/\s*\d+(?:\.\d+)?)?(?:[eE][+-]?\d+)?)`)
)

// extractIEEE754Fields 从学生作答 OCR 文本中正则抽取 IEEE 754 各字段（键名严格对齐 verifiers.IEEE754FloatRequest）。
func extractIEEE754Fields(text string) map[string]any {
	out := make(map[string]any, 5)
	if m := reIEEE754Sign.FindStringSubmatch(text); len(m) == 2 {
		out["student_sign_bit"] = m[1]
	}
	if m := reIEEE754Exp.FindStringSubmatch(text); len(m) == 2 {
		out["student_exponent_bits"] = m[1]
	}
	if m := reIEEE754Mant.FindStringSubmatch(text); len(m) == 2 {
		out["student_mantissa_bits"] = m[1]
	}
	if m := reIEEE754Hex.FindStringSubmatch(text); len(m) == 4 {
		for _, g := range m[1:] {
			if g != "" {
				out["student_hex"] = strings.ToUpper(g)
				break
			}
		}
	}
	if m := reIEEE754Dec.FindStringSubmatch(text); len(m) == 2 {
		out["student_decimal"] = strings.TrimSpace(m[1])
	}
	return out
}

func isIEEE754Incomplete(fields map[string]any, params map[string]any) bool {
	dir := "dec_to_ieee"
	if params != nil {
		if d, ok := params["direction"].(string); ok && strings.TrimSpace(d) != "" {
			dir = strings.ToLower(strings.TrimSpace(d))
		}
	}
	if dir == "ieee_to_dec" {
		_, hasDec := fields["student_decimal"]
		return !hasDec
	}
	for _, k := range []string{"student_sign_bit", "student_exponent_bits", "student_mantissa_bits", "student_hex"} {
		if _, ok := fields[k]; !ok {
			return true
		}
	}
	return false
}

type ieee754VerifierAnalyzer struct{}

func (ieee754VerifierAnalyzer) ID() string         { return "ieee754_float_verifier" }
func (ieee754VerifierAnalyzer) Mode() AnalysisMode { return AnalysisModeHybridExtractVerify }
func (ieee754VerifierAnalyzer) Supports(ac AnalysisContext) bool {
	return normalizedPluginID(ac.Question) == "ieee754_float"
}
func (ieee754VerifierAnalyzer) Analyze(ac AnalysisContext) gradeOutcome {
	// 第一级：正则抽取
	fields := extractIEEE754Fields(ac.Text)
	// 第二级：抽取不完整且 LLM 可用时，触发轻量结构化补抽
	if isIEEE754Incomplete(fields, ac.Question.VerifierParams) && ac.LLMClient != nil {
		if llmFields, ok := ac.LLMClient.ExtractIEEE754(ac.Ctx, ac.Question, ac.Text); ok {
			mergeMissingFields(fields, llmFields)
		}
	}
	// 第三级：仍全空则优雅降级 L1 语义判分
	if len(fields) == 0 {
		return fallbackToSpecializedL1(ac, "学生作答中未抽取到可验算的 IEEE 754 字段，已降级语义判分")
	}

	payload := make(map[string]any, len(ac.Question.VerifierParams)+len(fields)+2)
	for k, v := range ac.Question.VerifierParams {
		payload[k] = v
	}
	for k, v := range fields {
		payload[k] = v
	}
	payload["max_score"] = ac.Question.MaxScore

	report, err := verifiers.Verify("ieee754_float", payload)
	if err != nil {
		return fallbackToSpecializedL1(ac, err.Error())
	}
	return buildHybridVerifierOutcome(ieee754VerifierAnalyzer{}.ID(), report, "IEEE 754 浮点数验算存在差异待复核")
}

// ---------- 流水线性能正则抽取与三级管线 ----------

var (
	rePipeClock = regexp.MustCompile(`(?i)(?:时钟周期|流水线周期|周期)\s*[Δ△]?t?\s*[=：:≈]\s*(\d+(?:\.\d+)?(?:\s*(?:ns|纳秒))?)`)
	rePipeTotal = regexp.MustCompile(`(?i)(?:总时间|总执行时间|执行时间)\s*T?\s*[=：:≈]\s*(\d+(?:\.\d+)?(?:\s*(?:ns|纳秒))?)`)
	rePipeTP    = regexp.MustCompile(`(?i)(?:吞吐率|\bTP\b)\s*[=：:≈]\s*(\d+(?:\.\d+)?(?:\s*/\s*\d+(?:\.\d+)?)?(?:\s*(?:条/ns|条指令/ns|inst/ns))?)`)
	rePipeSpd   = regexp.MustCompile(`(?i)(?:加速比|\bS\b)\s*[=：:≈]\s*(\d+(?:\.\d+)?(?:\s*/\s*\d+(?:\.\d+)?)?(?:\s*倍)?)`)
	rePipeEff   = regexp.MustCompile(`(?i)(?:效率|\bE\b)\s*[=：:≈]\s*(\d+(?:\.\d+)?(?:\s*%|\s*％|\s*/\s*\d+(?:\.\d+)?)?)`)
	rePipeCPI   = regexp.MustCompile(`(?i)\bCPI\b\s*[=：:≈]\s*(\d+(?:\.\d+)?(?:\s*/\s*\d+(?:\.\d+)?)?)`)
)

// extractPipelinePerfFields 从学生作答 OCR 文本中正则抽取流水线性能指标，
// 透传原始字符串（保留分数、百分数及单位）给验算器精确解析。
func extractPipelinePerfFields(text string) map[string]any {
	out := make(map[string]any, 6)
	if m := rePipeClock.FindStringSubmatch(text); len(m) == 2 {
		if s := strings.TrimSpace(m[1]); s != "" {
			out["student_clock_cycle_ns"] = s
		}
	}
	if m := rePipeTotal.FindStringSubmatch(text); len(m) == 2 {
		if s := strings.TrimSpace(m[1]); s != "" {
			out["student_total_time_ns"] = s
		}
	}
	if m := rePipeTP.FindStringSubmatch(text); len(m) == 2 {
		if s := strings.TrimSpace(m[1]); s != "" {
			out["student_throughput"] = s
		}
	}
	if m := rePipeSpd.FindStringSubmatch(text); len(m) == 2 {
		if s := strings.TrimSpace(m[1]); s != "" {
			out["student_speedup"] = s
		}
	}
	if m := rePipeEff.FindStringSubmatch(text); len(m) == 2 {
		if s := strings.TrimSpace(m[1]); s != "" {
			out["student_efficiency"] = s
		}
	}
	if m := rePipeCPI.FindStringSubmatch(text); len(m) == 2 {
		if s := strings.TrimSpace(m[1]); s != "" {
			out["student_cpi"] = s
		}
	}
	return out
}

type pipelinePerfVerifierAnalyzer struct{}

func (pipelinePerfVerifierAnalyzer) ID() string         { return "pipeline_perf_verifier" }
func (pipelinePerfVerifierAnalyzer) Mode() AnalysisMode { return AnalysisModeHybridExtractVerify }
func (pipelinePerfVerifierAnalyzer) Supports(ac AnalysisContext) bool {
	return normalizedPluginID(ac.Question) == "pipeline_perf"
}
func (pipelinePerfVerifierAnalyzer) Analyze(ac AnalysisContext) gradeOutcome {
	fields := extractPipelinePerfFields(ac.Text)
	if len(fields) < 6 && ac.LLMClient != nil {
		if llmFields, ok := ac.LLMClient.ExtractPipelinePerf(ac.Ctx, ac.Question, ac.Text); ok {
			mergeMissingFields(fields, llmFields)
		}
	}
	if len(fields) == 0 {
		return fallbackToSpecializedL1(ac, "学生作答中未抽取到可验算的流水线性能指标，已降级语义判分")
	}

	payload := make(map[string]any, len(ac.Question.VerifierParams)+len(fields)+2)
	for k, v := range ac.Question.VerifierParams {
		payload[k] = v
	}
	for k, v := range fields {
		payload[k] = v
	}
	payload["max_score"] = ac.Question.MaxScore

	report, err := verifiers.Verify("pipeline_perf", payload)
	if err != nil {
		return fallbackToSpecializedL1(ac, err.Error())
	}
	return buildHybridVerifierOutcome(pipelinePerfVerifierAnalyzer{}.ID(), report, "流水线性能验算存在差异待复核")
}

// ---------- Cache 组相联/全相联正则抽取与三级管线 ----------

var (
	reSetAssocIdx      = regexp.MustCompile(`(?i)(?:组号|组索引|组地址|Set\s*Index|\bSet\b)[^\d\n]{0,10}(\d+)`)
	reSetAssocHitCount = regexp.MustCompile(`(?i)(?:命中次数|命中数|命中)\s*[=：:≈]?\s*(\d+)\s*(?:次)?`)
	reSetAssocHitRate  = regexp.MustCompile(`(?i)(?:命中率|Hit\s*Rate)\s*[=：:≈]\s*(\d+(?:\.\d+)?(?:\s*%|\s*％|\s*/\s*\d+(?:\.\d+)?)?)`)
)

// extractCacheSetAssocFields 从学生作答 OCR 文本中正则抽取 Cache 组相联/全相联字段。
func extractCacheSetAssocFields(text string) map[string]any {
	out := make(map[string]any, 7)
	// 先剥离组号与 Cache 块号段，避免误命中 reCacheTag
	tagSearchText := reSetAssocIdx.ReplaceAllString(reCacheIdx.ReplaceAllString(text, " "), " ")
	if m := reCacheTag.FindStringSubmatch(tagSearchText); len(m) == 2 {
		if bits, err := strconv.Atoi(m[1]); err == nil && bits > 0 {
			out["student_tag_bits"] = bits
		}
	}
	if m := reSetAssocIdx.FindStringSubmatch(text); len(m) == 2 {
		if bits, err := strconv.Atoi(m[1]); err == nil && bits >= 0 {
			out["student_set_index_bits"] = bits
		}
	}
	if m := reCacheOff.FindStringSubmatch(text); len(m) == 2 {
		if bits, err := strconv.Atoi(m[1]); err == nil && bits > 0 {
			out["student_offset_bits"] = bits
		}
	}
	if v, ok := extractCacheEntryBits(text); ok && v > 0 {
		out["student_tag_entry_bits"] = v
	}
	if capStr, ok := extractCacheTotalCap(text); ok && capStr != "" {
		out["student_total_capacity"] = capStr
	}
	if m := reSetAssocHitRate.FindStringSubmatch(text); len(m) == 2 {
		if s := strings.TrimSpace(m[1]); s != "" {
			out["student_hit_rate"] = s
		}
	}
	// 先剥离命中率子句，避免命中率数字被误抽为命中次数
	hitCountSearch := reSetAssocHitRate.ReplaceAllString(text, " ")
	if m := reSetAssocHitCount.FindStringSubmatch(hitCountSearch); len(m) == 2 {
		if cnt, err := strconv.Atoi(m[1]); err == nil && cnt >= 0 {
			out["student_hit_count"] = cnt
		}
	}
	return out
}

type cacheSetAssocAnalyzer struct{}

func (cacheSetAssocAnalyzer) ID() string         { return "cache_set_assoc_verifier" }
func (cacheSetAssocAnalyzer) Mode() AnalysisMode { return AnalysisModeHybridExtractVerify }
func (cacheSetAssocAnalyzer) Supports(ac AnalysisContext) bool {
	return normalizedPluginID(ac.Question) == "cache_set_assoc"
}
func (cacheSetAssocAnalyzer) Analyze(ac AnalysisContext) gradeOutcome {
	fields := extractCacheSetAssocFields(ac.Text)
	if len(fields) < 7 && ac.LLMClient != nil {
		if llmFields, ok := ac.LLMClient.ExtractCacheSetAssoc(ac.Ctx, ac.Question, ac.Text); ok {
			mergeMissingFields(fields, llmFields)
		}
	}
	if len(fields) == 0 {
		return fallbackToSpecializedL1(ac, "学生作答中未抽取到可验算的组相联 Cache 字段，已降级语义判分")
	}

	payload := make(map[string]any, len(ac.Question.VerifierParams)+len(fields)+2)
	for k, v := range ac.Question.VerifierParams {
		payload[k] = v
	}
	for k, v := range fields {
		payload[k] = v
	}
	payload["max_score"] = ac.Question.MaxScore

	// 使用字符串字面量调用验算插件，避免对并行新增的 verifier 常量产生编译期强依赖。
	report, err := verifiers.Verify("cache_set_assoc", payload)
	if err != nil {
		return fallbackToSpecializedL1(ac, err.Error())
	}
	return buildHybridVerifierOutcome(cacheSetAssocAnalyzer{}.ID(), report, "Cache 组相联验算存在差异待复核")
}

// ---------- 主存扩展正则抽取与三级管线 ----------

var (
	reMemWordGroups   = regexp.MustCompile(`(?i)(?:字扩展组数|字扩展|芯片组数|分组数)\s*[=：:≈]?\s*(\d+)\s*组?`)
	reMemBitChips     = regexp.MustCompile(`(?i)(?:位扩展每组片数|每组片数|每组|位扩展)\s*[=：:≈]?\s*(\d+)\s*片?`)
	reMemTotalChips   = regexp.MustCompile(`(?i)(?:芯片总数|总片数|共需|需要|共)\s*[=：:≈]?\s*(\d+)\s*片`)
	reMemChipAddr     = regexp.MustCompile(`(?i)(?:片内地址线|芯片地址线|单片地址线)\s*[=：:≈]?\s*(\d+)\s*位?`)
	reMemTotalAddr    = regexp.MustCompile(`(?i)(?:系统总地址线|总地址线|CPU\s*地址线|主存地址线)\s*[=：:≈]?\s*(\d+)\s*位?`)
	reMemDecoderIn    = regexp.MustCompile(`(?i)(?:译码器输入位数|译码器输入|高位地址线)\s*[=：:≈]?\s*(\d+)\s*位?`)
	reMemDecoderSpec  = regexp.MustCompile(`(\d)\s*[/\-]\s*(\d+)\s*译码`)
	reMemGroupRange   = regexp.MustCompile(`(?i)\b((?:0x)?[0-9a-f]{2,8}h?\s*[-~～至到]\s*(?:0x)?[0-9a-f]{2,8}h?)\b`)
)

// extractMemoryExpansionFields 从学生作答 OCR 文本中正则抽取主存扩展结构化字段。
func extractMemoryExpansionFields(text string) map[string]any {
	out := make(map[string]any, 7)
	if m := reMemWordGroups.FindStringSubmatch(text); len(m) == 2 {
		if n, err := strconv.Atoi(m[1]); err == nil && n > 0 {
			out["student_word_groups"] = n
		}
	}
	if m := reMemBitChips.FindStringSubmatch(text); len(m) == 2 {
		if n, err := strconv.Atoi(m[1]); err == nil && n > 0 {
			out["student_bit_chips_per_group"] = n
		}
	}
	if m := reMemTotalChips.FindStringSubmatch(text); len(m) == 2 {
		if n, err := strconv.Atoi(m[1]); err == nil && n > 0 {
			out["student_total_chips"] = n
		}
	}
	if m := reMemChipAddr.FindStringSubmatch(text); len(m) == 2 {
		if n, err := strconv.Atoi(m[1]); err == nil && n > 0 {
			out["student_chip_addr_lines"] = n
		}
	}
	if m := reMemTotalAddr.FindStringSubmatch(text); len(m) == 2 {
		if n, err := strconv.Atoi(m[1]); err == nil && n > 0 {
			out["student_total_addr_lines"] = n
		}
	}
	if m := reMemDecoderIn.FindStringSubmatch(text); len(m) == 2 {
		if n, err := strconv.Atoi(m[1]); err == nil && n >= 0 {
			out["student_decoder_inputs"] = n
		}
	} else if m := reMemDecoderSpec.FindStringSubmatch(text); len(m) == 3 {
		if n, err := strconv.Atoi(m[1]); err == nil && n > 0 {
			out["student_decoder_inputs"] = n
		}
	}
	if matches := reMemGroupRange.FindAllStringSubmatch(text, -1); len(matches) > 0 {
		ranges := make([]string, 0, len(matches))
		seen := make(map[string]bool, len(matches))
		for _, m := range matches {
			r := strings.TrimSpace(m[1])
			if r != "" && !seen[r] {
				seen[r] = true
				ranges = append(ranges, r)
			}
		}
		if len(ranges) > 0 {
			out["student_group_ranges"] = ranges
		}
	}
	return out
}

type memoryExpansionAnalyzer struct{}

func (memoryExpansionAnalyzer) ID() string         { return "memory_expansion_verifier" }
func (memoryExpansionAnalyzer) Mode() AnalysisMode { return AnalysisModeHybridExtractVerify }
func (memoryExpansionAnalyzer) Supports(ac AnalysisContext) bool {
	return normalizedPluginID(ac.Question) == "memory_expansion"
}
func (memoryExpansionAnalyzer) Analyze(ac AnalysisContext) gradeOutcome {
	fields := extractMemoryExpansionFields(ac.Text)
	if len(fields) < 7 && ac.LLMClient != nil {
		if llmFields, ok := ac.LLMClient.ExtractMemoryExpansion(ac.Ctx, ac.Question, ac.Text); ok {
			mergeMissingFields(fields, llmFields)
		}
	}
	if len(fields) == 0 {
		return fallbackToSpecializedL1(ac, "学生作答中未抽取到可验算的主存扩展字段，已降级语义判分")
	}

	payload := make(map[string]any, len(ac.Question.VerifierParams)+len(fields)+2)
	for k, v := range ac.Question.VerifierParams {
		payload[k] = v
	}
	for k, v := range fields {
		payload[k] = v
	}
	payload["max_score"] = ac.Question.MaxScore

	// 使用字符串字面量调用验算插件，避免对并行新增的 verifier 常量产生编译期强依赖。
	report, err := verifiers.Verify("memory_expansion", payload)
	if err != nil {
		return fallbackToSpecializedL1(ac, err.Error())
	}
	return buildHybridVerifierOutcome(memoryExpansionAnalyzer{}.ID(), report, "主存扩展参数验算存在差异待复核")
}

// attachAnalysisProfile 将题型分类结果与策略分析器实际执行元信息统一写入 outcome.Diff，
// 供前端复核台与审计日志追踪每题的真实分类、路由与降级依据（不失真）。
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
		if raw, ok := out.Diff["verifier_fallback_reason"].(string); ok {
			fallbackReason = strings.TrimSpace(raw)
		}
	}
	rules := cls.MatchedRules
	if rules == nil {
		rules = []string{}
	}
	profile := map[string]any{
		"strategy_id":           actualStrategy,
		"mode":                  string(actualMode),
		"classification_source": cls.Source,
		"confidence":            cls.Confidence,
		"matched_rules":         rules,
		"prompt_profile":        coPromptProfileName(cls.QuestionType),
	}
	if fallbackReason != "" {
		profile["verifier_fallback_reason"] = fallbackReason
		out.Diff["verifier_fallback_reason"] = fallbackReason
	}
	out.Diff["co_question_type"] = string(cls.QuestionType)
	out.Diff["analysis_profile"] = profile
}

// gradeSingleQuestion 是批量批改与逐题改判共用的单题判分统一入口：
// 执行顺序：ClassifyCOQuestion（仅执行一次并透传） -> 空文本守卫 -> AnalyzerRegistry.Dispatch ->
// shouldApplyTitleRelevanceGate -> 写入 co_question_type 与不失真 analysis_profile ->
// annotateScorePoints -> reconcileOutcomeScorePoints。
func gradeSingleQuestion(ac AnalysisContext) gradeOutcome {
	q := ac.Question
	cls := ac.Classification
	if cls.Source == "" {
		cls = ClassifyCOQuestion(q)
		ac.Classification = cls
	}

	// 1. 空文本守卫：文本类题不自动扣分转人工；L3 画图题仍裁切手绘图并预检清单。
	if strings.TrimSpace(ac.Text) == "" {
		if q != nil && q.CapabilityTier == model.TierL3CircuitDrawing {
			l3Out := gradeL3CircuitDrawingWithCOType(
				ac.Ctx, ac.Conn, ac.LLMClient, q, "",
				ac.Asset, ac.BBox, ac.PageW, ac.PageH, ac.StorageDir, ac.SubmissionID,
				cls.QuestionType,
			)
			l3Out.NeedsAttention = true
			l3Out.AttentionReason = "未定位到本题作答区域，画图清单待人工勾选"
			if l3Out.Diff == nil {
				l3Out.Diff = map[string]any{}
			}
			l3Out.Diff["ocr_region_matched"] = ac.RegionMatched
			attachAnalysisProfile(&l3Out, cls, l3DiagramAnalyzer{}.ID(), l3DiagramAnalyzer{}.Mode())
			annotateScorePoints(q, &l3Out, "")
			reconcileOutcomeScorePoints(q, &l3Out)
			return l3Out
		}

		qNo := ""
		if q != nil {
			qNo = q.QuestionNo
		}
		emptyReason := "未定位到本题作答区域，待人工核对"
		emptyDiff := map[string]any{"ocr_region_matched": false}
		var emptyFeedback string
		if ac.IsRegrade {
			emptyFeedback = fmt.Sprintf(
				"第 %d 页中未定位到「%s」的作答区域（转写为空），暂评 0 分，请人工确认。",
				ac.PageIndex+1, qNo,
			)
		} else {
			if len(ac.FailedPageNums) > 0 {
				emptyReason = fmt.Sprintf("部分页 OCR 失败（%s），未定位到本题作答区域，待人工核对原图", ac.FailedPageLabel)
				emptyDiff["partial_ocr_failed_pages"] = ac.FailedPageNums
			}
			emptyFeedback = fmt.Sprintf(
				"OCR 版面中未定位到「%s」的作答区域（转写为空）。为避免误判，本题不自动扣分，请人工确认。",
				qNo,
			)
		}
		emptyOut := gradeOutcome{
			Score:           0.0,
			NeedsAttention:  true,
			AttentionReason: emptyReason,
			Feedback:        emptyFeedback,
			Diff:            emptyDiff,
		}
		attachAnalysisProfile(&emptyOut, cls, "empty_text_guard", AnalysisModeSpecializedLLM)
		reconcileOutcomeScorePoints(q, &emptyOut)
		return emptyOut
	}

	// 2. 按策略注册表分发判分
	analyzer, out := DefaultAnalyzerRegistry().Dispatch(ac)
	if out.Diff == nil {
		out.Diff = map[string]any{}
	}

	// 3. 相关性门禁：仅对文本/语义类判分生效，避免误杀确定性验算器或 LLM 已确认相关作答。
	if shouldApplyTitleRelevanceGate(q, out) && !titleRelevant(q, ac.Text) {
		qNo := ""
		if q != nil {
			qNo = q.QuestionNo
		}
		var relFeedback string
		if ac.IsRegrade {
			relFeedback = fmt.Sprintf(
				"OCR 转写与「%s」题目关键词无交集，暂评 0 分；请教师人工核对作答页。",
				qNo,
			)
		} else {
			relFeedback = fmt.Sprintf(
				"OCR 转写与「%s」题目关键词无交集，暂评 0 分；请用复核台逐题「作答页」绑定改判。",
				qNo,
			)
		}
		prevStrategy := out.ActualStrategyID
		prevMode := out.ActualMode
		prevFallback := out.VerifierFallbackReason
		relDiff := map[string]any{"relevance_passed": false, "matched_dimensions": []string{}}
		if prevFallback != "" {
			relDiff["verifier_fallback_reason"] = prevFallback
		}
		out = gradeOutcome{
			Score:                  0.0,
			NeedsAttention:         true,
			AttentionReason:        "疑似答非所问（作答/图片与本题不匹配）",
			Feedback:               relFeedback,
			Diff:                   relDiff,
			ActualStrategyID:       prevStrategy,
			ActualMode:             prevMode,
			VerifierFallbackReason: prevFallback,
		}
	}

	out.Diff["ocr_region_matched"] = ac.RegionMatched
	// 4. 挂载题型分类与不失真的实际分析策略画像
	attachAnalysisProfile(&out, cls, analyzer.ID(), analyzer.Mode())
	// 5. 生成得分点明细并完成分值对账
	annotateScorePoints(q, &out, ac.Text)
	reconcileOutcomeScorePoints(q, &out)
	return out
}
