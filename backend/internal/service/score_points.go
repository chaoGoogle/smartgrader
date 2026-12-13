package service

import (
	"fmt"
	"math"
	"regexp"
	"strings"
	"unicode/utf8"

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
	Label        string  `json:"label"`
	Points       float64 `json:"points"`
	EarnedPoints float64 `json:"earned_points"`
	Status       string  `json:"status"`
	Evidence     string  `json:"evidence,omitempty"`
	Note         string  `json:"note,omitempty"`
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
	bestKW := ""
	for _, kw := range keywords {
		k := strings.ToLower(strings.TrimSpace(kw))
		if k == "" {
			continue
		}
		if idx := strings.Index(lower, k); idx >= 0 && len(k) > bestLen {
			bestIdx, bestLen = idx, len(k)
			bestKW = k
		}
	}
	if bestIdx < 0 {
		return ""
	}

	// strings.ToLower 与原文保持 '\n' 一一对应，按行号定位原行，彻底规避 İ/K 长度增减抵消引发的字节偏移错位
	lineNum := strings.Count(lower[:bestIdx], "\n")
	rawLine := ""
	rem := text
	for i := 0; i <= lineNum; i++ {
		if nl := strings.IndexByte(rem, '\n'); nl >= 0 {
			if i == lineNum {
				rawLine = rem[:nl]
				break
			}
			rem = rem[nl+1:]
		} else {
			rawLine = rem
			break
		}
	}
	trimmed := strings.TrimSpace(rawLine)
	const maxRunes = 80
	runes := []rune(trimmed)
	if len(runes) <= maxRunes {
		return trimmed
	}

	// 在裁剪空白后的行内重新定位命中关键词（兼容全角空格 U+3000 及 Unicode 大小写折叠）
	lowerTrimmed := strings.ToLower(trimmed)
	hitByte := strings.Index(lowerTrimmed, bestKW)
	if hitByte < 0 {
		hitByte = 0
	}
	hitRuneOff := utf8.RuneCountInString(lowerTrimmed[:hitByte])
	if hitRuneOff > len(runes) {
		hitRuneOff = len(runes)
	}
	start := hitRuneOff - maxRunes/2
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

// rubricKeywordTokens 从评标准文本（清单 label/desc/标准答案）提取关键词，
// 供基准命中检索与证据摘录使用。
func rubricKeywordTokens(s string) []string {
	return extractRelevanceTokens(s)
}

func normalizeDimName(s string) string {
	return l1LabelTagRe.ReplaceAllString(strings.TrimSpace(s), "")
}

func alignDimensionNames(q *model.AssignmentQuestion, matched, missed []string) ([]string, []string) {
	dims := l1DimensionsFor(q)
	canonicalByLower := make(map[string]string, len(dims))
	for _, d := range dims {
		canonicalByLower[strings.ToLower(normalizeDimName(d.Name))] = d.Name
	}
	resolve := func(raw string) string {
		norm := normalizeDimName(raw)
		if norm == "" {
			return ""
		}
		if c, ok := canonicalByLower[strings.ToLower(norm)]; ok {
			return c
		}
		low := strings.ToLower(norm)
		var uniqueMatch string
		matchCnt := 0
		for _, d := range dims {
			dl := strings.ToLower(d.Name)
			if strings.Contains(dl, low) || strings.Contains(low, dl) {
				uniqueMatch = d.Name
				matchCnt++
			}
		}
		if matchCnt == 1 {
			return uniqueMatch
		}
		return norm
	}

	seen := make(map[string]bool, len(matched)+len(missed))
	outMatched := make([]string, 0, len(matched))
	for _, m := range matched {
		c := resolve(m)
		if c == "" || seen[c] {
			continue
		}
		seen[c] = true
		outMatched = append(outMatched, c)
	}
	outMissed := make([]string, 0, len(missed))
	for _, m := range missed {
		c := resolve(m)
		if c == "" || seen[c] {
			continue
		}
		seen[c] = true
		outMissed = append(outMissed, c)
	}
	return outMatched, outMissed
}

var reRubricSplit = regexp.MustCompile(`[\r\n;；]+`)

// deriveDimensionsFromRubricText 在题目未配置 ChecklistItems 且非 CISC/RISC 题时，
// 从标准答案与题干自动推导采分维度，避免 CISC/RISC 预置维度污染其他计组题型。
func deriveDimensionsFromRubricText(q *model.AssignmentQuestion) []l1DimSpec {
	if q == nil {
		return l1TextDimensions
	}
	var dims []l1DimSpec
	if std := strings.TrimSpace(q.StandardAnswer); std != "" {
		for _, seg := range reRubricSplit.Split(std, -1) {
			seg = strings.TrimSpace(seg)
			if seg == "" {
				continue
			}
			kws := rubricKeywordTokens(seg)
			if len(kws) == 0 {
				continue
			}
			name := truncateStr(seg, 24)
			dims = append(dims, l1DimSpec{Name: name, Keywords: kws})
			if len(dims) >= 12 {
				break
			}
		}
	}
	if len(dims) > 0 {
		return dims
	}
	if title := strings.TrimSpace(q.Title); title != "" {
		kws := rubricKeywordTokens(title)
		if len(kws) > 0 {
			return []l1DimSpec{{Name: truncateStr(title, 24), Keywords: kws}}
		}
	}
	return l1TextDimensions
}

// l1DimensionsFor 返回题目的 L1 简答判分维度：题目配置了采分核查清单时，
// 按题目自身清单逐项建维度（label+desc 提取关键词、清单项分值）；
// 无清单时仅当题干与标准答案均为空或明确涉及 CISC/RISC 才回退 CISC/RISC 预置维度，
// 其余题型按自身标准答案与题干动态推导维度，防止跨题型污染。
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
	if q == nil {
		return l1TextDimensions
	}
	combined := strings.ToLower(strings.TrimSpace(q.Title + " " + q.StandardAnswer))
	if combined == "" || strings.Contains(combined, "cisc") || strings.Contains(combined, "risc") {
		return l1TextDimensions
	}
	return deriveDimensionsFromRubricText(q)
}

// parseDimensionScores 兼容 []DimensionScore 与 JSON 反序列化后的 []any 两种形态。
func parseDimensionScores(v any) []DimensionScore {
	switch t := v.(type) {
	case []DimensionScore:
		return t
	case []any:
		out := make([]DimensionScore, 0, len(t))
		for _, item := range t {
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
			out = append(out, DimensionScore{
				Label:        label,
				Status:       st,
				EarnedPoints: safeFloat(m["earned_points"], 0),
			})
		}
		return out
	}
	return nil
}

// dimensionScorePoints 由命中/漏掉维度清单或细粒度 dimension_scores 生成得分点明细：
// 命中项在 OCR 原文中摘录证据片段（供颜色加重），漏掉项注明未见的相关表述。
// 当使用 dimension_scores 且题目配置了 checklist 时，自动补齐未被提及的 checklist 维度项并标记为 0 分/未命中。
func dimensionScorePoints(q *model.AssignmentQuestion, diff map[string]any, qText string) []ScorePoint {
	if dsList := parseDimensionScores(diff["dimension_scores"]); len(dsList) > 0 {
		dims := l1DimensionsFor(q)
		byName := make(map[string]l1DimSpec, len(dims))
		for _, d := range dims {
			byName[d.Name] = d
			byName[strings.ToLower(d.Name)] = d
		}
		// 统计合并 checklist 后总条目数，用于无单点分值时的均分计算
		seenLower := make(map[string]bool, len(dsList)+len(dims))
		validDS := make([]DimensionScore, 0, len(dsList))
		for _, ds := range dsList {
			name := normalizeDimName(ds.Label)
			if name == "" {
				continue
			}
			low := strings.ToLower(name)
			if seenLower[low] {
				continue
			}
			seenLower[low] = true
			if d, ok := byName[low]; ok {
				name = d.Name
			}
			ds.Label = name
			validDS = append(validDS, ds)
		}
		var missingChecklistDims []l1DimSpec
		if q != nil && len(q.ChecklistItems) > 0 {
			for _, d := range dims {
				if !seenLower[strings.ToLower(d.Name)] {
					missingChecklistDims = append(missingChecklistDims, d)
				}
			}
		}

		totalCount := len(validDS) + len(missingChecklistDims)
		evenPoints := 0.0
		if q != nil && q.MaxScore > 0 && totalCount > 0 {
			evenPoints = math.Round(q.MaxScore/float64(totalCount)*10) / 10
		}

		out := make([]ScorePoint, 0, totalCount)
		allEven := true
		for _, ds := range validDS {
			name := ds.Label
			d, ok := byName[name]
			if !ok {
				d = byName[strings.ToLower(name)]
			}
			kws := d.Keywords
			if len(kws) == 0 {
				kws = rubricKeywordTokens(name)
			}
			pts := d.Points
			if pts <= 0 {
				pts = evenPoints
			} else {
				allEven = false
			}
			earned := round1Service(ds.EarnedPoints)
			if earned < 0 {
				earned = 0
			}
			if pts > 0 && earned > pts {
				earned = pts
			}
			sp := ScorePoint{
				Label:        name,
				Points:       pts,
				EarnedPoints: earned,
				Status:       ds.Status,
			}
			switch ds.Status {
			case ScorePointHit:
				if sp.EarnedPoints <= 0 && pts > 0 {
					sp.EarnedPoints = pts
				}
				sp.Evidence = findEvidenceSnippet(qText, kws)
				sp.Note = "命中采分点，已计入得分"
			case ScorePointPartial:
				sp.Evidence = findEvidenceSnippet(qText, kws)
				sp.Note = "部分命中采分点，已按过程计分"
			default:
				sp.Status = ScorePointMiss
				sp.EarnedPoints = 0
				joined := strings.Join(kws, " / ")
				if joined == "" {
					joined = name
				}
				sp.Note = fmt.Sprintf("未见「%s」相关表述，未计入得分", joined)
			}
			out = append(out, sp)
		}
		// 补齐 checklist 中未被 dimension_scores 提及的维度项，保留并标为 0 分/未命中
		for _, d := range missingChecklistDims {
			pts := d.Points
			if pts <= 0 {
				pts = evenPoints
			} else {
				allEven = false
			}
			kws := d.Keywords
			if len(kws) == 0 {
				kws = rubricKeywordTokens(d.Name)
			}
			joined := strings.Join(kws, " / ")
			if joined == "" {
				joined = d.Name
			}
			out = append(out, ScorePoint{
				Label:        d.Name,
				Points:       pts,
				EarnedPoints: 0,
				Status:       ScorePointMiss,
				Note:         fmt.Sprintf("未见「%s」相关表述，未计入得分", joined),
			})
		}
		if allEven && len(out) > 1 && q != nil && q.MaxScore > 0 {
			prefix := 0.0
			for i := 0; i < len(out)-1; i++ {
				prefix += out[i].Points
			}
			lastPts := math.Max(0.0, math.Round((q.MaxScore-prefix)*10)/10)
			out[len(out)-1].Points = lastPts
			if out[len(out)-1].Status == ScorePointHit {
				out[len(out)-1].EarnedPoints = lastPts
			} else if out[len(out)-1].EarnedPoints > lastPts {
				out[len(out)-1].EarnedPoints = lastPts
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	matched := asStringSlice(diff["matched_dimensions"])
	missed := asStringSlice(diff["missed_dimensions"])
	if len(matched)+len(missed) == 0 {
		return nil
	}
	dims := l1DimensionsFor(q)
	byName := make(map[string]l1DimSpec, len(dims))
	for _, d := range dims {
		byName[d.Name] = d
		byName[strings.ToLower(d.Name)] = d
	}
	totalDims := len(matched) + len(missed)
	evenPoints := 0.0
	if q != nil && q.MaxScore > 0 && totalDims > 0 {
		evenPoints = math.Round(q.MaxScore/float64(totalDims)*10) / 10
	}

	out := make([]ScorePoint, 0, totalDims)
	allEven := true
	appendDim := func(raw string, hit bool) {
		name := normalizeDimName(raw)
		if name == "" {
			return
		}
		d, ok := byName[name]
		if !ok {
			d = byName[strings.ToLower(name)]
		}
		kws := d.Keywords
		if len(kws) == 0 {
			kws = rubricKeywordTokens(name)
		}
		pts := d.Points
		if pts <= 0 {
			pts = evenPoints
		} else {
			allEven = false
		}
		sp := ScorePoint{Label: name, Points: pts, Status: ScorePointMiss}
		if hit {
			sp.Status = ScorePointHit
			sp.EarnedPoints = pts
			sp.Evidence = findEvidenceSnippet(qText, kws)
			sp.Note = "命中采分点关键词，已计入得分"
		} else {
			sp.EarnedPoints = 0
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
	if allEven && len(out) > 1 && q != nil && q.MaxScore > 0 {
		prefix := 0.0
		for i := 0; i < len(out)-1; i++ {
			prefix += out[i].Points
		}
		lastPts := math.Max(0.0, math.Round((q.MaxScore-prefix)*10)/10)
		out[len(out)-1].Points = lastPts
		if out[len(out)-1].Status == ScorePointHit {
			out[len(out)-1].EarnedPoints = lastPts
		}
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
	"final_quotient":        "最终商结论",
	"sign_bit":              "符号位 (S)",
	"biased_exponent":       "阶码/移码 (E)",
	"mantissa":              "尾数 (M)",
	"hex_encoding":          "十六进制机器码",
	"clock_cycle_ns":        "流水线时钟周期",
	"total_time_ns":         "流水线总执行时间",
	"throughput":            "流水线吞吐率",
	"speedup":               "流水线加速比",
	"efficiency":            "流水线效率",
	"cpi":                   "流水线 CPI",
	"decimal_value":         "十进制真值",
	"tag_bits":              "主存标记位宽 (Tag)",
	"set_index_bits":        "组号位宽 (Set Index)",
	"offset_bits":           "块内/页内偏移位宽 (Offset)",
	"hit_count":             "Cache 命中次数",
	"hit_rate":              "Cache 命中率",
	"word_groups":           "字扩展组数",
	"bit_chips_per_group":   "位扩展每组片数",
	"total_chips":           "芯片总片数",
	"chip_addr_lines":       "片内地址线位数",
	"total_addr_lines":      "系统总地址线位数",
	"decoder_inputs":        "译码器输入位数",
	"group_ranges":          "各芯片组地址范围",
	"vpn_bits":              "虚页号位宽 (VPN)",
	"pfn_bits":              "页框号位宽 (PFN)",
	"page_table_size_str":   "页表总容量",
	"pa_hex":                "物理地址 (PA)",
	"eat_ns":                "有效访存时间 (EAT)",
	"max_one_addr_count":    "最多一地址指令条数",
	"max_zero_addr_count":   "最多零地址指令条数",
	"ea_hex":                "有效地址 (EA)",
}

var verifierFieldPoints = map[string]float64{
	"three_box_diagram":     5,
	"address_bit_widths":    8,
	"tag_entry_bits":        6,
	"total_capacity":        6,
	"address_decomposition": 4,
	"final_sign_bit":        2,
	"final_product":         4,
	"final_quotient":        4,
	"sign_bit":              2,
	"biased_exponent":       4,
	"mantissa":              4,
	"hex_encoding":          5,
	"clock_cycle_ns":        3,
	"total_time_ns":         4,
	"throughput":            4,
	"speedup":               4,
	"efficiency":            3,
	"cpi":                   3,
	"decimal_value":         5,
	"tag_bits":              3,
	"set_index_bits":        3,
	"offset_bits":           2,
	"hit_count":             3,
	"hit_rate":              3,
	"word_groups":           2,
	"bit_chips_per_group":   2,
	"total_chips":           2,
	"chip_addr_lines":       2,
	"total_addr_lines":      2,
	"decoder_inputs":        2,
	"group_ranges":          4,
	"vpn_bits":              2,
	"pfn_bits":              2,
	"page_table_size_str":   3,
	"pa_hex":                3,
	"eat_ns":                3,
	"max_one_addr_count":    4,
	"max_zero_addr_count":   4,
	"ea_hex":                4,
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
		var pts float64
		if rawWP, hasWP := m["weight_points"]; hasWP {
			pts = safeFloat(rawWP, 0)
		} else {
			pts = verifierFieldPoints[fieldName]
		}
		spStatus := checkStatusToScorePointStatus(status)
		earned := 0.0
		if rawEarned, hasEarned := m["earned_points"]; hasEarned {
			earned = safeFloat(rawEarned, 0)
		} else if spStatus == ScorePointHit {
			earned = pts
		}
		if spStatus == ScorePointMiss && earned > 0 && pts > 0 {
			if earned >= pts-1e-6 {
				spStatus = ScorePointHit
			} else {
				spStatus = ScorePointPartial
			}
		}
		sp := ScorePoint{
			Label:        label,
			Points:       pts,
			EarnedPoints: earned,
			Status:       spStatus,
			Evidence:     actual,
			Note:         message,
		}
		if expected != "" && sp.Status != ScorePointHit {
			sp.Note = fmt.Sprintf("标准：%s；%s", expected, message)
		}
		out = append(out, sp)
	}
	return out
}

// l2ScorePoints 由 L2 竖式验算报告的逐轮 step_diffs 与符号/乘积/商结论生成得分点明细。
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

			spStatus := checkStatusToScorePointStatus(status)
			var pts, earned float64
			if rawWP, hasWP := m["weight_points"]; hasWP {
				pts = safeFloat(rawWP, 0)
				if rawEP, hasEP := m["earned_points"]; hasEP {
					earned = safeFloat(rawEP, 0)
				} else if spStatus == ScorePointHit || spStatus == ScorePointPartial || spStatus == ScorePointManual {
					earned = pts
				}
			} else {
				// 兼容旧版/手造 step_diffs 测试（无 weight_points 字段时回退读取 deducted_points）。
				pts = deducted
				if spStatus == ScorePointHit || spStatus == ScorePointPartial || spStatus == ScorePointManual {
					earned = pts
				}
			}

			// 兼容 sign_mag_mul / booth_mul / restoring_div 三种字段形态
			stuP, _ := m["student_shifted_p"].(string)
			stuQ, _ := m["student_shifted_q"].(string)
			expP, _ := m["expected_shifted_p"].(string)
			expQ, _ := m["expected_shifted_q"].(string)
			if stuP == "" && expP == "" {
				stuP, _ = m["student_p"].(string)
				stuQ, _ = m["student_q"].(string)
				expP, _ = m["expected_p"].(string)
				expQ, _ = m["expected_q"].(string)
			}

			var label, evidence, detailNote string
			if expQBit, isDiv := m["expected_q_bit"].(string); isDiv {
				stuQBit, _ := m["student_q_bit"].(string)
				stuRem, _ := m["student_remainder"].(string)
				expRem, _ := m["expected_remainder"].(string)
				label = fmt.Sprintf("第%d步 · 商位 %s", int(step), expQBit)
				if stuRem != "" {
					evidence = strings.TrimSpace(stuQBit + " | " + stuRem)
				} else {
					evidence = strings.TrimSpace(stuQBit)
				}
				detailNote = fmt.Sprintf("学生 %s | %s；标准 %s | %s", stuQBit, stuRem, expQBit, expRem)
			} else {
				label = fmt.Sprintf("第%d轮", int(step))
				if op != "" {
					label += " · " + op
				}
				evidence = strings.TrimSpace(stuP + " | " + stuQ)
				detailNote = fmt.Sprintf("学生 %s | %s；标准 %s | %s", stuP, stuQ, expP, expQ)
			}
			if note != "" {
				detailNote += "；" + note
			}
			out = append(out, ScorePoint{
				Label:        label,
				Points:       pts,
				EarnedPoints: earned,
				Status:       spStatus,
				Evidence:     evidence,
				Note:         detailNote,
			})
		}
	}
	for _, key := range []string{"sign_check", "product_check", "quotient_check"} {
		m, ok := diff[key].(map[string]any)
		if !ok {
			continue
		}
		status, _ := m["status"].(string)
		message, _ := m["message"].(string)
		actual, _ := m["actual"].(string)
		expected, _ := m["expected_standard"].(string)
		label := "符号位异或结论"
		switch key {
		case "product_check":
			label = "X·Y 最终乘积结论"
		case "quotient_check":
			label = "最终商结论"
		}
		var pts float64
		if rawWP, hasWP := m["weight_points"]; hasWP {
			pts = safeFloat(rawWP, 0)
		} else {
			pts = verifierFieldPoints[keyToField(key)]
		}
		spStatus := checkStatusToScorePointStatus(status)
		earned := 0.0
		if rawEarned, hasEarned := m["earned_points"]; hasEarned {
			earned = safeFloat(rawEarned, 0)
		} else if spStatus == ScorePointHit || spStatus == ScorePointPartial || spStatus == ScorePointManual {
			earned = pts
		}
		sp := ScorePoint{
			Label:        label,
			Points:       pts,
			EarnedPoints: earned,
			Status:       spStatus,
			Evidence:     actual,
			Note:         message,
		}
		if expected != "" && sp.Status != ScorePointHit {
			sp.Note = fmt.Sprintf("标准 %s；%s", expected, message)
		}
		out = append(out, sp)
	}
	return out
}

func keyToField(key string) string {
	switch key {
	case "product_check":
		return "final_product"
	case "quotient_check":
		return "final_quotient"
	default:
		return "final_sign_bit"
	}
}

// checklistScorePoints 由 L3 画图题采分核查清单生成得分点明细：
// AI 预检命中记 hit，其余待人工目视勾选记 manual。
func checklistScorePoints(items []model.ChecklistItem) []ScorePoint {
	out := make([]ScorePoint, 0, len(items))
	for _, it := range items {
		pts := it.Points
		if math.IsNaN(pts) || math.IsInf(pts, 0) || pts < 0 {
			pts = 0
		}
		sp := ScorePoint{Label: it.Label, Points: pts, EarnedPoints: 0, Status: ScorePointManual, Note: it.Reason}
		if it.Checked != nil && *it.Checked {
			sp.Status = ScorePointHit
			sp.EarnedPoints = pts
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
	if q == nil || out == nil {
		return
	}
	if out.Diff == nil {
		out.Diff = map[string]any{}
	}
	// 优先按实际 Diff 载荷结构（checks / step_diffs / checklist）分发，避免插件与 CapabilityTier 交叉时漏生成得分点明细。
	var points []ScorePoint
	switch {
	case out.Diff["checks"] != nil:
		points = mapScorePoints(out.Diff["checks"])
	case out.Diff["step_diffs"] != nil:
		points = l2ScorePoints(out.Diff)
	case len(out.ChecklistState) > 0 || q.CapabilityTier == model.TierL3CircuitDrawing:
		points = checklistScorePoints(out.ChecklistState)
	default:
		points = dimensionScorePoints(q, out.Diff, qText)
	}
	if len(points) > 0 {
		out.Diff["score_points"] = points
	}
}

func round1Service(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return math.Round(v*10) / 10
}

// syncDimensionsFromScorePoints 在对账调整采分点状态后，同步更新 diff 中的 matched_dimensions 与 missed_dimensions，
// 防止向下缩放总分导致 score_points 变 miss 后与 matched_dimensions 出现矛盾。
func syncDimensionsFromScorePoints(diff map[string]any, points []ScorePoint) {
	if diff == nil || len(points) == 0 {
		return
	}
	_, hasMatched := diff["matched_dimensions"]
	_, hasMissed := diff["missed_dimensions"]
	if !hasMatched && !hasMissed {
		return
	}
	matched := make([]string, 0, len(points))
	missed := make([]string, 0, len(points))
	for _, sp := range points {
		if sp.Status == ScorePointManual || strings.TrimSpace(sp.Label) == "" {
			continue
		}
		if sp.Status == ScorePointHit || sp.Status == ScorePointPartial {
			matched = append(matched, sp.Label)
		} else {
			missed = append(missed, sp.Label)
		}
	}
	diff["matched_dimensions"] = matched
	diff["missed_dimensions"] = missed
}

// reconcileOutcomeScorePoints 保证最终输出满足：
//  1. 0 <= out.Score <= q.MaxScore（当 q.MaxScore > 0 时，保留 1 位小数）；
//  2. 若 !relevant 或 out.Score <= 0，清零所有 earned_points 并同步清理 matched_dimensions / missed_dimensions；
//  3. 深拷贝 score_points 后再对账，绝不原地修改调用方传入的原始 rubric Points 切片；
//  4. 若 len(score_points) > 0，协调各条 score_points[i].EarnedPoints ∈ [0, Points]，
//     且 round1(sum(EarnedPoints)) == out.Score，并同步更新 matched_dimensions / missed_dimensions。
func reconcileOutcomeScorePoints(q *model.AssignmentQuestion, out *gradeOutcome) {
	if out == nil {
		return
	}
	maxScore := 0.0
	if q != nil && !math.IsNaN(q.MaxScore) && !math.IsInf(q.MaxScore, 0) && q.MaxScore > 0 {
		maxScore = round1Service(q.MaxScore)
	}
	appendAttnReason := func(msg string) {
		out.NeedsAttention = true
		if strings.TrimSpace(out.AttentionReason) == "" {
			out.AttentionReason = msg
		} else if !strings.Contains(out.AttentionReason, msg) {
			out.AttentionReason = out.AttentionReason + "；" + msg
		}
	}
	if math.IsNaN(out.Score) || math.IsInf(out.Score, 0) || out.Score < 0 {
		out.Score = 0
	}
	// 守卫 maxScore <= 0：题目满分配置非正数时将得分钳制为 0，避免出现无上限得分或后续除零/NaN
	if q != nil && maxScore <= 0 {
		out.Score = 0
	} else if maxScore > 0 && out.Score > maxScore {
		out.Score = maxScore
		appendAttnReason("模型总分超出满分上限已截断，待人工核对")
	}
	out.Score = round1Service(out.Score)

	if out.Diff == nil {
		out.Diff = map[string]any{}
	}

	relevant := true
	if v, ok := out.Diff["relevance_passed"].(bool); ok && !v {
		relevant = false
	}
	if v, ok := out.Diff["llm_relevant"].(bool); ok && !v {
		relevant = false
	}
	if !relevant {
		out.Score = 0.0
	}

	rawPoints, hasPoints := out.Diff["score_points"].([]ScorePoint)
	if !hasPoints || len(rawPoints) == 0 {
		if !relevant {
			out.Diff["matched_dimensions"] = []string{}
		}
		return
	}

	// 深拷贝原始 score_points，严禁原地修改调用方或 rubric 传入的底层切片
	points := make([]ScorePoint, len(rawPoints))
	copy(points, rawPoints)

	tier := ""
	if q != nil {
		tier = q.CapabilityTier
	}

	if !relevant || out.Score <= 0 {
		out.Score = 0.0
		for i := range points {
			points[i].EarnedPoints = 0.0
			if !relevant || tier != model.TierL3CircuitDrawing {
				points[i].Status = ScorePointMiss
			} else if points[i].Status == ScorePointHit {
				points[i].Status = ScorePointManual
			}
		}
		if !relevant || tier != model.TierL3CircuitDrawing {
			syncDimensionsFromScorePoints(out.Diff, points)
			out.Diff["matched_dimensions"] = []string{}
		}
		out.Diff["score_points"] = points
		return
	}

	totalMax := 0.0
	for i := range points {
		if math.IsNaN(points[i].Points) || math.IsInf(points[i].Points, 0) || points[i].Points < 0 {
			points[i].Points = 0
		}
		points[i].Points = round1Service(points[i].Points)
		if math.IsNaN(points[i].EarnedPoints) || math.IsInf(points[i].EarnedPoints, 0) || points[i].EarnedPoints < 0 {
			points[i].EarnedPoints = 0
		}
		if points[i].EarnedPoints > points[i].Points {
			points[i].EarnedPoints = points[i].Points
		}
		points[i].EarnedPoints = round1Service(points[i].EarnedPoints)
		totalMax += points[i].Points
	}
	totalMax = round1Service(totalMax)

	if totalMax > 0 && out.Score > totalMax {
		out.Score = totalMax
		appendAttnReason("模型总分超出采分点上限已截断，待人工核对")
	}

	curSum := 0.0
	for i := range points {
		curSum += points[i].EarnedPoints
	}
	curSum = round1Service(curSum)

	if math.Abs(curSum-out.Score) >= 0.05 {
		if out.Score > curSum {
			need := round1Service(out.Score - curSum)
			// 仅允许向已有 partial 采分点补充差额，严禁篡改 miss / manual 采分点状态或凭空翻绿。
			for i := range points {
				if need <= 0 {
					break
				}
				if points[i].Status != ScorePointPartial {
					continue
				}
				capLeft := round1Service(points[i].Points - points[i].EarnedPoints)
				if capLeft <= 0 {
					continue
				}
				add := math.Min(need, capLeft)
				points[i].EarnedPoints = round1Service(points[i].EarnedPoints + add)
				need = round1Service(need - add)
				if points[i].EarnedPoints >= points[i].Points-1e-6 && points[i].Points > 0 {
					points[i].Status = ScorePointHit
				}
			}
			// 若仍存在未归属正差额，追加独立的待核对提示项，同时确保副本总 Points 不超过 MaxScore 且强制转人工复核
			if need >= 0.05 {
				points = append(points, ScorePoint{
					Label:        "未归属分差（待人工核对）",
					Points:       need,
					EarnedPoints: need,
					Status:       ScorePointManual,
					Note:         "模型总分高于已命中采分点之和，未向未命中/人工项凭空补分，请人工核对",
				})
				appendAttnReason("采分点对账存在未归属分差，待人工核对")
				if maxScore > 0 {
					sumPts := 0.0
					for i := range points {
						sumPts = round1Service(sumPts + points[i].Points)
					}
					if excess := round1Service(sumPts - maxScore); excess >= 0.05 {
						// 在拷贝副本上从未获满分的既有采分点余量（Points - EarnedPoints）中扣减超出部分
						for i := len(points) - 2; i >= 0 && excess >= 0.05; i-- {
							room := round1Service(points[i].Points - points[i].EarnedPoints)
							if room <= 0 {
								continue
							}
							deduct := math.Min(excess, room)
							points[i].Points = round1Service(points[i].Points - deduct)
							excess = round1Service(excess - deduct)
						}
					}
				}
			}
		} else if curSum > 0 {
			// out.Score < curSum: 守卫 curSum > 0 防除零，按比例调减并由尾部吸收舍入误差
			posIdx := make([]int, 0, len(points))
			for i := range points {
				if points[i].EarnedPoints > 0 {
					posIdx = append(posIdx, i)
				}
			}
			if len(posIdx) > 0 {
				prefix := 0.0
				for k := 0; k < len(posIdx)-1; k++ {
					i := posIdx[k]
					scaled := round1Service(points[i].EarnedPoints * out.Score / curSum)
					if scaled > points[i].Points {
						scaled = points[i].Points
					}
					if prefix+scaled > out.Score {
						scaled = math.Max(0, round1Service(out.Score-prefix))
					}
					points[i].EarnedPoints = scaled
					prefix = round1Service(prefix + scaled)
				}
				lastIdx := posIdx[len(posIdx)-1]
				rem := math.Max(0, round1Service(out.Score-prefix))
				if rem <= points[lastIdx].Points {
					points[lastIdx].EarnedPoints = rem
				} else {
					points[lastIdx].EarnedPoints = points[lastIdx].Points
					extra := round1Service(rem - points[lastIdx].Points)
					for _, i := range posIdx[:len(posIdx)-1] {
						if extra <= 0 {
							break
						}
						room := round1Service(points[i].Points - points[i].EarnedPoints)
						if room <= 0 {
							continue
						}
						add := math.Min(extra, room)
						points[i].EarnedPoints = round1Service(points[i].EarnedPoints + add)
						extra = round1Service(extra - add)
					}
				}
				for _, i := range posIdx {
					if points[i].Status == ScorePointManual {
						continue
					}
					if points[i].EarnedPoints >= points[i].Points-1e-6 && points[i].Points > 0 {
						points[i].Status = ScorePointHit
					} else if points[i].EarnedPoints > 0 {
						points[i].Status = ScorePointPartial
					} else {
						points[i].Status = ScorePointMiss
					}
				}
			}
		}
		// 同步更新 matched_dimensions / missed_dimensions，防止缩放后维度列表与采分点状态失配
		syncDimensionsFromScorePoints(out.Diff, points)
	}

	out.Diff["score_points"] = points
}
