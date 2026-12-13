package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/google/uuid"

	"smartgrader/backend/internal/applog"
	"smartgrader/backend/internal/config"
	"smartgrader/backend/internal/model"
	"smartgrader/backend/internal/verifiers"
)

// BuildOCRClientFromSettings builds an OCRClient from Config + optional RuntimeSettings.
func BuildOCRClientFromSettings(cfg *config.Config, rt *model.RuntimeSettings) *OCRClient {
	baseURL := config.DefaultLLMAPIBaseURL
	token := ""
	modelName := config.DefaultLLMModelName
	prompt := ""
	timeoutSec := config.DefaultLLMTimeoutSeconds
	maxTokens := config.DefaultLLMMaxTokens
	allowMock := false

	if cfg != nil {
		baseURL = cfg.LLMAPIBaseURL
		token = cfg.LLMAPIKey
		modelName = cfg.LLMModelName
		if cfg.LLMTimeoutSeconds > 0 {
			timeoutSec = cfg.LLMTimeoutSeconds
		}
		if cfg.LLMMaxTokens > 0 {
			maxTokens = cfg.LLMMaxTokens
		}
		allowMock = cfg.AllowMockOCR
	}
	if rt != nil {
		if strings.TrimSpace(rt.LLMAPIBaseURL) != "" {
			baseURL = rt.LLMAPIBaseURL
		}
		if strings.TrimSpace(rt.LLMAPIKey) != "" {
			token = rt.LLMAPIKey
		}
		if strings.TrimSpace(rt.LLMModelName) != "" {
			modelName = rt.LLMModelName
		}
		if strings.TrimSpace(rt.OcrPrompt) != "" {
			prompt = rt.OcrPrompt
		}
		if rt.LLMTimeoutSeconds > 0 {
			timeoutSec = rt.LLMTimeoutSeconds
		}
		if rt.LLMMaxTokens > 0 {
			maxTokens = rt.LLMMaxTokens
		}
	}

	mode := ModeOpenAIVision

	return NewOCRClient(OCRConfig{
		Mode:              mode,
		BaseURL:           baseURL,
		APIToken:          token,
		ModelName:         modelName,
		SystemPrompt:      prompt,
		MaxImageSide:      1536,
		MaxTokens:         maxTokens,
		TimeoutSeconds:    timeoutSec,
		MaxRetries:        2,
		AllowMockFallback: allowMock,
	}, nil)
}

// BuildLLMClientFromSettings builds an LLMClient from Config + optional RuntimeSettings.
func BuildLLMClientFromSettings(cfg *config.Config, rt *model.RuntimeSettings) *LLMClient {
	baseURL := config.DefaultLLMAPIBaseURL
	apiKey := ""
	modelName := config.DefaultLLMModelName
	analyzeRubricPrompt := ""
	timeoutSec := config.DefaultLLMTimeoutSeconds
	maxTokens := config.DefaultLLMMaxTokens

	if cfg != nil {
		baseURL = cfg.LLMAPIBaseURL
		apiKey = cfg.LLMAPIKey
		modelName = cfg.LLMModelName
		if cfg.LLMTimeoutSeconds > 0 {
			timeoutSec = cfg.LLMTimeoutSeconds
		}
		if cfg.LLMMaxTokens > 0 {
			maxTokens = cfg.LLMMaxTokens
		}
	}
	if rt != nil {
		if strings.TrimSpace(rt.LLMAPIBaseURL) != "" {
			baseURL = rt.LLMAPIBaseURL
		}
		if strings.TrimSpace(rt.LLMAPIKey) != "" {
			apiKey = rt.LLMAPIKey
		}
		if strings.TrimSpace(rt.LLMModelName) != "" {
			modelName = rt.LLMModelName
		}
		if strings.TrimSpace(rt.AnalyzeRubricPrompt) != "" {
			analyzeRubricPrompt = strings.TrimSpace(rt.AnalyzeRubricPrompt)
		}
		if rt.LLMTimeoutSeconds > 0 {
			timeoutSec = rt.LLMTimeoutSeconds
		}
		if rt.LLMMaxTokens > 0 {
			maxTokens = rt.LLMMaxTokens
		}
	}

	mode := LLMModeLocal

	return NewLLMClient(LLMConfig{
		Mode:                mode,
		BaseURL:             baseURL,
		APIKey:              apiKey,
		ModelName:           modelName,
		AnalyzeRubricPrompt: analyzeRubricPrompt,
		TimeoutSeconds:      timeoutSec,
		MaxTokens:           maxTokens,
		MaxRetries:          2,
		Temperature:         0.0,
	}, nil)
}

// ReverseEngineerRubricFromTier returns the exact 408 preset rubric for the given capability tier.
func ReverseEngineerRubricFromTier(tier string) map[string]any {
	switch tier {
	case model.TierL3CircuitDrawing:
		return map[string]any{
			"suggested_title":          "字位同时扩展及 CPU 连接图（图 3.13）",
			"verifier_plugin":          nil,
			"verifier_params":          map[string]any{},
			"diagram_as_scoring_point": true,
			"checklist_items": []model.ChecklistItem{
				{ID: "c1", Label: "[AI预检] 芯片数量与规格", Desc: "画出 8 片 16K×4 位芯片并两两分组（4组×2片组成64K×8）", Points: 5, Mode: "ai_precheck"},
				{ID: "c2", Label: "[AI预检] 2/4 译码器与高位", Desc: "画出 2/4 译码器且输入端正确标明接 CPU 的 A15、A14", Points: 5, Mode: "ai_precheck"},
				{ID: "c3", Label: "[目视核线] 4 组 /CS 片选连线", Desc: "译码器输出 0/1/2/3 分别连至①②、③④、⑤⑥、⑦⑧ 的 /CS", Points: 5, Mode: "human_visual"},
				{ID: "c4", Label: "[目视核线] A0~A13 与 /WE 并联", Desc: "低 14 位地址线 A0~A13 及写使能 /WE 全部并联接入 8 片芯片", Points: 5, Mode: "human_visual"},
				{ID: "c5", Label: "[目视核线] D0~D7 高低 4 位分接", Desc: "每组内两片芯片分别接入高 4 位 (D4~D7) 与低 4 位 (D0~D3)", Points: 5, Mode: "human_visual"},
			},
			"note": "已基于标准参考图反推 5 项核查清单。",
		}
	case model.TierL2BinaryVertical:
		return map[string]any{
			"suggested_title":          "原码一位乘双栏竖式（X=+0.1101, Y=+0.1011）",
			"verifier_plugin":          verifiers.SignMagMulPluginID,
			"verifier_params":          map[string]any{"x": "+0.1101", "y": "+0.1011", "guard_bits": 2},
			"diagram_as_scoring_point": false,
			"checklist_items": []model.ChecklistItem{
				{ID: "s1", Label: "第 1~4 轮部分积加法与右移", Desc: "每轮判断乘数末位(+X/+0)、加法与右移 1 位", Points: 20, Mode: "code_verify"},
				{ID: "s2", Label: "乘积低位同步右移", Desc: "4 轮右移低位拼接 1111", Points: 4, Mode: "code_verify"},
				{ID: "s3", Label: "符号位异或与最终结论", Desc: "X0 ⊕ Y0 = 0（正数）及 X·Y = +0.10001111", Points: 6, Mode: "code_verify"},
			},
			"note": "已自动解析 PPT 标准图中的输入参数并绑定原码一位乘确定性验算器。",
		}
	case model.TierL1DiagramCalc:
		return map[string]any{
			"suggested_title": "Cache 直接映射三格地址结构与总容量（原 18 题）",
			"verifier_plugin": verifiers.CacheDirectMapPluginID,
			"verifier_params": map[string]any{
				"main_mem_addr_bits": 32,
				"word_size_bits":     32,
				"words_per_block":    4,
				"cache_data_words":   4096,
				"write_back":         true,
			},
			"diagram_as_scoring_point": true,
			"checklist_items": []model.ChecklistItem{
				{ID: "d1", Label: "三格地址结构框", Desc: "画出 Tag(18) | Index(10) | Offset(4)", Points: 5, Mode: "code_verify"},
				{ID: "d2", Label: "位宽推导过程", Desc: "块内 4 位、Cache 行号 10 位、主存标记 18 位", Points: 8, Mode: "code_verify"},
				{ID: "d3", Label: "标记阵列位宽", Desc: "回写法含有效位(1)+脏位(1) -> 20 位/行", Points: 6, Mode: "code_verify"},
				{ID: "d4", Label: "总容量核算", Desc: "128K位 + 20K位 = 148K位（18.5KB 等价）", Points: 6, Mode: "code_verify"},
			},
			"note": "已自动解析三格地址结构框参数并启用漏加回写脏位连带容错。",
		}
	default:
		return map[string]any{
			"suggested_title":          "CISC 与 RISC 对比简答题",
			"verifier_plugin":          nil,
			"verifier_params":          map[string]any{},
			"diagram_as_scoring_point": false,
			"checklist_items": []model.ChecklistItem{
				{ID: "t1", Label: "指令复杂度与字长", Desc: "CISC 复杂变长 vs RISC 精简定长", Points: 5, Mode: "l1_semantic"},
				{ID: "t2", Label: "控制器实现方式", Desc: "CISC 微程序为主 vs RISC 硬布线为主", Points: 5, Mode: "l1_semantic"},
				{ID: "t3", Label: "访存方式", Desc: "CISC 多指令访存 vs RISC 仅 Load/Store", Points: 5, Mode: "l1_semantic"},
				{ID: "t4", Label: "通用寄存器数量", Desc: "CISC 寄存器少 vs RISC 通用寄存器多", Points: 5, Mode: "l1_semantic"},
			},
			"note": "已生成 4 维度对比矩阵与相关性前置门禁草案。",
		}
	}
}

type gradeOutcome struct {
	Score                  float64
	NeedsAttention         bool
	AttentionReason        string
	Feedback               string
	Diff                   map[string]any
	ChecklistState         []model.ChecklistItem
	CroppedDiagramPath     *string
	ActualStrategyID       string
	ActualMode             AnalysisMode
	VerifierFallbackReason string
	PipelineStage          string
	VerifierPlugin         string
	OCRTruncated           bool
}

func gradeL1Text(ctx context.Context, q *model.AssignmentQuestion, text string, llmClient *LLMClient) gradeOutcome {
	return gradeL1TextWithClassification(ctx, q, text, llmClient, ClassifyCOQuestion(q))
}

func gradeL1TextWithClassification(ctx context.Context, q *model.AssignmentQuestion, text string, llmClient *LLMClient, cls ClassificationResult) gradeOutcome {
	if cls.Source == "" {
		cls = ClassifyCOQuestion(q)
	}
	lower := strings.ToLower(text)
	// 题目采分清单驱动的判分维度：新增题目按自身清单/标准答案严谨判分。
	dimensions := l1DimensionsFor(q)

	// 跑题预检：转写未触及本题任一采分点关键词 → 疑似跑题（LLM 相关性复核兜底）。
	anyHit := false
	for _, d := range dimensions {
		for _, kw := range d.Keywords {
			if strings.Contains(lower, kw) {
				anyHit = true
				break
			}
		}
		if anyHit {
			break
		}
	}
	if !anyHit {
		base := gradeOutcome{
			Score:           0.0,
			NeedsAttention:  true,
			AttentionReason: "L1 疑似跑题（作答未触及本题采分点关键词）",
			Feedback:        "相关性前置校验未通过：回答内容未触及本题任一采分点关键词，暂评 0 分，请教师人工核验。",
			Diff: map[string]any{
				"relevance_passed":   false,
				"matched_dimensions": []string{},
			},
		}
		return applyLLMRefinementWithCOType(ctx, q, text, base, llmClient, cls.QuestionType)
	}

	matched := make([]string, 0, len(dimensions))
	missed := make([]string, 0, len(dimensions))
	score := 0.0
	// 清单未配分值的维度按满分均分兜底。
	dimPoints := 0.0
	if q.MaxScore > 0 {
		dimPoints = q.MaxScore / float64(len(dimensions))
	}

	for _, d := range dimensions {
		hit := false
		for _, kw := range d.Keywords {
			if strings.Contains(lower, kw) {
				hit = true
				break
			}
		}
		if hit {
			matched = append(matched, d.Name)
			if d.Points > 0 {
				score += d.Points
			} else {
				score += dimPoints
			}
		} else {
			missed = append(missed, d.Name)
		}
	}
	score = math.Min(q.MaxScore, math.Round(score*10)/10)

	fb := fmt.Sprintf("相关性通过 · 命中 %d/%d 采分点，基准得分 %g/%g", len(matched), len(dimensions), score, q.MaxScore)
	if len(missed) > 0 {
		fb += fmt.Sprintf("，未见「%s」采分点。", strings.Join(missed, "、"))
	}

	needsAttn := len(missed) > 0
	attnReason := ""
	if needsAttn {
		attnReason = "L1 采分点不完整待确认"
	}

	base := gradeOutcome{
		Score:           score,
		NeedsAttention:  needsAttn,
		AttentionReason: attnReason,
		Feedback:        fb,
		Diff: map[string]any{
			"relevance_passed":   true,
			"matched_dimensions": matched,
			"missed_dimensions":  missed,
		},
	}
	return applyLLMRefinementWithCOType(ctx, q, text, base, llmClient, cls.QuestionType)
}

func applyLLMRefinement(ctx context.Context, q *model.AssignmentQuestion, qText string, base gradeOutcome, llmClient *LLMClient) gradeOutcome {
	return applyLLMRefinementWithCOType(ctx, q, qText, base, llmClient, ClassifyCOQuestion(q).QuestionType)
}

func applyLLMRefinementWithCOType(ctx context.Context, q *model.AssignmentQuestion, qText string, base gradeOutcome, llmClient *LLMClient, coType COQuestionType) gradeOutcome {
	if llmClient == nil {
		return base
	}
	if !ValidCOQuestionType(coType) {
		coType = ClassifyCOQuestion(q).QuestionType
	}
	res := llmClient.RefineL1TextWithCOType(
		ctx, coType, q.Title, q.CustomPrompt, q.StandardAnswer, qText, base.Score, q.MaxScore, base.Feedback, q.ChecklistItems,
	)
	if res.OCRTruncated {
		if base.Diff == nil {
			base.Diff = map[string]any{}
		}
		base.Diff["ocr_truncated"] = true
		base.OCRTruncated = true
	}
	if res.Degraded {
		base.Feedback = base.Feedback + "；LLM 语义精修不可用，保留基准"
		base.NeedsAttention = true
		base.AttentionReason = "语义大模型精修失败，待人工核验"
		if res.OCRTruncated {
			base.AttentionReason += "；学生作答过长已截断"
		}
		return base
	}
	if !res.Relevant {
		base.Score = 0.0
		base.NeedsAttention = true
		base.AttentionReason = "LLM 语义判定：疑似答非所问（作答/图片与本题不匹配）"
		base.Feedback = res.Feedback
		if base.Diff == nil {
			base.Diff = map[string]any{}
		}
		base.Diff["llm_relevant"] = false
		base.Diff["relevance_passed"] = false
		base.Diff["matched_dimensions"] = []string{}
		if len(res.Missed) > 0 {
			_, alignedMissed := alignDimensionNames(q, nil, res.Missed)
			base.Diff["missed_dimensions"] = alignedMissed
		} else {
			dims := l1DimensionsFor(q)
			missedAll := make([]string, 0, len(dims))
			for _, d := range dims {
				missedAll = append(missedAll, d.Name)
			}
			base.Diff["missed_dimensions"] = missedAll
		}
		// 相关性门控提前返回时必须保留错因标签与 OCR 截断告警，防止关键诊断信息丢失。
		if normTags := normalizeErrorTags(res.ErrorTags); len(normTags) > 0 {
			base.Diff["error_tags"] = normTags
		}
		if res.OCRTruncated {
			base.Diff["ocr_truncated"] = true
			base.OCRTruncated = true
			truncMsg := "学生作答过长发生 OCR 截断，请人工核对原文"
			if !strings.Contains(base.AttentionReason, truncMsg) {
				base.AttentionReason = base.AttentionReason + "；" + truncMsg
			}
		}
		return base
	}
	baseScore := base.Score
	score := res.Score
	if math.IsNaN(score) || math.IsInf(score, 0) || score < 0 {
		score = 0
	}
	if q != nil && q.MaxScore > 0 && score > q.MaxScore {
		score = q.MaxScore
	}
	base.Score = round1Service(score)
	base.Feedback = res.Feedback
	if base.Diff == nil {
		base.Diff = map[string]any{}
	}
	base.Diff["relevance_passed"] = true
	base.Diff["llm_relevant"] = true

	var alignedMatched, alignedMissed []string
	// LLM 给出语义命中/漏掉维度时覆盖基准关键词判定，并与题目清单对齐，得分点明细随之同步。
	if len(res.Matched) > 0 || len(res.Missed) > 0 {
		alignedMatched, alignedMissed = alignDimensionNames(q, res.Matched, res.Missed)
		if q != nil && len(q.ChecklistItems) > 0 {
			seen := make(map[string]bool, len(alignedMatched)+len(alignedMissed))
			for _, m := range alignedMatched {
				seen[m] = true
			}
			for _, m := range alignedMissed {
				seen[m] = true
			}
			for _, d := range l1DimensionsFor(q) {
				if !seen[d.Name] {
					alignedMissed = append(alignedMissed, d.Name)
				}
			}
		}
		base.Diff["matched_dimensions"] = alignedMatched
		base.Diff["missed_dimensions"] = alignedMissed
	} else {
		alignedMatched = asStringSlice(base.Diff["matched_dimensions"])
		alignedMissed = asStringSlice(base.Diff["missed_dimensions"])
	}

	fullScore := q != nil && q.MaxScore > 0 && base.Score >= round1Service(q.MaxScore)
	if res.Uncertain {
		base.NeedsAttention = true
		base.AttentionReason = "LLM 语义复核不确定，待教师人工核验"
		base.Diff["llm_uncertain"] = true
	} else if fullScore && len(alignedMissed) == 0 {
		base.NeedsAttention = false
		base.AttentionReason = ""
	} else if len(alignedMissed) > 0 || (q != nil && q.MaxScore > 0 && base.Score < round1Service(q.MaxScore)) {
		base.NeedsAttention = true
		if base.AttentionReason == "" || strings.Contains(base.AttentionReason, "疑似跑题") {
			if base.Score <= 0 {
				base.AttentionReason = "LLM 语义复核：作答未命中采分点"
			} else {
				base.AttentionReason = "LLM 语义复核：部分采分点待确认"
			}
		}
	} else if strings.Contains(base.AttentionReason, "疑似跑题") {
		base.NeedsAttention = false
		base.AttentionReason = ""
	}

	if normTags := normalizeErrorTags(res.ErrorTags); len(normTags) > 0 {
		base.Diff["error_tags"] = normTags
	}
	if len(res.DimensionScores) > 0 {
		base.Diff["dimension_scores"] = res.DimensionScores
	}
	if res.OCRTruncated {
		base.Diff["ocr_truncated"] = true
		base.NeedsAttention = true
		truncMsg := "学生作答过长发生 OCR 截断，请人工核对原文"
		if strings.TrimSpace(base.AttentionReason) == "" {
			base.AttentionReason = truncMsg
		} else if !strings.Contains(base.AttentionReason, truncMsg) {
			base.AttentionReason = base.AttentionReason + "；" + truncMsg
		}
	}

	base.Diff["llm"] = map[string]any{
		"model":          llmClient.Config.ModelName,
		"temperature":    llmClient.Config.Temperature,
		"baseline_score": baseScore,
	}
	return base
}

func shouldUseCacheVerifier(q *model.AssignmentQuestion) bool {
	if q == nil {
		return false
	}
	// 入口排他守卫：题干或参数明确指向组相联/全相联时，禁止路由到直接映射验算器。
	if isExplicitSetAssociative(q) {
		return false
	}
	if q.VerifierPlugin != nil && strings.TrimSpace(*q.VerifierPlugin) != "" {
		return strings.ToLower(strings.TrimSpace(*q.VerifierPlugin)) == verifiers.CacheDirectMapPluginID
	}
	// 组相联/全相联 Cache 题目禁止误路由到直接映射验算器。
	if ClassifyCOQuestion(q).QuestionType == COTypeCacheSetAssoc {
		return false
	}
	if len(q.ChecklistItems) == 0 && len(q.VerifierParams) > 0 {
		for _, k := range []string{"main_mem_addr_bits", "word_size_bits", "words_per_block", "cache_data_words", "write_back"} {
			if _, ok := q.VerifierParams[k]; ok {
				return true
			}
		}
	}
	return false
}

// gradeL1DiagramCalc 兼容旧入口，委托给带完整上下文与 3 阶段优雅降级机制的 gradeL1DiagramCalcWithContext。
func gradeL1DiagramCalc(ctx context.Context, q *model.AssignmentQuestion, text string, llmClient *LLMClient) gradeOutcome {
	return gradeL1DiagramCalcWithContext(AnalysisContext{
		Ctx:            ctx,
		LLMClient:      llmClient,
		Question:       q,
		Text:           text,
		Classification: ClassifyCOQuestion(q),
	})
}

// gradeL1DiagramCalcWithContext 执行 Cache 直接映射 3 阶段混合批改（Stage-1 正则 → Stage-2 LLM 补抽 → Stage-3 优雅降级 L1）。
func gradeL1DiagramCalcWithContext(ac AnalysisContext) gradeOutcome {
	q := ac.Question
	text := ac.Text
	llmClient := ac.LLMClient

	payload := make(map[string]any, len(q.VerifierParams)+6)
	for k, v := range q.VerifierParams {
		payload[k] = v
	}

	var tagBits, idxBits, offBits, entryBits *int
	totalCap := ""

	// Stage 1：正则抽取（先剥离 Cache 块号段，避免「Cache字块标记」被 reCacheTag 的「块标记」分支误匹配）
	tagSearchText := reCacheIdx.ReplaceAllString(text, " ")
	if m := reCacheTag.FindStringSubmatch(tagSearchText); len(m) == 2 {
		if bits, err := strconv.Atoi(m[1]); err == nil {
			tagBits = &bits
		}
	}
	if m := reCacheIdx.FindStringSubmatch(text); len(m) == 2 {
		if bits, err := strconv.Atoi(m[1]); err == nil {
			idxBits = &bits
		}
	}
	if m := reCacheOff.FindStringSubmatch(text); len(m) == 2 {
		if bits, err := strconv.Atoi(m[1]); err == nil {
			offBits = &bits
		}
	}
	if v, ok := extractCacheEntryBits(text); ok {
		entryBits = &v
	}
	if capStr, ok := extractCacheTotalCap(text); ok {
		totalCap = capStr
	}

	stage := PipelineStageRegex
	llmAttempted := false
	llmSucceeded := false
	ocrTruncated := false

	// Stage 2：正则抽取不完整且 LLM 可用时，触发 LLM 结构化补抽
	if llmClient != nil && (tagBits == nil || idxBits == nil || offBits == nil || entryBits == nil || totalCap == "") {
		llmAttempted = true
		if ext, ok := llmClient.ExtractCacheDirectMap(ac.Ctx, q, text); ext != nil {
			if ext.OCRTruncated {
				ocrTruncated = true
			}
			if ok {
				added := false
				if tagBits == nil && ext.TagBits != nil {
					tagBits = ext.TagBits
					added = true
				}
				if idxBits == nil && ext.IndexBits != nil {
					idxBits = ext.IndexBits
					added = true
				}
				if offBits == nil && ext.OffsetBits != nil {
					offBits = ext.OffsetBits
					added = true
				}
				if entryBits == nil && ext.TagEntryBits != nil {
					entryBits = ext.TagEntryBits
					added = true
				}
				if totalCap == "" && ext.TotalCapacity != "" {
					totalCap = ext.TotalCapacity
					added = true
				}
				if added {
					llmSucceeded = true
					stage = PipelineStageLLMExtract
				}
			}
		}
	}

	hasAny := tagBits != nil || idxBits != nil || offBits != nil || entryBits != nil || totalCap != ""
	stillIncomplete := tagBits == nil || idxBits == nil || offBits == nil || entryBits == nil || totalCap == ""

	// Stage 3 优雅降级：全空或半提取且 LLM 补抽失败时，降级至 L1 语义批改而非强行判 0/低分
	if !hasAny {
		return fallbackToSpecializedL1(
			ac,
			"学生作答中未抽取到 Cache 直接映射位宽或容量字段，已降级 L1 语义批改",
			verifiers.CacheDirectMapPluginID,
			ocrTruncated,
		)
	}
	if llmAttempted && !llmSucceeded && stillIncomplete {
		return fallbackToSpecializedL1(
			ac,
			"Cache 直接映射正则仅部分提取且 LLM 补抽失败，已优雅降级至 L1 语义批改",
			verifiers.CacheDirectMapPluginID,
			ocrTruncated,
		)
	}

	boxes := make([]map[string]any, 0, 3)
	if tagBits != nil {
		boxes = append(boxes, map[string]any{"label": "主存字块标记", "bits": *tagBits})
	}
	if idxBits != nil {
		boxes = append(boxes, map[string]any{"label": "Cache字块标记", "bits": *idxBits})
	}
	if offBits != nil {
		boxes = append(boxes, map[string]any{"label": "字块内地址", "bits": *offBits})
	}

	payload["diagram_as_scoring_point"] = q.DiagramAsScoringPoint
	payload["max_score"] = q.MaxScore
	payload["student_boxes"] = boxes
	if entryBits != nil {
		payload["student_tag_entry_bits"] = *entryBits
	}
	if totalCap != "" {
		payload["student_total_capacity"] = totalCap
	}

	report, err := verifiers.Verify(verifiers.CacheDirectMapPluginID, payload)
	if err != nil {
		return fallbackToSpecializedL1(ac, err.Error(), verifiers.CacheDirectMapPluginID, ocrTruncated)
	}

	return buildHybridVerifierOutcome(
		cacheDirectMapAnalyzer{}.ID(),
		verifiers.CacheDirectMapPluginID,
		stage,
		ocrTruncated,
		report,
		"Cache 位宽或回写脏位待复核",
	)
}

var (
	reL2Step     = regexp.MustCompile(`第\s*(\d+)\s*轮[^+\n]*(\+X|\+0)[^\d\n]*([01]+)?[^01\n]*右移[^\d\n]*([01]+)\s*\|\s*([01]+)`)
	reL2Sign     = regexp.MustCompile(`(?m)符号位[^\n]*[=：:]\s*([01])\s*(?:$|[；;（(\n])`)
	reL2Prod     = regexp.MustCompile(`X\s*[·*]\s*Y\s*=\s*([+-]?0\.[01]+)`)
	reBoothProd  = regexp.MustCompile(`(?i)(?:\[\s*X\s*[·*×]\s*Y\s*\]\s*补|X\s*[·*×]\s*Y|最终乘积|乘积)\s*[=：:]\s*([+-]?[01]{1,2}\.[01]+)`)
	reBoothLine  = regexp.MustCompile(`(?i)^\s*(?:第\s*(\d+|[一二三四五六七八九十]+)\s*[步轮]|(?:step|步)\s*(\d+)|[（(]\s*(\d+)\s*[）)]|(\d+)\s*[.、:：)）])`)
	reBinPair    = regexp.MustCompile(`((?:[01]+\.[01]+|[01]{2,}))\s*\|\s*((?:[01]+\.[01]+|[01]{2,}))`)
	reBinSingle  = regexp.MustCompile(`((?:[01]{1,2}\.[01]{2,}|[01]{2,}\.[01]+|[01]{3,}))`)
	reDivQBit    = regexp.MustCompile(`(?i)(?:(?:商位|商)\s*[=：:]?|q\d*\s*[=：:]|q\s+)\s*([01])\b`)
	reDivRem     = regexp.MustCompile(`(?i)(?:(?:余数|余)\s*[=：:]?|r\d*\s*[=：:]|r\s+)\s*([01]+\.[01]+|[01]{2,})`)
	reDivFinalQ  = regexp.MustCompile(`(?i)(?:X\s*/\s*Y|最终商|商|Q)\s*[=：:]\s*([+-]?0\.[01]+)`)
	reDivPipe    = regexp.MustCompile(`([01])\s*\|\s*([01]{2,})`)
	reDivTailBit = regexp.MustCompile(`\b([01])\s*$`)
)

func parseL2StepNumber(line string, m []int) int {
	for _, idx := range []int{2, 4, 6, 8} {
		if idx+1 < len(m) && m[idx] != -1 {
			raw := strings.TrimSpace(line[m[idx]:m[idx+1]])
			if n, err := strconv.Atoi(raw); err == nil {
				return n
			}
			if n := chineseNumToInt(raw); n > 0 {
				return n
			}
		}
	}
	return -1
}

func chineseNumToInt(s string) int {
	digits := map[rune]int{'一': 1, '二': 2, '三': 3, '四': 4, '五': 5, '六': 6, '七': 7, '八': 8, '九': 9}
	rs := []rune(strings.TrimSpace(s))
	if len(rs) == 0 {
		return -1
	}
	if len(rs) == 1 {
		if rs[0] == '十' {
			return 10
		}
		if v, ok := digits[rs[0]]; ok {
			return v
		}
		return -1
	}
	if len(rs) == 2 && rs[0] == '十' {
		if v, ok := digits[rs[1]]; ok {
			return 10 + v
		}
	}
	if len(rs) == 2 && rs[1] == '十' {
		if v, ok := digits[rs[0]]; ok {
			return v * 10
		}
	}
	if len(rs) == 3 && rs[1] == '十' {
		a, ok1 := digits[rs[0]]
		b, ok2 := digits[rs[2]]
		if ok1 && ok2 {
			return a*10 + b
		}
	}
	return -1
}

func parseBoothSteps(text string) []map[string]any {
	steps := make([]map[string]any, 0)
	for _, rawLine := range strings.Split(text, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		m := reBoothLine.FindStringSubmatchIndex(line)
		if m == nil {
			continue
		}
		// 仅当分隔符为小数点 '.' 时排除小数开头（如 1.5），放行 1:0101 | 1010 与 1)0101 | 1010。
		end := m[1]
		if m[8] != -1 && end > 0 && line[end-1] == '.' && end < len(line) && line[end] >= '0' && line[end] <= '9' {
			continue
		}
		stepNum := parseL2StepNumber(line, m)
		if stepNum <= 0 {
			continue
		}
		rest := line[end:]
		if pairs := reBinPair.FindAllStringSubmatch(rest, -1); len(pairs) > 0 {
			last := pairs[len(pairs)-1]
			steps = append(steps, map[string]any{
				"step":         stepNum,
				"after_step_p": last[1],
				"after_step_q": last[2],
			})
		} else if singles := reBinSingle.FindAllStringSubmatch(rest, -1); len(singles) > 0 {
			last := singles[len(singles)-1]
			steps = append(steps, map[string]any{
				"step":         stepNum,
				"after_step_p": last[1],
			})
		}
	}
	return steps
}

func parseRestoringDiv(text string) ([]map[string]any, string) {
	steps := make([]map[string]any, 0)
	for _, rawLine := range strings.Split(text, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		m := reBoothLine.FindStringSubmatchIndex(line)
		if m == nil {
			continue
		}
		end := m[1]
		if m[8] != -1 && end > 0 && line[end-1] == '.' && end < len(line) && line[end] >= '0' && line[end] <= '9' {
			continue
		}
		stepNum := parseL2StepNumber(line, m)
		if stepNum < 0 {
			continue
		}
		rest := line[end:]
		qBit := ""
		rem := ""
		if qm := reDivQBit.FindStringSubmatch(rest); len(qm) == 2 {
			qBit = qm[1]
		} else if pm := reDivPipe.FindStringSubmatch(rest); len(pm) == 3 {
			qBit = pm[1]
			rem = pm[2]
		} else if tm := reDivTailBit.FindStringSubmatch(rest); len(tm) == 2 {
			qBit = tm[1]
		}
		if qBit == "" {
			continue
		}
		if rem == "" {
			if rm := reDivRem.FindStringSubmatch(rest); len(rm) == 2 {
				rem = rm[1]
			}
		}
		item := map[string]any{
			"step":         stepNum,
			"quotient_bit": qBit,
		}
		if rem != "" {
			item["remainder"] = rem
		}
		steps = append(steps, item)
	}
	finalQ := ""
	if fq := reDivFinalQ.FindStringSubmatch(text); len(fq) == 2 {
		finalQ = fq[1]
	}
	return steps, finalQ
}

func gradeL2LLMFallback(ctx context.Context, q *model.AssignmentQuestion, text string, llmClient *LLMClient) (gradeOutcome, bool) {
	return gradeL2LLMFallbackWithCOType(ctx, q, text, llmClient, ClassifyCOQuestion(q).QuestionType)
}

func gradeL2LLMFallbackWithCOType(ctx context.Context, q *model.AssignmentQuestion, text string, llmClient *LLMClient, coType COQuestionType) (gradeOutcome, bool) {
	if llmClient == nil {
		return gradeOutcome{}, false
	}
	if !ValidCOQuestionType(coType) {
		coType = ClassifyCOQuestion(q).QuestionType
	}
	res := llmClient.RefineL1TextWithCOType(
		ctx, coType, q.Title, q.CustomPrompt, q.StandardAnswer, text, 0.0, q.MaxScore,
		"OCR 转写未匹配竖式步骤格式，确定性验算器无步可核，转 LLM 语义判分",
		q.ChecklistItems,
	)
	if res.Degraded {
		return gradeOutcome{}, false
	}
	s := math.Min(q.MaxScore, math.Max(0, round1Service(res.Score)))
	if !res.Relevant {
		s = 0.0
	}
	fallbackDiff := map[string]any{
		"llm_fallback":   true,
		"llm_relevant":   res.Relevant,
		"model":          llmClient.Config.ModelName,
		"baseline_score": 0.0,
	}
	if !res.Relevant {
		fallbackDiff["matched_dimensions"] = []string{}
		_, alignedMissed := alignDimensionNames(q, nil, res.Missed)
		fallbackDiff["missed_dimensions"] = alignedMissed
	} else if len(res.Matched) > 0 || len(res.Missed) > 0 {
		alignedMatched, alignedMissed := alignDimensionNames(q, res.Matched, res.Missed)
		fallbackDiff["matched_dimensions"] = alignedMatched
		fallbackDiff["missed_dimensions"] = alignedMissed
	}
	needsAttn := s < q.MaxScore || !res.Relevant || res.Uncertain
	attnReason := ""
	switch {
	case !res.Relevant:
		attnReason = "LLM 语义判定：疑似答非所问（作答与本题不匹配）"
	case res.Uncertain:
		attnReason = "LLM 语义复核不确定，待教师人工核验"
	case s < q.MaxScore:
		attnReason = "L2 语义兜底部分得分，待人工核对"
	}
	if res.Uncertain {
		fallbackDiff["llm_uncertain"] = true
	}
	if normTags := normalizeErrorTags(res.ErrorTags); len(normTags) > 0 {
		fallbackDiff["error_tags"] = normTags
	}
	if len(res.DimensionScores) > 0 {
		fallbackDiff["dimension_scores"] = res.DimensionScores
	}
	if res.OCRTruncated {
		fallbackDiff["ocr_truncated"] = true
		needsAttn = true
		truncMsg := "学生作答过长发生 OCR 截断，请人工核对原文"
		if attnReason == "" {
			attnReason = truncMsg
		} else if !strings.Contains(attnReason, truncMsg) {
			attnReason = attnReason + "；" + truncMsg
		}
	}
	return gradeOutcome{
		Score:            s,
		NeedsAttention:   needsAttn,
		AttentionReason:  attnReason,
		Feedback:         res.Feedback,
		Diff:             fallbackDiff,
		ActualStrategyID: "specialized_l1_llm",
		ActualMode:       AnalysisModeSpecializedLLM,
		PipelineStage:    PipelineStageLLMFallback,
		OCRTruncated:     res.OCRTruncated,
	}, true
}

// hasRequiredL2XY 判断 L2 二进制竖式验算器是否具备非空的 x 与 y 参数。
func hasRequiredL2XY(payload map[string]any) bool {
	if payload == nil {
		return false
	}
	x, okX := payload["x"].(string)
	y, okY := payload["y"].(string)
	return okX && okY && strings.TrimSpace(x) != "" && strings.TrimSpace(y) != ""
}

// fallbackL2MissingParams 在 L2 竖式题缺失必需的 x/y 验算参数时，禁止回退硬编码演示值，
// 改为降级到 LLM 语义复核并在 Diff 中明确标注 missing_verifier_params 且强制转人工。
func fallbackL2MissingParams(ctx context.Context, q *model.AssignmentQuestion, text string, llmClient *LLMClient, coType COQuestionType) gradeOutcome {
	const reason = "L2 验算器缺少必要参数（x/y），已降级语义复核并转人工"
	if out, ok := gradeL2LLMFallbackWithCOType(ctx, q, text, llmClient, coType); ok {
		if out.Diff == nil {
			out.Diff = map[string]any{}
		}
		out.Diff["missing_verifier_params"] = true
		out.Diff["verifier_fallback_reason"] = reason
		out.NeedsAttention = true
		if strings.TrimSpace(out.AttentionReason) == "" {
			out.AttentionReason = reason
		} else if !strings.Contains(out.AttentionReason, reason) {
			out.AttentionReason = out.AttentionReason + "；" + reason
		}
		out.VerifierFallbackReason = reason
		return out
	}
	return gradeOutcome{
		Score:                  0.0,
		NeedsAttention:         true,
		AttentionReason:        reason,
		Feedback:               "本题未配置确定性验算必需的 x/y 操作数参数且语义大模型不可用，已转入人工复核队列。",
		Diff:                   map[string]any{"missing_verifier_params": true, "verifier_fallback_reason": reason},
		ActualStrategyID:       "specialized_l1_llm",
		ActualMode:             AnalysisModeSpecializedLLM,
		VerifierFallbackReason: reason,
	}
}

func gradeL2BinaryVertical(ctx context.Context, q *model.AssignmentQuestion, text string, llmClient *LLMClient) gradeOutcome {
	return gradeL2BinaryVerticalWithCOType(ctx, q, text, llmClient, ClassifyCOQuestion(q).QuestionType)
}

func gradeL2BinaryVerticalWithCOType(ctx context.Context, q *model.AssignmentQuestion, text string, llmClient *LLMClient, coType COQuestionType) gradeOutcome {
	hasExplicitPlugin := q.VerifierPlugin != nil && strings.TrimSpace(*q.VerifierPlugin) != ""
	pluginID := verifiers.SignMagMulPluginID
	if hasExplicitPlugin {
		pluginID = strings.ToLower(strings.TrimSpace(*q.VerifierPlugin))
	}

	payload := make(map[string]any, len(q.VerifierParams)+8)
	for k, v := range q.VerifierParams {
		payload[k] = v
	}
	payload["max_score"] = q.MaxScore
	extractOCRUncertain := false
	ocrTruncated := false
	stage := PipelineStageRegex

	switch pluginID {
	case verifiers.SignMagMulPluginID:
		matches := reL2Step.FindAllStringSubmatch(text, -1)
		steps := make([]map[string]any, 0, len(matches))
		for _, m := range matches {
			stepNum, _ := strconv.Atoi(m[1])
			stepObj := map[string]any{
				"step":                    stepNum,
				"operation":               m[2],
				"shifted_partial_product": m[4],
				"shifted_multiplier_low":  m[5],
			}
			if m[3] != "" {
				stepObj["sum_after_add"] = m[3]
			}
			steps = append(steps, stepObj)
		}
		finalSign := ""
		if sm := reL2Sign.FindStringSubmatch(text); len(sm) == 2 {
			finalSign = sm[1]
		}
		finalProd := ""
		if pm := reL2Prod.FindStringSubmatch(text); len(pm) == 2 {
			finalProd = pm[1]
		}
		// 多行手写竖式正则未命中时，先用 LLM 结构化抽取步骤表；即使 len(ext.Steps)==0 也保留符号位与最终乘积，避免丢失结论分
		if len(steps) == 0 && llmClient != nil {
			if ext, ok := llmClient.ExtractL2VerticalSteps(ctx, pluginID, q, text); ext != nil {
				if ext.OCRTruncated {
					ocrTruncated = true
				}
				if ok {
					added := false
					if len(ext.Steps) > 0 {
						steps = ext.Steps
						added = true
					}
					if ext.OCRUncertain {
						extractOCRUncertain = true
					}
					if finalSign == "" && ext.FinalSignBit != "" {
						finalSign = ext.FinalSignBit
						added = true
					}
					if finalProd == "" && ext.FinalProduct != "" {
						finalProd = ext.FinalProduct
						added = true
					}
					if added {
						stage = PipelineStageLLMExtract
					}
				}
			}
		}
		if len(steps) == 0 && finalProd == "" && finalSign == "" {
			if out, ok := gradeL2LLMFallbackWithCOType(ctx, q, text, llmClient, coType); ok {
				out.VerifierPlugin = pluginID
				out.VerifierFallbackReason = "未抽取到原码一位乘步骤与最终乘积，已降级 L1 语义批改"
				if out.Diff != nil {
					out.Diff["verifier_fallback_reason"] = out.VerifierFallbackReason
					out.Diff["fallback_reason"] = out.VerifierFallbackReason
				}
				if ocrTruncated {
					out.OCRTruncated = true
					if out.Diff != nil {
						out.Diff["ocr_truncated"] = true
					}
				}
				return out
			}
			if !hasExplicitPlugin {
				return gradeL1TextWithClassification(ctx, q, text, nil, ClassificationResult{QuestionType: coType, Source: "passthrough"})
			}
		}
		if !hasRequiredL2XY(payload) {
			return fallbackL2MissingParams(ctx, q, text, llmClient, coType)
		}

		if _, ok := payload["guard_bits"]; !ok {
			payload["guard_bits"] = 2
		}
		payload["allow_carry_over_tolerance"] = true
		payload["assume_missing_is_ocr_uncertain"] = true
		payload["steps"] = steps
		if finalSign != "" {
			payload["final_sign_bit"] = finalSign
		}
		if finalProd != "" {
			payload["final_product"] = finalProd
		}
	case verifiers.BoothMulPluginID:
		steps := parseBoothSteps(text)
		finalProd := ""
		if pm := reBoothProd.FindStringSubmatch(text); len(pm) == 2 {
			finalProd = strings.TrimSpace(pm[1])
		} else if pm := reL2Prod.FindStringSubmatch(text); len(pm) == 2 {
			finalProd = strings.TrimSpace(pm[1])
		}
		if len(steps) == 0 && llmClient != nil {
			if ext, ok := llmClient.ExtractL2VerticalSteps(ctx, pluginID, q, text); ext != nil {
				if ext.OCRTruncated {
					ocrTruncated = true
				}
				if ok {
					added := false
					if len(ext.Steps) > 0 {
						steps = ext.Steps
						added = true
					}
					if ext.OCRUncertain {
						extractOCRUncertain = true
					}
					if finalProd == "" && ext.FinalProduct != "" {
						finalProd = ext.FinalProduct
						added = true
					}
					if added {
						stage = PipelineStageLLMExtract
					}
				}
			}
		}
		if len(steps) == 0 {
			if out, ok := gradeL2LLMFallbackWithCOType(ctx, q, text, llmClient, coType); ok {
				out.VerifierPlugin = pluginID
				out.VerifierFallbackReason = "未抽取到补码 Booth 乘法步骤，已降级 L1 语义批改"
				if out.Diff != nil {
					out.Diff["verifier_fallback_reason"] = out.VerifierFallbackReason
					out.Diff["fallback_reason"] = out.VerifierFallbackReason
				}
				if ocrTruncated {
					out.OCRTruncated = true
					if out.Diff != nil {
						out.Diff["ocr_truncated"] = true
					}
				}
				return out
			}
			if !hasExplicitPlugin {
				return gradeL1TextWithClassification(ctx, q, text, nil, ClassificationResult{QuestionType: coType, Source: "passthrough"})
			}
		}
		if !hasRequiredL2XY(payload) {
			return fallbackL2MissingParams(ctx, q, text, llmClient, coType)
		}
		payload["allow_carry_over_tolerance"] = true
		payload["steps"] = steps
		if finalProd != "" {
			payload["final_product"] = finalProd
		}
	case verifiers.RestoringDivPluginID:
		steps, finalQ := parseRestoringDiv(text)
		if len(steps) == 0 && llmClient != nil {
			if ext, ok := llmClient.ExtractL2VerticalSteps(ctx, pluginID, q, text); ext != nil {
				if ext.OCRTruncated {
					ocrTruncated = true
				}
				if ok {
					added := false
					if len(ext.Steps) > 0 {
						steps = ext.Steps
						added = true
					}
					if ext.OCRUncertain {
						extractOCRUncertain = true
					}
					if finalQ == "" && ext.FinalQuotient != "" {
						finalQ = ext.FinalQuotient
						added = true
					}
					if added {
						stage = PipelineStageLLMExtract
					}
				}
			}
		}
		if len(steps) == 0 && finalQ == "" {
			if out, ok := gradeL2LLMFallbackWithCOType(ctx, q, text, llmClient, coType); ok {
				out.VerifierPlugin = pluginID
				out.VerifierFallbackReason = "未抽取到定点除法步骤与最终商，已降级 L1 语义批改"
				if out.Diff != nil {
					out.Diff["verifier_fallback_reason"] = out.VerifierFallbackReason
					out.Diff["fallback_reason"] = out.VerifierFallbackReason
				}
				if ocrTruncated {
					out.OCRTruncated = true
					if out.Diff != nil {
						out.Diff["ocr_truncated"] = true
					}
				}
				return out
			}
			if !hasExplicitPlugin {
				return gradeL1TextWithClassification(ctx, q, text, nil, ClassificationResult{QuestionType: coType, Source: "passthrough"})
			}
		}
		if !hasRequiredL2XY(payload) {
			return fallbackL2MissingParams(ctx, q, text, llmClient, coType)
		}
		if _, ok := payload["mode"]; !ok {
			payload["mode"] = "non_restoring"
		}
		payload["steps"] = steps
		if finalQ != "" {
			payload["final_quotient"] = finalQ
		}
	default:
		if out, ok := gradeL2LLMFallbackWithCOType(ctx, q, text, llmClient, coType); ok {
			return out
		}
		if !hasExplicitPlugin {
			return gradeL1TextWithClassification(ctx, q, text, nil, ClassificationResult{QuestionType: coType, Source: "passthrough"})
		}
	}

	report, err := verifiers.Verify(pluginID, payload)
	if err != nil {
		// L2 确定性验算器失败时纳入优雅降级机制，尝试交由 L1 语义批改兜底
		if out, ok := gradeL2LLMFallbackWithCOType(ctx, q, text, llmClient, coType); ok {
			out.VerifierPlugin = pluginID
			out.VerifierFallbackReason = err.Error()
			if out.Diff == nil {
				out.Diff = map[string]any{}
			}
			out.Diff["verifier_fallback_reason"] = err.Error()
			out.Diff["fallback_reason"] = err.Error()
			if ocrTruncated {
				out.OCRTruncated = true
				out.Diff["ocr_truncated"] = true
			}
			return out
		}
		return gradeOutcome{
			Score:                  0.0,
			NeedsAttention:         true,
			AttentionReason:        "L2 验算器参数异常待人工核查",
			Feedback:               fmt.Sprintf("本题验算参数存在异常（%v），已自动转入人工复核队列。", err),
			Diff:                   map[string]any{"error": err.Error(), "fallback_reason": err.Error()},
			PipelineStage:          PipelineStageLLMFallback,
			VerifierPlugin:         pluginID,
			VerifierFallbackReason: err.Error(),
			OCRTruncated:           ocrTruncated,
		}
	}

	passed, _ := report["passed"].(bool)
	suggestedScore := safeFloat(report["suggested_score"], 0)
	summary, _ := report["summary"].(string)
	indErrors := safeInt(report["total_independent_errors"], 0)
	attnReason, _ := report["attention_reason"].(string)
	needsAttn := !passed
	if !passed && attnReason == "" {
		attnReason = fmt.Sprintf("L2 竖式检出 %d 处错位", indErrors)
	}
	if extractOCRUncertain {
		report["ocr_uncertain"] = true
		needsAttn = true
		uncMsg := "LLM 抽取到数值型二进制串可能丢失前导/尾随零，待人工复核"
		if strings.TrimSpace(attnReason) == "" {
			attnReason = uncMsg
		} else if !strings.Contains(attnReason, uncMsg) {
			attnReason = attnReason + "；" + uncMsg
		}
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
		Score:           suggestedScore,
		NeedsAttention:  needsAttn,
		AttentionReason: attnReason,
		Feedback:        summary,
		Diff:            report,
		PipelineStage:   stage,
		VerifierPlugin:  pluginID,
		OCRTruncated:    ocrTruncated,
	}
}

func gradeL3CircuitDrawing(
	ctx context.Context,
	conn *sql.DB,
	llmClient *LLMClient,
	q *model.AssignmentQuestion,
	text string,
	asset *model.ImageAsset,
	diagramBBox []float64,
	pageW, pageH int,
	storageDir string,
	submissionID int64,
) gradeOutcome {
	return gradeL3CircuitDrawingWithCOType(ctx, conn, llmClient, q, text, asset, diagramBBox, pageW, pageH, storageDir, submissionID, ClassifyCOQuestion(q).QuestionType)
}

func gradeL3CircuitDrawingWithCOType(
	ctx context.Context,
	conn *sql.DB,
	llmClient *LLMClient,
	q *model.AssignmentQuestion,
	text string,
	asset *model.ImageAsset,
	diagramBBox []float64,
	pageW, pageH int,
	storageDir string,
	submissionID int64,
	coType COQuestionType,
) gradeOutcome {
	if !ValidCOQuestionType(coType) {
		coType = ClassifyCOQuestion(q).QuestionType
	}
	var croppedPath *string
	var studentImgPath string
	if asset != nil {
		absStorage, _ := filepath.Abs(storageDir)
		// 每次裁切生成独立文件名，防止重评事务回滚前覆盖已提交的旧裁切图
		destAbs := filepath.Join(absStorage, "crops", fmt.Sprintf("sub_%d_q_%d_%s.jpg", submissionID, q.ID, uuid.NewString()[:8]))
		archiveAbs := ResolveStoragePath(storageDir, asset.ArchivePath)
		if archiveAbs != "" {
			if _, err := os.Stat(archiveAbs); err == nil {
				if out, cropErr := cropDiagramROIWithDims(archiveAbs, diagramBBox, pageW, pageH, destAbs); cropErr == nil {
					rel := NormalizeStorageRelPath(storageDir, out)
					croppedPath = &rel
					studentImgPath = out
				}
			}
		}
		if croppedPath == nil && asset.PreviewPath != "" {
			previewAbs := ResolveStoragePath(storageDir, asset.PreviewPath)
			if _, err := os.Stat(previewAbs); err == nil {
				rel := NormalizeStorageRelPath(storageDir, previewAbs)
				croppedPath = &rel
				studentImgPath = previewAbs
			}
		}
	}

	trimmedText := strings.TrimSpace(text)
	lower := strings.ToLower(text)
	upper := strings.ToUpper(text)
	isMemExpansion := coType == COTypeMemoryExpansion
	has8Chips := false
	hasDecoder := false
	if isMemExpansion {
		has8Chips = trimmedText != "" && ((strings.Contains(text, "8") && strings.Contains(upper, "16K")) || strings.Contains(text, "8片"))
		hasDecoder = trimmedText != "" && (strings.Contains(text, "2/4") || strings.Contains(text, "译码器"))
	}

	template := q.ChecklistItems
	if len(template) == 0 {
		if preset, ok := ReverseEngineerRubricFromTier(model.TierL3CircuitDrawing)["checklist_items"].([]model.ChecklistItem); ok {
			template = preset
		}
	}

	// 若具备裁切手绘图与多模态 LLM，优先调用 VLM 对 ai_precheck 项进行视觉预检
	var vlmChecks map[string]L3VisualCheckItem
	vlmUsed := false
	if llmClient != nil && studentImgPath != "" {
		if studentBytes, err := readFileRetry(studentImgPath); err == nil && len(studentBytes) > 0 {
			var refBytes []byte
			if conn != nil && q.ReferenceImageID != nil && *q.ReferenceImageID > 0 {
				if refAsset, rErr := findImageAssetByID(conn, *q.ReferenceImageID); rErr == nil && refAsset != nil {
					refPath := ResolveStoragePath(storageDir, refAsset.OCRPath)
					if refPath == "" {
						refPath = ResolveStoragePath(storageDir, refAsset.ArchivePath)
					}
					if refPath != "" {
						refBytes, _ = readFileRetry(refPath)
					}
				}
			}
			// 构造带稳定 ID 的模板副本供 VLM 对齐
			normTemplate := make([]model.ChecklistItem, len(template))
			for i, it := range template {
				if it.ID == "" {
					it.ID = fmt.Sprintf("c%d", i+1)
				}
				if it.Mode == "" {
					it.Mode = "human_visual"
				}
				normTemplate[i] = it
			}
			if res, ok := llmClient.PrecheckL3Drawing(ctx, q, text, normTemplate, studentBytes, refBytes); ok {
				vlmChecks = res
				vlmUsed = true
			}
		}
	}

	checklistState := make([]model.ChecklistItem, 0, len(template))
	draftScore := 0.0
	for idx, item := range template {
		mode := item.Mode
		if mode == "" {
			mode = "human_visual"
		}
		pts := item.Points
		if math.IsNaN(pts) || math.IsInf(pts, 0) || pts < 0 {
			pts = 5.0
		}
		id := item.ID
		if id == "" {
			id = fmt.Sprintf("c%d", idx+1)
		}
		label := item.Label
		if label == "" {
			label = fmt.Sprintf("核查项 %d", idx+1)
		}

		var checked bool
		var reason string
		if mode == "ai_precheck" {
			if vlmUsed {
				if vc, ok := vlmChecks[id]; ok {
					checked = vc.Checked
					reason = vc.Reason
					if reason == "" {
						if checked {
							reason = "多模态 VLM 视觉预检通过"
						} else {
							reason = "多模态 VLM 未确认该项，请人工目视核查"
						}
					}
				} else {
					checked = false
					reason = "多模态 VLM 未返回该项判定，请人工目视核查"
				}
			} else if trimmedText == "" {
				checked = false
				reason = "OCR 转写为空，请人工对照手绘图核查"
			} else if isMemExpansion && idx == 0 && (strings.Contains(item.Label, "芯片") || strings.Contains(item.Desc, "16K")) {
				checked = has8Chips
				if has8Chips {
					reason = "AI 已检出 8 片 16K×4 标注"
				} else {
					reason = "未检出完整 8 片芯片标注，请目视核查"
				}
			} else if isMemExpansion && idx == 1 && (strings.Contains(item.Label, "译码器") || strings.Contains(item.Desc, "2/4")) {
				checked = hasDecoder
				if hasDecoder {
					reason = "AI 已检出 2/4 译码器与高位地址标注"
				} else {
					reason = "未检出 2/4 译码器，请目视核查"
				}
			} else {
				cleanLabel := normalizeDimName(item.Label)
				kws := extractRelevanceTokens(cleanLabel + " " + item.Desc)
				hits := make([]string, 0, 2)
				for _, kw := range kws {
					if l3PrecheckStopwords[kw] {
						continue
					}
					if strings.Contains(lower, kw) {
						hits = append(hits, kw)
					}
				}
				if len(hits) > 0 {
					checked = true
					reason = fmt.Sprintf("AI 预检命中关键词（%s）", strings.Join(hits[:minInt(len(hits), 3)], "、"))
				} else {
					checked = false
					reason = fmt.Sprintf("未检出「%s」相关标注，请目视核查", cleanLabel)
				}
			}
		} else {
			checked = false
			reason = "复杂连线不盲猜，请在双图对照台目视打勾确认"
		}

		if checked {
			draftScore += pts
		}

		cCopy := checked
		sCopy := checked
		checklistState = append(checklistState, model.ChecklistItem{
			ID:          id,
			Label:       label,
			Desc:        item.Desc,
			Points:      pts,
			Mode:        mode,
			Checked:     &cCopy,
			AISuggested: &sCopy,
			Reason:      reason,
		})
	}

	draftScore = math.Min(q.MaxScore, math.Round(draftScore*10)/10)
	diff := map[string]any{
		"vlm_visual_precheck": vlmUsed,
	}
	if isMemExpansion {
		diff["has_8_chips"] = has8Chips
		diff["has_decoder"] = hasDecoder
	}
	return gradeOutcome{
		Score:              draftScore,
		NeedsAttention:     true,
		AttentionReason:    "L3 画图连线待教师双图目视勾选",
		Feedback:           fmt.Sprintf("AI 已预检器件（暂估 %g/%g），请在双图对照台勾选剩余连线项。", draftScore, q.MaxScore),
		ChecklistState:     checklistState,
		CroppedDiagramPath: croppedPath,
		Diff:               diff,
	}
}

// GradeAssignmentConcurrently grades all pending/failed submissions of assignmentID using a
// per-submission pipeline (OCR -> grade -> persist -> advance progress) so partial progress is
// immediately saved and resumable.
func GradeAssignmentConcurrently(
	ctx context.Context,
	conn *sql.DB,
	cfg *config.Config,
	storageDir string,
	assignmentID int64,
	rt *model.RuntimeSettings,
	ocrClient *OCRClient,
	llmClient *LLMClient,
) (int, error) {
	if !TryStartGradeProgress(assignmentID, 0) {
		return 0, fmt.Errorf("该任务正在批量批改中，请等待当前进度完成")
	}
	return GradeAssignmentWithLockHeld(ctx, conn, cfg, storageDir, assignmentID, rt, ocrClient, llmClient)
}

// GradeAssignmentWithLockHeld executes the per-submission grading pipeline assuming the caller
// already acquired TryStartGradeProgress(assignmentID, ...). It always calls FinishGradeProgress on return.
func GradeAssignmentWithLockHeld(
	ctx context.Context,
	conn *sql.DB,
	cfg *config.Config,
	storageDir string,
	assignmentID int64,
	rt *model.RuntimeSettings,
	ocrClient *OCRClient,
	llmClient *LLMClient,
) (retGraded int, retErr error) {
	defer func() {
		if retErr != nil {
			SetGradeError(assignmentID, retErr.Error())
		}
		FinishGradeProgress(assignmentID)
	}()

	questions, err := loadAssignmentQuestions(conn, assignmentID)
	if err != nil {
		return 0, err
	}
	pendingSubs, err := loadPendingSubmissions(conn, assignmentID)
	if err != nil {
		return 0, err
	}
	SetGradeTotal(assignmentID, len(pendingSubs))
	if len(pendingSubs) == 0 {
		return 0, nil
	}

	if ocrClient == nil {
		ocrClient = BuildOCRClientFromSettings(cfg, rt)
	}
	if llmClient == nil {
		llmClient = BuildLLMClientFromSettings(cfg, rt)
	}
	if strings.TrimSpace(storageDir) == "" {
		if cfg != nil && strings.TrimSpace(cfg.StorageDir) != "" {
			storageDir = cfg.StorageDir
		} else {
			storageDir = "./data/storage"
		}
	}

	// Preload all PageImageIDs ImageAssets sequentially on DB connection.
	subAssets := make(map[int64][]*model.ImageAsset, len(pendingSubs))
	for _, sub := range pendingSubs {
		assets := make([]*model.ImageAsset, 0, len(sub.PageImageIDs))
		for _, pid := range sub.PageImageIDs {
			asset, err := findImageAssetByID(conn, pid)
			if err == nil {
				assets = append(assets, asset)
			} else {
				assets = append(assets, nil)
			}
		}
		subAssets[sub.ID] = assets
	}

	concurrency := 4
	if cfg != nil && cfg.GradingConcurrency > 0 {
		concurrency = cfg.GradingConcurrency
	}
	// Local OpenAI Vision models run strictly sequentially (concurrency=1) to prevent VRAM OOM.
	if ocrClient.Config.Mode == ModeOpenAIVision {
		concurrency = 1
	}

	// 逐份流水线：OCR -> 判分 -> 立即落库 -> 推进进度（断点续批，中断不丢失已批改答卷）
	graded := 0
	var firstErr error
	var mu sync.Mutex

	if concurrency <= 1 {
		for _, sub := range pendingSubs {
			if ctx.Err() != nil {
				if firstErr == nil {
					firstErr = ctx.Err()
				}
				break
			}
			SetGradeCurrent(assignmentID, sub.StudentName, "OCR 转写中")
			pages, callErr := ocrSubmissionPages(ctx, conn, storageDir, ocrClient, subAssets[sub.ID], sub.StudentNo, true)
			if callErr != nil {
				if ctx.Err() != nil {
					if firstErr == nil {
						firstErr = ctx.Err()
					}
					break
				}
				_ = markSubmissionOCRFailed(ctx, conn, sub, questions, callErr.Error())
				SetGradeError(assignmentID, callErr.Error())
				if firstErr == nil {
					firstErr = callErr
				}
				AdvanceGradeProgress(assignmentID, true)
				continue
			}
			if ctx.Err() != nil {
				if firstErr == nil {
					firstErr = ctx.Err()
				}
				break
			}
			SetGradeCurrent(assignmentID, sub.StudentName, "AI 判分中")
			if err := persistSubmissionGradesMultiPage(ctx, conn, sub, questions, pages, llmClient, storageDir); err != nil {
				SetGradeError(assignmentID, err.Error())
				if firstErr == nil {
					firstErr = err
				}
				AdvanceGradeProgress(assignmentID, true)
				continue
			}
			AdvanceGradeProgress(assignmentID, false)
			graded++
		}
	} else {
		sem := make(chan struct{}, concurrency)
		var wg sync.WaitGroup
		for _, sub := range pendingSubs {
			if ctx.Err() != nil {
				mu.Lock()
				if firstErr == nil {
					firstErr = ctx.Err()
				}
				mu.Unlock()
				break
			}
			wg.Add(1)
			go func(s model.Submission, assets []*model.ImageAsset) {
				defer wg.Done()
				defer func() {
					if r := recover(); r != nil {
						panicErr := fmt.Errorf("批改协程内部异常: %v", r)
						applog.Error("grading", fmt.Sprintf("批改学生 %s(%s) 时捕获 panic", s.StudentName, s.StudentNo), fmt.Sprintf("%v", r))
						SetGradeError(assignmentID, panicErr.Error())
						mu.Lock()
						if firstErr == nil {
							firstErr = panicErr
						}
						mu.Unlock()
						AdvanceGradeProgress(assignmentID, true)
					}
				}()
				select {
				case sem <- struct{}{}:
				case <-ctx.Done():
					mu.Lock()
					if firstErr == nil {
						firstErr = ctx.Err()
					}
					mu.Unlock()
					return
				}
				defer func() { <-sem }()
				if ctx.Err() != nil {
					return
				}
				SetGradeCurrent(assignmentID, s.StudentName, "OCR 转写中")
				pages, callErr := ocrSubmissionPages(ctx, conn, storageDir, ocrClient, assets, s.StudentNo, true)
				if callErr != nil {
					if ctx.Err() != nil {
						mu.Lock()
						if firstErr == nil {
							firstErr = ctx.Err()
						}
						mu.Unlock()
						return
					}
					_ = markSubmissionOCRFailed(ctx, conn, s, questions, callErr.Error())
					SetGradeError(assignmentID, callErr.Error())
					mu.Lock()
					if firstErr == nil {
						firstErr = callErr
					}
					mu.Unlock()
					AdvanceGradeProgress(assignmentID, true)
					return
				}
				if ctx.Err() != nil {
					return
				}
				SetGradeCurrent(assignmentID, s.StudentName, "AI 判分中")
				if err := persistSubmissionGradesMultiPage(ctx, conn, s, questions, pages, llmClient, storageDir); err != nil {
					SetGradeError(assignmentID, err.Error())
					mu.Lock()
					if firstErr == nil {
						firstErr = err
					}
					mu.Unlock()
					AdvanceGradeProgress(assignmentID, true)
					return
				}
				mu.Lock()
				graded++
				mu.Unlock()
				AdvanceGradeProgress(assignmentID, false)
			}(sub, subAssets[sub.ID])
		}
		wg.Wait()
	}

	if err := ctx.Err(); err != nil {
		return graded, err
	}
	if graded == 0 && firstErr != nil {
		return 0, firstErr
	}
	return graded, nil
}

// markSubmissionOCRFailed 在全部页 OCR 失败时将提交标记为 ocr_failed，不写入任何假转写或假成绩。
func markSubmissionOCRFailed(
	ctx context.Context,
	conn *sql.DB,
	sub model.Submission,
	questions []model.AssignmentQuestion,
	errMsg string,
) error {
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.Exec(`DELETE FROM submission_question_grades WHERE submission_id = ?`, sub.ID); err != nil {
		return err
	}
	extractedBytes, _ := json.Marshal(map[string]any{
		"ocr_text":  "",
		"ocr_error": errMsg,
	})
	diffBytes, _ := json.Marshal(map[string]any{
		"ocr_failed": true,
		"ocr_error":  errMsg,
	})
	for _, q := range questions {
		if _, err := tx.Exec(
			`INSERT INTO submission_question_grades (
				submission_id, question_id, extracted_content_json, verifier_diff_json,
				checklist_state_json, cropped_diagram_path, ai_draft_score, final_score,
				needs_attention, attention_reason, feedback, teacher_adjusted, question_page_index
			) VALUES (?, ?, ?, ?, '[]', NULL, 0, NULL, 1, ?, ?, 0, NULL)`,
			sub.ID, q.ID, string(extractedBytes), string(diffBytes),
			"OCR 识别失败，请检查模型服务后重试",
			"OCR 识别失败："+truncateStr(errMsg, 240),
		); err != nil {
			return err
		}
	}
	tagsJSON, _ := json.Marshal([]string{"OCR 识别失败，请重试"})
	if _, err := tx.Exec(
		`UPDATE submissions
		    SET ai_draft_total = 0, final_total = NULL, review_status = ?,
		        priority_score = 100.0, priority_tags_json = ?, confirmed_at = NULL
		  WHERE id = ?`,
		model.StatusOCRFailed, string(tagsJSON), sub.ID,
	); err != nil {
		return err
	}
	return tx.Commit()
}

type ocrPageResult struct {
	PageIndex int
	Asset     *model.ImageAsset
	Resp      *LayoutParsingResponse
	Blocks    []ParsingBlock
	PageW     int
	PageH     int
	FullText  string
	LogID     string
	OK        bool
}

func extractPageTextAndBlocks(resp *LayoutParsingResponse) ([]ParsingBlock, int, int, string, string) {
	if resp == nil || len(resp.Pages) == 0 {
		return nil, 0, 0, "", ""
	}
	p0 := resp.Pages[0]
	blocks := p0.ParsingResList
	fullText := ""
	if len(blocks) > 0 {
		parts := make([]string, 0, len(blocks))
		for _, b := range blocks {
			parts = append(parts, b.BlockContent)
		}
		fullText = strings.Join(parts, "\n")
	} else {
		fullText = p0.MarkdownText
	}
	return blocks, p0.Width, p0.Height, fullText, resp.LogID
}

// ocrSubmissionPages 对多页作答逐页执行 OCR（支持 ocr_cache 缓存复用）：
//   - 若至少 1 页成功，失败页保持空文本 ""（绝不混入 mock 假文本）；
//   - 生产路径下全部页失败时返回明确错误（不静默注入 buildMockOCRResponse），仅当显式开启 AllowMockFallback（测试/E2E）时回退罐头文本。
func ocrSubmissionPages(
	ctx context.Context,
	conn *sql.DB,
	storageDir string,
	client *OCRClient,
	assets []*model.ImageAsset,
	studentNo string,
	useCache bool,
) ([]ocrPageResult, error) {
	if len(assets) == 0 {
		resp, err := parseSubmissionPageImage(ctx, conn, storageDir, client, nil, studentNo, useCache)
		if err != nil {
			return nil, err
		}
		blocks, w, h, fullText, logID := extractPageTextAndBlocks(resp)
		return []ocrPageResult{{
			PageIndex: -1,
			Resp:      resp,
			Blocks:    blocks,
			PageW:     w,
			PageH:     h,
			FullText:  fullText,
			LogID:     logID,
			OK:        true,
		}}, nil
	}

	promptHash := ComputeOCRPromptHash(client.Config.SystemPrompt)
	modelKey := strings.TrimSpace(client.Config.ModelName)
	if modelKey == "" {
		modelKey = client.resolveModelName(ctx)
	}

	pages := make([]ocrPageResult, len(assets))
	successCount := 0
	var lastErr error
	for i, asset := range assets {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		pages[i] = ocrPageResult{PageIndex: i, Asset: asset}
		if asset == nil || asset.OCRPath == "" {
			lastErr = fmt.Errorf("第 %d 页图片资产缺失", i+1)
			continue
		}
		if useCache {
			if cached, ok := GetCachedOCR(conn, asset.ID, modelKey, promptHash); ok {
				blocks, w, h, fullText, logID := extractPageTextAndBlocks(cached)
				pages[i].Resp = cached
				pages[i].Blocks = blocks
				pages[i].PageW = w
				pages[i].PageH = h
				pages[i].FullText = fullText
				pages[i].LogID = logID
				pages[i].OK = true
				successCount++
				continue
			}
		}
		ocrAbs := ResolveStoragePath(storageDir, asset.OCRPath)
		if _, err := os.Stat(ocrAbs); err != nil {
			lastErr = fmt.Errorf("第 %d 页 OCR 图片文件不存在: %w", i+1, err)
			continue
		}
		resp, err := client.ParseImageFile(ctx, ocrAbs, studentNo)
		if err != nil && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err == nil && resp != nil && len(resp.Pages) > 0 {
			SaveCachedOCR(conn, asset.ID, modelKey, promptHash, resp)
			blocks, w, h, fullText, logID := extractPageTextAndBlocks(resp)
			pages[i].Resp = resp
			pages[i].Blocks = blocks
			pages[i].PageW = w
			pages[i].PageH = h
			pages[i].FullText = fullText
			pages[i].LogID = logID
			pages[i].OK = true
			successCount++
		} else if err != nil {
			lastErr = err
		}
	}

	if successCount == 0 {
		if client.Config.AllowMockFallback {
			mockResp := buildMockOCRResponse(studentNo)
			blocks, w, h, fullText, logID := extractPageTextAndBlocks(mockResp)
			pages[0].Resp = mockResp
			pages[0].Blocks = blocks
			pages[0].PageW = w
			pages[0].PageH = h
			pages[0].FullText = fullText
			pages[0].LogID = logID
			pages[0].OK = true
			return pages, nil
		}
		if lastErr == nil {
			lastErr = fmt.Errorf("全部 %d 页 OCR 识别返回空结果", len(assets))
		}
		return nil, lastErr
	}
	return pages, nil
}

func parseSubmissionPageImage(
	ctx context.Context,
	conn *sql.DB,
	storageDir string,
	client *OCRClient,
	asset *model.ImageAsset,
	studentNo string,
	useCache bool,
) (*LayoutParsingResponse, error) {
	promptHash := ComputeOCRPromptHash(client.Config.SystemPrompt)
	modelKey := strings.TrimSpace(client.Config.ModelName)
	if modelKey == "" {
		modelKey = client.resolveModelName(ctx)
	}
	if asset != nil && asset.OCRPath != "" {
		if useCache {
			if cached, ok := GetCachedOCR(conn, asset.ID, modelKey, promptHash); ok {
				return cached, nil
			}
		}
		ocrAbs := ResolveStoragePath(storageDir, asset.OCRPath)
		if _, err := os.Stat(ocrAbs); err == nil {
			resp, err := client.ParseImageFile(ctx, ocrAbs, studentNo)
			if err == nil {
				SaveCachedOCR(conn, asset.ID, modelKey, promptHash, resp)
				return resp, nil
			}
			if client.Config.AllowMockFallback {
				return buildMockOCRResponse(studentNo), nil
			}
			return nil, err
		}
	}
	if client.Config.AllowMockFallback {
		resp, err := client.ParseImageBytes(ctx, []byte("mock"), studentNo)
		if err != nil {
			return buildMockOCRResponse(studentNo), nil
		}
		return resp, nil
	}
	return nil, &OCRError{Message: "该提交缺少有效答卷图片，无法执行 OCR 识别"}
}

var (
	reAlnumTok          = regexp.MustCompile(`[a-z0-9]{2,}`)
	reZhRun             = regexp.MustCompile(`[\x{4e00}-\x{9fa5}]{2,}`)
	l3PrecheckStopwords = map[string]bool{
		"画出": true, "正确": true, "标明": true, "标注": true, "接入": true,
		"器件": true, "连接": true, "位置": true, "预检": true, "分别": true,
		"组成": true, "全部": true, "以及": true, "并且": true,
	}
	titleRelevanceStopwords = map[string]bool{
		"计算": true, "说明": true, "以下": true, "原因": true, "简述": true,
		"比较": true, "分析": true, "回答": true, "题目": true, "分别": true,
		"过程": true, "结果": true, "要求": true, "步骤": true, "下列": true,
		"根据": true, "写出": true, "给出": true, "哪些": true, "什么": true,
		"如何": true, "为什": true, "主要": true, "特点": true,
		"区别": true, "联系": true, "对比": true, "解答": true, "设计": true,
		"请简": true, "并说": true, "或者": true, "以及": true, "并且": true,
	}
)

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// extractRelevanceTokens 提取字母数字词元与中文 2-gram，避免无空格长中文标题无法命中。
func extractRelevanceTokens(s string) []string {
	low := strings.ToLower(strings.TrimSpace(s))
	if low == "" {
		return nil
	}
	seen := make(map[string]bool)
	out := make([]string, 0, 16)
	add := func(tok string) {
		if tok != "" && !seen[tok] {
			seen[tok] = true
			out = append(out, tok)
		}
	}
	for _, m := range reAlnumTok.FindAllString(low, -1) {
		add(m)
	}
	for _, run := range reZhRun.FindAllString(low, -1) {
		rs := []rune(run)
		for i := 0; i+1 < len(rs); i++ {
			add(string(rs[i : i+2]))
		}
	}
	return out
}

// titleRelevant 题目/标准答案/清单（含 Label 与 Desc）关键词与转写零交集时返回 false。
// 仅作为 LLM 不可用降级时的辅助预检，先剥离常见题干停用词再提取 2-gram，避免跨词伪命中。
func titleRelevant(q *model.AssignmentQuestion, text string) bool {
	if q == nil {
		return true
	}
	lower := strings.ToLower(text)
	var src strings.Builder
	src.WriteString(q.Title)
	src.WriteByte(' ')
	src.WriteString(q.StandardAnswer)
	for _, item := range q.ChecklistItems {
		src.WriteByte(' ')
		src.WriteString(normalizeDimName(item.Label))
		if strings.TrimSpace(item.Desc) != "" {
			src.WriteByte(' ')
			src.WriteString(item.Desc)
		}
	}
	cleanedSrc := src.String()
	for sw := range titleRelevanceStopwords {
		cleanedSrc = strings.ReplaceAll(cleanedSrc, sw, " ")
	}
	rawTokens := extractRelevanceTokens(cleanedSrc)
	tokens := make([]string, 0, len(rawTokens))
	for _, tok := range rawTokens {
		if titleRelevanceStopwords[tok] {
			continue
		}
		tokens = append(tokens, tok)
	}
	for _, tok := range tokens {
		if strings.Contains(lower, tok) {
			return true
		}
	}
	return len(tokens) == 0
}

func shouldApplyTitleRelevanceGate(q *model.AssignmentQuestion, out gradeOutcome) bool {
	if q == nil {
		return false
	}
	// 当语义 LLM 已成功返回 llm_relevant: true 或确定性验算插件已产出报告时，不再由字面 2-gram 门禁一票否决清零。
	if out.Diff != nil {
		if llmRel, ok := out.Diff["llm_relevant"].(bool); ok && llmRel {
			return false
		}
		if _, hasPlugin := out.Diff["plugin_id"]; hasPlugin {
			return false
		}
	}
	switch q.CapabilityTier {
	case model.TierL3CircuitDrawing:
		return false
	case model.TierL1DiagramCalc:
		return !shouldUseCacheVerifier(q)
	case model.TierL2BinaryVertical:
		if out.Diff != nil {
			if _, isPlugin := out.Diff["plugin_id"]; isPlugin {
				return false
			}
			if _, isLLM := out.Diff["llm_fallback"]; isLLM {
				return false
			}
		}
		return true
	default:
		return true
	}
}

type matchedQuestionPage struct {
	pageArrayIdx int
	pageIndex    int
	slice        questionTextSlice
}

func scoreCandidateForQuestion(q *model.AssignmentQuestion, text string, matchedAnchor bool, blocks []ParsingBlock) int {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return 0
	}
	score := 10
	if matchedAnchor {
		score += 1000
	}
	lower := strings.ToLower(trimmed)
	var src strings.Builder
	src.WriteString(q.Title)
	src.WriteByte(' ')
	src.WriteString(q.StandardAnswer)
	for _, it := range q.ChecklistItems {
		src.WriteByte(' ')
		src.WriteString(normalizeDimName(it.Label))
	}
	for _, tok := range extractRelevanceTokens(src.String()) {
		if strings.Contains(lower, tok) {
			score += 20
		}
	}
	switch q.CapabilityTier {
	case model.TierL1DiagramCalc:
		if reCacheTag.MatchString(trimmed) || reCacheIdx.MatchString(trimmed) || reCacheOff.MatchString(trimmed) || reCacheCapLine.MatchString(trimmed) {
			score += 120
		}
	case model.TierL2BinaryVertical:
		score += len(reL2Step.FindAllString(trimmed, -1)) * 100
		score += len(parseBoothSteps(trimmed)) * 100
		if divSteps, fq := parseRestoringDiv(trimmed); len(divSteps) > 0 || fq != "" {
			score += len(divSteps)*80 + 40
		}
		if reL2Sign.MatchString(trimmed) || reL2Prod.MatchString(trimmed) {
			score += 50
		}
	case model.TierL3CircuitDrawing:
		for _, kw := range []string{"图", "芯片", "译码", "电路", "16k", "a0", "d0", "/cs", "/we"} {
			if strings.Contains(lower, kw) {
				score += 40
			}
		}
		for _, b := range blocks {
			if strings.EqualFold(b.BlockLabel, "image") {
				score += 40
				break
			}
		}
	}
	return score
}

// hasAnyMatchedAnchor 判断单页切分结果中是否至少有一道题命中了显式题号锚点。
func hasAnyMatchedAnchor(slices []questionTextSlice) bool {
	for _, sl := range slices {
		if sl.Matched {
			return true
		}
	}
	return false
}

// splitPageQuestionsWithLLMFallback 封装单页多题切段与无锚点塌缩 LLM 兜底拆分，
// 供批量批改（matchQuestionsToPages）与逐题改判（regrade.go）共享复用。
func splitPageQuestionsWithLLMFallback(
	ctx context.Context,
	questions []model.AssignmentQuestion,
	blocks []ParsingBlock,
	fullText string,
	llmClient *LLMClient,
) []questionTextSlice {
	slices := splitQuestionTexts(questions, blocks, fullText)
	// 零锚点多题单块塌缩保护：若仅第 1 题分到文本且其余全空，尝试轻量 LLM 按题号结构化拆分
	if len(questions) > 1 && llmClient != nil && strings.TrimSpace(fullText) != "" {
		anyMatched := false
		nonEmpty := 0
		for _, sl := range slices {
			if sl.Matched {
				anyMatched = true
				break
			}
			if strings.TrimSpace(sl.Text) != "" {
				nonEmpty++
			}
		}
		if !anyMatched && nonEmpty <= 1 {
			if segs, ok := llmClient.SplitQuestionsText(ctx, questions, fullText); ok {
				var baseBBox []float64
				if len(blocks) > 0 {
					baseBBox = blocks[0].BlockBBox
				}
				for i := range questions {
					if txt := strings.TrimSpace(segs[i]); txt != "" {
						slices[i] = questionTextSlice{Text: txt, BBox: baseBBox, Matched: true}
					} else {
						slices[i] = questionTextSlice{Text: ""}
					}
				}
			}
		}
	}
	return slices
}

func matchQuestionsToPages(ctx context.Context, questions []model.AssignmentQuestion, pages []ocrPageResult, llmClient *LLMClient) []matchedQuestionPage {
	out := make([]matchedQuestionPage, len(questions))
	if len(pages) == 0 {
		return out
	}
	if len(pages) == 1 {
		p0 := pages[0]
		slices := splitPageQuestionsWithLLMFallback(ctx, questions, p0.Blocks, p0.FullText, llmClient)
		for i := range questions {
			out[i] = matchedQuestionPage{
				pageArrayIdx: 0,
				pageIndex:    p0.PageIndex,
				slice:        slices[i],
			}
		}
		return out
	}

	// 单题多页答卷直接按页序合并所有非空页，避免第 2..N 页被误判为独立锚点页而丢弃续写内容
	if len(questions) == 1 {
		primaryP := 0
		foundPrimary := false
		parts := make([]string, 0, len(pages))
		var primaryBBox []float64
		for p := range pages {
			if !pages[p].OK && strings.TrimSpace(pages[p].FullText) == "" {
				continue
			}
			if !foundPrimary {
				primaryP = p
				foundPrimary = true
				if len(pages[p].Blocks) > 0 {
					primaryBBox = pages[p].Blocks[0].BlockBBox
				}
			}
			if t := strings.TrimSpace(pages[p].FullText); t != "" {
				parts = append(parts, t)
			}
		}
		mergedText := strings.Join(parts, "\n")
		out[0] = matchedQuestionPage{
			pageArrayIdx: primaryP,
			pageIndex:    pages[primaryP].PageIndex,
			slice: questionTextSlice{
				Text:    mergedText,
				BBox:    primaryBBox,
				Matched: mergedText != "",
			},
		}
		return out
	}

	pageSlices := make([][]questionTextSlice, len(pages))
	pageHasAnyAnchor := make([]bool, len(pages))
	for p := range pages {
		pageSlices[p] = splitPageQuestionsWithLLMFallback(ctx, questions, pages[p].Blocks, pages[p].FullText, llmClient)
		for _, sl := range pageSlices[p] {
			if sl.Matched {
				pageHasAnyAnchor[p] = true
				break
			}
		}
	}

	for qIdx := range questions {
		q := &questions[qIdx]
		bestP := 0
		bestScore := -1
		bestSlice := questionTextSlice{}

		for p := range pages {
			if !pages[p].OK && strings.TrimSpace(pages[p].FullText) == "" {
				continue
			}
			sl := pageSlices[p][qIdx]
			if sl.Matched && strings.TrimSpace(sl.Text) != "" {
				sc := scoreCandidateForQuestion(q, sl.Text, true, pages[p].Blocks)
				if sc > bestScore {
					bestScore = sc
					bestP = p
					bestSlice = sl
				}
				continue
			}
			if strings.TrimSpace(sl.Text) != "" {
				sc := scoreCandidateForQuestion(q, sl.Text, false, pages[p].Blocks) + 100
				if sc > bestScore {
					bestScore = sc
					bestP = p
					bestSlice = sl
				}
			} else if !pageHasAnyAnchor[p] && strings.TrimSpace(pages[p].FullText) != "" {
				rawSc := scoreCandidateForQuestion(q, pages[p].FullText, false, pages[p].Blocks)
				// 若前一页有题号锚点且当前无锚点页与本题缺乏明显相关性，留给下方续写拼接逻辑归属前页末题，避免被未作答题目抢占
				if p > 0 && pageHasAnyAnchor[p-1] && rawSc <= 10 {
					continue
				}
				var bbox []float64
				if len(pages[p].Blocks) > 0 {
					bbox = pages[p].Blocks[0].BlockBBox
				}
				sc := rawSc + 50
				if sc > bestScore {
					bestScore = sc
					bestP = p
					bestSlice = questionTextSlice{Text: strings.TrimSpace(pages[p].FullText), BBox: bbox}
				}
			}
		}

		// 若没有任何文本命中（如纯空白页），对 L3 题优先选带 image 块或最后一个有效页。
		if bestScore < 0 {
			for p := range pages {
				if pages[p].OK {
					bestP = p
					if q.CapabilityTier != model.TierL3CircuitDrawing {
						break
					}
				}
			}
		}

		out[qIdx] = matchedQuestionPage{
			pageArrayIdx: bestP,
			pageIndex:    pages[bestP].PageIndex,
			slice:        bestSlice,
		}
	}

	// 跨页长解答续写拼接：不含任何新题号锚点且未被选为任何题主页的有效页，
	// 自动拼接到前一页最末一道题的 slice.Text，防止跨页推导/竖式后半段被截断丢弃。
	claimedAsPrimary := make([]bool, len(pages))
	for _, m := range out {
		if m.pageArrayIdx >= 0 && m.pageArrayIdx < len(pages) && strings.TrimSpace(m.slice.Text) != "" {
			claimedAsPrimary[m.pageArrayIdx] = true
		}
	}
	for p := 1; p < len(pages); p++ {
		if claimedAsPrimary[p] || pageHasAnyAnchor[p] || !pages[p].OK {
			continue
		}
		contText := strings.TrimSpace(pages[p].FullText)
		if contText == "" {
			continue
		}
		// 找归属于 p-1 页（或更早最近一页）的最后一道题
		targetQ := -1
		for prev := p - 1; prev >= 0 && targetQ < 0; prev-- {
			for qIdx := len(out) - 1; qIdx >= 0; qIdx-- {
				if out[qIdx].pageArrayIdx == prev && strings.TrimSpace(out[qIdx].slice.Text) != "" {
					targetQ = qIdx
					break
				}
			}
		}
		if targetQ >= 0 {
			out[targetQ].slice.Text = strings.TrimSpace(out[targetQ].slice.Text) + "\n" + contText
		}
	}
	return out
}

func persistSubmissionGradesMultiPage(
	ctx context.Context,
	conn *sql.DB,
	sub model.Submission,
	questions []model.AssignmentQuestion,
	pages []ocrPageResult,
	llmClient *LLMClient,
	storageDir string,
) error {
	matched := matchQuestionsToPages(ctx, questions, pages, llmClient)

	// 统计部分页 OCR 失败的页码（1-based），用于写入告警原因与 priority_tags，避免漏页静默判 0 分。
	failedPageNums := make([]int, 0)
	for i, p := range pages {
		if !p.OK && p.PageIndex >= 0 {
			failedPageNums = append(failedPageNums, i+1)
		}
	}
	failedPageLabels := make([]string, 0, len(failedPageNums))
	for _, num := range failedPageNums {
		failedPageLabels = append(failedPageLabels, fmt.Sprintf("第%d页", num))
	}
	partialFailedSummary := strings.Join(failedPageLabels, "、")

	// 读取已有单题人工调分、L3 勾选清单与手动页码绑定（仅对未终审 ai_draft 生效，已终审单份复测允许全量重置）。
	type preservedGradeEdit struct {
		teacherAdjusted bool
		finalScore      *float64
		manualPageIdx   *int
		checklistJSON   string
	}
	preserved := make(map[int64]preservedGradeEdit)
	if sub.ReviewStatus != model.StatusTeacherConfirmed {
		if oldRows, qErr := conn.Query(
			`SELECT question_id, teacher_adjusted, final_score, question_page_index, checklist_state_json, verifier_diff_json
			   FROM submission_question_grades WHERE submission_id = ?`,
			sub.ID,
		); qErr == nil {
			for oldRows.Next() {
				var qid int64
				var ta int
				var fs sql.NullFloat64
				var mpi sql.NullInt64
				var chk, diffRaw string
				if oldRows.Scan(&qid, &ta, &fs, &mpi, &chk, &diffRaw) == nil {
					pe := preservedGradeEdit{
						teacherAdjusted: ta != 0,
						checklistJSON:   chk,
					}
					if fs.Valid {
						v := fs.Float64
						pe.finalScore = &v
					}
					// 仅当存在显式手动改判标记 regraded_page 时，才将 question_page_index 视为教师手动绑定页，
					// 避免初评自动分配页码在追加新页或整卷重评时锁死旧页。
					if mpi.Valid {
						var oldDiff map[string]any
						if json.Unmarshal([]byte(diffRaw), &oldDiff) == nil {
							if _, isManual := oldDiff["regraded_page"]; isManual {
								v := int(mpi.Int64)
								pe.manualPageIdx = &v
							}
						}
					}
					if pe.teacherAdjusted || pe.manualPageIdx != nil {
						preserved[qid] = pe
					}
				}
			}
			_ = oldRows.Close()
		}
	}

	// 若某题已有教师手动绑定的页码，在评分前优先按绑定页重新切段与评分，保证页码、正文、得分三者严格一致。
	for idx := range questions {
		pe, ok := preserved[questions[idx].ID]
		if !ok || pe.manualPageIdx == nil {
			continue
		}
		targetPage := *pe.manualPageIdx
		if targetPage < 0 || targetPage >= len(pages) || targetPage == matched[idx].pageArrayIdx {
			continue
		}
		pRes := pages[targetPage]
		_, sl, _ := resolveQuestionSliceOnPage(ctx, questions, idx, pRes.Blocks, pRes.FullText, llmClient, false)
		matched[idx] = matchedQuestionPage{
			pageArrayIdx: targetPage,
			pageIndex:    pRes.PageIndex,
			slice:        sl,
		}
	}

	// Compute all question outcomes (may invoke LLM or crop image) before opening DB transaction.
	type preparedGrade struct {
		questionID int64
		qText      string
		bbox       []float64
		logID      string
		pageIndex  int
		outcome    gradeOutcome
		tier       string
	}
	prepared := make([]preparedGrade, 0, len(questions))

	for idx := range questions {
		q := &questions[idx]
		m := matched[idx]
		pRes := pages[m.pageArrayIdx]
		sec := m.slice
		qText := sec.Text
		bbox := sec.BBox
		SetGradeCurrent(sub.AssignmentID, "", q.QuestionNo)

		out := gradeSingleQuestion(AnalysisContext{
			Ctx:             ctx,
			Conn:            conn,
			LLMClient:       llmClient,
			Question:        q,
			Text:            qText,
			RegionMatched:   sec.Matched,
			Asset:           pRes.Asset,
			BBox:            bbox,
			PageW:           pRes.PageW,
			PageH:           pRes.PageH,
			StorageDir:      storageDir,
			SubmissionID:    sub.ID,
			PageIndex:       m.pageIndex,
			IsRegrade:       false,
			FailedPageNums:  failedPageNums,
			FailedPageLabel: partialFailedSummary,
		})
		// 若本题所在页之后存在 OCR 失败页，强制标记待人工核对，防止跨页续写后半段遗漏未察觉。
		if strings.TrimSpace(qText) != "" && len(failedPageNums) > 0 && m.pageArrayIdx >= 0 {
			laterFailed := make([]string, 0, len(failedPageNums))
			for _, fn := range failedPageNums {
				if fn > m.pageArrayIdx+1 {
					laterFailed = append(laterFailed, fmt.Sprintf("第%d页", fn))
				}
			}
			if len(laterFailed) > 0 {
				out.NeedsAttention = true
				warnMsg := fmt.Sprintf("后续%s OCR 失败，请核对是否存在跨页续写", strings.Join(laterFailed, "、"))
				if strings.TrimSpace(out.AttentionReason) == "" {
					out.AttentionReason = warnMsg
				} else if !strings.Contains(out.AttentionReason, warnMsg) {
					out.AttentionReason = out.AttentionReason + "；" + warnMsg
				}
			}
		}

		storedText := qText
		if strings.TrimSpace(storedText) == "" {
			storedText = ""
		}
		prepared = append(prepared, preparedGrade{
			questionID: q.ID,
			qText:      storedText,
			bbox:       bbox,
			logID:      pRes.LogID,
			pageIndex:  m.pageIndex,
			outcome:    out,
			tier:       q.CapabilityTier,
		})
	}

	// 预先收集旧裁切图路径，待事务提交后回收不再被引用的孤立文件
	var oldCropPaths []string
	if cropRows, cErr := conn.Query(
		`SELECT cropped_diagram_path FROM submission_question_grades WHERE submission_id = ? AND cropped_diagram_path IS NOT NULL AND cropped_diagram_path != ''`,
		sub.ID,
	); cErr == nil {
		for cropRows.Next() {
			var p string
			if cropRows.Scan(&p) == nil && strings.TrimSpace(p) != "" {
				oldCropPaths = append(oldCropPaths, strings.TrimSpace(p))
			}
		}
		_ = cropRows.Close()
	}

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin grading tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.Exec(`DELETE FROM submission_question_grades WHERE submission_id = ?`, sub.ID); err != nil {
		return fmt.Errorf("clear old grades: %w", err)
	}

	summaryItems := make([]submissionGradeSummaryItem, 0, len(prepared))

	for _, pg := range prepared {
		extractedBytes, _ := json.Marshal(map[string]any{
			"ocr_text":   pg.qText,
			"bbox":       pg.bbox,
			"ocr_log_id": pg.logID,
		})
		diffMap := pg.outcome.Diff
		if diffMap == nil {
			diffMap = map[string]any{}
		}
		if len(failedPageNums) > 0 {
			diffMap["partial_ocr_failed_pages"] = failedPageNums
		}
		if pe, ok := preserved[pg.questionID]; ok && pe.manualPageIdx != nil {
			diffMap["regraded_page"] = *pe.manualPageIdx
		}
		diffBytes, _ := json.Marshal(diffMap)
		checklist := pg.outcome.ChecklistState
		if checklist == nil {
			checklist = []model.ChecklistItem{}
		}
		checklistBytes, _ := json.Marshal(checklist)

		needsAttnInt := 0
		if pg.outcome.NeedsAttention {
			needsAttnInt = 1
		}

		var croppedVal any
		if pg.outcome.CroppedDiagramPath != nil {
			croppedVal = *pg.outcome.CroppedDiagramPath
		}
		var pageIdxVal any
		if pg.pageIndex >= 0 {
			pageIdxVal = pg.pageIndex
		}
		var finalScoreVal any
		teacherAdjInt := 0
		if pe, ok := preserved[pg.questionID]; ok {
			if pe.teacherAdjusted && pe.finalScore != nil {
				finalScoreVal = *pe.finalScore
				teacherAdjInt = 1
				if strings.TrimSpace(pe.checklistJSON) != "" && strings.TrimSpace(pe.checklistJSON) != "[]" {
					checklistBytes = []byte(pe.checklistJSON)
				}
			}
		}

		_, err := tx.Exec(
			`INSERT INTO submission_question_grades (
				submission_id, question_id, extracted_content_json, verifier_diff_json,
				checklist_state_json, cropped_diagram_path, ai_draft_score, final_score,
				needs_attention, attention_reason, feedback, teacher_adjusted, question_page_index
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			sub.ID, pg.questionID, string(extractedBytes), string(diffBytes),
			string(checklistBytes), croppedVal, pg.outcome.Score, finalScoreVal,
			needsAttnInt, pg.outcome.AttentionReason, pg.outcome.Feedback, teacherAdjInt, pageIdxVal,
		)
		if err != nil {
			return fmt.Errorf("insert question grade: %w", err)
		}

		summaryItems = append(summaryItems, submissionGradeSummaryItem{
			Score:           pg.outcome.Score,
			NeedsAttention:  pg.outcome.NeedsAttention,
			AttentionReason: pg.outcome.AttentionReason,
			CapabilityTier:  pg.tier,
		})
	}

	summary := computeSubmissionSummary(summaryItems, failedPageNums)
	if err := updateSubmissionSummaryTx(tx, sub.ID, summary, sub.ReviewStatus == model.StatusTeacherConfirmed); err != nil {
		return fmt.Errorf("update submission draft: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit grading tx: %w", err)
	}
	if len(oldCropPaths) > 0 {
		newCropSet := make(map[string]struct{}, len(prepared))
		for _, pg := range prepared {
			if pg.outcome.CroppedDiagramPath != nil {
				if p := strings.TrimSpace(*pg.outcome.CroppedDiagramPath); p != "" {
					newCropSet[p] = struct{}{}
				}
			}
		}
		staleCrops := make([]string, 0, len(oldCropPaths))
		for _, p := range oldCropPaths {
			if _, kept := newCropSet[p]; !kept {
				staleCrops = append(staleCrops, p)
			}
		}
		if len(staleCrops) > 0 {
			CleanupOrphanImages(conn, storageDir, nil, staleCrops)
		}
	}
	return nil
}

func loadAssignmentQuestions(conn *sql.DB, assignmentID int64) ([]model.AssignmentQuestion, error) {
	rows, err := conn.Query(
		`SELECT id, assignment_id, order_index, question_no, title, capability_tier,
		        max_score, reference_image_id, diagram_as_scoring_point, verifier_plugin,
		        verifier_params_json, checklist_items_json, rubric_flags_json, custom_prompt,
		        standard_answer
		   FROM assignment_questions
		  WHERE assignment_id = ?
		  ORDER BY order_index ASC, id ASC`,
		assignmentID,
	)
	if err != nil {
		return nil, fmt.Errorf("query assignment questions: %w", err)
	}
	defer rows.Close()

	var out []model.AssignmentQuestion
	for rows.Next() {
		var q model.AssignmentQuestion
		var refID sql.NullInt64
		var diagInt int
		var plugin sql.NullString
		var paramsRaw, checklistRaw, flagsRaw string
		if err := rows.Scan(
			&q.ID, &q.AssignmentID, &q.OrderIndex, &q.QuestionNo, &q.Title, &q.CapabilityTier,
			&q.MaxScore, &refID, &diagInt, &plugin,
			&paramsRaw, &checklistRaw, &flagsRaw, &q.CustomPrompt, &q.StandardAnswer,
		); err != nil {
			return nil, fmt.Errorf("scan assignment question: %w", err)
		}
		if refID.Valid {
			v := refID.Int64
			q.ReferenceImageID = &v
		}
		q.DiagramAsScoringPoint = diagInt != 0
		if plugin.Valid {
			v := plugin.String
			q.VerifierPlugin = &v
		}
		q.VerifierParams = map[string]any{}
		_ = json.Unmarshal([]byte(paramsRaw), &q.VerifierParams)
		q.ChecklistItems = []model.ChecklistItem{}
		_ = json.Unmarshal([]byte(checklistRaw), &q.ChecklistItems)
		q.RubricFlags = map[string]any{}
		_ = json.Unmarshal([]byte(flagsRaw), &q.RubricFlags)
		out = append(out, q)
	}
	return out, rows.Err()
}

func loadPendingSubmissions(conn *sql.DB, assignmentID int64) ([]model.Submission, error) {
	rows, err := conn.Query(
		`SELECT id, assignment_id, student_no, student_name, page_image_ids_json,
		        review_status, priority_score, priority_tags_json, ai_draft_total,
		        final_total, teacher_comment
		   FROM submissions
		  WHERE assignment_id = ? AND review_status IN (?, ?)
		  ORDER BY id ASC`,
		assignmentID, model.StatusPendingOCR, model.StatusOCRFailed,
	)
	if err != nil {
		return nil, fmt.Errorf("query pending submissions: %w", err)
	}
	defer rows.Close()

	var out []model.Submission
	for rows.Next() {
		var s model.Submission
		var pagesRaw, tagsRaw string
		var finalTotal sql.NullFloat64
		if err := rows.Scan(
			&s.ID, &s.AssignmentID, &s.StudentNo, &s.StudentName, &pagesRaw,
			&s.ReviewStatus, &s.PriorityScore, &tagsRaw, &s.AIDraftTotal,
			&finalTotal, &s.TeacherComment,
		); err != nil {
			return nil, fmt.Errorf("scan pending submission: %w", err)
		}
		_ = json.Unmarshal([]byte(pagesRaw), &s.PageImageIDs)
		_ = json.Unmarshal([]byte(tagsRaw), &s.PriorityTags)
		if finalTotal.Valid {
			v := finalTotal.Float64
			s.FinalTotal = &v
		}
		out = append(out, s)
	}
	return out, rows.Err()
}
