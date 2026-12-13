package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"smartgrader/backend/internal/applog"
	"smartgrader/backend/internal/config"
	"smartgrader/backend/internal/model"
)

// LLMMode represents the semantic LLM deployment mode.
type LLMMode string

const (
	LLMModeLocal LLMMode = "local"
)

// LLMConfig holds connection and inference parameters for LLMClient.
type LLMConfig struct {
	Mode                LLMMode
	BaseURL             string
	APIKey              string
	ModelName           string
	AnalyzeRubricPrompt string
	TimeoutSeconds      float64
	MaxTokens           int
	MaxRetries          int
	RetryBackoffBase    time.Duration
	Temperature         float64
}

func (c LLMConfig) withDefaults() LLMConfig {
	if c.Mode == "" {
		c.Mode = LLMModeLocal
	}
	if strings.TrimSpace(c.BaseURL) == "" {
		c.BaseURL = config.DefaultLLMAPIBaseURL
	}
	if c.TimeoutSeconds <= 0 {
		c.TimeoutSeconds = config.DefaultLLMTimeoutSeconds
	}
	if c.MaxTokens <= 0 {
		c.MaxTokens = config.DefaultLLMMaxTokens
	}
	if c.MaxRetries <= 0 {
		c.MaxRetries = 2
	}
	if c.RetryBackoffBase <= 0 {
		c.RetryBackoffBase = 200 * time.Millisecond
	}
	return c
}

// EndpointURL returns the normalized POST /chat/completions endpoint URL.
func (c LLMConfig) EndpointURL() string {
	base := NormalizeOpenAIBaseURL(c.BaseURL)
	if strings.HasSuffix(base, "/chat/completions") {
		return base
	}
	return base + "/chat/completions"
}

// ModelsURL returns the normalized GET /models URL for health checks.
func (c LLMConfig) ModelsURL() string {
	base := NormalizeOpenAIBaseURL(c.BaseURL)
	return base + "/models"
}

// BuildHeaders constructs OpenAI-compatible HTTP headers.
func (c LLMConfig) BuildHeaders() http.Header {
	h := http.Header{}
	h.Set("Content-Type", "application/json")
	if key := strings.TrimSpace(c.APIKey); key != "" {
		h.Set("Authorization", "Bearer "+key)
	}
	return h
}

// LLMClient calls an OpenAI-compatible semantic LLM for L1 short-answer refinement.
type LLMClient struct {
	Config     LLMConfig
	httpClient *http.Client
}

// NewLLMClient creates a new LLMClient with optional injected *http.Client.
func NewLLMClient(cfg LLMConfig, httpClient *http.Client) *LLMClient {
	cfg = cfg.withDefaults()
	hc := httpClient
	if hc == nil {
		hc = NewOutboundHTTPClient(time.Duration(cfg.TimeoutSeconds * float64(time.Second)))
	}
	return &LLMClient{Config: cfg, httpClient: hc}
}

// discoverFirstModel queries GET /models when ModelName is empty so a newly deployed
// local LM Studio instance works automatically without a hardcoded model name.
func (c *LLMClient) resolveModelName(ctx context.Context) string {
	if m := strings.TrimSpace(c.Config.ModelName); m != "" {
		return m
	}
	modelsURL := c.Config.ModelsURL()
	cacheKey := modelProbeCacheKey(modelsURL, c.Config.APIKey)
	if cached, ok := getCachedModelProbe(cacheKey); ok {
		return cached
	}
	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, modelsURL, nil)
	if err != nil {
		return ""
	}
	req.Header = c.Config.BuildHeaders()
	resp, err := c.httpClient.Do(req)
	if err != nil {
		applog.Warn("llm", "未配置模型名称且自动探测 /models 失败", DiagnoseConnectError(modelsURL, err))
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return ""
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	var mResp struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if json.Unmarshal(body, &mResp) == nil && len(mResp.Data) > 0 && strings.TrimSpace(mResp.Data[0].ID) != "" {
		picked := strings.TrimSpace(mResp.Data[0].ID)
		setCachedModelProbe(cacheKey, picked)
		applog.Info("llm", fmt.Sprintf("未指定模型名，已自动选用本地已加载模型: %s", picked), modelsURL)
		return picked
	}
	return ""
}

var jsonFenceRe = regexp.MustCompile("(?s)```(?:json)?\\s*(\\{.*?\\})\\s*```")

// buildChecklistPromptSection 把题目采分核查清单拼入用户提示词：逐项 label/desc/分值，
// 要求模型按清单原文逐项填写命中/漏掉，实现新增题目按自身要求严谨判分。
func buildChecklistPromptSection(items []model.ChecklistItem) string {
	if len(items) == 0 {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("\n采分点清单（逐项判断作答命中与否，命中的写入 matched_dimensions、漏掉的写入 missed_dimensions，均用 label 原文）：\n")
	seq := 0
	for _, item := range items {
		label := strings.TrimSpace(item.Label)
		if label == "" {
			continue
		}
		seq++
		fmt.Fprintf(&sb, "%d. %s", seq, label)
		if desc := strings.TrimSpace(item.Desc); desc != "" {
			fmt.Fprintf(&sb, "（%s）", truncateStr(desc, 120))
		}
		if item.Points > 0 {
			fmt.Fprintf(&sb, "，%g 分", item.Points)
		}
		sb.WriteString("\n")
	}
	if seq == 0 {
		return ""
	}
	return sb.String()
}

func extractJSONObject(content string) (map[string]any, error) {
	text := stripThinkBlocks(content)
	if text == "" {
		return nil, fmt.Errorf("模型输出不含 JSON 对象：%s", truncateStr(content, 120))
	}
	// 1. Prefer the last valid JSON object inside markdown fences (handles draft + final blocks).
	if matches := jsonFenceRe.FindAllStringSubmatch(text, -1); len(matches) > 0 {
		for i := len(matches) - 1; i >= 0; i-- {
			var parsed map[string]any
			if json.Unmarshal([]byte(matches[i][1]), &parsed) == nil && parsed != nil {
				return parsed, nil
			}
		}
	}
	// 2. Scan balanced { ... } top-level spans (ignoring braces inside JSON strings) and pick the last valid one.
	candidates := extractBalancedJSONObjects(text)
	for i := len(candidates) - 1; i >= 0; i-- {
		var parsed map[string]any
		if json.Unmarshal([]byte(candidates[i]), &parsed) == nil && parsed != nil {
			return parsed, nil
		}
	}
	// 3. Fallback: first '{' to last '}'
	start := strings.Index(text, "{")
	end := strings.LastIndex(text, "}")
	if start == -1 || end <= start {
		return nil, fmt.Errorf("模型输出不含 JSON 对象：%s", truncateStr(content, 120))
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(text[start:end+1]), &parsed); err != nil {
		return nil, fmt.Errorf("模型输出 JSON 解析失败：%w", err)
	}
	return parsed, nil
}

// extractBalancedJSONObjects collects top-level balanced {...} substrings while respecting JSON string quoting.
func extractBalancedJSONObjects(s string) []string {
	var out []string
	depth := 0
	start := -1
	inStr := false
	escaped := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if inStr {
			if escaped {
				escaped = false
			} else if ch == '\\' {
				escaped = true
			} else if ch == '"' {
				inStr = false
			}
			continue
		}
		switch ch {
		case '"':
			if depth > 0 {
				inStr = true
			}
		case '{':
			if depth == 0 {
				start = i
			}
			depth++
		case '}':
			if depth > 0 {
				depth--
				if depth == 0 && start >= 0 {
					out = append(out, s[start:i+1])
					start = -1
				}
			}
		}
	}
	return out
}

// DimensionScore 表示 LLM 对单个采分维度给出的精细判定（支持 hit/partial/miss 与实际得分）。
type DimensionScore struct {
	Label        string  `json:"label"`
	Status       string  `json:"status"`
	EarnedPoints float64 `json:"earned_points"`
}

// llmRefineResult 是 LLM 语义精修结果：精修分数、反馈、降级/相关性标记、
// 命中/漏掉维度、可选细粒度维度分值、错因标签与 OCR 截断标志。
type llmRefineResult struct {
	Score           float64
	Feedback        string
	Degraded        bool
	Relevant        bool
	Uncertain       bool
	Matched         []string
	Missed          []string
	DimensionScores []DimensionScore
	ErrorTags       []string
	OCRTruncated    bool
}

// RefineL1Text refines an L1 text question's baseline score and feedback via the configured LLM.
// checklistItems 为题目采分核查清单：逐项写入提示词，令模型按题目自身要求严谨判分。
// On any error in local mode, it gracefully degrades to the baseline (Degraded=true).
func (c *LLMClient) RefineL1Text(
	ctx context.Context,
	questionTitle string,
	customPrompt string,
	standardAnswer string,
	ocrText string,
	baseScore float64,
	maxScore float64,
	baseFeedback string,
	checklistItems []model.ChecklistItem,
) llmRefineResult {
	coType := ClassifyCOQuestion(&model.AssignmentQuestion{
		Title:          questionTitle,
		StandardAnswer: standardAnswer,
		ChecklistItems: checklistItems,
		CapabilityTier: model.TierL1Text,
	}).QuestionType
	return c.RefineL1TextWithCOType(
		ctx, coType, questionTitle, customPrompt, standardAnswer, ocrText,
		baseScore, maxScore, baseFeedback, checklistItems,
	)
}

// RefineL1TextWithCOType 按指定的计组细分题型构造自适应系统提示词并执行 L1 语义精修。
func (c *LLMClient) RefineL1TextWithCOType(
	ctx context.Context,
	coType COQuestionType,
	questionTitle string,
	customPrompt string,
	standardAnswer string,
	ocrText string,
	baseScore float64,
	maxScore float64,
	baseFeedback string,
	checklistItems []model.ChecklistItem,
) llmRefineResult {
	if c == nil {
		return llmRefineResult{Score: baseScore, Feedback: baseFeedback, Relevant: true}
	}

	customSection := ""
	if trimmed := strings.TrimSpace(customPrompt); trimmed != "" {
		customSection = "\n教师补充评分要求：" + trimmed
	}
	standardSection := ""
	if trimmed := strings.TrimSpace(standardAnswer); trimmed != "" {
		standardSection = "\n标准答案：\n" + truncateStr(standardAnswer, 1000)
	}
	checklistSection := buildChecklistPromptSection(checklistItems)
	const maxOCRRunes = 2000
	ocrTruncated := utf8.RuneCountInString(ocrText) > maxOCRRunes
	// 不向 LLM 注入机械关键词 baseScore，避免锚定偏差；由模型结合题干、标准答案与采分点清单独立语义判分。
	userPrompt := fmt.Sprintf(
		"题目：%s\n满分：%g%s%s%s\n学生作答：\n%s",
		questionTitle, maxScore, customSection, standardSection, checklistSection, truncateStr(ocrText, maxOCRRunes),
	)

	sysPrompt := buildL1RefineSystemPrompt(coType)
	parsed, ok := c.chatJSON(ctx, sysPrompt, userPrompt)
	if !ok {
		// 降级兜底保留基准分时必须保持 Relevant=true，避免上游误判为答非所问清零。
		return llmRefineResult{
			Score:        baseScore,
			Feedback:     baseFeedback,
			Degraded:     true,
			Relevant:     true,
			OCRTruncated: ocrTruncated,
		}
	}

	relevant := true
	if rawRel, exists := parsed["relevant"]; exists && rawRel != nil {
		relevant = parseTolerantBool(rawRel)
	}
	score := baseScore
	rawScore, hasScore := parsed["score"]
	if relevant {
		s, validScore := parseStrictScore(rawScore)
		if !hasScore || !validScore {
			applog.Warn("llm", "L1 语义精修响应缺少合法 score 字段，已降级保留基准分", "")
			return llmRefineResult{
				Score:        baseScore,
				Feedback:     baseFeedback,
				Degraded:     true,
				Relevant:     true,
				OCRTruncated: ocrTruncated,
			}
		}
		s = math.Round(s*10) / 10
		if s < 0 {
			s = 0
		}
		if maxScore > 0 && s > maxScore {
			s = maxScore
		}
		score = s
	} else {
		score = 0
	}

	feedback := baseFeedback
	if fb, ok := parsed["feedback"].(string); ok && strings.TrimSpace(fb) != "" {
		feedback = strings.TrimSpace(fb)
	}

	uncertain := false
	if rawUnc, exists := parsed["uncertain"]; exists && rawUnc != nil {
		uncertain = parseTolerantBool(rawUnc)
	}

	// 解析可选错因标签（去空去重）
	var errorTags []string
	if rawTags := asStringSlice(parsed["error_tags"]); len(rawTags) > 0 {
		seenTag := make(map[string]bool, len(rawTags))
		for _, tg := range rawTags {
			tg = strings.TrimSpace(tg)
			if tg == "" || seenTag[tg] {
				continue
			}
			seenTag[tg] = true
			errorTags = append(errorTags, tg)
		}
	}

	// 解析可选细粒度维度分值（支持 hit|partial|miss 与 earned_points）
	var dimScores []DimensionScore
	if rawDS, ok := parsed["dimension_scores"].([]any); ok && len(rawDS) > 0 {
		for _, item := range rawDS {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			label := strings.TrimSpace(fmt.Sprint(m["label"]))
			if label == "" || label == "<nil>" {
				continue
			}
			st := strings.ToLower(strings.TrimSpace(fmt.Sprint(m["status"])))
			switch st {
			case ScorePointHit, ScorePointPartial, ScorePointMiss:
			default:
				st = ScorePointMiss
			}
			earned := safeFloat(m["earned_points"], 0)
			if math.IsNaN(earned) || math.IsInf(earned, 0) || earned < 0 {
				earned = 0
			}
			earned = math.Round(earned*10) / 10
			dimScores = append(dimScores, DimensionScore{
				Label:        label,
				Status:       st,
				EarnedPoints: earned,
			})
		}
	}

	return llmRefineResult{
		Score:           score,
		Feedback:        feedback,
		Relevant:        relevant,
		Uncertain:       uncertain,
		Matched:         asStringSlice(parsed["matched_dimensions"]),
		Missed:          asStringSlice(parsed["missed_dimensions"]),
		DimensionScores: dimScores,
		ErrorTags:       errorTags,
		OCRTruncated:    ocrTruncated,
	}
}

// chatJSON 发送 system+user 消息（userContent 可为字符串或多模态片段数组），
// 解析回复中的合法 JSON 对象；支持网络/5xx 指数退避重试与 JSON 格式纠错重试，任一步最终失败返回 ok=false。
func (c *LLMClient) chatJSON(ctx context.Context, systemPrompt string, userContent any) (map[string]any, bool) {
	modelName := c.resolveModelName(ctx)
	endpoint := c.Config.EndpointURL()
	baseMessages := []map[string]any{
		{"role": "system", "content": systemPrompt},
		{"role": "user", "content": userContent},
	}
	messages := baseMessages
	maxRetries := c.Config.MaxRetries
	if maxRetries < 0 {
		maxRetries = 0
	}
	formatRetried := false

	for attempt := 0; attempt <= maxRetries; attempt++ {
		payload := map[string]any{
			"model":       modelName,
			"messages":    messages,
			"temperature": c.Config.Temperature,
			"max_tokens":  c.Config.MaxTokens,
			"stream":      false,
		}
		bodyBytes, err := json.Marshal(payload)
		if err != nil {
			applog.Error("llm", "序列化大模型请求失败", err.Error())
			return nil, false
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
		if err != nil {
			applog.Error("llm", "构造大模型请求失败", err.Error())
			return nil, false
		}
		req.Header = c.Config.BuildHeaders()

		start := time.Now()
		resp, err := c.httpClient.Do(req)
		if err != nil {
			applog.Error("llm", fmt.Sprintf("调用大模型失败 (attempt=%d, model=%s, 耗时=%dms)", attempt+1, modelName, time.Since(start).Milliseconds()), DiagnoseConnectError(endpoint, err))
			if attempt < maxRetries && ctx.Err() == nil {
				if sleepBackoff(ctx, c.Config.RetryBackoffBase, attempt) != nil {
					return nil, false
				}
				continue
			}
			return nil, false
		}

		respBytes, readErr := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
		_ = resp.Body.Close()
		if readErr != nil || resp.StatusCode == http.StatusTooManyRequests || (resp.StatusCode >= 500 && resp.StatusCode <= 599) {
			applog.Error("llm", fmt.Sprintf("大模型返回异常 HTTP %d (attempt=%d, model=%s, 耗时=%dms)", resp.StatusCode, attempt+1, modelName, time.Since(start).Milliseconds()), truncateStr(string(respBytes), 300))
			if attempt < maxRetries && ctx.Err() == nil {
				if sleepBackoff(ctx, c.Config.RetryBackoffBase, attempt) != nil {
					return nil, false
				}
				continue
			}
			return nil, false
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			applog.Error("llm", fmt.Sprintf("大模型返回异常 HTTP %d (model=%s, 耗时=%dms)", resp.StatusCode, modelName, time.Since(start).Milliseconds()), truncateStr(string(respBytes), 300))
			return nil, false
		}
		var chatResp struct {
			Choices []struct {
				Message struct {
					Content any `json:"content"`
				} `json:"message"`
			} `json:"choices"`
		}
		if err := json.Unmarshal(respBytes, &chatResp); err != nil || len(chatResp.Choices) == 0 {
			applog.Error("llm", "大模型响应 JSON 结构异常", truncateStr(string(respBytes), 240))
			return nil, false
		}
		content := extractOpenAIMessageText(chatResp.Choices[0].Message.Content)
		parsed, err := extractJSONObject(content)
		if err != nil {
			applog.Warn("llm", fmt.Sprintf("大模型回复未包含有效 JSON (attempt=%d)", attempt+1), err.Error())
			if !formatRetried && attempt < maxRetries && ctx.Err() == nil {
				formatRetried = true
				messages = append(append([]map[string]any{}, baseMessages...),
					map[string]any{"role": "assistant", "content": truncateStr(content, 1000)},
					map[string]any{"role": "user", "content": "你上一次的回复不是合法 JSON。请严格只输出一个合法 JSON 对象，不要包含 Markdown 代码块、解释文字或思考过程。"},
				)
				continue
			}
			return nil, false
		}
		applog.Info("llm", fmt.Sprintf("大模型调用成功 (model=%s, 耗时=%dms)", modelName, time.Since(start).Milliseconds()), endpoint)
		return parsed, true
	}
	return nil, false
}

// RubricAnalysisInput 是一键 AI 分析采分点的输入：题目、满分、标准答案、
// 教师补充要求、现有清单（可优化）与选填的标准参考图字节（多模态分析）。
type RubricAnalysisInput struct {
	QuestionNo     string
	Title          string
	CapabilityTier string
	MaxScore       float64
	CustomPrompt   string
	StandardAnswer string
	CurrentItems   []model.ChecklistItem
	ImageBytes     []byte
}

// defaultChecklistMode 按题型给出清单缺省核查方式。
func defaultChecklistMode(tier string) string {
	switch tier {
	case model.TierL2BinaryVertical, model.TierL1DiagramCalc:
		return "code_verify"
	case model.TierL3CircuitDrawing:
		return "human_visual"
	default:
		return "l1_semantic"
	}
}

// AnalyzeChecklist 由题目内容与（可选）标准参考图一键推导采分核查清单：
// 分值按比例归一到满分、核查方式校验、生成 a1..an 稳定 ID；
// LLM 不可用或输出异常时回退题型预置清单（degraded=true）供人工调整。
func (c *LLMClient) AnalyzeChecklist(ctx context.Context, in RubricAnalysisInput) ([]model.ChecklistItem, string, bool) {
	preset := func() ([]model.ChecklistItem, string) {
		items, _ := ReverseEngineerRubricFromTier(in.CapabilityTier)["checklist_items"].([]model.ChecklistItem)
		if items == nil {
			items = []model.ChecklistItem{}
		}
		return items, "LLM 语义分析不可用，已用题型预置清单兜底，请人工调整分值与核查方式。"
	}
	if c == nil {
		items, note := preset()
		return items, note, true
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "题号：%s\n题目：%s\n题型：%s\n满分：%g\n", in.QuestionNo, in.Title, in.CapabilityTier, in.MaxScore)
	if trimmed := strings.TrimSpace(in.CustomPrompt); trimmed != "" {
		fmt.Fprintf(&sb, "教师补充评分要求：%s\n", trimmed)
	}
	if trimmed := strings.TrimSpace(in.StandardAnswer); trimmed != "" {
		fmt.Fprintf(&sb, "标准答案：\n%s\n", truncateStr(trimmed, 1200))
	}
	if len(in.CurrentItems) > 0 {
		sb.WriteString("现有清单（可优化或合并，勿照抄）：\n")
		for _, it := range in.CurrentItems {
			fmt.Fprintf(&sb, "- %s（%g 分）\n", it.Label, it.Points)
		}
	}
	userText := sb.String()

	var userContent any = userText
	if len(in.ImageBytes) > 0 {
		imgPayload := in.ImageBytes
		if jpegBytes, _, _, err := PrepareVisionJPEG(in.ImageBytes, 1536, 88); err == nil && len(jpegBytes) > 0 {
			imgPayload = jpegBytes
		}
		userContent = []map[string]any{
			{"type": "text", "text": userText},
			{"type": "image_url", "image_url": map[string]string{
				"url": encodeImageDataURL(imgPayload),
			}},
		}
	}

	coType := ClassifyCOQuestion(&model.AssignmentQuestion{
		Title:          in.Title,
		CapabilityTier: in.CapabilityTier,
		StandardAnswer: in.StandardAnswer,
		ChecklistItems: in.CurrentItems,
	}).QuestionType
	sysPrompt := buildAnalyzeChecklistSystemPrompt(coType, c.Config.AnalyzeRubricPrompt)

	parsed, ok := c.chatJSON(ctx, sysPrompt, userContent)
	if !ok {
		items, note := preset()
		return items, note, true
	}
	list, _ := parsed["checklist_items"].([]any)
	if len(list) == 0 {
		items, note := preset()
		return items, note, true
	}

	items := make([]model.ChecklistItem, 0, len(list))
	for _, raw := range list {
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		label := strings.TrimSpace(fmt.Sprint(m["label"]))
		if label == "" || label == "<nil>" {
			continue
		}
		desc, _ := m["desc"].(string)
		points := safeFloat(m["points"], 0)
		mode, _ := m["mode"].(string)
		items = append(items, model.ChecklistItem{
			ID:     fmt.Sprintf("a%d", len(items)+1),
			Label:  label,
			Desc:   strings.TrimSpace(desc),
			Points: points,
			Mode:   strings.TrimSpace(mode),
		})
	}
	if len(items) == 0 {
		presetItems, note := preset()
		return presetItems, note, true
	}

	// 分值归一：先对 <= 0 的原始分值以均分兜底，再求和按比例缩放到满分，
	// 末项吸收舍入尾差，保证每项 Points > 0 且合计精确等于 round1(MaxScore)。
	fallback := 0.5
	if in.MaxScore > 0 {
		fallback = math.Round(in.MaxScore/float64(len(items))*10) / 10
		if fallback <= 0 {
			fallback = 0.1
		}
	}
	sum := 0.0
	for i := range items {
		if items[i].Points <= 0 {
			items[i].Points = fallback
		}
		sum += items[i].Points
	}

	if in.MaxScore > 0 {
		targetTotal := math.Round(in.MaxScore*10) / 10
		if targetTotal <= 0 {
			targetTotal = math.Round(in.MaxScore*100) / 100
		}
		scale := 1.0
		if sum > 0 {
			scale = targetTotal / sum
		}
		prefixSum := 0.0
		for i := 0; i < len(items)-1; i++ {
			pts := math.Round(items[i].Points*scale*10) / 10
			if pts <= 0 {
				pts = 0.1
			}
			items[i].Points = pts
			prefixSum = math.Round((prefixSum+pts)*10) / 10
		}
		last := len(items) - 1
		rem := math.Round((targetTotal-prefixSum)*10) / 10
		if rem > 0 {
			items[last].Points = rem
		} else if targetTotal >= float64(len(items))*0.1 {
			items[last].Points = 0.1
			excess := math.Round((prefixSum+0.1-targetTotal)*10) / 10
			for excess > 0 {
				reduced := false
				for i := last - 1; i >= 0 && excess > 0; i-- {
					if items[i].Points > 0.1 {
						step := math.Round(math.Min(excess, items[i].Points-0.1)*10) / 10
						if step > 0 {
							items[i].Points = math.Round((items[i].Points-step)*10) / 10
							excess = math.Round((excess-step)*10) / 10
							reduced = true
						}
					}
				}
				if !reduced {
					break
				}
			}
		} else {
			even := targetTotal / float64(len(items))
			for i := range items {
				items[i].Points = even
			}
		}
	} else {
		for i := range items {
			pts := math.Round(items[i].Points*10) / 10
			if pts <= 0 {
				pts = fallback
			}
			items[i].Points = pts
		}
	}

	for i := range items {
		if !validChecklistMode(items[i].Mode) {
			items[i].Mode = defaultChecklistMode(in.CapabilityTier)
		}
	}
	note, _ := parsed["note"].(string)
	if strings.TrimSpace(note) == "" {
		note = "已按题目内容与标准答案推导出采分核查清单，请人工复核分值。"
	}
	return items, strings.TrimSpace(note), false
}

func validChecklistMode(mode string) bool {
	switch mode {
	case "ai_precheck", "human_visual", "code_verify", "l1_semantic":
		return true
	}
	return false
}

// encodeImageDataURL 按字节魔数自动探测图片 MIME 类型生成 data URL，避免回退原始 PNG/WebP 时错贴 image/jpeg 头。
func encodeImageDataURL(raw []byte) string {
	mimeType := http.DetectContentType(raw)
	if !strings.HasPrefix(mimeType, "image/") {
		mimeType = "image/jpeg"
	}
	return "data:" + mimeType + ";base64," + base64.StdEncoding.EncodeToString(raw)
}

// SplitQuestionsText 在零锚点多题整页 OCR 文本时，调用一次轻量 LLM 按题号结构化拆分各题作答文本。
func (c *LLMClient) SplitQuestionsText(ctx context.Context, questions []model.AssignmentQuestion, fullText string) (map[int]string, bool) {
	if c == nil || len(questions) < 2 || strings.TrimSpace(fullText) == "" {
		return nil, false
	}
	var sb strings.Builder
	sb.WriteString("题目列表：\n")
	for i, q := range questions {
		fmt.Fprintf(&sb, "- index=%d, 题号=%s, 题目=%s\n", i, q.QuestionNo, truncateStr(q.Title, 80))
	}
	sb.WriteString("\n整页 OCR 文本：\n")
	sb.WriteString(truncateStr(fullText, 3000))

	sysPrompt := "你是作业版面切段助手。请将学生整页 OCR 文本按题目列表拆分为每道题对应的作答片段（原样摘录，不要编造内容，未作答的题留空字符串）。" +
		`只输出一个 JSON 对象：{"segments": {"0": "第0题作答文本", "1": "第1题作答文本"}}，key 为题目的 index 字符串。`
	parsed, ok := c.chatJSON(ctx, sysPrompt, sb.String())
	if !ok {
		return nil, false
	}
	segsRaw, ok := parsed["segments"].(map[string]any)
	if !ok || len(segsRaw) == 0 {
		return nil, false
	}
	out := make(map[int]string, len(questions))
	nonEmpty := 0
	for i := range questions {
		if v, exists := segsRaw[fmt.Sprintf("%d", i)]; exists {
			if s, ok := v.(string); ok {
				s = strings.TrimSpace(s)
				out[i] = s
				if s != "" {
					nonEmpty++
				}
			}
		}
	}
	return out, nonEmpty > 0
}

// CacheDirectMapExtract 是 LLM 从手写 OCR 文本中抽取的 Cache 直接映射结构化字段。
const (
	extractDefaultMaxOCRRunes = 2000
	extractL2MaxOCRRunes      = 2500
)

// detectExtractOCRTruncation 检查传入 Stage-2 提取器的 OCR 文本是否超过截断阈值并记录告警日志。
func detectExtractOCRTruncation(extractorName, ocrText string, maxRunes int) bool {
	if utf8.RuneCountInString(ocrText) > maxRunes {
		applog.Warn("llm", fmt.Sprintf("%s 输入 OCR 文本超过 %d 字已截断", extractorName, maxRunes), "")
		return true
	}
	return false
}

type CacheDirectMapExtract struct {
	TagBits       *int
	IndexBits     *int
	OffsetBits    *int
	TagEntryBits  *int
	TotalCapacity string
	OCRTruncated  bool
}

// ExtractCacheDirectMap 使用 LLM 将手写 Cache 直接映射题 OCR 文本抽取为标准结构化字段，
// 供确定性 Go 验算器精确算分。
func (c *LLMClient) ExtractCacheDirectMap(ctx context.Context, q *model.AssignmentQuestion, ocrText string) (*CacheDirectMapExtract, bool) {
	if c == nil || strings.TrimSpace(ocrText) == "" {
		return nil, false
	}
	title := ""
	if q != nil {
		title = q.Title
	}
	sysPrompt := "你是《计算机组成原理》Cache 直接映射题结构化抽取助手。请从学生手写 OCR 文本中如实抽取学生写出的最终数值（不要替学生纠错或补算）：" +
		"tag_bits（主存字块标记/主存标记/Tag位数，整数或null）、index_bits（Cache字块标记/行号/Index位数，整数或null）、" +
		"offset_bits（字块内地址/块内偏移/Offset位数，整数或null）、tag_entry_bits（每行标记项总位数，取等号右侧最终值，整数或null）、" +
		"total_capacity（Cache总容量最终值字符串，如 \"148K位\" 或 \"148Kb\"，取等号右侧最终结果，未写留空）。" +
		`只输出一个 JSON 对象：{"tag_bits": 18, "index_bits": 10, "offset_bits": 4, "tag_entry_bits": 20, "total_capacity": "148K位"}。`
	ocrTruncated := detectExtractOCRTruncation("ExtractCacheDirectMap", ocrText, extractDefaultMaxOCRRunes)
	userPrompt := fmt.Sprintf("题目：%s\n学生作答 OCR：\n%s", truncateStr(title, 200), truncateStr(ocrText, extractDefaultMaxOCRRunes))
	parsed, ok := c.chatJSON(ctx, sysPrompt, userPrompt)
	if !ok {
		return &CacheDirectMapExtract{OCRTruncated: ocrTruncated}, false
	}
	ext := &CacheDirectMapExtract{OCRTruncated: ocrTruncated}
	hasAny := false
	if v, exists := parsed["tag_bits"]; exists && v != nil {
		n := safeInt(v, -1)
		if n > 0 {
			ext.TagBits = &n
			hasAny = true
		}
	}
	if v, exists := parsed["index_bits"]; exists && v != nil {
		n := safeInt(v, -1)
		if n > 0 {
			ext.IndexBits = &n
			hasAny = true
		}
	}
	if v, exists := parsed["offset_bits"]; exists && v != nil {
		n := safeInt(v, -1)
		if n > 0 {
			ext.OffsetBits = &n
			hasAny = true
		}
	}
	if v, exists := parsed["tag_entry_bits"]; exists && v != nil {
		n := safeInt(v, -1)
		if n > 0 {
			ext.TagEntryBits = &n
			hasAny = true
		}
	}
	if s, ok := parsed["total_capacity"].(string); ok && strings.TrimSpace(s) != "" {
		ext.TotalCapacity = strings.TrimSpace(s)
		hasAny = true
	}
	return ext, hasAny
}

// L2VerticalExtract 是 LLM 从手写竖式 OCR 文本中抽取的结构化步骤与最终结果。
type L2VerticalExtract struct {
	Steps         []map[string]any
	FinalSignBit  string
	FinalProduct  string
	FinalQuotient string
	OCRUncertain  bool // 若 LLM 将二进制串输出为 JSON 数值（float64），可能丢失前导/尾随零，置为 true
	OCRTruncated  bool // 若输入 OCR 文本超过截断阈值，置为 true 供上层持久化到 analysis_profile.ocr_truncated
}

// ExtractL2VerticalSteps 使用 LLM 将多行手写二进制竖式（原码一位乘 / 补码 Booth 乘 / 恢复余数法除法）
// 抽取为标准 JSON 步骤表，再交由确定性 Go 验算器精确判定每步对错。
func (c *LLMClient) ExtractL2VerticalSteps(ctx context.Context, pluginID string, q *model.AssignmentQuestion, ocrText string) (*L2VerticalExtract, bool) {
	if c == nil || strings.TrimSpace(ocrText) == "" {
		return nil, false
	}
	title := ""
	if q != nil {
		title = q.Title
	}
	var sysPrompt string
	switch pluginID {
	case "sign_mag_mul":
		sysPrompt = "你是《计算机组成原理》原码一位乘手写竖式抽取助手。请如实抽取学生每轮竖式计算结果（不要替学生纠错，含该轮逻辑右移丢弃的乘数末位 dropped_bit）：" +
			`只输出一个 JSON 对象：{"steps": [{"step": 1, "operation": "+X或+0", "sum_after_add": "二进制串", "shifted_partial_product": "右移后部分积高位二进制串", "shifted_multiplier_low": "右移后乘数低位二进制串", "dropped_bit": "0或1或空"}], "final_sign_bit": "0或1或空", "final_product": "+0.xxxx或-0.xxxx或空"}。`
	case "booth_mul":
		sysPrompt = "你是《计算机组成原理》补码 Booth 一位乘手写竖式抽取助手。请如实抽取学生每步计算结果（不要替学生纠错；注意第 n+1 步只加减不右移，step n+1 does not shift right）：" +
			`只输出一个 JSON 对象：{"steps": [{"step": 1, "after_step_p": "本步完成后的部分积二进制串", "after_step_q": "本步完成后的乘数寄存器二进制串"}], "final_product": "+0.xxxx或-0.xxxx或补码串或空"}。`
	case "restoring_div":
		sysPrompt = "你是《计算机组成原理》原码恢复/加减交替除法手写竖式抽取助手。请如实抽取学生每步商位与余数（不要替学生纠错；step 从 0 开始，step=0 为初减 |X|-|Y| 判溢出步，step=1..n 为各小数商位步）：" +
			`只输出一个 JSON 对象：{"steps": [{"step": 0, "quotient_bit": "0", "remainder": "二进制余数串"}, {"step": 1, "quotient_bit": "0或1", "remainder": "二进制余数串"}], "final_quotient": "+0.xxxx或-0.xxxx或空"}。`
	default:
		return nil, false
	}
	ocrTruncated := detectExtractOCRTruncation("ExtractL2VerticalSteps", ocrText, extractL2MaxOCRRunes)
	userPrompt := fmt.Sprintf("题目：%s\n学生手写竖式 OCR：\n%s", truncateStr(title, 200), truncateStr(ocrText, extractL2MaxOCRRunes))
	parsed, ok := c.chatJSON(ctx, sysPrompt, userPrompt)
	if !ok {
		return &L2VerticalExtract{OCRTruncated: ocrTruncated}, false
	}
	stringifyScalar := func(v any) (string, bool) {
		switch t := v.(type) {
		case string:
			return strings.TrimSpace(t), true
		case float64:
			return strings.TrimSpace(strconv.FormatFloat(t, 'f', -1, 64)), true
		case int:
			return strconv.Itoa(t), true
		case int64:
			return strconv.FormatInt(t, 10), true
		case json.Number:
			return strings.TrimSpace(t.String()), true
		default:
			return "", false
		}
	}
	stepStringFields := []string{
		"quotient_bit", "remainder", "after_step_p", "after_step_q",
		"operation", "sum_after_add", "shifted_partial_product",
		"shifted_multiplier_low", "dropped_bit", "multiplier_bit",
	}
	ext := &L2VerticalExtract{OCRTruncated: ocrTruncated}
	if rawSteps, ok := parsed["steps"].([]any); ok {
		for _, item := range rawSteps {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			rawStep, hasStep := m["step"]
			if !hasStep {
				continue
			}
			sStep, ok := stringifyScalar(rawStep)
			if !ok {
				continue
			}
			fStep, err := strconv.ParseFloat(sStep, 64)
			if err != nil || math.IsNaN(fStep) || math.IsInf(fStep, 0) {
				continue
			}
			cleaned := make(map[string]any, len(stepStringFields)+2)
			cleaned["step"] = int(fStep)
			stepUncertain := false
			for _, f := range stepStringFields {
				if rawVal, exists := m[f]; exists && rawVal != nil {
					if _, isFloat := rawVal.(float64); isFloat {
						// JSON 数值反序列化为 float64 会丢失二进制串前导零/尾随零，标记 ocr_uncertain
						stepUncertain = true
						ext.OCRUncertain = true
					}
					if s, ok := stringifyScalar(rawVal); ok {
						cleaned[f] = s
					}
				}
			}
			if stepUncertain {
				cleaned["ocr_uncertain"] = true
			}
			ext.Steps = append(ext.Steps, cleaned)
		}
	}
	if rawVal, exists := parsed["final_sign_bit"]; exists && rawVal != nil {
		if _, isFloat := rawVal.(float64); isFloat {
			ext.OCRUncertain = true
		}
		if s, ok := stringifyScalar(rawVal); ok {
			ext.FinalSignBit = s
		}
	}
	if rawVal, exists := parsed["final_product"]; exists && rawVal != nil {
		if _, isFloat := rawVal.(float64); isFloat {
			ext.OCRUncertain = true
		}
		if s, ok := stringifyScalar(rawVal); ok {
			ext.FinalProduct = s
		}
	}
	if rawVal, exists := parsed["final_quotient"]; exists && rawVal != nil {
		if _, isFloat := rawVal.(float64); isFloat {
			ext.OCRUncertain = true
		}
		if s, ok := stringifyScalar(rawVal); ok {
			ext.FinalQuotient = s
		}
	}
	hasAny := len(ext.Steps) > 0 || ext.FinalProduct != "" || ext.FinalQuotient != ""
	return ext, hasAny
}

// stringifyExtractedScalar 将 LLM 返回的字符串或标量数值规范化为去空白字符串。
func stringifyExtractedScalar(v any) (string, bool) {
	switch t := v.(type) {
	case string:
		s := strings.TrimSpace(t)
		return s, s != ""
	case float64:
		if math.IsNaN(t) || math.IsInf(t, 0) {
			return "", false
		}
		return strings.TrimSpace(strconv.FormatFloat(t, 'f', -1, 64)), true
	case int:
		return strconv.Itoa(t), true
	case int64:
		return strconv.FormatInt(t, 10), true
	case json.Number:
		s := strings.TrimSpace(t.String())
		return s, s != ""
	default:
		return "", false
	}
}

// ExtractIEEE754 使用轻量 LLM 从学生手写 OCR 文本中补抽 IEEE 754 浮点数结构化字段（严格白名单清洗）。
func (c *LLMClient) ExtractIEEE754(ctx context.Context, q *model.AssignmentQuestion, ocrText string) (map[string]any, bool) {
	out, ok, _ := c.extractIEEE754WithTruncate(ctx, q, ocrText)
	return out, ok
}

// extractIEEE754WithTruncate 执行 IEEE 754 补抽并返回第三值 ocrTruncated，供上层标记 analysis_profile.ocr_truncated。
func (c *LLMClient) extractIEEE754WithTruncate(ctx context.Context, q *model.AssignmentQuestion, ocrText string) (map[string]any, bool, bool) {
	if c == nil || strings.TrimSpace(ocrText) == "" {
		return nil, false, false
	}
	title := ""
	if q != nil {
		title = q.Title
	}
	ocrTruncated := detectExtractOCRTruncation("ExtractIEEE754", ocrText, extractDefaultMaxOCRRunes)
	sysPrompt := "你是《计算机组成原理》IEEE 754 浮点数题结构化抽取助手。请如实抽取学生作答中的最终字段（不要替学生纠错或补算，未写出的字段留 null 或空字符串）：" +
		"student_sign_bit（符号位 0 或 1）、student_exponent_bits（移码阶码二进制串）、student_mantissa_bits（尾数二进制串）、" +
		"student_hex（十六进制机器码，如 C14C0000）、student_decimal（十进制真值，如 -12.75）。" +
		`只输出一个 JSON 对象：{"student_sign_bit": "1", "student_exponent_bits": "10000010", "student_mantissa_bits": "10011000000000000000000", "student_hex": "C14C0000", "student_decimal": "-12.75"}。`
	userPrompt := fmt.Sprintf("题目：%s\n学生作答 OCR：\n%s", truncateStr(title, 200), truncateStr(ocrText, extractDefaultMaxOCRRunes))
	parsed, ok := c.chatJSON(ctx, sysPrompt, userPrompt)
	if !ok {
		return nil, false, ocrTruncated
	}
	out := make(map[string]any, 5)
	if s, ok := stringifyExtractedScalar(parsed["student_sign_bit"]); ok {
		if s == "0" || s == "1" {
			out["student_sign_bit"] = s
		}
	}
	if s, ok := stringifyExtractedScalar(parsed["student_exponent_bits"]); ok {
		out["student_exponent_bits"] = compactBinaryDigits(s)
	}
	if s, ok := stringifyExtractedScalar(parsed["student_mantissa_bits"]); ok {
		out["student_mantissa_bits"] = compactBinaryDigits(s)
	}
	if s, ok := stringifyExtractedScalar(parsed["student_hex"]); ok {
		cleanHex := normalizeHexToken(s)
		if cleanHex != "" {
			out["student_hex"] = cleanHex
		}
	}
	if s, ok := stringifyExtractedScalar(parsed["student_decimal"]); ok {
		out["student_decimal"] = s
	}
	return out, len(out) > 0, ocrTruncated
}

// ExtractPipelinePerf 使用轻量 LLM 从学生手写 OCR 文本中补抽流水线性能指标（严格白名单清洗并保留原始表达式字符串）。
func (c *LLMClient) ExtractPipelinePerf(ctx context.Context, q *model.AssignmentQuestion, ocrText string) (map[string]any, bool) {
	out, ok, _ := c.extractPipelinePerfWithTruncate(ctx, q, ocrText)
	return out, ok
}

// extractPipelinePerfWithTruncate 执行流水线性能补抽并返回第三值 ocrTruncated。
func (c *LLMClient) extractPipelinePerfWithTruncate(ctx context.Context, q *model.AssignmentQuestion, ocrText string) (map[string]any, bool, bool) {
	if c == nil || strings.TrimSpace(ocrText) == "" {
		return nil, false, false
	}
	title := ""
	if q != nil {
		title = q.Title
	}
	ocrTruncated := detectExtractOCRTruncation("ExtractPipelinePerf", ocrText, extractDefaultMaxOCRRunes)
	sysPrompt := "你是《计算机组成原理》指令流水线性能题结构化抽取助手。请如实抽取学生写出的最终数值表达式字符串（保留分数如 10/14、百分数如 75% 及吞吐率单位如 MIPS/条/μs，不要替学生纠错，未写留空）：" +
		"student_clock_cycle_ns（时钟周期）、student_total_time_ns（流水线总执行时间）、student_throughput（吞吐率 TP，保留单位）、" +
		"student_speedup（加速比 S）、student_efficiency（效率 E）、student_cpi（CPI）。" +
		`只输出一个 JSON 对象：{"student_clock_cycle_ns": "20ns", "student_total_time_ns": "280ns", "student_throughput": "10/280 条/ns", "student_speedup": "50/14", "student_efficiency": "71.4%", "student_cpi": "1.4"}。`
	userPrompt := fmt.Sprintf("题目：%s\n学生作答 OCR：\n%s", truncateStr(title, 200), truncateStr(ocrText, extractDefaultMaxOCRRunes))
	parsed, ok := c.chatJSON(ctx, sysPrompt, userPrompt)
	if !ok {
		return nil, false, ocrTruncated
	}
	whitelist := []string{
		"student_clock_cycle_ns",
		"student_total_time_ns",
		"student_throughput",
		"student_speedup",
		"student_efficiency",
		"student_cpi",
	}
	out := make(map[string]any, len(whitelist))
	for _, key := range whitelist {
		if s, ok := stringifyExtractedScalar(parsed[key]); ok {
			out[key] = s
		}
	}
	return out, len(out) > 0, ocrTruncated
}

// ExtractCacheSetAssoc 使用轻量 LLM 从学生手写 OCR 文本中补抽 Cache 组相联/全相联结构化字段（严格白名单清洗）。
func (c *LLMClient) ExtractCacheSetAssoc(ctx context.Context, q *model.AssignmentQuestion, ocrText string) (map[string]any, bool) {
	out, ok, _ := c.extractCacheSetAssocWithTruncate(ctx, q, ocrText)
	return out, ok
}

// extractCacheSetAssocWithTruncate 执行 Cache 组相联补抽并返回第三值 ocrTruncated。
func (c *LLMClient) extractCacheSetAssocWithTruncate(ctx context.Context, q *model.AssignmentQuestion, ocrText string) (map[string]any, bool, bool) {
	if c == nil || strings.TrimSpace(ocrText) == "" {
		return nil, false, false
	}
	title := ""
	if q != nil {
		title = q.Title
	}
	ocrTruncated := detectExtractOCRTruncation("ExtractCacheSetAssoc", ocrText, extractDefaultMaxOCRRunes)
	sysPrompt := "你是《计算机组成原理》Cache 组相联/全相联题结构化抽取助手。请如实抽取学生写出的最终数值（不要替学生纠错，未写留 null 或空串）：" +
		"student_tag_bits（主存标记 Tag 位宽，正整数）、student_set_index_bits（组号 Set Index 位宽，非负整数，全相联为 0）、" +
		"student_offset_bits（块内偏移 Offset 位宽，正整数）、student_tag_entry_bits（每行标记项总位数，正整数）、" +
		"student_total_capacity（总容量字符串，如 148K位 或 18.5KB）、student_hit_count（命中次数，非负整数）、student_hit_rate（命中率字符串，如 75% 或 3/4）。" +
		`只输出一个 JSON 对象：{"student_tag_bits": 20, "student_set_index_bits": 8, "student_offset_bits": 4, "student_tag_entry_bits": 22, "student_total_capacity": "150K位", "student_hit_count": 6, "student_hit_rate": "75%"}。`
	userPrompt := fmt.Sprintf("题目：%s\n学生作答 OCR：\n%s", truncateStr(title, 200), truncateStr(ocrText, extractDefaultMaxOCRRunes))
	parsed, ok := c.chatJSON(ctx, sysPrompt, userPrompt)
	if !ok {
		return nil, false, ocrTruncated
	}
	out := make(map[string]any, 7)
	for _, key := range []string{"student_tag_bits", "student_offset_bits", "student_tag_entry_bits"} {
		if v, exists := parsed[key]; exists && v != nil {
			if n := safeInt(v, -1); n > 0 {
				out[key] = n
			}
		}
	}
	for _, key := range []string{"student_set_index_bits", "student_hit_count"} {
		if v, exists := parsed[key]; exists && v != nil {
			if n := safeInt(v, -1); n >= 0 {
				out[key] = n
			}
		}
	}
	for _, key := range []string{"student_total_capacity", "student_hit_rate"} {
		if s, ok := stringifyExtractedScalar(parsed[key]); ok {
			out[key] = s
		}
	}
	return out, len(out) > 0, ocrTruncated
}

// ExtractMemoryExpansion 使用轻量 LLM 从学生手写 OCR 文本中补抽主存扩展结构化字段（严格白名单清洗）。
func (c *LLMClient) ExtractMemoryExpansion(ctx context.Context, q *model.AssignmentQuestion, ocrText string) (map[string]any, bool) {
	out, ok, _ := c.extractMemoryExpansionWithTruncate(ctx, q, ocrText)
	return out, ok
}

// extractMemoryExpansionWithTruncate 执行主存扩展补抽并返回第三值 ocrTruncated。
func (c *LLMClient) extractMemoryExpansionWithTruncate(ctx context.Context, q *model.AssignmentQuestion, ocrText string) (map[string]any, bool, bool) {
	if c == nil || strings.TrimSpace(ocrText) == "" {
		return nil, false, false
	}
	title := ""
	if q != nil {
		title = q.Title
	}
	ocrTruncated := detectExtractOCRTruncation("ExtractMemoryExpansion", ocrText, extractDefaultMaxOCRRunes)
	sysPrompt := "你是《计算机组成原理》主存扩展题结构化抽取助手。请如实抽取学生写出的最终数值（不要替学生纠错，未写留 null 或空数组）：" +
		"student_word_groups（字扩展组数，正整数）、student_bit_chips_per_group（位扩展每组片数，正整数）、" +
		"student_total_chips（芯片总片数，正整数）、student_chip_addr_lines（单片地址线位数，正整数）、" +
		"student_total_addr_lines（系统总地址线位数，正整数）、student_decoder_inputs（译码器输入位数，非负整数）、" +
		"student_group_ranges（各组地址范围字符串数组，如 [\"0000H-3FFFH\", \"4000H-7FFFH\"]）。" +
		`只输出一个 JSON 对象：{"student_word_groups": 4, "student_bit_chips_per_group": 2, "student_total_chips": 8, "student_chip_addr_lines": 14, "student_total_addr_lines": 16, "student_decoder_inputs": 2, "student_group_ranges": ["0000H-3FFFH", "4000H-7FFFH", "8000H-BFFFH", "C000H-FFFFH"]}。`
	userPrompt := fmt.Sprintf("题目：%s\n学生作答 OCR：\n%s", truncateStr(title, 200), truncateStr(ocrText, extractDefaultMaxOCRRunes))
	parsed, ok := c.chatJSON(ctx, sysPrompt, userPrompt)
	if !ok {
		return nil, false, ocrTruncated
	}
	out := make(map[string]any, 7)
	for _, key := range []string{
		"student_word_groups",
		"student_bit_chips_per_group",
		"student_total_chips",
		"student_chip_addr_lines",
		"student_total_addr_lines",
	} {
		if v, exists := parsed[key]; exists && v != nil {
			if n := safeInt(v, -1); n > 0 {
				out[key] = n
			}
		}
	}
	if v, exists := parsed["student_decoder_inputs"]; exists && v != nil {
		if n := safeInt(v, -1); n >= 0 {
			out["student_decoder_inputs"] = n
		}
	}
	if rawRanges := asStringSlice(parsed["student_group_ranges"]); len(rawRanges) > 0 {
		cleaned := make([]string, 0, len(rawRanges))
		for _, r := range rawRanges {
			r = strings.TrimSpace(r)
			if r != "" {
				cleaned = append(cleaned, r)
			}
		}
		if len(cleaned) > 0 {
			out["student_group_ranges"] = cleaned
		}
	}
	return out, len(out) > 0, ocrTruncated
}

// ExtractVirtualMemPaging 使用轻量 LLM 从学生手写 OCR 文本中补抽虚拟存储分页结构化字段（严格白名单清洗）。
func (c *LLMClient) ExtractVirtualMemPaging(ctx context.Context, q *model.AssignmentQuestion, ocrText string) (map[string]any, bool) {
	out, ok, _ := c.extractVirtualMemPagingWithTruncate(ctx, q, ocrText)
	return out, ok
}

// extractVirtualMemPagingWithTruncate 执行虚拟存储分页补抽并返回第三值 ocrTruncated。
func (c *LLMClient) extractVirtualMemPagingWithTruncate(ctx context.Context, q *model.AssignmentQuestion, ocrText string) (map[string]any, bool, bool) {
	if c == nil || strings.TrimSpace(ocrText) == "" {
		return nil, false, false
	}
	title := ""
	if q != nil {
		title = q.Title
	}
	ocrTruncated := detectExtractOCRTruncation("ExtractVirtualMemPaging", ocrText, extractDefaultMaxOCRRunes)
	sysPrompt := "你是《计算机组成原理》虚拟存储分页题结构化抽取助手。请如实抽取学生写出的最终数值（不要替学生纠错，未写留 null 或空串）：" +
		"student_offset_bits（页内偏移位宽，正整数）、student_vpn_bits（虚页号 VPN 位宽，正整数）、student_pfn_bits（页框号 PFN 位宽，正整数）、" +
		"student_page_table_size_str（页表总容量字符串，如 4MB 或 512KB）、student_pa_hex（物理地址 PA 十六进制，如 0x1A2B3）、" +
		"student_eat_ns（有效访存时间 EAT 字符串，如 112ns）。" +
		`只输出一个 JSON 对象：{"student_offset_bits": 12, "student_vpn_bits": 20, "student_pfn_bits": 16, "student_page_table_size_str": "4MB", "student_pa_hex": "0x1A2B3", "student_eat_ns": "112ns"}。`
	userPrompt := fmt.Sprintf("题目：%s\n学生作答 OCR：\n%s", truncateStr(title, 200), truncateStr(ocrText, extractDefaultMaxOCRRunes))
	parsed, ok := c.chatJSON(ctx, sysPrompt, userPrompt)
	if !ok {
		return nil, false, ocrTruncated
	}
	out := make(map[string]any, 6)
	for _, key := range []string{"student_offset_bits", "student_vpn_bits", "student_pfn_bits"} {
		if v, exists := parsed[key]; exists && v != nil {
			if n := safeInt(v, -1); n > 0 {
				out[key] = n
			}
		}
	}
	if s, ok := stringifyExtractedScalar(parsed["student_page_table_size_str"]); ok {
		out["student_page_table_size_str"] = s
	}
	if s, ok := stringifyExtractedScalar(parsed["student_pa_hex"]); ok {
		if cleanHex := normalizeHexToken(s); cleanHex != "" {
			out["student_pa_hex"] = "0x" + cleanHex
		}
	}
	if s, ok := stringifyExtractedScalar(parsed["student_eat_ns"]); ok {
		out["student_eat_ns"] = s
	}
	return out, len(out) > 0, ocrTruncated
}

// ExtractISAAddressing 使用轻量 LLM 从学生手写 OCR 文本中补抽指令系统与寻址方式结构化字段（严格白名单清洗）。
func (c *LLMClient) ExtractISAAddressing(ctx context.Context, q *model.AssignmentQuestion, ocrText string) (map[string]any, bool) {
	out, ok, _ := c.extractISAAddressingWithTruncate(ctx, q, ocrText)
	return out, ok
}

// extractISAAddressingWithTruncate 执行指令系统与寻址方式补抽并返回第三值 ocrTruncated。
func (c *LLMClient) extractISAAddressingWithTruncate(ctx context.Context, q *model.AssignmentQuestion, ocrText string) (map[string]any, bool, bool) {
	if c == nil || strings.TrimSpace(ocrText) == "" {
		return nil, false, false
	}
	title := ""
	if q != nil {
		title = q.Title
	}
	ocrTruncated := detectExtractOCRTruncation("ExtractISAAddressing", ocrText, extractDefaultMaxOCRRunes)
	sysPrompt := "你是《计算机组成原理》指令系统与寻址方式题结构化抽取助手。请如实抽取学生写出的最终数值（不要替学生纠错，未写留 null 或空串）：" +
		"student_max_one_addr_count（最多一地址指令条数，非负整数）、student_max_zero_addr_count（最多零地址指令条数，非负整数）、" +
		"student_ea_hex（有效地址 EA 十六进制，如 0x2048）。" +
		`只输出一个 JSON 对象：{"student_max_one_addr_count": 63, "student_max_zero_addr_count": 64, "student_ea_hex": "0x2048"}。`
	userPrompt := fmt.Sprintf("题目：%s\n学生作答 OCR：\n%s", truncateStr(title, 200), truncateStr(ocrText, extractDefaultMaxOCRRunes))
	parsed, ok := c.chatJSON(ctx, sysPrompt, userPrompt)
	if !ok {
		return nil, false, ocrTruncated
	}
	out := make(map[string]any, 3)
	for _, key := range []string{"student_max_one_addr_count", "student_max_zero_addr_count"} {
		if v, exists := parsed[key]; exists && v != nil {
			if n := safeInt(v, -1); n >= 0 {
				out[key] = n
			}
		}
	}
	if s, ok := stringifyExtractedScalar(parsed["student_ea_hex"]); ok {
		if cleanHex := normalizeHexToken(s); cleanHex != "" {
			out["student_ea_hex"] = "0x" + cleanHex
		}
	}
	return out, len(out) > 0, ocrTruncated
}

// L3VisualCheckItem 表示多模态 VLM 对单个 ai_precheck 清单项的视觉核查结果。
type L3VisualCheckItem struct {
	Checked bool
	Reason  string
}

// PrecheckL3Drawing 将裁切后的学生手绘图（及可选的标准参考图）连同 ai_precheck 清单项发给多模态 VLM 进行结构化视觉预检。
func (c *LLMClient) PrecheckL3Drawing(
	ctx context.Context,
	q *model.AssignmentQuestion,
	ocrText string,
	items []model.ChecklistItem,
	studentImgBytes []byte,
	refImgBytes []byte,
) (map[string]L3VisualCheckItem, bool) {
	if c == nil || len(studentImgBytes) == 0 || len(items) == 0 {
		return nil, false
	}
	precheckItems := make([]model.ChecklistItem, 0, len(items))
	for _, it := range items {
		if it.Mode == "ai_precheck" {
			precheckItems = append(precheckItems, it)
		}
	}
	if len(precheckItems) == 0 {
		return nil, false
	}

	var sb strings.Builder
	if q != nil {
		fmt.Fprintf(&sb, "题目：%s\n", truncateStr(q.Title, 200))
		if strings.TrimSpace(q.StandardAnswer) != "" {
			fmt.Fprintf(&sb, "标准答案参考：%s\n", truncateStr(q.StandardAnswer, 600))
		}
		if strings.TrimSpace(q.CustomPrompt) != "" {
			fmt.Fprintf(&sb, "教师补充要求：%s\n", truncateStr(q.CustomPrompt, 300))
		}
	}
	if strings.TrimSpace(ocrText) != "" {
		fmt.Fprintf(&sb, "辅助 OCR 文字：%s\n", truncateStr(ocrText, 600))
	}
	sb.WriteString("请结合学生手绘图（第一张图）")
	if len(refImgBytes) > 0 {
		sb.WriteString("与标准参考图（第二张图）")
	}
	sb.WriteString("，逐项视觉核查以下 ai_precheck 清单项（不确定时宁可判 false 交由人工复核）：\n")
	for _, it := range precheckItems {
		fmt.Fprintf(&sb, "- id=%s | 名称=%s | 说明=%s\n", it.ID, it.Label, truncateStr(it.Desc, 120))
	}

	studentPayload := studentImgBytes
	if jpegBytes, _, _, err := PrepareVisionJPEG(studentImgBytes, 1536, 88); err == nil && len(jpegBytes) > 0 {
		studentPayload = jpegBytes
	}
	contentParts := []map[string]any{
		{"type": "text", "text": sb.String()},
		{"type": "image_url", "image_url": map[string]string{
			"url": encodeImageDataURL(studentPayload),
		}},
	}
	if len(refImgBytes) > 0 {
		refPayload := refImgBytes
		if jpegBytes, _, _, err := PrepareVisionJPEG(refImgBytes, 1536, 88); err == nil && len(jpegBytes) > 0 {
			refPayload = jpegBytes
		}
		contentParts = append(contentParts, map[string]any{
			"type": "image_url",
			"image_url": map[string]string{
				"url": encodeImageDataURL(refPayload),
			},
		})
	}

	sysPrompt := "你是《计算机组成原理》手绘图示多模态视觉预检助手（适用于电路连接图、数据通路图、流水线时空图、时序波形图、状态转移图与地址结构框图等）。请严格根据学生手绘图（及可选标准参考图）核查给定的 ai_precheck 项，给出每项是否命中及简短中文理由。" +
		`只输出一个 JSON 对象：{"items": [{"id": "c1", "checked": true, "reason": "图中清晰绘出该核查项要求的关键标注与结构"}]}。`
	parsed, ok := c.chatJSON(ctx, sysPrompt, contentParts)
	if !ok {
		return nil, false
	}
	rawList, ok := parsed["items"].([]any)
	if !ok || len(rawList) == 0 {
		return nil, false
	}
	out := make(map[string]L3VisualCheckItem, len(rawList))
	for _, raw := range rawList {
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		id := strings.TrimSpace(fmt.Sprint(m["id"]))
		if id == "" || id == "<nil>" {
			continue
		}
		checked := parseTolerantBool(m["checked"])
		reason, _ := m["reason"].(string)
		out[id] = L3VisualCheckItem{
			Checked: checked,
			Reason:  strings.TrimSpace(reason),
		}
	}
	return out, len(out) > 0
}

// parseStrictScore 严格解析 LLM 返回的 score 数值字段（支持 JSON 数值或纯数字字符串），
// 缺失、nil、NaN/Inf 或非数字字符串一律返回 false，防止静默沿用 baseScore 且误标 Degraded=false。
func parseStrictScore(v any) (float64, bool) {
	switch t := v.(type) {
	case float64:
		if math.IsNaN(t) || math.IsInf(t, 0) {
			return 0, false
		}
		return t, true
	case int:
		return float64(t), true
	case int64:
		return float64(t), true
	case json.Number:
		f, err := t.Float64()
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, false
		}
		return f, true
	case string:
		s := strings.TrimSpace(t)
		if s == "" {
			return 0, false
		}
		f, err := strconv.ParseFloat(s, 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, false
		}
		return f, true
	default:
		return 0, false
	}
}

// parseTolerantBool 宽容解析模型返回的布尔字段（兼容 bool、"true"/"false"、1/0）。
func parseTolerantBool(v any) bool {
	switch t := v.(type) {
	case bool:
		return t
	case string:
		s := strings.ToLower(strings.TrimSpace(t))
		return s == "true" || s == "1" || s == "yes"
	case float64:
		return t != 0 && !math.IsNaN(t)
	case int:
		return t != 0
	case int64:
		return t != 0
	case json.Number:
		if f, err := t.Float64(); err == nil {
			return f != 0
		}
	}
	return false
}

// HealthCheck probes GET {base}/models for OpenAI-compatible LLM readiness.
func (c *LLMClient) HealthCheck(ctx context.Context) map[string]any {
	url := c.Config.ModelsURL()
	configuredModel := strings.TrimSpace(c.Config.ModelName)
	probeCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, url, nil)
	if err != nil {
		detail := fmt.Sprintf("构造探测请求失败：%v", err)
		applog.Error("llm", "大模型连通性测试失败", detail)
		return map[string]any{
			"ok":               false,
			"mode":             string(c.Config.Mode),
			"endpoint":         url,
			"configured_model": configuredModel,
			"detail":           detail,
		}
	}
	req.Header = c.Config.BuildHeaders()

	start := time.Now()
	resp, err := c.httpClient.Do(req)
	latencyMs := time.Since(start).Milliseconds()
	if err != nil {
		detail := DiagnoseConnectError(url, err)
		applog.Error("llm", fmt.Sprintf("大模型连通性测试失败 (耗时 %dms)", latencyMs), detail)
		return map[string]any{
			"ok":               false,
			"mode":             string(c.Config.Mode),
			"endpoint":         url,
			"configured_model": configuredModel,
			"latency_ms":       latencyMs,
			"detail":           detail,
		}
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1024*1024))
	models := make([]string, 0)
	if resp.StatusCode == http.StatusOK {
		var mResp struct {
			Data []struct {
				ID string `json:"id"`
			} `json:"data"`
		}
		if json.Unmarshal(respBody, &mResp) == nil {
			for _, item := range mResp.Data {
				if item.ID != "" {
					models = append(models, item.ID)
				}
			}
		}
	}

	httpOK := resp.StatusCode >= 200 && resp.StatusCode < 300
	modelMatched := configuredModel == ""
	if configuredModel != "" {
		for _, m := range models {
			if m == configuredModel {
				modelMatched = true
				break
			}
		}
	}
	// 仅当 HTTP 可达、至少存在 1 个已加载模型且配置模型匹配时才返回 ok=true，避免前端放行必败任务
	ok := httpOK && len(models) > 0 && modelMatched

	detail := fmt.Sprintf("语义大模型服务可达（耗时 %dms，检测到 %d 个模型）", latencyMs, len(models))
	if !httpOK {
		detail = fmt.Sprintf("服务返回异常状态码 (%d)：%s", resp.StatusCode, truncateStr(string(respBody), 200))
		applog.Error("llm", fmt.Sprintf("大模型连通性测试异常 HTTP %d", resp.StatusCode), fmt.Sprintf("endpoint=%s %s", url, detail))
	} else if len(models) == 0 {
		detail = fmt.Sprintf("服务已连通（耗时 %dms），但未检测到已加载模型，请先在 LM Studio 中加载模型。", latencyMs)
		applog.Warn("llm", "大模型连通性测试：已连通但无已加载模型", url)
	} else if configuredModel != "" && !modelMatched {
		detail = fmt.Sprintf("服务已连通（耗时 %dms），但当前配置的模型 %q 不在服务已加载列表中，请在下方下拉框选择可用模型。", latencyMs, configuredModel)
		applog.Warn("llm", detail, fmt.Sprintf("endpoint=%s models=%v", url, models))
	} else {
		applog.Info("llm", detail, fmt.Sprintf("endpoint=%s models=%v", url, models))
	}

	return map[string]any{
		"ok":               ok,
		"http_ok":          httpOK,
		"mode":             string(c.Config.Mode),
		"endpoint":         url,
		"status_code":      resp.StatusCode,
		"latency_ms":       latencyMs,
		"models":           models,
		"configured_model": configuredModel,
		"model_matched":    modelMatched,
		"detail":           detail,
	}
}
