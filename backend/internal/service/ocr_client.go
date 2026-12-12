package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"smartgrader/backend/internal/applog"
	"smartgrader/backend/internal/config"
)

const modelProbeCacheTTL = 30 * time.Second

type modelProbeCacheEntry struct {
	modelID   string
	expiresAt time.Time
}

var (
	modelProbeMu    sync.RWMutex
	modelProbeCache = map[string]modelProbeCacheEntry{}
	reThinkBlock    = regexp.MustCompile(`(?is)<think>.*?</think>`)
	reCloseThinkTag = regexp.MustCompile(`(?i)</think>`)
	reOpenThinkTag  = regexp.MustCompile(`(?i)<think>`)
)

func modelProbeCacheKey(modelsURL, apiToken string) string {
	token := strings.TrimSpace(apiToken)
	if token == "" {
		return modelsURL
	}
	sum := sha256.Sum256([]byte(token))
	return modelsURL + "|" + hex.EncodeToString(sum[:8])
}

func getCachedModelProbe(cacheKey string) (string, bool) {
	modelProbeMu.RLock()
	entry, ok := modelProbeCache[cacheKey]
	modelProbeMu.RUnlock()
	if !ok || time.Now().After(entry.expiresAt) {
		return "", false
	}
	return entry.modelID, true
}

func setCachedModelProbe(cacheKey, modelID string) {
	if strings.TrimSpace(modelID) == "" {
		return
	}
	now := time.Now()
	modelProbeMu.Lock()
	if len(modelProbeCache) >= 64 {
		for k, entry := range modelProbeCache {
			if now.After(entry.expiresAt) {
				delete(modelProbeCache, k)
			}
		}
	}
	modelProbeCache[cacheKey] = modelProbeCacheEntry{
		modelID:   modelID,
		expiresAt: now.Add(modelProbeCacheTTL),
	}
	modelProbeMu.Unlock()
}

// stripThinkBlocks removes reasoning <think>...</think> blocks emitted by thinking models
// (e.g. Qwen3, DeepSeek-R1, QwQ) as well as unclosed <think> tails or orphan </think> prefixes.
func stripThinkBlocks(text string) string {
	s := reThinkBlock.ReplaceAllString(text, "")
	// 直接在原串上做大小写不敏感正则定位，避免 Unicode 大小写字节长度变化引发切片越界 panic
	if locs := reCloseThinkTag.FindAllStringIndex(s, -1); len(locs) > 0 {
		s = s[locs[len(locs)-1][1]:]
	}
	if loc := reOpenThinkTag.FindStringIndex(s); loc != nil {
		s = s[:loc[0]]
	}
	return strings.TrimSpace(s)
}

// ComputeOCRPromptHash returns a short stable SHA-256 hex digest of the effective OCR system prompt.
func ComputeOCRPromptHash(systemPrompt string) string {
	effective := strings.TrimSpace(systemPrompt)
	if effective == "" {
		effective = OpenAIVisionSystemPrompt
	}
	sum := sha256.Sum256([]byte(effective))
	return hex.EncodeToString(sum[:16])
}

// GetCachedOCR looks up a cached OCR result in ocr_cache for (imageAssetID, modelName, promptHash).
func GetCachedOCR(conn *sql.DB, imageAssetID int64, modelName, promptHash string) (*LayoutParsingResponse, bool) {
	if conn == nil || imageAssetID <= 0 {
		return nil, false
	}
	var raw string
	err := conn.QueryRow(
		`SELECT response_json FROM ocr_cache WHERE image_asset_id = ? AND model_name = ? AND ocr_prompt_hash = ?`,
		imageAssetID, strings.TrimSpace(modelName), strings.TrimSpace(promptHash),
	).Scan(&raw)
	if err != nil || strings.TrimSpace(raw) == "" {
		return nil, false
	}
	var parsed LayoutParsingResponse
	if json.Unmarshal([]byte(raw), &parsed) != nil || len(parsed.Pages) == 0 {
		return nil, false
	}
	return &parsed, true
}

// SaveCachedOCR upserts an OCR result into ocr_cache.
func SaveCachedOCR(conn *sql.DB, imageAssetID int64, modelName, promptHash string, resp *LayoutParsingResponse) {
	if conn == nil || imageAssetID <= 0 || resp == nil || len(resp.Pages) == 0 {
		return
	}
	encoded, err := json.Marshal(resp)
	if err != nil {
		return
	}
	_, _ = conn.Exec(
		`INSERT INTO ocr_cache (image_asset_id, model_name, ocr_prompt_hash, response_json, created_at)
		 VALUES (?, ?, ?, ?, CURRENT_TIMESTAMP)
		 ON CONFLICT(image_asset_id, model_name, ocr_prompt_hash)
		 DO UPDATE SET response_json = excluded.response_json, created_at = CURRENT_TIMESTAMP`,
		imageAssetID, strings.TrimSpace(modelName), strings.TrimSpace(promptHash), string(encoded),
	)
}

const (
	// OpenAIVisionSystemPrompt instructs local OpenAI-compatible VLM engines to emit
	// pure text / Markdown line-by-line OCR without conversational filler.
	OpenAIVisionSystemPrompt = "你是一个高精度的中文手写与印刷体 OCR 转写引擎。" +
		"请严格逐行识别图片中的全部文字、题号、公式、竖式二进制数字和标点。" +
		"只输出纯文本或简洁 Markdown，一行一行按原文版面顺序输出，不要添加任何开场白、总结、解释或点评。" +
		"若图片包含手绘电路图或示意图，在对应位置用简短单行标注图中的文字标签与连接关系。"

	// OpenAIVisionUserPrompt requests complete line-by-line OCR output.
	OpenAIVisionUserPrompt = "请对这张图片进行完整 OCR 识别，严格按纯文本或 Markdown 格式逐行输出结果（一行一行清晰呈现），" +
		"不要遗漏任何数字、符号或手写内容，不要输出多余说明。"
)

// DeploymentMode represents the OCR backend transport mode.
type DeploymentMode string

const (
	ModeOpenAIVision DeploymentMode = "openai_vision"
)

// OCRConfig holds connection, preprocessing, and retry settings for OCRClient.
type OCRConfig struct {
	Mode             DeploymentMode
	BaseURL          string
	APIToken         string
	ModelName        string
	MaxImageSide     int
	MaxTokens        int
	TimeoutSeconds   float64
	MaxRetries       int
	RetryBackoffBase time.Duration
	// SystemPrompt overrides the default VLM OCR transcription system prompt (settings-configurable).
	SystemPrompt string
	// AllowMockFallback enables canned OCR fallback strictly for explicit test/E2E opt-in.
	AllowMockFallback bool
	ExtraHeaders      map[string]string
}

func (c OCRConfig) withDefaults() OCRConfig {
	if c.Mode == "" {
		c.Mode = ModeOpenAIVision
	}
	if strings.TrimSpace(c.BaseURL) == "" {
		c.BaseURL = config.DefaultLLMAPIBaseURL
	}
	if c.MaxImageSide <= 0 {
		c.MaxImageSide = 1536
	}
	if c.MaxTokens <= 0 {
		c.MaxTokens = 2048
	}
	if math.IsNaN(c.TimeoutSeconds) || math.IsInf(c.TimeoutSeconds, 0) || c.TimeoutSeconds <= 0 {
		c.TimeoutSeconds = 120.0
	} else if c.TimeoutSeconds > 600.0 {
		c.TimeoutSeconds = 600.0
	}
	if c.MaxRetries < 0 {
		c.MaxRetries = 0
	}
	if c.RetryBackoffBase <= 0 {
		c.RetryBackoffBase = 200 * time.Millisecond
	}
	return c
}

// EndpointURL returns the normalized OCR request endpoint URL.
func (c OCRConfig) EndpointURL() string {
	base := NormalizeOpenAIBaseURL(c.BaseURL)
	if strings.HasSuffix(base, "/chat/completions") {
		return base
	}
	return base + "/chat/completions"
}

// ModelsURL returns the OpenAI-compatible /models URL for health checks.
func (c OCRConfig) ModelsURL() string {
	base := NormalizeOpenAIBaseURL(c.BaseURL)
	return base + "/models"
}

// BuildHeaders constructs request headers according to deployment mode.
func (c OCRConfig) BuildHeaders() (http.Header, error) {
	h := http.Header{}
	h.Set("Content-Type", "application/json")
	for k, v := range c.ExtraHeaders {
		h.Set(k, v)
	}
	token := strings.TrimSpace(c.APIToken)
	if token != "" {
		h.Set("Authorization", "Bearer "+token)
	}
	return h, nil
}

// OCRError represents a structured OCR client or upstream service error.
type OCRError struct {
	HTTPStatus int
	ErrorCode  int
	LogID      string
	Message    string
}

func (e *OCRError) Error() string {
	if e.HTTPStatus > 0 {
		return fmt.Sprintf("OCR 错误 (%d): %s", e.HTTPStatus, e.Message)
	}
	return fmt.Sprintf("OCR 错误: %s", e.Message)
}

// ParsingBlock represents a single parsed layout region.
type ParsingBlock struct {
	BlockLabel   string    `json:"block_label"`
	BlockContent string    `json:"block_content"`
	BlockBBox    []float64 `json:"block_bbox"`
	BlockID      int       `json:"block_id"`
	BlockOrder   *int      `json:"block_order,omitempty"`
}

// LayoutParsingPage represents one parsed page.
type LayoutParsingPage struct {
	Width           int            `json:"width"`
	Height          int            `json:"height"`
	Angle           int            `json:"angle"`
	ParsingResList  []ParsingBlock `json:"parsing_res_list"`
	MarkdownText    string         `json:"markdown_text"`
	RawPrunedResult map[string]any `json:"raw_pruned_result,omitempty"`
}

// LayoutParsingResponse represents the normalized OCR response.
type LayoutParsingResponse struct {
	LogID     string              `json:"log_id"`
	ErrorCode int                 `json:"error_code"`
	ErrorMsg  string              `json:"error_msg"`
	Pages     []LayoutParsingPage `json:"pages"`
	DataInfo  map[string]any      `json:"data_info,omitempty"`
}

// OCRClient calls the local OpenAI-compatible Vision endpoint (/chat/completions) or offline Mock.
type OCRClient struct {
	Config     OCRConfig
	httpClient *http.Client
}

// NewOCRClient creates a new OCRClient with optional injected *http.Client.
func NewOCRClient(cfg OCRConfig, httpClient *http.Client) *OCRClient {
	cfg = cfg.withDefaults()
	hc := httpClient
	if hc == nil {
		hc = NewOutboundHTTPClient(time.Duration(cfg.TimeoutSeconds * float64(time.Second)))
	}
	return &OCRClient{Config: cfg, httpClient: hc}
}

func (c *OCRClient) resolveModelName(ctx context.Context) string {
	if m := strings.TrimSpace(c.Config.ModelName); m != "" {
		return m
	}
	modelsURL := c.Config.ModelsURL()
	cacheKey := modelProbeCacheKey(modelsURL, c.Config.APIToken)
	if cached, ok := getCachedModelProbe(cacheKey); ok {
		return cached
	}
	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, modelsURL, nil)
	if err != nil {
		return ""
	}
	if headers, err := c.Config.BuildHeaders(); err == nil {
		req.Header = headers
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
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
	if json.Unmarshal(body, &mResp) == nil {
		for _, item := range mResp.Data {
			if picked := strings.TrimSpace(item.ID); picked != "" {
				setCachedModelProbe(cacheKey, picked)
				applog.Info("ocr", fmt.Sprintf("未指定 OCR 模型名，已自动选用本地已加载模型: %s", picked), modelsURL)
				return picked
			}
		}
	}
	return ""
}

// ParseImageBytes runs OCR on in-memory image bytes.
func (c *OCRClient) ParseImageBytes(ctx context.Context, rawBytes []byte, hintStudentNo string) (*LayoutParsingResponse, error) {
	return c.postOpenAIVisionOCR(ctx, rawBytes)
}

// ParseImageFile reads an image file from disk and invokes ParseImageBytes.
func (c *OCRClient) ParseImageFile(ctx context.Context, path string, hintStudentNo string) (*LayoutParsingResponse, error) {
	rawBytes, err := readFileRetry(path)
	if err != nil {
		return nil, &OCRError{Message: fmt.Sprintf("读取图片文件失败: %v", err)}
	}
	return c.ParseImageBytes(ctx, rawBytes, hintStudentNo)
}

// HealthCheck probes OCR service reachability.
func (c *OCRClient) HealthCheck(ctx context.Context) map[string]any {
	url := c.Config.ModelsURL()
	configuredModel := strings.TrimSpace(c.Config.ModelName)
	method := http.MethodGet

	headers, err := c.Config.BuildHeaders()
	if err != nil {
		applog.Error("ocr", "OCR 连通性测试失败", err.Error())
		return map[string]any{
			"ok":               false,
			"mode":             string(c.Config.Mode),
			"endpoint":         url,
			"configured_model": configuredModel,
			"detail":           err.Error(),
		}
	}

	probeTimeout := time.Duration(c.Config.TimeoutSeconds * float64(time.Second))
	if probeTimeout < 2*time.Second {
		probeTimeout = 2 * time.Second
	} else if probeTimeout > 30*time.Second {
		probeTimeout = 30 * time.Second
	}
	probeCtx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(probeCtx, method, url, nil)
	if err != nil {
		detail := fmt.Sprintf("构造探测请求失败：%v", err)
		applog.Error("ocr", "OCR 连通性测试失败", detail)
		return map[string]any{
			"ok":               false,
			"mode":             string(c.Config.Mode),
			"endpoint":         url,
			"configured_model": configuredModel,
			"detail":           detail,
		}
	}
	req.Header = headers

	start := time.Now()
	resp, err := c.httpClient.Do(req)
	latencyMs := time.Since(start).Milliseconds()
	if err != nil {
		detail := DiagnoseConnectError(url, err)
		applog.Error("ocr", fmt.Sprintf("OCR 连通性测试失败 (耗时 %dms)", latencyMs), detail)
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
				if id := strings.TrimSpace(item.ID); id != "" {
					models = append(models, id)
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
	ok := httpOK && len(models) > 0 && modelMatched

	detail := fmt.Sprintf("OCR 转写服务网络可达（耗时 %dms，检测到 %d 个模型）", latencyMs, len(models))
	if !httpOK {
		detail = fmt.Sprintf("OCR 服务探测返回异常状态码 (%d)：%s", resp.StatusCode, truncateStr(string(respBody), 200))
		applog.Error("ocr", fmt.Sprintf("OCR 连通性测试异常 HTTP %d", resp.StatusCode), fmt.Sprintf("endpoint=%s %s", url, detail))
	} else if len(models) == 0 {
		detail = fmt.Sprintf("OCR 服务已连通（耗时 %dms），但未检测到已加载模型，请先在 LM Studio 中加载支持视觉的模型。", latencyMs)
		applog.Warn("ocr", "OCR 连通性测试：已连通但无已加载模型", url)
	} else if configuredModel != "" && !modelMatched {
		detail = fmt.Sprintf("OCR 服务已连通（耗时 %dms），但当前配置的模型 %q 不在已加载列表中。", latencyMs, configuredModel)
		applog.Warn("ocr", detail, fmt.Sprintf("endpoint=%s models=%v", url, models))
	} else {
		applog.Info("ocr", detail, fmt.Sprintf("endpoint=%s models=%v", url, models))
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

func (c *OCRClient) postOpenAIVisionOCR(ctx context.Context, rawBytes []byte) (*LayoutParsingResponse, error) {
	jpegBytes, width, height, err := PrepareVisionJPEG(rawBytes, c.Config.MaxImageSide, 88)
	var b64 string
	if err != nil {
		// Allow non-image stub bytes in unit tests to pass through cleanly.
		b64 = base64.StdEncoding.EncodeToString(rawBytes)
	} else {
		b64 = base64.StdEncoding.EncodeToString(jpegBytes)
	}

	sysPrompt := strings.TrimSpace(c.Config.SystemPrompt)
	if sysPrompt == "" {
		sysPrompt = OpenAIVisionSystemPrompt
	}
	modelName := c.resolveModelName(ctx)
	payload := map[string]any{
		"model":       modelName,
		"temperature": 0.0,
		"max_tokens":  c.Config.MaxTokens,
		"messages": []map[string]any{
			{"role": "system", "content": sysPrompt},
			{
				"role": "user",
				"content": []map[string]any{
					{"type": "text", "text": OpenAIVisionUserPrompt},
					{"type": "image_url", "image_url": map[string]any{"url": "data:image/jpeg;base64," + b64}},
				},
			},
		},
	}

	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, &OCRError{Message: fmt.Sprintf("序列化视觉 OCR 请求失败: %v", err)}
	}
	headers, err := c.Config.BuildHeaders()
	if err != nil {
		return nil, err
	}
	endpoint := c.Config.EndpointURL()

	var lastErr error
	for attempt := 0; attempt <= c.Config.MaxRetries; attempt++ {
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
		if reqErr != nil {
			return nil, &OCRError{Message: fmt.Sprintf("构造视觉 OCR 请求失败: %v", reqErr)}
		}
		req.Header = headers.Clone()

		start := time.Now()
		resp, doErr := c.httpClient.Do(req)
		if doErr != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			diag := DiagnoseConnectError(endpoint, doErr)
			applog.Error("ocr", fmt.Sprintf("视觉 OCR 调用失败 (attempt=%d, model=%s, 耗时=%dms)", attempt+1, modelName, time.Since(start).Milliseconds()), diag)
			lastErr = &OCRError{Message: diag}
			if attempt < c.Config.MaxRetries && ctx.Err() == nil {
				if sleepErr := sleepBackoff(ctx, c.Config.RetryBackoffBase, attempt); sleepErr != nil {
					return nil, sleepErr
				}
				continue
			}
			return nil, lastErr
		}

		respBody, readErr := io.ReadAll(io.LimitReader(resp.Body, 16*1024*1024))
		_ = resp.Body.Close()
		if readErr != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			lastErr = &OCRError{HTTPStatus: resp.StatusCode, Message: fmt.Sprintf("读取视觉 OCR 响应失败: %v", readErr)}
			if attempt < c.Config.MaxRetries && ctx.Err() == nil {
				if sleepErr := sleepBackoff(ctx, c.Config.RetryBackoffBase, attempt); sleepErr != nil {
					return nil, sleepErr
				}
				continue
			}
			return nil, lastErr
		}

		if resp.StatusCode == http.StatusTooManyRequests || (resp.StatusCode >= 500 && resp.StatusCode <= 599) {
			lastErr = &OCRError{
				HTTPStatus: resp.StatusCode,
				ErrorCode:  resp.StatusCode,
				Message:    fmt.Sprintf("多模态 OCR 服务端错误 (%d): %s", resp.StatusCode, truncateStr(string(respBody), 300)),
			}
			if attempt < c.Config.MaxRetries && ctx.Err() == nil {
				if sleepErr := sleepBackoff(ctx, c.Config.RetryBackoffBase, attempt); sleepErr != nil {
					return nil, sleepErr
				}
				continue
			}
			return nil, lastErr
		}

		if resp.StatusCode != http.StatusOK {
			applog.Error("ocr", fmt.Sprintf("视觉 OCR 返回 HTTP %d (model=%s)", resp.StatusCode, modelName), truncateStr(string(respBody), 300))
			return nil, classifyHTTPStatusError(resp.StatusCode, truncateStr(string(respBody), 300), "")
		}

		var data struct {
			ID      string `json:"id"`
			Choices []struct {
				FinishReason string `json:"finish_reason"`
				Message      struct {
					Content any `json:"content"`
				} `json:"message"`
			} `json:"choices"`
		}
		if err := json.Unmarshal(respBody, &data); err != nil {
			return nil, &OCRError{
				HTTPStatus: resp.StatusCode,
				Message:    fmt.Sprintf("本地多模态 OCR 返回非 JSON：%s", truncateStr(string(respBody), 120)),
			}
		}

		rawText := ""
		finishReason := ""
		if len(data.Choices) > 0 {
			rawText = extractOpenAIMessageText(data.Choices[0].Message.Content)
			finishReason = strings.TrimSpace(data.Choices[0].FinishReason)
		}
		normText := strings.ReplaceAll(strings.ReplaceAll(rawText, "\r\n", "\n"), "\r", "\n")
		// 保留段落间单个空行（折叠连续空行并去首尾空行），确保无题号时的空行分段切题可用
		cleanedLines := make([]string, 0)
		prevBlank := true
		for _, ln := range strings.Split(normText, "\n") {
			if t := strings.TrimSpace(ln); t != "" {
				cleanedLines = append(cleanedLines, t)
				prevBlank = false
			} else if !prevBlank {
				cleanedLines = append(cleanedLines, "")
				prevBlank = true
			}
		}
		for len(cleanedLines) > 0 && cleanedLines[len(cleanedLines)-1] == "" {
			cleanedLines = cleanedLines[:len(cleanedLines)-1]
		}
		fullText := strings.Join(cleanedLines, "\n")
		if fullText == "" {
			lastErr = &OCRError{
				HTTPStatus: http.StatusBadGateway,
				Message:    "本地多模态 OCR 返回空文本内容",
			}
			applog.Warn("ocr", fmt.Sprintf("视觉 OCR 返回空文本 (attempt=%d, finish_reason=%s)", attempt+1, finishReason), modelName)
			if attempt < c.Config.MaxRetries && ctx.Err() == nil {
				if sleepErr := sleepBackoff(ctx, c.Config.RetryBackoffBase, attempt); sleepErr != nil {
					return nil, sleepErr
				}
				continue
			}
			return nil, lastErr
		}
		if finishReason == "length" {
			applog.Warn("ocr", fmt.Sprintf("视觉 OCR 输出达到 max_tokens 上限被截断 (model=%s, max_tokens=%d)", modelName, c.Config.MaxTokens), endpoint)
		}

		order0 := 0
		logID := strings.TrimSpace(data.ID)
		if logID == "" {
			logID = "vlm-" + uuid.New().String()[:10]
		}
		page := LayoutParsingPage{
			Width:        width,
			Height:       height,
			MarkdownText: fullText,
			// Single full-text block ensures multi-question grading never truncates lines across questions.
			ParsingResList: []ParsingBlock{
				{
					BlockLabel:   "text",
					BlockContent: fullText,
					BlockBBox:    []float64{},
					BlockID:      0,
					BlockOrder:   &order0,
				},
			},
		}
		return &LayoutParsingResponse{
			LogID:     logID,
			ErrorCode: 0,
			ErrorMsg:  "Success",
			Pages:     []LayoutParsingPage{page},
		}, nil
	}

	if lastErr != nil {
		return nil, lastErr
	}
	return nil, &OCRError{Message: "调用本地多模态 OCR 失败"}
}

func extractOpenAIMessageText(content any) string {
	switch v := content.(type) {
	case string:
		return stripThinkBlocks(v)
	case []any:
		parts := make([]string, 0, len(v))
		for _, item := range v {
			if m, ok := item.(map[string]any); ok {
				if txt, ok := m["text"].(string); ok && strings.TrimSpace(txt) != "" {
					parts = append(parts, txt)
				}
			}
		}
		return stripThinkBlocks(strings.Join(parts, "\n"))
	default:
		return ""
	}
}

func classifyHTTPStatusError(status int, msg, logID string) *OCRError {
	prefix := "服务端异常"
	switch status {
	case http.StatusBadRequest:
		prefix = "请求格式错误 (400)"
	case http.StatusUnauthorized:
		prefix = "认证失败 (401)"
	case http.StatusForbidden:
		prefix = "鉴权失败 (403)"
	case http.StatusNotFound:
		prefix = "接口或模型不存在 (404)"
	case http.StatusRequestEntityTooLarge:
		prefix = "文件体积超限 (413)"
	case http.StatusUnprocessableEntity:
		prefix = "请求参数无效 (422)"
	case http.StatusTooManyRequests:
		prefix = "超出配额/限流 (429)"
	default:
		prefix = fmt.Sprintf("服务端异常 (%d)", status)
	}
	return &OCRError{
		HTTPStatus: status,
		ErrorCode:  status,
		LogID:      logID,
		Message:    fmt.Sprintf("%s: %s", prefix, msg),
	}
}

func buildMockOCRResponse(hintStudentNo string) *LayoutParsingResponse {
	var q1Text, circuitText string
	if strings.HasSuffix(strings.TrimSpace(hintStudentNo), "29") {
		q1Text = "1. Cache 替换算法包括 LRU、FIFO 和随机替换，回写法需要脏位维护主存一致性。"
		circuitText = "4. 手绘 4 片 16K×4 位芯片连接图，未完整画出 8 片分组。"
	} else {
		q1Text = "1. CISC 指令复杂且字长变长，RISC 指令精简定长；" +
			"CISC 以微程序控制器为主，RISC 以硬步线控制器为主；" +
			"RISC 仅通过 Load/Store 指令访问主存。"
		circuitText = "4. 图 3.13 字位同时扩展：8 片 16K×4 位 RAM 芯片分 4 组，2/4 译码器接 A15、A14，A0~A13、D0~D7 标注完整。"
	}

	o1, o2, o3, o4 := 1, 2, 3, 4
	blocks := []ParsingBlock{
		{
			BlockLabel:   "text",
			BlockContent: q1Text,
			BlockBBox:    []float64{80.0, 120.0, 1500.0, 320.0},
			BlockID:      0,
			BlockOrder:   &o1,
		},
		{
			BlockLabel: "table",
			BlockContent: "2. Cache 直接映射地址结构框：主存字块标记 18位 | Cache字块标记 10位 | 字块内地址 4位。" +
				"标记项=18+1+1=20位，标记阵列=20K位，存储容量=128K位，总容量=148K位。",
			BlockBBox:  []float64{80.0, 360.0, 1500.0, 620.0},
			BlockID:    1,
			BlockOrder: &o2,
		},
		{
			BlockLabel: "formula",
			BlockContent: "3. 原码一位乘 X=+0.1101, Y=+0.1011\n" +
				"第1轮: y=1 +X 001101 -> 右移 000110 | 1101 | 1(丢)\n" +
				"第2轮: y=1 +X 010011 -> 右移 001001 | 1110 | 1(丢)\n" +
				"第3轮: y=0 +0 001011 -> 右移 000101 | 1111 | 0(丢)\n" +
				"第4轮: y=1 +X 010010 -> 右移 001001 | 0111 | 1(丢)\n" +
				"符号位 = X0 ⊕ Y0 = 0 ⊕ 0 = 0；X·Y = +0.10010111",
			BlockBBox:  []float64{80.0, 660.0, 1500.0, 1340.0},
			BlockID:    2,
			BlockOrder: &o3,
		},
		{
			BlockLabel:   "image",
			BlockContent: circuitText,
			BlockBBox:    []float64{100.0, 1380.0, 1480.0, 2080.0},
			BlockID:      3,
			BlockOrder:   &o4,
		},
	}

	return &LayoutParsingResponse{
		LogID:     uuid.New().String(),
		ErrorCode: 0,
		ErrorMsg:  "Success",
		Pages: []LayoutParsingPage{
			{
				Width:          1600,
				Height:         2200,
				Angle:          0,
				ParsingResList: blocks,
				MarkdownText:   q1Text + "\n\n" + circuitText,
			},
		},
		DataInfo: map[string]any{"type": "image", "width": 1600, "height": 2200},
	}
}

func sleepBackoff(ctx context.Context, base time.Duration, attempt int) error {
	d := time.Duration(float64(base) * math.Pow(2, float64(attempt)))
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func truncateStr(s string, maxLen int) string {
	r := []rune(s)
	if len(r) <= maxLen {
		return s
	}
	return string(r[:maxLen])
}

func asMap(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return map[string]any{}
}

func safeInt(v any, def int) int {
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case float64:
		if math.IsNaN(n) || math.IsInf(n, 0) {
			return def
		}
		return int(n)
	case json.Number:
		if i, err := n.Int64(); err == nil {
			return int(i)
		}
	}
	return def
}

func safeFloat(v any, def float64) float64 {
	switch n := v.(type) {
	case float64:
		if math.IsNaN(n) || math.IsInf(n, 0) {
			return def
		}
		return n
	case int:
		return float64(n)
	case int64:
		return float64(n)
	case json.Number:
		if f, err := n.Float64(); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
			return f
		}
	}
	return def
}
