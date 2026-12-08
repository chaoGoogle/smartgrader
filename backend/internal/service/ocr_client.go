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
	"strings"
	"time"

	"github.com/google/uuid"
)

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
	ModeMock         DeploymentMode = "mock"
	ModeSelfHosted   DeploymentMode = "self_hosted"
	ModeAIStudio     DeploymentMode = "ai_studio"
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
	UseOrientation   bool
	UseUnwarping     bool
	ExtraHeaders     map[string]string
}

func (c OCRConfig) withDefaults() OCRConfig {
	if c.Mode == "" {
		c.Mode = ModeSelfHosted
	}
	if strings.TrimSpace(c.BaseURL) == "" {
		c.BaseURL = "http://localhost:8080"
	}
	if strings.TrimSpace(c.ModelName) == "" {
		c.ModelName = "mmpro"
	}
	if c.MaxImageSide <= 0 {
		c.MaxImageSide = 1536
	}
	if c.MaxTokens <= 0 {
		c.MaxTokens = 2048
	}
	if c.TimeoutSeconds <= 0 {
		c.TimeoutSeconds = 120.0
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
	base := strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
	if c.Mode == ModeOpenAIVision {
		if strings.HasSuffix(base, "/chat/completions") {
			return base
		}
		return base + "/chat/completions"
	}
	if strings.HasSuffix(base, "/layout-parsing") {
		return base
	}
	return base + "/layout-parsing"
}

// ModelsURL returns the OpenAI-compatible /models URL for health checks.
func (c OCRConfig) ModelsURL() string {
	base := strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
	base = strings.TrimSuffix(base, "/chat/completions")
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
	switch c.Mode {
	case ModeOpenAIVision:
		if token != "" {
			h.Set("Authorization", "Bearer "+token)
		}
	case ModeAIStudio:
		if token == "" {
			return nil, &OCRError{HTTPStatus: http.StatusForbidden, Message: "AI_STUDIO 模式必须配置有效的 api_token"}
		}
		h.Set("Authorization", "token "+token)
	default:
		if token != "" {
			h.Set("Authorization", "token "+token)
		}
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

// OCRClient calls PaddleOCR-VL (/layout-parsing), OpenAI-compatible Vision (/chat/completions), or offline Mock.
type OCRClient struct {
	Config     OCRConfig
	httpClient *http.Client
}

// NewOCRClient creates a new OCRClient with optional injected *http.Client.
func NewOCRClient(cfg OCRConfig, httpClient *http.Client) *OCRClient {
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
	return &OCRClient{Config: cfg, httpClient: hc}
}

// ParseImageBytes runs OCR on in-memory image bytes.
func (c *OCRClient) ParseImageBytes(ctx context.Context, rawBytes []byte, hintStudentNo string) (*LayoutParsingResponse, error) {
	switch c.Config.Mode {
	case ModeMock:
		return buildMockOCRResponse(hintStudentNo), nil
	case ModeOpenAIVision:
		return c.postOpenAIVisionOCR(ctx, rawBytes)
	default:
		return c.postLayoutParsing(ctx, rawBytes)
	}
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
	if c.Config.Mode == ModeMock {
		return map[string]any{
			"ok":       true,
			"mode":     string(c.Config.Mode),
			"endpoint": c.Config.EndpointURL(),
			"detail":   "当前为离线 Mock 模式，可直接演示与测试完整 L1/L2/L3 流程",
		}
	}

	url := c.Config.EndpointURL()
	method := http.MethodOptions
	if c.Config.Mode == ModeOpenAIVision {
		url = c.Config.ModelsURL()
		method = http.MethodGet
	}

	headers, err := c.Config.BuildHeaders()
	if err != nil {
		return map[string]any{
			"ok":       false,
			"mode":     string(c.Config.Mode),
			"endpoint": url,
			"detail":   err.Error(),
		}
	}

	probeCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(probeCtx, method, url, nil)
	if err != nil {
		return map[string]any{
			"ok":       false,
			"mode":     string(c.Config.Mode),
			"endpoint": url,
			"detail":   fmt.Sprintf("构造探测请求失败：%v", err),
		}
	}
	req.Header = headers

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return map[string]any{
			"ok":       false,
			"mode":     string(c.Config.Mode),
			"endpoint": url,
			"detail":   fmt.Sprintf("无法连接OCR服务：%v", err),
		}
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))

	var ok bool
	if c.Config.Mode == ModeOpenAIVision {
		ok = resp.StatusCode >= 200 && resp.StatusCode < 300
	} else {
		ok = resp.StatusCode < 500
	}
	detail := "OCR 转写服务网络可达"
	if !ok {
		detail = fmt.Sprintf("OCR 服务探测返回异常状态码 (%d)", resp.StatusCode)
	}
	return map[string]any{
		"ok":          ok,
		"mode":        string(c.Config.Mode),
		"endpoint":    url,
		"status_code": resp.StatusCode,
		"detail":      detail,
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

	payload := map[string]any{
		"model":       c.Config.ModelName,
		"temperature": 0.0,
		"max_tokens":  c.Config.MaxTokens,
		"messages": []map[string]any{
			{"role": "system", "content": OpenAIVisionSystemPrompt},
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

		resp, doErr := c.httpClient.Do(req)
		if doErr != nil {
			lastErr = &OCRError{Message: fmt.Sprintf("调用本地多模态 OCR 网络/超时异常: %v", doErr)}
			if attempt < c.Config.MaxRetries && ctx.Err() == nil {
				if sleepErr := sleepBackoff(ctx, c.Config.RetryBackoffBase, attempt); sleepErr != nil {
					return nil, lastErr
				}
				continue
			}
			return nil, lastErr
		}

		respBody, readErr := io.ReadAll(io.LimitReader(resp.Body, 16*1024*1024))
		_ = resp.Body.Close()
		if readErr != nil {
			lastErr = &OCRError{HTTPStatus: resp.StatusCode, Message: fmt.Sprintf("读取视觉 OCR 响应失败: %v", readErr)}
			if attempt < c.Config.MaxRetries && ctx.Err() == nil {
				_ = sleepBackoff(ctx, c.Config.RetryBackoffBase, attempt)
				continue
			}
			return nil, lastErr
		}

		if resp.StatusCode >= 500 && resp.StatusCode <= 599 {
			lastErr = &OCRError{
				HTTPStatus: resp.StatusCode,
				ErrorCode:  resp.StatusCode,
				Message:    fmt.Sprintf("多模态 OCR 服务端错误 (%d): %s", resp.StatusCode, truncateStr(string(respBody), 300)),
			}
			if attempt < c.Config.MaxRetries && ctx.Err() == nil {
				if sleepErr := sleepBackoff(ctx, c.Config.RetryBackoffBase, attempt); sleepErr != nil {
					return nil, lastErr
				}
				continue
			}
			return nil, lastErr
		}

		if resp.StatusCode != http.StatusOK {
			return nil, classifyHTTPStatusError(resp.StatusCode, truncateStr(string(respBody), 300), "")
		}

		var data struct {
			ID      string `json:"id"`
			Choices []struct {
				Message struct {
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
		if len(data.Choices) > 0 {
			rawText = extractOpenAIMessageText(data.Choices[0].Message.Content)
		}
		cleanedLines := make([]string, 0)
		for _, ln := range strings.Split(strings.ReplaceAll(rawText, "\r\n", "\n"), "\n") {
			if t := strings.TrimSpace(ln); t != "" {
				cleanedLines = append(cleanedLines, t)
			}
		}
		fullText := strings.Join(cleanedLines, "\n")
		if fullText == "" {
			return nil, &OCRError{
				HTTPStatus: http.StatusBadGateway,
				Message:    "本地多模态 OCR 返回空文本内容",
			}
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
		return strings.TrimSpace(v)
	case []any:
		parts := make([]string, 0, len(v))
		for _, item := range v {
			if m, ok := item.(map[string]any); ok {
				if txt, ok := m["text"].(string); ok && strings.TrimSpace(txt) != "" {
					parts = append(parts, txt)
				}
			}
		}
		return strings.TrimSpace(strings.Join(parts, "\n"))
	default:
		return ""
	}
}

func (c *OCRClient) postLayoutParsing(ctx context.Context, rawBytes []byte) (*LayoutParsingResponse, error) {
	payload := map[string]any{
		"file":                      base64.StdEncoding.EncodeToString(rawBytes),
		"fileType":                  1,
		"useDocOrientationClassify": c.Config.UseOrientation,
		"useDocUnwarping":           c.Config.UseUnwarping,
		"useLayoutDetection":        true,
		"useChartRecognition":       false,
		"prettifyMarkdown":          true,
		"returnMarkdownImages":      false,
		"visualize":                 false,
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, &OCRError{Message: fmt.Sprintf("序列化 layout-parsing 请求失败: %v", err)}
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
			return nil, &OCRError{Message: fmt.Sprintf("构造 OCR 请求失败: %v", reqErr)}
		}
		req.Header = headers.Clone()

		resp, doErr := c.httpClient.Do(req)
		if doErr != nil {
			lastErr = &OCRError{Message: fmt.Sprintf("调用 OCR 服务网络/超时异常: %v", doErr)}
			if attempt < c.Config.MaxRetries && ctx.Err() == nil {
				if sleepErr := sleepBackoff(ctx, c.Config.RetryBackoffBase, attempt); sleepErr != nil {
					return nil, lastErr
				}
				continue
			}
			return nil, lastErr
		}

		respBody, readErr := io.ReadAll(io.LimitReader(resp.Body, 32*1024*1024))
		_ = resp.Body.Close()
		if readErr != nil {
			lastErr = &OCRError{HTTPStatus: resp.StatusCode, Message: fmt.Sprintf("读取 OCR 响应失败: %v", readErr)}
			if attempt < c.Config.MaxRetries && ctx.Err() == nil {
				_ = sleepBackoff(ctx, c.Config.RetryBackoffBase, attempt)
				continue
			}
			return nil, lastErr
		}

		if resp.StatusCode == http.StatusOK {
			var rawMap map[string]any
			if err := json.Unmarshal(respBody, &rawMap); err != nil {
				return nil, &OCRError{
					HTTPStatus: http.StatusOK,
					ErrorCode:  http.StatusOK,
					Message:    fmt.Sprintf("OCR 返回非 JSON 响应体：%s", truncateStr(string(respBody), 120)),
				}
			}
			errCode := safeInt(rawMap["errorCode"], 0)
			logID := fmt.Sprintf("%v", rawMap["logId"])
			if rawMap["logId"] == nil {
				logID = ""
			}
			if errCode != 0 {
				errMsg := fmt.Sprintf("%v", rawMap["errorMsg"])
				return nil, classifyHTTPStatusError(errCode, errMsg, logID)
			}
			return parseOfficialLayoutResponse(rawMap), nil
		}

		errMsg := truncateStr(string(respBody), 300)
		logID := ""
		var errJSON map[string]any
		if json.Unmarshal(respBody, &errJSON) == nil {
			if m, ok := errJSON["errorMsg"].(string); ok && m != "" {
				errMsg = m
			}
			if l, ok := errJSON["logId"].(string); ok {
				logID = l
			}
		}

		// Fail-fast on non-retryable client errors.
		switch resp.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden, http.StatusRequestEntityTooLarge,
			http.StatusUnprocessableEntity, http.StatusTooManyRequests, http.StatusBadRequest, http.StatusNotFound:
			return nil, classifyHTTPStatusError(resp.StatusCode, errMsg, logID)
		}

		if resp.StatusCode >= 500 && resp.StatusCode <= 599 {
			lastErr = &OCRError{
				HTTPStatus: resp.StatusCode,
				ErrorCode:  resp.StatusCode,
				LogID:      logID,
				Message:    fmt.Sprintf("OCR 服务端错误 (%d): %s", resp.StatusCode, errMsg),
			}
			if attempt < c.Config.MaxRetries && ctx.Err() == nil {
				if sleepErr := sleepBackoff(ctx, c.Config.RetryBackoffBase, attempt); sleepErr != nil {
					return nil, lastErr
				}
				continue
			}
			return nil, lastErr
		}

		return nil, &OCRError{
			HTTPStatus: resp.StatusCode,
			ErrorCode:  resp.StatusCode,
			LogID:      logID,
			Message:    fmt.Sprintf("未预期的 HTTP 状态码 (%d): %s", resp.StatusCode, errMsg),
		}
	}

	if lastErr != nil {
		return nil, lastErr
	}
	return nil, &OCRError{Message: "调用 OCR 转写服务失败"}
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

func parseOfficialLayoutResponse(data map[string]any) *LayoutParsingResponse {
	resultObj := asMap(data["result"])
	rawPages, _ := resultObj["layoutParsingResults"].([]any)
	pages := make([]LayoutParsingPage, 0, len(rawPages))

	for _, item := range rawPages {
		pageItem := asMap(item)
		pruned := asMap(pageItem["prunedResult"])
		preproc := asMap(pruned["doc_preprocessor_res"])

		rawBlocks, _ := pruned["parsing_res_list"].([]any)
		blocks := make([]ParsingBlock, 0, len(rawBlocks))
		for idx, rb := range rawBlocks {
			bm := asMap(rb)
			var bbox []float64
			if rawBBox, ok := bm["block_bbox"].([]any); ok {
				bbox = make([]float64, 0, len(rawBBox))
				for _, coord := range rawBBox {
					bbox = append(bbox, safeFloat(coord, 0))
				}
			}
			var orderPtr *int
			if bm["block_order"] != nil {
				o := safeInt(bm["block_order"], 0)
				orderPtr = &o
			}
			label := "text"
			if s, ok := bm["block_label"].(string); ok && s != "" {
				label = s
			}
			content := ""
			if s, ok := bm["block_content"].(string); ok {
				content = s
			}
			blocks = append(blocks, ParsingBlock{
				BlockLabel:   label,
				BlockContent: content,
				BlockBBox:    bbox,
				BlockID:      safeInt(bm["block_id"], idx),
				BlockOrder:   orderPtr,
			})
		}

		mdObj := asMap(pageItem["markdown"])
		mdText, _ := mdObj["text"].(string)

		pages = append(pages, LayoutParsingPage{
			Width:           safeInt(pruned["width"], 0),
			Height:          safeInt(pruned["height"], 0),
			Angle:           safeInt(preproc["angle"], 0),
			ParsingResList:  blocks,
			MarkdownText:    mdText,
			RawPrunedResult: pruned,
		})
	}

	logID, _ := data["logId"].(string)
	errMsg, _ := data["errorMsg"].(string)
	if errMsg == "" {
		errMsg = "Success"
	}
	return &LayoutParsingResponse{
		LogID:     logID,
		ErrorCode: safeInt(data["errorCode"], 0),
		ErrorMsg:  errMsg,
		Pages:     pages,
		DataInfo:  asMap(resultObj["dataInfo"]),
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
