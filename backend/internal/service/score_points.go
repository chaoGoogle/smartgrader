package service

import (
	"fmt"
	"math"
	"regexp"
	"strings"

	"smartgrader/backend/internal/model"
)

// 得分点状态：hit=命中得分、miss=未命中、partial=部分得分/连带免扣、manual=待人工核对。
const (
	ScorePointHit     = "hit"
	ScorePointMiss    = "miss"
	ScorePointPartial = "partial"
	ScorePointManual  = "manual"
)

// ScorePoint 是单条得分点明细：AI 判分依据、对应分值与 OCR 原文证据摘录，
// 供复核台颜色加重展示「得分的地方」，让教师人工核对得分是否正确。
type ScorePoint struct {
	Label    string  `json:"label"`
	Points   float64 `json:"points"`
	Status   string  `json:"status"`
	Evidence string  `json:"evidence,omitempty"`
	Note     string  `json:"note,omitempty"`
}

// asStringSlice 兼容 []string 与 JSON 反序列化后的 []any 两种维度列表形态。
func asStringSlice(v any) []string {
	switch t := v.(type) {
	case []string:
		return t
	case []any:
		out := make([]string, 0, len(t))
		for _, item := range t {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// findEvidenceSnippet 在 OCR 原文中定位任一关键词的首次命中，返回其所在行的证据摘录
// （以命中位置为中心截断至 80 字，超出部分加省略号）；未命中返回空串。
func findEvidenceSnippet(text string, keywords []string) string {
	lower := strings.ToLower(text)
	bestIdx, bestLen := -1, 0
	for _, kw := range keywords {
		k := strings.ToLower(strings.TrimSpace(kw))
		if k == "" {
			continue
		}
		if idx := strings.Index(lower, k); idx >= 0 && len(k) > bestLen {
			bestIdx, bestLen = idx, len(k)
		}
	}
	if bestIdx < 0 {
		return ""
	}

	lineStart := strings.LastIndex(text[:bestIdx], "\n") + 1
	rest := text[lineStart:]
	lineEnd := len(rest)
	if nl := strings.IndexByte(rest, '\n'); nl >= 0 {
		lineEnd = nl
	}
	rawLine := rest[:lineEnd]
	trimmed := strings.TrimSpace(rawLine)
	const maxRunes = 80
	if len([]rune(trimmed)) <= maxRunes {
		return trimmed
	}

	// 以命中点为中心截断，保证证据片段覆盖判分关键词。
	lead := len(rawLine) - len(strings.TrimLeft(rawLine, " \t"))
	hitOff := bestIdx - lineStart - lead
	if hitOff < 0 {
		hitOff = 0
	}
	runes := []rune(trimmed)
	start := hitOff - maxRunes/2
	if start < 0 {
		start = 0
	}
	end := start + maxRunes
	if end > len(runes) {
		end = len(runes)
		start = end - maxRunes
	}
	var sb strings.Builder
	if start > 0 {
		sb.WriteRune('…')
	}
	sb.WriteString(string(runes[start:end]))
	if end < len(runes) {
		sb.WriteRune('…')
	}
	return sb.String()
}

// l1DimSpec 是 L1 简答的判分维度：采分点名、命中关键词与分值（≤0 表示按满分均分）。
type l1DimSpec struct {
	Name     string
	Keywords []string
	Points   float64
}

// l1TextDimensions 是题目未配置采分清单时的内置兜底维度（CISC/RISC 对比预置）。
var l1TextDimensions = []l1DimSpec{
	{Name: "指令长度", Keywords: []string{"变长", "定长", "精简", "复杂"}},
	{Name: "控制器", Keywords: []string{"微程序", "硬布线", "硬步线"}},
	{Name: "访存方式", Keywords: []string{"load", "store", "访存"}},
	{Name: "寄存器", Keywords: []string{"寄存器"}},
}

var l1LabelTagRe = regexp.MustCompile(`^\[[^\]]*\]\s*`)

// rubricKeywordTokens 从评标准文本（清单 label/desc/标准答案）提取 ≥2 字符关键词，
// 供基准命中检索与证据摘录使用。
func rubricKeywordTokens(s string) []string {
	return relevanceTokenRe.FindAllString(strings.ToLower(strings.TrimSpace(s)), -1)
}

// l1DimensionsFor 返回题目的 L1 简答判分维度：题目配置了采分核查清单时，
// 按题目自身清单逐项建维度（label+desc 提取关键词、清单项分值），
// 新增题目即按自身要求严谨判分；无清单时回退内置 CISC/RISC 预置维度。
func l1DimensionsFor(q *model.AssignmentQuestion) []l1DimSpec {
	if q != nil && len(q.ChecklistItems) > 0 {
		dims := make([]l1DimSpec, 0, len(q.ChecklistItems))
		for _, item := range q.ChecklistItems {
			label := l1LabelTagRe.ReplaceAllString(strings.TrimSpace(item.Label), "")
			if label == "" {
				continue
			}
			kws := rubricKeywordTokens(label)
			if desc := strings.TrimSpace(item.Desc); desc != "" {
				kws = append(kws, rubricKeywordTokens(desc)...)
			}
			pts := item.Points
			if math.IsNaN(pts) || math.IsInf(pts, 0) || pts < 0 {
				pts = 0
			}
			dims = append(dims, l1DimSpec{Name: label, Keywords: kws, Points: pts})
		}
		if len(dims) > 0 {
			return dims
		}
	}
	return l1TextDimensions
}

// dimensionScorePoints 由命中/漏掉维度清单生成得分点明细：命中项在 OCR 原文中
// 摘录证据片段（供颜色加重），漏掉项注明未见的相关表述。关键词与分值优先取
// 题目自身采分清单（l1DimensionsFor），清单未覆盖的维度退化为名称分词与均分。
func dimensionScorePoints(q *model.AssignmentQuestion, diff map[string]any, qText string) []ScorePoint {
	matched := asStringSlice(diff["matched_dimensions"])
	missed := asStringSlice(diff["missed_dimensions"])
	if len(matched)+len(missed) == 0 {
		return nil
	}
	dims := l1DimensionsFor(q)
	byName := make(map[string]l1DimSpec, len(dims))
	for _, d := range dims {
		byName[d.Name] = d
	}
	evenPoints := 0.0
	if q.MaxScore > 0 {
		evenPoints = math.Round(q.MaxScore/float64(len(matched)+len(missed))*10) / 10
	}

	out := make([]ScorePoint, 0, len(matched)+len(missed))
	appendDim := func(raw string, hit bool) {
		name := strings.TrimSpace(raw)
		if name == "" {
			return
		}
		d := byName[name]
		kws := d.Keywords
		if len(kws) == 0 {
			kws = rubricKeywordTokens(name)
		}
		pts := d.Points
		if pts <= 0 {
			pts = evenPoints
		}
		sp := ScorePoint{Label: name, Points: pts, Status: ScorePointMiss}
		if hit {
			sp.Status = ScorePointHit
			sp.Evidence = findEvidenceSnippet(qText, kws)
			sp.Note = "命中采分点关键词，已计入得分"
		} else {
			joined := strings.Join(kws, " / ")
			if joined == "" {
				joined = name
			}
			sp.Note = fmt.Sprintf("未见「%s」相关表述，未计入得分", joined)
		}
		out = append(out, sp)
	}
	for _, m := range matched {
		appendDim(m, true)
	}
	for _, m := range missed {
		appendDim(m, false)
	}
	return out
}

// verifierFieldLabels / verifierFieldPoints 把确定性验算器的字段名映射为教师可读的得分点名与分值。
var verifierFieldLabels = map[string]string{
	"three_box_diagram":     "三格地址结构框",
	"address_bit_widths":    "地址位宽推导",
	"tag_entry_bits":        "标记阵列位宽（含回写脏位）",
	"total_capacity":        "总容量核算",
	"address_decomposition": "主存地址分解",
	"final_sign_bit":        "符号位异或结论",
	"final_product":         "最终乘积结论",
}

var verifierFieldPoints = map[string]float64{
	"three_box_diagram":     5,
	"address_bit_widths":    8,
	"tag_entry_bits":        6,
	"total_capacity":        6,
	"address_decomposition": 4,
	"final_sign_bit":        3,
	"final_product":         3,
}

// checkStatusToScorePointStatus 把验算器字段状态映射为得分点状态。
func checkStatusToScorePointStatus(status string) string {
	switch status {
	case "exact_match":
		return ScorePointHit
	case "independent_error", "missing":
		return ScorePointMiss
	case "carry_over_exempt":
		return ScorePointPartial
	case "ocr_uncertain":
		return ScorePointManual
	}
	return ScorePointManual
}

// mapScorePoints 由 L1 Diagram/Cache 验算报告的 checks 生成得分点明细。
func mapScorePoints(checksAny any) []ScorePoint {
	list, ok := checksAny.([]any)
	if !ok {
		return nil
	}
	out := make([]ScorePoint, 0, len(list))
	for _, item := range list {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		fieldName, _ := m["field_name"].(string)
		status, _ := m["status"].(string)
		message, _ := m["message"].(string)
		actual, _ := m["actual"].(string)
		expected, _ := m["expected_standard"].(string)
		label := verifierFieldLabels[fieldName]
		if label == "" {
			label = fieldName
		}
		sp := ScorePoint{
			Label:    label,
			Points:   verifierFieldPoints[fieldName],
			Status:   checkStatusToScorePointStatus(status),
			Evidence: actual,
			Note:     message,
		}
		if expected != "" && sp.Status != ScorePointHit {
			sp.Note = fmt.Sprintf("标准：%s；%s", expected, message)
		}
		out = append(out, sp)
	}
	return out
}

// l2ScorePoints 由 L2 竖式验算报告的逐轮 step_diffs 与符号/乘积结论生成得分点明细。
func l2ScorePoints(diff map[string]any) []ScorePoint {
	out := make([]ScorePoint, 0, 8)
	if steps, ok := diff["step_diffs"].([]any); ok {
		for _, item := range steps {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			step, _ := m["step"].(float64)
			op, _ := m["operation"].(string)
			status, _ := m["status"].(string)
			deducted, _ := m["deducted_points"].(float64)
			note, _ := m["note"].(string)
			stuP, _ := m["student_shifted_p"].(string)
			stuQ, _ := m["student_shifted_q"].(string)
			expP, _ := m["expected_shifted_p"].(string)
			expQ, _ := m["expected_shifted_q"].(string)
			label := fmt.Sprintf("第%d轮", int(step))
			if op != "" {
				label += " · " + op
			}
			sp := ScorePoint{
				Label:    label,
				Points:   deducted,
				Status:   checkStatusToScorePointStatus(status),
				Evidence: strings.TrimSpace(stuP + " | " + stuQ),
				Note:     fmt.Sprintf("学生 %s | %s；标准 %s | %s", stuP, stuQ, expP, expQ),
			}
			if note != "" {
				sp.Note += "；" + note
			}
			out = append(out, sp)
		}
	}
	for _, key := range []string{"sign_check", "product_check"} {
		m, ok := diff[key].(map[string]any)
		if !ok {
			continue
		}
		status, _ := m["status"].(string)
		message, _ := m["message"].(string)
		actual, _ := m["actual"].(string)
		expected, _ := m["expected_standard"].(string)
		label := "符号位异或结论"
		if key == "product_check" {
			label = "X·Y 最终乘积结论"
		}
		sp := ScorePoint{
			Label:    label,
			Points:   verifierFieldPoints[keyToField(key)],
			Status:   checkStatusToScorePointStatus(status),
			Evidence: actual,
			Note:     message,
		}
		if expected != "" && sp.Status != ScorePointHit {
			sp.Note = fmt.Sprintf("标准 %s；%s", expected, message)
		}
		out = append(out, sp)
	}
	return out
}

func keyToField(key string) string {
	if key == "product_check" {
		return "final_product"
	}
	return "final_sign_bit"
}

// checklistScorePoints 由 L3 画图题采分核查清单生成得分点明细：
// AI 预检命中记 hit，其余待人工目视勾选记 manual。
func checklistScorePoints(items []model.ChecklistItem) []ScorePoint {
	out := make([]ScorePoint, 0, len(items))
	for _, it := range items {
		sp := ScorePoint{Label: it.Label, Points: it.Points, Status: ScorePointManual, Note: it.Reason}
		if it.Checked != nil && *it.Checked {
			sp.Status = ScorePointHit
		}
		if sp.Note == "" && it.Desc != "" {
			sp.Note = it.Desc
		}
		out = append(out, sp)
	}
	return out
}

// annotateScorePoints 为单题判分结果生成「得分点明细」并写入 verifier_diff_json.score_points：
// L1 语义维度 / L1 Cache 验算项 / L2 竖式逐轮 / L3 画图清单各生成带证据摘录的得分点，
// 复核台据此颜色加重展示得分的地方，供人工核对得分是否正确。
func annotateScorePoints(q *model.AssignmentQuestion, out *gradeOutcome, qText string) {
	if out == nil {
		return
	}
	if out.Diff == nil {
		out.Diff = map[string]any{}
	}
	var points []ScorePoint
	switch q.CapabilityTier {
	case model.TierL1Text:
		points = dimensionScorePoints(q, out.Diff, qText)
	case model.TierL1DiagramCalc:
		points = mapScorePoints(out.Diff["checks"])
	case model.TierL2BinaryVertical:
		if _, hasSteps := out.Diff["step_diffs"]; hasSteps {
			points = l2ScorePoints(out.Diff)
		} else {
			// LLM 语义兜底判分：无逐轮验算时由命中/漏掉维度生成明细。
			points = dimensionScorePoints(q, out.Diff, qText)
		}
	case model.TierL3CircuitDrawing:
		points = checklistScorePoints(out.ChecklistState)
	}
	if len(points) > 0 {
		out.Diff["score_points"] = points
	}
}