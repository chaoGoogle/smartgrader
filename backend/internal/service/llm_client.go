package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"regexp"
	"strings"
	"time"

	"smartgrader/backend/internal/model"
)

// LLMMode represents the semantic LLM deployment mode.
type LLMMode string

const (
	LLMModeLocal LLMMode = "local"
)

// LLMConfig holds connection and inference parameters for LLMClient.
type LLMConfig struct {
	Mode           LLMMode
	BaseURL        string
	APIKey         string
	ModelName      string
	TimeoutSeconds float64
	Temperature    float64
}

func (c LLMConfig) withDefaults() LLMConfig {
	if c.Mode == "" {
		c.Mode = LLMModeLocal
	}
	if strings.TrimSpace(c.BaseURL) == "" {
		c.BaseURL = "http://localhost:1234/v1"
	}
	if strings.TrimSpace(c.ModelName) == "" {
		c.ModelName = "mmpro"
	}
	if c.TimeoutSeconds <= 0 {
		c.TimeoutSeconds = 60.0
	}
	return c
}

// EndpointURL returns the normalized POST /chat/completions endpoint URL.
func (c LLMConfig) EndpointURL() string {
	base := strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
	if strings.HasSuffix(base, "/chat/completions") {
		return base
	}
	return base + "/chat/completions"
}

// ModelsURL returns the normalized GET /models URL for health checks.
func (c LLMConfig) ModelsURL() string {
	base := strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
	base = strings.TrimSuffix(base, "/chat/completions")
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
		hc = &http.Client{
			Timeout: time.Duration(cfg.TimeoutSeconds * float64(time.Second)),
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}
	return &LLMClient{Config: cfg, httpClient: hc}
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

	payload := map[string]any{
		"model": c.Config.ModelName,
		"messages": []map[string]string{
			{"role": "system", "content": l1RefineSystemPrompt},
			{"role": "user", "content": userPrompt},
		},
		"temperature": c.Config.Temperature,
		"stream":      false,
	}

	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return llmRefineResult{Score: baseScore, Feedback: baseFeedback, Degraded: true}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Config.EndpointURL(), bytes.NewReader(bodyBytes))
	if err != nil {
		return llmRefineResult{Score: baseScore, Feedback: baseFeedback, Degraded: true}
	}
	req.Header = c.Config.BuildHeaders()

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return llmRefineResult{Score: baseScore, Feedback: baseFeedback, Degraded: true}
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil || resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return llmRefineResult{Score: baseScore, Feedback: baseFeedback, Degraded: true}
	}

	var chatResp struct {
		Choices []struct {
			Message struct {
				Content any `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(respBytes, &chatResp); err != nil || len(chatResp.Choices) == 0 {
		return llmRefineResult{Score: baseScore, Feedback: baseFeedback, Degraded: true}
	}

	content := extractOpenAIMessageText(chatResp.Choices[0].Message.Content)
	parsed, err := extractJSONObject(content)
	if err != nil {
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

// HealthCheck probes GET {base}/models for OpenAI-compatible LLM readiness.
func (c *LLMClient) HealthCheck(ctx context.Context) map[string]any {
	url := c.Config.ModelsURL()
	probeCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, url, nil)
	if err != nil {
		return map[string]any{
			"ok":       false,
			"mode":     string(c.Config.Mode),
			"endpoint": url,
			"detail":   fmt.Sprintf("构造探测请求失败：%v", err),
		}
	}
	req.Header = c.Config.BuildHeaders()

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return map[string]any{
			"ok":       false,
			"mode":     string(c.Config.Mode),
			"endpoint": url,
			"detail":   fmt.Sprintf("无法连接语义大模型服务：%v", err),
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
	detail := "语义大模型服务可达"
	if !ok {
		detail = fmt.Sprintf("服务返回异常状态码 (%d)", resp.StatusCode)
	}
	return map[string]any{
		"ok":          ok,
		"mode":        string(c.Config.Mode),
		"endpoint":    url,
		"status_code": resp.StatusCode,
		"models":      models,
		"detail":      detail,
	}
}
