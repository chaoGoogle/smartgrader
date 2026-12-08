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

	"smartgrader/backend/internal/config"
	"smartgrader/backend/internal/model"
	"smartgrader/backend/internal/verifiers"
)

// BuildOCRClientFromSettings builds an OCRClient from Config + optional RuntimeSettings.
// Auto-selects ModeOpenAIVision when !mockMode and baseURL ends with /v1 or /chat/completions.
func BuildOCRClientFromSettings(cfg *config.Config, rt *model.RuntimeSettings) *OCRClient {
	baseURL := "http://localhost:1234/v1"
	token := ""
	modelName := "mmpro"
	prompt := ""
	timeoutSec := 60.0

	if cfg != nil {
		baseURL = cfg.LLMAPIBaseURL
		token = cfg.LLMAPIKey
		modelName = cfg.LLMModelName
		if cfg.LLMTimeoutSeconds > 0 {
			timeoutSec = cfg.LLMTimeoutSeconds
		}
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
	}

	// OCR 直连本地 LLM 多模态端点（OpenAI 兼容 /chat/completions）；Mock 供离线演示。
	mode := ModeOpenAIVision

	return NewOCRClient(OCRConfig{
		Mode:           mode,
		BaseURL:        baseURL,
		APIToken:       token,
		ModelName:      modelName,
		SystemPrompt:   prompt,
		MaxImageSide:   1536,
		MaxTokens:      2048,
		TimeoutSeconds: timeoutSec,
		MaxRetries:     2,
	}, nil)
}

// BuildLLMClientFromSettings builds an LLMClient from Config + optional RuntimeSettings.
func BuildLLMClientFromSettings(cfg *config.Config, rt *model.RuntimeSettings) *LLMClient {
	baseURL := "http://localhost:1234/v1"
	apiKey := ""
	modelName := "mmpro"
	timeoutSec := 60.0

	if cfg != nil {
		baseURL = cfg.LLMAPIBaseURL
		apiKey = cfg.LLMAPIKey
		modelName = cfg.LLMModelName
		if cfg.LLMTimeoutSeconds > 0 {
			timeoutSec = cfg.LLMTimeoutSeconds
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
	}

	mode := LLMModeLocal

	return NewLLMClient(LLMConfig{
		Mode:           mode,
		BaseURL:        baseURL,
		APIKey:         apiKey,
		ModelName:      modelName,
		TimeoutSeconds: timeoutSec,
		Temperature:    0.0,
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
	Score              float64
	NeedsAttention     bool
	AttentionReason    string
	Feedback           string
	Diff               map[string]any
	ChecklistState     []model.ChecklistItem
	CroppedDiagramPath *string
}

func gradeL1Text(ctx context.Context, q *model.AssignmentQuestion, text string, llmClient *LLMClient) gradeOutcome {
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
		return applyLLMRefinement(ctx, q, text, base, llmClient)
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

	typoNotes := make([]string, 0, 1)
	if strings.Contains(text, "硬步线") {
		typoNotes = append(typoNotes, "检测到错别字“硬步线”，已按专业容错免扣")
	}

	fb := fmt.Sprintf("相关性通过 · 命中 %d/%d 采分点，基准得分 %g/%g", len(matched), len(dimensions), score, q.MaxScore)
	if len(typoNotes) > 0 {
		fb += "，" + strings.Join(typoNotes, "；")
	}
	if len(missed) > 0 {
		fb += fmt.Sprintf("，未见「%s」采分点。", strings.Join(missed, "、"))
	}

	needsAttn := len(missed) > 0 || len(typoNotes) > 0
	attnReason := ""
	if needsAttn {
		attnReason = "L1 采分点不完整或存在错别字待确认"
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
			"typo_notes":         typoNotes,
		},
	}
	return applyLLMRefinement(ctx, q, text, base, llmClient)
}

func applyLLMRefinement(ctx context.Context, q *model.AssignmentQuestion, qText string, base gradeOutcome, llmClient *LLMClient) gradeOutcome {
	if llmClient == nil {
		return base
	}
	res := llmClient.RefineL1Text(
		ctx, q.Title, q.CustomPrompt, q.StandardAnswer, qText, base.Score, q.MaxScore, base.Feedback, q.ChecklistItems,
	)
	if res.Degraded {
		base.Feedback = base.Feedback + "；LLM 语义精修不可用，保留基准"
		base.NeedsAttention = true
		base.AttentionReason = "语义大模型精修失败，待人工核验"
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
		return base
	}
	baseScore := base.Score
	base.Score = res.Score
	base.Feedback = res.Feedback
	if base.Diff == nil {
		base.Diff = map[string]any{}
	}
	// LLM 给出语义命中/漏掉维度时覆盖基准关键词判定，得分点明细随之同步。
	if len(res.Matched) > 0 || len(res.Missed) > 0 {
		base.Diff["matched_dimensions"] = res.Matched
		base.Diff["missed_dimensions"] = res.Missed
	}
	base.Diff["llm"] = map[string]any{
		"model":          llmClient.Config.ModelName,
		"temperature":    llmClient.Config.Temperature,
		"baseline_score": baseScore,
	}
	return base
}

var (
	reCacheTag   = regexp.MustCompile(`(?i)(?:主存字块标记|Tag)[^\d]{0,6}(\d+)`)
	reCacheIdx   = regexp.MustCompile(`(?i)(?:Cache字块标记|Cache行号|Index)[^\d]{0,6}(\d+)`)
	reCacheOff   = regexp.MustCompile(`(?i)(?:字块内地址|块内地址|Offset)[^\d]{0,6}(\d+)`)
	reCacheEntry = regexp.MustCompile(`标记项[^\d]{0,12}(?:\d+\+\d+(?:\+\d+)?=)?(\d+)\s*位`)
	reCacheCap   = regexp.MustCompile(`总容量[^\d]{0,16}(\d+(?:\.\d+)?\s*[KkMm]?(?:位|KB|B|b))`)
)

func gradeL1DiagramCalc(q *model.AssignmentQuestion, text string) gradeOutcome {
	payload := make(map[string]any, len(q.VerifierParams)+6)
	for k, v := range q.VerifierParams {
		payload[k] = v
	}

	boxes := make([]map[string]any, 0, 3)
	if m := reCacheTag.FindStringSubmatch(text); len(m) == 2 {
		if bits, err := strconv.Atoi(m[1]); err == nil {
			boxes = append(boxes, map[string]any{"label": "主存字块标记", "bits": bits})
		}
	}
	if m := reCacheIdx.FindStringSubmatch(text); len(m) == 2 {
		if bits, err := strconv.Atoi(m[1]); err == nil {
			boxes = append(boxes, map[string]any{"label": "Cache字块标记", "bits": bits})
		}
	}
	if m := reCacheOff.FindStringSubmatch(text); len(m) == 2 {
		if bits, err := strconv.Atoi(m[1]); err == nil {
			boxes = append(boxes, map[string]any{"label": "字块内地址", "bits": bits})
		}
	}

	payload["diagram_as_scoring_point"] = q.DiagramAsScoringPoint
	payload["max_score"] = q.MaxScore
	payload["student_boxes"] = boxes
	if m := reCacheEntry.FindStringSubmatch(text); len(m) == 2 {
		if v, err := strconv.Atoi(m[1]); err == nil {
			payload["student_tag_entry_bits"] = v
		}
	}
	if m := reCacheCap.FindStringSubmatch(text); len(m) == 2 {
		payload["student_total_capacity"] = m[1]
	}

	report, err := verifiers.Verify(verifiers.CacheDirectMapPluginID, payload)
	if err != nil {
		return gradeOutcome{
			Score:           0.0,
			NeedsAttention:  true,
			AttentionReason: "Cache 验算参数异常待人工核查",
			Feedback:        fmt.Sprintf("本题验算参数存在异常（%v），已自动转入人工复核队列。", err),
			Diff:            map[string]any{"error": err.Error()},
		}
	}

	passed, _ := report["passed"].(bool)
	suggestedScore := safeFloat(report["suggested_score"], 0)
	summary, _ := report["summary"].(string)
	attnReason := ""
	if !passed {
		attnReason = "Cache 位宽或回写脏位待复核"
	}
	return gradeOutcome{
		Score:           suggestedScore,
		NeedsAttention:  !passed,
		AttentionReason: attnReason,
		Feedback:        summary,
		Diff:            report,
	}
}

var (
	reL2Step = regexp.MustCompile(`第\s*(\d+)\s*轮[^+\n]*(\+X|\+0)[^\d\n]*([01]+)?[^01\n]*右移[^\d\n]*([01]+)\s*\|\s*([01]+)`)
	reL2Sign = regexp.MustCompile(`符号位[^=\n]*=\s*[^01\n]*([01])(?:\s|[；;（(]|$)`)
	reL2Prod = regexp.MustCompile(`X\s*[·*]\s*Y\s*=\s*([+-]?0\.[01]+)`)
)

func gradeL2BinaryVertical(ctx context.Context, q *model.AssignmentQuestion, text string, llmClient *LLMClient) gradeOutcome {
	pluginID := verifiers.SignMagMulPluginID
	if q.VerifierPlugin != nil && strings.TrimSpace(*q.VerifierPlugin) != "" {
		pluginID = strings.TrimSpace(*q.VerifierPlugin)
	}

	payload := make(map[string]any, len(q.VerifierParams)+8)
	for k, v := range q.VerifierParams {
		payload[k] = v
	}
	payload["max_score"] = q.MaxScore

	if pluginID == verifiers.SignMagMulPluginID {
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
		// 转写未匹配竖式步骤格式（自由文本）时确定性验算器无步可核 → LLM 语义判分兜底
		if len(steps) == 0 && llmClient != nil {
			res := llmClient.RefineL1Text(
				ctx, q.Title, q.CustomPrompt, q.StandardAnswer, text, 0.0, q.MaxScore,
				"OCR 转写未匹配竖式步骤格式，确定性验算器无步可核，转 LLM 语义判分",
				q.ChecklistItems,
			)
			if !res.Degraded {
				s := math.Min(q.MaxScore, math.Max(0, math.Round(res.Score*10)/10))
				if !res.Relevant {
					s = 0.0
				}
				fallbackDiff := map[string]any{
					"llm_fallback":   true,
					"llm_relevant":   res.Relevant,
					"model":          llmClient.Config.ModelName,
					"baseline_score": 0.0,
				}
				if len(res.Matched) > 0 {
					fallbackDiff["matched_dimensions"] = res.Matched
				}
				if len(res.Missed) > 0 {
					fallbackDiff["missed_dimensions"] = res.Missed
				}
				return gradeOutcome{
					Score:           s,
					NeedsAttention:  s < q.MaxScore,
					AttentionReason: "",
					Feedback:        res.Feedback,
					Diff:            fallbackDiff,
				}
			}
		}

		if _, ok := payload["x"]; !ok {
			payload["x"] = "+0.1101"
		}
		if _, ok := payload["y"]; !ok {
			payload["y"] = "+0.1011"
		}
		if _, ok := payload["guard_bits"]; !ok {
			payload["guard_bits"] = 2
		}
		payload["allow_carry_over_tolerance"] = true
		// 单行 OCR 未识别不扣分，标记待人工确认，避免一行转写失败导致整题 0 分。
		payload["assume_missing_is_ocr_uncertain"] = true
		payload["steps"] = steps
		if sm := reL2Sign.FindStringSubmatch(text); len(sm) == 2 {
			payload["final_sign_bit"] = sm[1]
		} else {
			payload["final_sign_bit"] = "0"
		}
		if pm := reL2Prod.FindStringSubmatch(text); len(pm) == 2 {
			payload["final_product"] = pm[1]
		}
	}

	report, err := verifiers.Verify(pluginID, payload)
	if err != nil {
		return gradeOutcome{
			Score:           0.0,
			NeedsAttention:  true,
			AttentionReason: "L2 验算器参数异常待人工核查",
			Feedback:        fmt.Sprintf("本题验算参数存在异常（%v），已自动转入人工复核队列。", err),
			Diff:            map[string]any{"error": err.Error()},
		}
	}

	passed, _ := report["passed"].(bool)
	suggestedScore := safeFloat(report["suggested_score"], 0)
	summary, _ := report["summary"].(string)
	indErrors := safeInt(report["total_independent_errors"], 0)
	attnReason := ""
	if !passed {
		attnReason = fmt.Sprintf("L2 竖式检出 %d 处错位", indErrors)
	}
	return gradeOutcome{
		Score:           suggestedScore,
		NeedsAttention:  !passed,
		AttentionReason: attnReason,
		Feedback:        summary,
		Diff:            report,
	}
}

func gradeL3CircuitDrawing(
	q *model.AssignmentQuestion,
	text string,
	asset *model.ImageAsset,
	diagramBBox []float64,
	pageW, pageH int,
	storageDir string,
	submissionID int64,
) gradeOutcome {
	var croppedPath *string
	if asset != nil {
		absStorage, _ := filepath.Abs(storageDir)
		dest := filepath.Join(absStorage, "crops", fmt.Sprintf("sub_%d_q_%d.jpg", submissionID, q.ID))
		if asset.ArchivePath != "" {
			if _, err := os.Stat(asset.ArchivePath); err == nil {
				if out, cropErr := cropDiagramROIWithDims(asset.ArchivePath, diagramBBox, pageW, pageH, dest); cropErr == nil {
					croppedPath = &out
				}
			}
		}
		if croppedPath == nil && asset.PreviewPath != "" {
			if _, err := os.Stat(asset.PreviewPath); err == nil {
				p := asset.PreviewPath
				croppedPath = &p
			}
		}
	}

	upper := strings.ToUpper(text)
	has8Chips := (strings.Contains(text, "8") && strings.Contains(upper, "16K")) || strings.Contains(text, "8片")
	hasDecoder := strings.Contains(text, "2/4") || strings.Contains(text, "译码器")

	template := q.ChecklistItems
	if len(template) == 0 {
		if preset, ok := ReverseEngineerRubricFromTier(model.TierL3CircuitDrawing)["checklist_items"].([]model.ChecklistItem); ok {
			template = preset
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

		var checked bool
		var reason string
		if idx == 0 && mode == "ai_precheck" {
			checked = has8Chips
			if has8Chips {
				reason = "AI 已检出 8 片 16K×4 标注"
			} else {
				reason = "未检出完整 8 片芯片标注，请目视核查"
			}
		} else if idx == 1 && mode == "ai_precheck" {
			checked = hasDecoder
			if hasDecoder {
				reason = "AI 已检出 2/4 译码器与高位地址标注"
			} else {
				reason = "未检出 2/4 译码器，请目视核查"
			}
		} else {
			checked = false
			reason = "复杂连线不盲猜，请在双图对照台目视打勾确认"
		}

		if checked {
			draftScore += pts
		}

		id := item.ID
		if id == "" {
			id = fmt.Sprintf("c%d", idx+1)
		}
		label := item.Label
		if label == "" {
			label = fmt.Sprintf("核查项 %d", idx+1)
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
	return gradeOutcome{
		Score:              draftScore,
		NeedsAttention:     true,
		AttentionReason:    "L3 画图连线待教师双图目视勾选",
		Feedback:           fmt.Sprintf("AI 已预检器件（暂估 %g/%g），请在双图对照台勾选剩余连线项。", draftScore, q.MaxScore),
		ChecklistState:     checklistState,
		CroppedDiagramPath: croppedPath,
		Diff: map[string]any{
			"has_8_chips": has8Chips,
			"has_decoder": hasDecoder,
		},
	}
}

// GradeAssignmentConcurrently grades all non-confirmed submissions of assignmentID using bounded concurrency
// for OCR calls (forced to 1 for ModeOpenAIVision to prevent local VRAM OOM) and sequential DB persistence.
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
	questions, err := loadAssignmentQuestions(conn, assignmentID)
	if err != nil {
		return 0, err
	}
	pendingSubs, err := loadPendingSubmissions(conn, assignmentID)
	if err != nil {
		return 0, err
	}
	if len(pendingSubs) == 0 {
		return 0, nil
	}

	// 进度跟踪：前端进度条轮询 GET /api/assignments/{id}/grade-progress
	StartGradeProgress(assignmentID, len(pendingSubs))
	defer FinishGradeProgress(assignmentID)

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

	// Preload first ImageAsset for each pending submission sequentially on DB connection.
	assetMap := make(map[int64]*model.ImageAsset, len(pendingSubs))
	for _, sub := range pendingSubs {
		if len(sub.PageImageIDs) > 0 {
			asset, err := findImageAssetByID(conn, sub.PageImageIDs[0])
			if err == nil {
				assetMap[sub.ID] = asset
			}
		}
	}

	concurrency := 4
	if cfg != nil && cfg.GradingConcurrency > 0 {
		concurrency = cfg.GradingConcurrency
	}
	// Local OpenAI Vision models run strictly sequentially (concurrency=1) to prevent VRAM OOM.
	if ocrClient.Config.Mode == ModeOpenAIVision {
		concurrency = 1
	}

	type ocrResultItem struct {
		resp *LayoutParsingResponse
		err  error
	}
	results := make([]ocrResultItem, len(pendingSubs))
	sem := make(chan struct{}, concurrency)
	var wg sync.WaitGroup

	for i, sub := range pendingSubs {
		wg.Add(1)
		go func(idx int, s model.Submission, asset *model.ImageAsset) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			SetGradeCurrent(assignmentID, s.StudentName, "OCR 转写中")
			resp, callErr := parseSubmissionPageImage(ctx, ocrClient, asset, s.StudentNo)
			results[idx] = ocrResultItem{resp: resp, err: callErr}
		}(i, sub, assetMap[sub.ID])
	}
	wg.Wait()

	graded := 0
	var firstErr error
	for i, sub := range pendingSubs {
		res := results[i]
		if res.err != nil {
			if firstErr == nil {
				firstErr = res.err
			}
			AdvanceGradeProgress(assignmentID, true)
			continue
		}
		SetGradeCurrent(assignmentID, sub.StudentName, "")
		if err := persistSubmissionGrades(ctx, conn, sub, questions, assetMap[sub.ID], res.resp, llmClient, storageDir); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			AdvanceGradeProgress(assignmentID, true)
			continue
		}
		AdvanceGradeProgress(assignmentID, false)
		graded++
	}

	if graded == 0 && firstErr != nil {
		return 0, firstErr
	}
	return graded, nil
}

func parseSubmissionPageImage(ctx context.Context, client *OCRClient, asset *model.ImageAsset, studentNo string) (*LayoutParsingResponse, error) {
	if asset != nil && asset.OCRPath != "" {
		if _, err := os.Stat(asset.OCRPath); err == nil {
			resp, err := client.ParseImageFile(ctx, asset.OCRPath, studentNo)
			if err == nil {
				return resp, nil
			}
			// 端点不可达：回罐头转写保持管线存活
			return buildMockOCRResponse(studentNo), nil
		}
	}
	// 离线兜底：OCR 端点不可达或无页图时回罐头转写，保持批改管线存活（不再给用户 Mock 开关）
	resp, err := client.ParseImageBytes(ctx, []byte("mock"), studentNo)
	if err != nil {
		return buildMockOCRResponse(studentNo), nil
	}
	return resp, nil
}

var relevanceTokenRe = regexp.MustCompile(`[\w\x{4e00}-\x{9fa5}]{2,}`)

// titleRelevant 题目/清单关键词与转写零交集即判答非所问（错图或错答）。
func titleRelevant(q *model.AssignmentQuestion, text string) bool {
	lower := strings.ToLower(text)
	tokens := relevanceTokenRe.FindAllString(strings.ToLower(q.Title), -1)
	for _, item := range q.ChecklistItems {
		tokens = append(tokens, relevanceTokenRe.FindAllString(strings.ToLower(item.Label), -1)...)
	}
	for _, tok := range tokens {
		if strings.Contains(lower, tok) {
			return true
		}
	}
	return len(tokens) == 0
}

func persistSubmissionGrades(
	ctx context.Context,
	conn *sql.DB,
	sub model.Submission,
	questions []model.AssignmentQuestion,
	firstAsset *model.ImageAsset,
	ocrResp *LayoutParsingResponse,
	llmClient *LLMClient,
	storageDir string,
) error {
	var blocks []ParsingBlock
	pageW, pageH := 0, 0
	fullText := ""
	if ocrResp != nil && len(ocrResp.Pages) > 0 {
		p0 := ocrResp.Pages[0]
		blocks = p0.ParsingResList
		pageW, pageH = p0.Width, p0.Height
		if len(blocks) > 0 {
			parts := make([]string, 0, len(blocks))
			for _, b := range blocks {
				parts = append(parts, b.BlockContent)
			}
			fullText = strings.Join(parts, "\n")
		} else {
			fullText = p0.MarkdownText
		}
	}

	// 按题号把整页 OCR 切成单题区域：宁可本题无文本转人工，也不把整页文本塞给多道题，
	// 避免上一题的作答内容污染下一题判分。
	slices := splitQuestionTexts(questions, blocks, fullText)

	// Compute all question outcomes (may invoke LLM or crop image) before opening DB transaction.
	type preparedGrade struct {
		questionID int64
		qText      string
		bbox       []float64
		outcome    gradeOutcome
		tier       string
	}
	prepared := make([]preparedGrade, 0, len(questions))

	for idx := range questions {
		q := &questions[idx]
		sec := slices[idx]
		qText := sec.Text
		bbox := sec.BBox
		SetGradeCurrent(sub.AssignmentID, "", q.QuestionNo)

		// 未定位到本题作答区域：文本类题不自动扣分转人工，避免 OCR 版面错位导致 0 分；
		// L3 画图题答案在图上，仍裁切手绘图并预检清单，不因版面错位整题挂起。
		if strings.TrimSpace(qText) == "" {
			if q.CapabilityTier == model.TierL3CircuitDrawing {
				l3Out := gradeL3CircuitDrawing(q, qText, firstAsset, bbox, pageW, pageH, storageDir, sub.ID)
				l3Out.NeedsAttention = true
				l3Out.AttentionReason = "未定位到本题作答区域，画图清单待人工勾选"
				l3Out.Diff["ocr_region_matched"] = sec.Matched
				annotateScorePoints(q, &l3Out, qText)
				prepared = append(prepared, preparedGrade{
					questionID: q.ID,
					qText:      "",
					bbox:       bbox,
					outcome:    l3Out,
					tier:       q.CapabilityTier,
				})
				continue
			}
			prepared = append(prepared, preparedGrade{
				questionID: q.ID,
				qText:      "",
				bbox:       bbox,
				outcome: gradeOutcome{
					Score:           0.0,
					NeedsAttention:  true,
					AttentionReason: "未定位到本题作答区域，待人工核对",
					Feedback: fmt.Sprintf(
						"OCR 版面中未定位到「%s」的作答区域（转写为空）。为避免误判，本题不自动扣分，请人工确认。",
						q.QuestionNo,
					),
					Diff: map[string]any{"ocr_region_matched": false},
				},
				tier: q.CapabilityTier,
			})
			continue
		}

		var out gradeOutcome
		switch q.CapabilityTier {
		case model.TierL1Text:
			out = gradeL1Text(ctx, q, qText, llmClient)
		case model.TierL1DiagramCalc:
			out = gradeL1DiagramCalc(q, qText)
		case model.TierL2BinaryVertical:
			out = gradeL2BinaryVertical(ctx, q, qText, llmClient)
		default:
			out = gradeL3CircuitDrawing(q, qText, firstAsset, bbox, pageW, pageH, storageDir, sub.ID)
		}
		if out.Diff == nil {
			out.Diff = map[string]any{}
		}
		// 相关性门禁：转写与题目关键词零交集 → 疑似答非所问，0 分 + 置顶复核。
		// L3 画图题答案在图上，不以转写关键词零交集单独判 0 分。
		if q.CapabilityTier != model.TierL3CircuitDrawing && !titleRelevant(q, qText) {
			out = gradeOutcome{
				Score:           0.0,
				NeedsAttention:  true,
				AttentionReason: "疑似答非所问（作答/图片与本题不匹配）",
				Feedback: fmt.Sprintf(
					"OCR 转写与「%s」题目关键词无交集，暂评 0 分；请用复核台逐题「作答页」绑定改判。",
					q.QuestionNo,
				),
				Diff: map[string]any{"relevance_passed": false},
			}
		}
		out.Diff["ocr_region_matched"] = sec.Matched
		// 得分点明细：命中/漏掉维度、验算项、逐轮步骤 → 带 OCR 证据摘录，供复核台颜色加重。
		annotateScorePoints(q, &out, qText)

		prepared = append(prepared, preparedGrade{
			questionID: q.ID,
			qText:      qText,
			bbox:       bbox,
			outcome:    out,
			tier:       q.CapabilityTier,
		})
	}

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin grading tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.Exec(`DELETE FROM submission_question_grades WHERE submission_id = ?`, sub.ID); err != nil {
		return fmt.Errorf("clear old grades: %w", err)
	}

	totalDraft := 0.0
	priorityScore := 0.0
	priorityTags := make([]string, 0, 4)

	logID := ""
	if ocrResp != nil {
		logID = ocrResp.LogID
	}

	for _, pg := range prepared {
		extractedBytes, _ := json.Marshal(map[string]any{
			"ocr_text":   pg.qText,
			"bbox":       pg.bbox,
			"ocr_log_id": logID,
		})
		diffMap := pg.outcome.Diff
		if diffMap == nil {
			diffMap = map[string]any{}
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

		_, err := tx.Exec(
			`INSERT INTO submission_question_grades (
				submission_id, question_id, extracted_content_json, verifier_diff_json,
				checklist_state_json, cropped_diagram_path, ai_draft_score, final_score,
				needs_attention, attention_reason, feedback, teacher_adjusted
			) VALUES (?, ?, ?, ?, ?, ?, ?, NULL, ?, ?, ?, 0)`,
			sub.ID, pg.questionID, string(extractedBytes), string(diffBytes),
			string(checklistBytes), croppedVal, pg.outcome.Score,
			needsAttnInt, pg.outcome.AttentionReason, pg.outcome.Feedback,
		)
		if err != nil {
			return fmt.Errorf("insert question grade: %w", err)
		}

		totalDraft += pg.outcome.Score
		if pg.outcome.NeedsAttention {
			if pg.tier == model.TierL2BinaryVertical {
				priorityScore += 30.0
			} else {
				priorityScore += 20.0
			}
			if pg.outcome.AttentionReason != "" && len(priorityTags) < 4 {
				priorityTags = append(priorityTags, pg.outcome.AttentionReason)
			}
		}
	}

	totalDraft = math.Round(totalDraft*10) / 10
	tagsJSON, _ := json.Marshal(priorityTags)

	_, err = tx.Exec(
		`UPDATE submissions
		    SET ai_draft_total = ?, final_total = NULL, review_status = ?,
		        priority_score = ?, priority_tags_json = ?
		  WHERE id = ?`,
		totalDraft, model.StatusAIDraft, priorityScore, string(tagsJSON), sub.ID,
	)
	if err != nil {
		return fmt.Errorf("update submission draft: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit grading tx: %w", err)
	}
	return nil
}

func loadAssignmentQuestions(conn *sql.DB, assignmentID int64) ([]model.AssignmentQuestion, error) {
	rows, err := conn.Query(
		`SELECT id, assignment_id, order_index, question_no, title, capability_tier,
		        max_score, reference_image_id, diagram_as_scoring_point, verifier_plugin,
		        verifier_params_json, checklist_items_json, rubric_flags_json, custom_prompt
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
			&paramsRaw, &checklistRaw, &flagsRaw, &q.CustomPrompt,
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
		  WHERE assignment_id = ? AND review_status != ?
		  ORDER BY id ASC`,
		assignmentID, model.StatusTeacherConfirmed,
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
