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

const l1RefineSystemPrompt = "你是高校《计算机组成原理》课程的 L1 语义初评助手。根据题目、满分值与" +
	"学生作答文本做语义判分：按题目采分点清单逐项判断作答是否命中采分点（语义命中即可，不要求逐字关键词），" +
	"给出 0 到满分的总分与供教师复核的中文反馈。" +
	`只输出一个 JSON 对象：{"score": 数值, "feedback": 字符串, "matched_dimensions": [字符串], "missed_dimensions": [字符串], "uncertain": 布尔, "relevant": 布尔}。` +
	"matched_dimensions / missed_dimensions 用清单 label 原文逐项填写。"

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

// llmRefineResult 是 LLM 语义精修结果：精修分数、反馈、降级/相关性标记，
// 以及模型给出的命中/漏掉维度（覆盖基准关键词判定，驱动得分点明细）。
type llmRefineResult struct {
	Score     float64
	Feedback  string
	Degraded  bool
	Relevant  bool
	Uncertain bool
	Matched   []string
	Missed    []string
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
	// 不向 LLM 注入机械关键词 baseScore，避免锚定偏差；由模型结合题干、标准答案与采分点清单独立语义判分。
	userPrompt := fmt.Sprintf(
		"题目：%s\n满分：%g%s%s%s\n学生作答：\n%s",
		questionTitle, maxScore, customSection, standardSection, checklistSection, truncateStr(ocrText, 2000),
	)

	parsed, ok := c.chatJSON(ctx, l1RefineSystemPrompt, userPrompt)
	if !ok {
		return llmRefineResult{Score: baseScore, Feedback: baseFeedback, Degraded: true}
	}

	relevant := true
	if v, ok := parsed["relevant"].(bool); ok {
		relevant = v
	}
	score := baseScore
	if rawScore, exists := parsed["score"]; exists && rawScore != nil {
		s := safeFloat(rawScore, baseScore)
		s = math.Round(s*10) / 10
		if s < 0 {
			s = 0
		}
		if maxScore > 0 && s > maxScore {
			s = maxScore
		}
		score = s
	}

	feedback := baseFeedback
	if fb, ok := parsed["feedback"].(string); ok && strings.TrimSpace(fb) != "" {
		feedback = strings.TrimSpace(fb)
	}

	uncertain := false
	if u, ok := parsed["uncertain"].(bool); ok {
		uncertain = u
	}

	return llmRefineResult{
		Score:     score,
		Feedback:  feedback,
		Relevant:  relevant,
		Uncertain: uncertain,
		Matched:   asStringSlice(parsed["matched_dimensions"]),
		Missed:    asStringSlice(parsed["missed_dimensions"]),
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

const analyzeChecklistSystemPrompt = "你是高校《计算机组成原理》课程的命题与阅卷助手。根据题目信息、满分值、标准答案与（可选）标准参考图，" +
	"推导本题的采分核查清单：逐项给出 label（采分点名称，简短）、desc（判定说明，含标准要点）、" +
	"points（分值，全部项合计约等于满分）、mode（ai_precheck=器件/标注预检、human_visual=连线目视核查、" +
	"code_verify=确定性代码验算、l1_semantic=语义要点核查）。" +
	`只输出一个 JSON 对象：{"checklist_items": [{"label": 字符串, "desc": 字符串, "points": 数值, "mode": 字符串}], "note": 字符串}。`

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

	sysPrompt := strings.TrimSpace(c.Config.AnalyzeRubricPrompt)
	if sysPrompt == "" {
		sysPrompt = analyzeChecklistSystemPrompt
	}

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
type CacheDirectMapExtract struct {
	TagBits       *int
	IndexBits     *int
	OffsetBits    *int
	TagEntryBits  *int
	TotalCapacity string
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
	userPrompt := fmt.Sprintf("题目：%s\n学生作答 OCR：\n%s", truncateStr(title, 200), truncateStr(ocrText, 2000))
	parsed, ok := c.chatJSON(ctx, sysPrompt, userPrompt)
	if !ok {
		return nil, false
	}
	ext := &CacheDirectMapExtract{}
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
		sysPrompt = "你是《计算机组成原理》原码一位乘手写竖式抽取助手。请如实抽取学生每轮竖式计算结果（不要替学生纠错）：" +
			`只输出一个 JSON 对象：{"steps": [{"step": 1, "operation": "+X或+0", "sum_after_add": "二进制串", "shifted_partial_product": "右移后部分积高位二进制串", "shifted_multiplier_low": "右移后乘数低位二进制串"}], "final_sign_bit": "0或1或空", "final_product": "+0.xxxx或-0.xxxx或空"}。`
	case "booth_mul":
		sysPrompt = "你是《计算机组成原理》补码 Booth 一位乘手写竖式抽取助手。请如实抽取学生每步计算结果（不要替学生纠错）：" +
			`只输出一个 JSON 对象：{"steps": [{"step": 1, "after_step_p": "本步右移后部分积二进制串", "after_step_q": "本步右移后乘数寄存器二进制串"}]}。`
	case "restoring_div":
		sysPrompt = "你是《计算机组成原理》原码恢复/加减交替除法手写竖式抽取助手。请如实抽取学生每步商位与余数（不要替学生纠错；step 从 0 开始，step=0 为初减 |X|-|Y| 判溢出步，step=1..n 为各小数商位步）：" +
			`只输出一个 JSON 对象：{"steps": [{"step": 0, "quotient_bit": "0", "remainder": "二进制余数串"}, {"step": 1, "quotient_bit": "0或1", "remainder": "二进制余数串"}], "final_quotient": "+0.xxxx或-0.xxxx或空"}。`
	default:
		return nil, false
	}
	userPrompt := fmt.Sprintf("题目：%s\n学生手写竖式 OCR：\n%s", truncateStr(title, 200), truncateStr(ocrText, 2500))
	parsed, ok := c.chatJSON(ctx, sysPrompt, userPrompt)
	if !ok {
		return nil, false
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
	ext := &L2VerticalExtract{}
	if rawSteps, ok := parsed["steps"].([]any); ok {
		for _, item := range rawSteps {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			cleaned := make(map[string]any, len(m))
			for k, v := range m {
				cleaned[k] = v
			}
			if rawStep, hasStep := m["step"]; hasStep {
				if s, ok := stringifyScalar(rawStep); ok {
					if f, err := strconv.ParseFloat(s, 64); err == nil {
						cleaned["step"] = int(f)
					}
				}
			}
			for _, f := range stepStringFields {
				if rawVal, exists := m[f]; exists && rawVal != nil {
					if s, ok := stringifyScalar(rawVal); ok {
						cleaned[f] = s
					}
				}
			}
			ext.Steps = append(ext.Steps, cleaned)
		}
	}
	if s, ok := stringifyScalar(parsed["final_sign_bit"]); ok {
		ext.FinalSignBit = s
	}
	if s, ok := stringifyScalar(parsed["final_product"]); ok {
		ext.FinalProduct = s
	}
	if s, ok := stringifyScalar(parsed["final_quotient"]); ok {
		ext.FinalQuotient = s
	}
	hasAny := len(ext.Steps) > 0 || ext.FinalProduct != "" || ext.FinalQuotient != ""
	return ext, hasAny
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

	sysPrompt := "你是《计算机组成原理》手绘电路图多模态视觉预检助手。请严格根据学生手绘图（及可选标准参考图）核查给定的 ai_precheck 项，给出每项是否命中及简短中文理由。" +
		`只输出一个 JSON 对象：{"items": [{"id": "c1", "checked": true, "reason": "图中清晰绘出8片16K×4芯片"}]}。`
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
		checked, _ := m["checked"].(bool)
		reason, _ := m["reason"].(string)
		out[id] = L3VisualCheckItem{
			Checked: checked,
			Reason:  strings.TrimSpace(reason),
		}
	}
	return out, len(out) > 0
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
