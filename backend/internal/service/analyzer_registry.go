package service

import (
	"context"
	"database/sql"
	"fmt"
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
	return &AnalyzerRegistry{analyzers: make([]QuestionAnalyzer, 0, 12)}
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
	r.Register(virtualMemPagingAnalyzer{})
	r.Register(isaAddressingAnalyzer{})
	r.Register(cacheDirectMapAnalyzer{})
	// 2. 泛化 Tier 策略兜底
	r.Register(l3DiagramAnalyzer{})
	r.Register(l2BinaryVerticalAnalyzer{})
	r.Register(specializedL1LLMAnalyzer{})
	return r
}

// ---------- 混合校验策略包装器（复用 co_analyzer.go 通用 3 阶段编排器） ----------

type ieee754VerifierAnalyzer struct{}

func (ieee754VerifierAnalyzer) ID() string         { return "ieee754_float_verifier" }
func (ieee754VerifierAnalyzer) Mode() AnalysisMode { return AnalysisModeHybridExtractVerify }
func (ieee754VerifierAnalyzer) Supports(ac AnalysisContext) bool {
	return normalizedPluginID(ac.Question) == "ieee754_float"
}
func (ieee754VerifierAnalyzer) Analyze(ac AnalysisContext) gradeOutcome {
	return runHybridVerifyPipeline(ac, hybridVerifyConfig{
		StrategyID:        ieee754VerifierAnalyzer{}.ID(),
		PluginID:          "ieee754_float",
		DefaultAttnReason: "IEEE 754 浮点数验算存在差异待复核",
		EmptyFallbackMsg:  "学生作答中未抽取到可验算的 IEEE 754 字段，已降级语义判分",
		ExtractRegex:      extractIEEE754Fields,
		IsIncomplete:      isIEEE754Incomplete,
		ExtractLLM: func(ctx context.Context, client *LLMClient, q *model.AssignmentQuestion, text string) (map[string]any, bool, bool) {
			return client.extractIEEE754WithTruncate(ctx, q, text)
		},
	})
}

type pipelinePerfVerifierAnalyzer struct{}

func (pipelinePerfVerifierAnalyzer) ID() string         { return "pipeline_perf_verifier" }
func (pipelinePerfVerifierAnalyzer) Mode() AnalysisMode { return AnalysisModeHybridExtractVerify }
func (pipelinePerfVerifierAnalyzer) Supports(ac AnalysisContext) bool {
	return normalizedPluginID(ac.Question) == "pipeline_perf"
}
func (pipelinePerfVerifierAnalyzer) Analyze(ac AnalysisContext) gradeOutcome {
	return runHybridVerifyPipeline(ac, hybridVerifyConfig{
		StrategyID:        pipelinePerfVerifierAnalyzer{}.ID(),
		PluginID:          "pipeline_perf",
		DefaultAttnReason: "流水线性能验算存在差异待复核",
		EmptyFallbackMsg:  "学生作答中未抽取到可验算的流水线性能指标，已降级语义判分",
		ExtractRegex:      extractPipelinePerfFields,
		IsIncomplete: func(fields map[string]any, _ map[string]any) bool {
			return len(fields) < 6
		},
		ExtractLLM: func(ctx context.Context, client *LLMClient, q *model.AssignmentQuestion, text string) (map[string]any, bool, bool) {
			return client.extractPipelinePerfWithTruncate(ctx, q, text)
		},
	})
}

type cacheSetAssocAnalyzer struct{}

func (cacheSetAssocAnalyzer) ID() string         { return "cache_set_assoc_verifier" }
func (cacheSetAssocAnalyzer) Mode() AnalysisMode { return AnalysisModeHybridExtractVerify }
func (cacheSetAssocAnalyzer) Supports(ac AnalysisContext) bool {
	return normalizedPluginID(ac.Question) == "cache_set_assoc"
}
func (cacheSetAssocAnalyzer) Analyze(ac AnalysisContext) gradeOutcome {
	return runHybridVerifyPipeline(ac, hybridVerifyConfig{
		StrategyID:        cacheSetAssocAnalyzer{}.ID(),
		PluginID:          "cache_set_assoc",
		DefaultAttnReason: "Cache 组相联验算存在差异待复核",
		EmptyFallbackMsg:  "学生作答中未抽取到可验算的组相联 Cache 字段，已降级语义判分",
		ExtractRegex:      extractCacheSetAssocFields,
		IsIncomplete: func(fields map[string]any, _ map[string]any) bool {
			return len(fields) < 7
		},
		ExtractLLM: func(ctx context.Context, client *LLMClient, q *model.AssignmentQuestion, text string) (map[string]any, bool, bool) {
			return client.extractCacheSetAssocWithTruncate(ctx, q, text)
		},
	})
}

type memoryExpansionAnalyzer struct{}

func (memoryExpansionAnalyzer) ID() string         { return "memory_expansion_verifier" }
func (memoryExpansionAnalyzer) Mode() AnalysisMode { return AnalysisModeHybridExtractVerify }
func (memoryExpansionAnalyzer) Supports(ac AnalysisContext) bool {
	return normalizedPluginID(ac.Question) == "memory_expansion"
}
func (memoryExpansionAnalyzer) Analyze(ac AnalysisContext) gradeOutcome {
	return runHybridVerifyPipeline(ac, hybridVerifyConfig{
		StrategyID:        memoryExpansionAnalyzer{}.ID(),
		PluginID:          "memory_expansion",
		DefaultAttnReason: "主存扩展参数验算存在差异待复核",
		EmptyFallbackMsg:  "学生作答中未抽取到可验算的主存扩展字段，已降级语义判分",
		ExtractRegex:      extractMemoryExpansionFields,
		IsIncomplete: func(fields map[string]any, _ map[string]any) bool {
			return len(fields) < 7
		},
		ExtractLLM: func(ctx context.Context, client *LLMClient, q *model.AssignmentQuestion, text string) (map[string]any, bool, bool) {
			return client.extractMemoryExpansionWithTruncate(ctx, q, text)
		},
	})
}

type virtualMemPagingAnalyzer struct{}

func (virtualMemPagingAnalyzer) ID() string         { return "virtual_mem_paging_verifier" }
func (virtualMemPagingAnalyzer) Mode() AnalysisMode { return AnalysisModeHybridExtractVerify }
func (virtualMemPagingAnalyzer) Supports(ac AnalysisContext) bool {
	return normalizedPluginID(ac.Question) == "virtual_mem_paging"
}
func (virtualMemPagingAnalyzer) Analyze(ac AnalysisContext) gradeOutcome {
	return runHybridVerifyPipeline(ac, hybridVerifyConfig{
		StrategyID:        virtualMemPagingAnalyzer{}.ID(),
		PluginID:          "virtual_mem_paging",
		DefaultAttnReason: "虚拟存储分页参数验算存在差异待复核",
		EmptyFallbackMsg:  "学生作答中未抽取到可验算的虚拟存储分页字段，已降级语义判分",
		ExtractRegex:      extractVirtualMemPagingFields,
		IsIncomplete:      isVirtualMemPagingIncomplete,
		ExtractLLM: func(ctx context.Context, client *LLMClient, q *model.AssignmentQuestion, text string) (map[string]any, bool, bool) {
			return client.extractVirtualMemPagingWithTruncate(ctx, q, text)
		},
	})
}

type isaAddressingAnalyzer struct{}

func (isaAddressingAnalyzer) ID() string         { return "isa_addressing_verifier" }
func (isaAddressingAnalyzer) Mode() AnalysisMode { return AnalysisModeHybridExtractVerify }
func (isaAddressingAnalyzer) Supports(ac AnalysisContext) bool {
	return normalizedPluginID(ac.Question) == "isa_addressing"
}
func (isaAddressingAnalyzer) Analyze(ac AnalysisContext) gradeOutcome {
	return runHybridVerifyPipeline(ac, hybridVerifyConfig{
		StrategyID:        isaAddressingAnalyzer{}.ID(),
		PluginID:          "isa_addressing",
		DefaultAttnReason: "指令系统与寻址方式验算存在差异待复核",
		EmptyFallbackMsg:  "学生作答中未抽取到可验算的指令系统/寻址字段，已降级语义判分",
		ExtractRegex:      extractISAAddressingFields,
		IsIncomplete:      isISAAddressingIncomplete,
		ExtractLLM: func(ctx context.Context, client *LLMClient, q *model.AssignmentQuestion, text string) (map[string]any, bool, bool) {
			return client.extractISAAddressingWithTruncate(ctx, q, text)
		},
	})
}

// ---------- Cache 直接映射 / L2 竖式 / L3 画图 / L1 语义分析器 ----------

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
	return gradeL1DiagramCalcWithContext(ac)
}

type l3DiagramAnalyzer struct{}

func (l3DiagramAnalyzer) ID() string         { return "l3_diagram_visual" }
func (l3DiagramAnalyzer) Mode() AnalysisMode { return AnalysisModeDiagramVisualCheck }
func (l3DiagramAnalyzer) Supports(ac AnalysisContext) bool {
	return ac.Question != nil && ac.Question.CapabilityTier == model.TierL3CircuitDrawing
}
func (l3DiagramAnalyzer) Analyze(ac AnalysisContext) gradeOutcome {
	out := gradeL3CircuitDrawingWithCOType(
		ac.Ctx, ac.Conn, ac.LLMClient, ac.Question, ac.Text,
		ac.Asset, ac.BBox, ac.PageW, ac.PageH, ac.StorageDir, ac.SubmissionID,
		ac.Classification.QuestionType,
	)
	out.PipelineStage = PipelineStageL3Visual
	return out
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

type specializedL1LLMAnalyzer struct{}

func (specializedL1LLMAnalyzer) ID() string         { return "specialized_l1_llm" }
func (specializedL1LLMAnalyzer) Mode() AnalysisMode { return AnalysisModeSpecializedLLM }
func (specializedL1LLMAnalyzer) Supports(AnalysisContext) bool {
	return true
}
func (specializedL1LLMAnalyzer) Analyze(ac AnalysisContext) gradeOutcome {
	out := gradeL1TextWithClassification(ac.Ctx, ac.Question, ac.Text, ac.LLMClient, ac.Classification)
	if out.PipelineStage == "" {
		out.PipelineStage = PipelineStageDirectLLM
	}
	return out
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
			l3Out.PipelineStage = PipelineStageL3Visual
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
			PipelineStage:   PipelineStageDirectLLM,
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

	// 3. 相关性门禁：仅对文本/语义类判分生效，避免误杀确定性验算器或 LLM 已确认相关作答；
	// 提前返回时完整保留 error_tags、ocr_truncated 与流水线诊断元信息，避免信息丢失。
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
		prevStage := out.PipelineStage
		prevPlugin := out.VerifierPlugin
		prevTruncated := out.OCRTruncated
		if !prevTruncated {
			if v, ok := out.Diff["ocr_truncated"].(bool); ok && v {
				prevTruncated = true
			}
		}
		prevErrorTags := normalizeErrorTags(asStringSlice(out.Diff["error_tags"]))

		relDiff := map[string]any{"relevance_passed": false, "matched_dimensions": []string{}}
		if prevFallback != "" {
			relDiff["verifier_fallback_reason"] = prevFallback
			relDiff["fallback_reason"] = prevFallback
		}
		if len(prevErrorTags) > 0 {
			relDiff["error_tags"] = prevErrorTags
		}
		if prevTruncated {
			relDiff["ocr_truncated"] = true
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
			PipelineStage:          prevStage,
			VerifierPlugin:         prevPlugin,
			OCRTruncated:           prevTruncated,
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
