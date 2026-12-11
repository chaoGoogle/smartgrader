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
	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, c.Config.ModelsURL(), nil)
	if err != nil {
		return ""
	}
	req.Header = c.Config.BuildHeaders()
	resp, err := c.httpClient.Do(req)
	if err != nil {
		applog.Warn("llm", "未配置模型名称且自动探测 /models 失败", DiagnoseConnectError(c.Config.ModelsURL(), err))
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
		applog.Info("llm", fmt.Sprintf("未指定模型名，已自动选用本地已加载模型: %s", picked), c.Config.ModelsURL())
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
	text := strings.TrimSpace(content)
	if m := jsonFenceRe.FindStringSubmatch(text); len(m) == 2 {
		text = m[1]
	}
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

// llmRefineResult 是 LLM 语义精修结果：精修分数、反馈、降级/相关性标记，
// 以及模型给出的命中/漏掉维度（覆盖基准关键词判定，驱动得分点明细）。
type llmRefineResult struct {
	Score    float64
	Feedback string
	Degraded bool
	Relevant bool
	Matched  []string
	Missed   []string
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
	userPrompt := fmt.Sprintf(
		"题目：%s\n满分：%g\n基准初评分：%g（%s）%s%s%s\n学生作答：\n%s",
		questionTitle, maxScore, baseScore, baseFeedback, customSection, standardSection, checklistSection, truncateStr(ocrText, 2000),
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

	return llmRefineResult{
		Score:    score,
		Feedback: feedback,
		Relevant: relevant,
		Matched:  asStringSlice(parsed["matched_dimensions"]),
		Missed:   asStringSlice(parsed["missed_dimensions"]),
	}
}

// chatJSON 发送 system+user 消息（userContent 可为字符串或多模态片段数组），
// 解析回复中的首个 JSON 对象；任一步失败返回 ok=false 由调用方降级。
func (c *LLMClient) chatJSON(ctx context.Context, systemPrompt string, userContent any) (map[string]any, bool) {
	modelName := c.resolveModelName(ctx)
	endpoint := c.Config.EndpointURL()
	payload := map[string]any{
		"model": modelName,
		"messages": []map[string]any{
			{"role": "system", "content": systemPrompt},
			{"role": "user", "content": userContent},
		},
		"temperature": c.Config.Temperature,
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
		applog.Error("llm", fmt.Sprintf("调用大模型失败 (model=%s, 耗时=%dms)", modelName, time.Since(start).Milliseconds()), DiagnoseConnectError(endpoint, err))
		return nil, false
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil || resp.StatusCode < 200 || resp.StatusCode >= 300 {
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
		applog.Warn("llm", "大模型回复未包含有效 JSON", err.Error())
		return nil, false
	}
	applog.Info("llm", fmt.Sprintf("大模型调用成功 (model=%s, 耗时=%dms)", modelName, time.Since(start).Milliseconds()), endpoint)
	return parsed, true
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
				"url": "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(imgPayload),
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

	ok := resp.StatusCode >= 200 && resp.StatusCode < 300
	modelMatched := configuredModel == ""
	if configuredModel != "" {
		for _, m := range models {
			if m == configuredModel {
				modelMatched = true
				break
			}
		}
	}

	detail := fmt.Sprintf("语义大模型服务可达（耗时 %dms，检测到 %d 个模型）", latencyMs, len(models))
	if !ok {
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
