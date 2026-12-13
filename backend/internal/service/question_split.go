package service

import (
	"regexp"
	"sort"
	"strconv"
	"strings"

	"smartgrader/backend/internal/model"
)

type markerHit struct {
	qIdx       int
	start, end int
}

// questionTextSlice 是单题的 OCR 文本切片。
// Matched 表示是否按题号在整页文本中定位到作答区域；
// 未定位到时会退回“按版面块/空行段落顺序分配”，但绝不与其他题共用同一段文本。
type questionTextSlice struct {
	Text    string
	BBox    []float64
	Matched bool
}

var (
	reQuestionSubNo     = regexp.MustCompile(`\d+(?:[.\-．]\d+)+`)
	reQuestionNoDigits  = regexp.MustCompile(`\d+`)
	reBlankLineSplit    = regexp.MustCompile(`\r?\n[ \t]*\r?\n+`)
	reSubListStart      = regexp.MustCompile(`(?m)^\s*(?:[#>*_~` + "`" + `]+\s*)*(?:[（(]\s*0*1\s*[）)]|0*1\s*([.、．)）]))`)
	mdLinePrefixPattern = `(?:[ \t]*(?:#{1,6}[ \t]+|>[ \t]*|\*{1,2}|_{1,2})[ \t]*)*`
)

// extractQuestionNumberKey 提取题号主键：
// 若题号为多级子题号（如 "3.1"、"2-1"、"第3.2题"），返回规范化子题号与 isSub=true，避免 3.1/3.2 碰撞；
// 否则返回主数字字符串与 isSub=false。
func extractQuestionNumberKey(questionNo string) (string, bool) {
	trimmed := strings.TrimSpace(questionNo)
	if trimmed == "" {
		return "", false
	}
	if sub := reQuestionSubNo.FindString(trimmed); sub != "" {
		return sub, true
	}
	if num := reQuestionNoDigits.FindString(trimmed); num != "" {
		return num, false
	}
	if zhNum, ok := parseChineseQuestionNum(trimmed); ok {
		return strconv.Itoa(zhNum), false
	}
	return "", false
}

// parseChineseQuestionNum 从题号（如 "一"、"第十二题"、"二十三、"）提取 1..99 的中文数字。
func parseChineseQuestionNum(s string) (int, bool) {
	digitMap := map[rune]int{
		'一': 1, '二': 2, '三': 3, '四': 4, '五': 5,
		'六': 6, '七': 7, '八': 8, '九': 9,
	}
	var seq []rune
	for _, r := range s {
		if r == '十' || digitMap[r] > 0 {
			seq = append(seq, r)
		} else if len(seq) > 0 {
			break
		}
	}
	if len(seq) == 0 || len(seq) > 3 {
		return 0, false
	}
	val := 0
	tensIdx := -1
	for i, r := range seq {
		if r == '十' {
			if tensIdx >= 0 {
				return 0, false
			}
			tensIdx = i
		}
	}
	if tensIdx == -1 {
		if len(seq) != 1 {
			return 0, false
		}
		return digitMap[seq[0]], true
	}
	if tensIdx == 0 {
		val = 10
	} else {
		val = digitMap[seq[0]] * 10
	}
	if tensIdx+1 < len(seq) {
		val += digitMap[seq[tensIdx+1]]
	}
	return val, val > 0 && val < 100
}

var zhDigits = []string{"", "一", "二", "三", "四", "五", "六", "七", "八", "九"}

// intToChineseNum 将 1..99 转为中文数字（一、二、…、十、十一、…、二十）。
func intToChineseNum(n int) string {
	if n <= 0 || n >= 100 {
		return ""
	}
	if n < 10 {
		return zhDigits[n]
	}
	tens := n / 10
	ones := n % 10
	if tens == 1 {
		if ones == 0 {
			return "十"
		}
		return "十" + zhDigits[ones]
	}
	if ones == 0 {
		return zhDigits[tens] + "十"
	}
	return zhDigits[tens] + "十" + zhDigits[ones]
}

// subNoRegexPattern 将多级子题号（如 "3.1" 或 "2-1"）转为匹配 `.` / `．` / `-` 分隔符的正则片段。
func subNoRegexPattern(subKey string) string {
	parts := regexp.MustCompile(`[.\-．]`).Split(subKey, -1)
	escaped := make([]string, 0, len(parts))
	for _, p := range parts {
		if p != "" {
			escaped = append(escaped, `0*`+regexp.QuoteMeta(p))
		}
	}
	return strings.Join(escaped, `\s*[.\-．]\s*`)
}

// splitQuestionTexts 按题号把整页 OCR 文本切成逐题区域。
// 规则：
//  1. 单题任务直接用整页文本；
//  2. 多题任务优先按强锚点（「第 N 题」「第 一 题」「QN」「【N】」「（一）」「一、」）切段；
//  3. 未命中强锚点的题目再按弱锚点（「N.」「N、」「(N)」「（N）」「3.1.」等，支持行首 Markdown 标题/加粗前缀）切段；
//  4. 零锚点且为单块多题时，尝试按空行段落拆分后再顺序分配，避免整页塌缩给第 1 题；
//  5. 任何情况下都不会把同一段文本同时分配给两道题，避免上一题内容污染下一题判分。
func splitQuestionTexts(
	questions []model.AssignmentQuestion,
	blocks []ParsingBlock,
	fullText string,
) []questionTextSlice {
	out := make([]questionTextSlice, len(questions))
	if len(questions) == 0 {
		return out
	}
	fullText = strings.TrimSpace(fullText)
	if fullText == "" {
		return out
	}

	if len(questions) == 1 {
		var bbox []float64
		for _, blk := range blocks {
			bbox = unionBBox(bbox, blk.BlockBBox)
		}
		return []questionTextSlice{{Text: fullText, BBox: bbox, Matched: true}}
	}

	// Pass 1: 优先匹配显式强锚点「第 N 题」「QN」「一、」「（一）」「【N】」等。
	strongHits := make([]markerHit, 0, len(questions))
	hasStrong := make([]bool, len(questions))
	for i := range questions {
		if s, e, ok := findStrongQuestionMarker(fullText, questions[i].QuestionNo); ok {
			strongHits = append(strongHits, markerHit{qIdx: i, start: s, end: e})
			hasStrong[i] = true
		}
	}
	sort.SliceStable(strongHits, func(a, b int) bool { return strongHits[a].start < strongHits[b].start })

	// Pass 2: 未命中强锚点的题目再尝试弱锚点「N.」「N、」「(N)」「（N）」「3.1」等，
	// 但禁止把强锚点题干内的子列表「1. ... 2. ...」或小数「3.17」「3.13」误判为题号。
	hits := make([]markerHit, 0, len(questions))
	hits = append(hits, strongHits...)
	for i := range questions {
		if hasStrong[i] {
			continue
		}
		candidates := findWeakQuestionMarkers(fullText, questions[i].QuestionNo)
		for _, c := range candidates {
			if shouldIgnoreWeakMarker(fullText, c[0], strongHits) {
				continue
			}
			hits = append(hits, markerHit{qIdx: i, start: c[0], end: c[1]})
			break
		}
	}
	sort.SliceStable(hits, func(a, b int) bool { return hits[a].start < hits[b].start })

	// 过滤乱序/重复命中：同一题只保留第一次出现。
	seen := make(map[int]bool, len(hits))
	ordered := hits[:0]
	for _, h := range hits {
		if seen[h.qIdx] {
			continue
		}
		seen[h.qIdx] = true
		ordered = append(ordered, h)
	}

	if len(ordered) >= 1 {
		blockSpans := computeBlockSpans(fullText, blocks)
		claimedBlocks := make(map[int]bool, len(blocks))
		for idx, h := range ordered {
			sectionEnd := len(fullText)
			if idx+1 < len(ordered) {
				sectionEnd = ordered[idx+1].start
			}
			if sectionEnd < h.end {
				sectionEnd = h.end
			}
			bbox, blockIdx := bboxForSpan(blocks, blockSpans, h.start, h.end, fullText[h.start:h.end])
			if blockIdx >= 0 {
				claimedBlocks[blockIdx] = true
			}
			secBody := strings.TrimSpace(fullText[h.end:sectionEnd])
			// 按精确字符区间重叠标记本段覆盖的续块，并合并整题区域 BBox，避免 L3 裁图只裁到题号条。
			for bi, sp := range blockSpans {
				if sp.valid && sp.start < sectionEnd && sp.end > h.start {
					claimedBlocks[bi] = true
					bbox = unionBBox(bbox, blocks[bi].BlockBBox)
				}
			}
			out[h.qIdx] = questionTextSlice{
				Text:    secBody,
				BBox:    bbox,
				Matched: true,
			}
		}
		assignUnclaimedBlocks(questions, blocks, claimedBlocks, out)
		return out
	}

	// 零锚点：若仅有 0 或 1 个大块（如 VLM 整页单块），先按空行段落拆成多个虚拟块，
	// 避免整页文本塌缩给第 1 题而其余题全为空。
	effectiveBlocks := blocks
	if len(effectiveBlocks) <= 1 {
		paras := splitNonEmptyParagraphs(fullText)
		if len(paras) >= 2 {
			var baseBBox []float64
			if len(blocks) > 0 {
				baseBBox = blocks[0].BlockBBox
			}
			effectiveBlocks = make([]ParsingBlock, 0, len(paras))
			for idx, p := range paras {
				order := idx
				effectiveBlocks = append(effectiveBlocks, ParsingBlock{
					BlockLabel:   "text",
					BlockContent: p,
					BlockBBox:    baseBBox,
					BlockID:      idx,
					BlockOrder:   &order,
				})
			}
		}
	}

	assignUnclaimedBlocks(questions, effectiveBlocks, map[int]bool{}, out)
	return out
}

func unionBBox(a, b []float64) []float64 {
	if len(b) != 4 {
		return a
	}
	if len(a) != 4 {
		return []float64{b[0], b[1], b[2], b[3]}
	}
	return []float64{
		min(a[0], b[0]),
		min(a[1], b[1]),
		max(a[2], b[2]),
		max(a[3], b[3]),
	}
}

func splitNonEmptyParagraphs(text string) []string {
	raw := reBlankLineSplit.Split(strings.TrimSpace(text), -1)
	out := make([]string, 0, len(raw))
	for _, p := range raw {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// findStrongQuestionMarker 匹配显式题号锚点（支持行首 Markdown 标题/加粗/引用修饰、中文数字、方括号及多级子题号）。
func findStrongQuestionMarker(text, questionNo string) (int, int, bool) {
	trimmed := strings.TrimSpace(questionNo)
	if trimmed == "" {
		return 0, 0, false
	}
	key, isSub := extractQuestionNumberKey(trimmed)
	if key == "" {
		re := regexp.MustCompile(`(?m)^` + mdLinePrefixPattern + regexp.QuoteMeta(trimmed) + `(?:\*{1,2}|_{1,2})?(?:\s*[：:、.．)）\]】]|\s|$)`)
		if loc := re.FindStringIndex(text); loc != nil {
			return loc[0], loc[1], true
		}
		return 0, 0, false
	}

	if isSub {
		subPat := subNoRegexPattern(key)
		// 1. 「第 3.1 题」 / 「### **第3.1题**」
		reZhSub := regexp.MustCompile(`(?m)` + mdLinePrefixPattern + `第\s*` + subPat + `\s*题(?:\s*[：:])?(?:\*{1,2}|_{1,2})?`)
		if loc := reZhSub.FindStringIndex(text); loc != nil {
			return loc[0], loc[1], true
		}
		// 2. 「【3.1】」（右括号天然定界，不与后续数字冲突）
		reBracketSub := regexp.MustCompile(`(?m)^` + mdLinePrefixPattern + `【\s*` + subPat + `\s*】(?:\*{1,2}|_{1,2})?(?:\s*[：:、.．)）])?(?:\*{1,2}|_{1,2})?`)
		if loc := reBracketSub.FindStringIndex(text); loc != nil {
			return loc[0], loc[1], true
		}
		// 3. 「Q3.1」（必须排除 Q3.10 / Q3.1.2 / Q3.1-2 / Q3.1．2 等更长题号前缀）
		reQSub := regexp.MustCompile(`(?im)^` + mdLinePrefixPattern + `Q\s*` + subPat)
		for _, loc := range reQSub.FindAllStringIndex(text, -1) {
			end := loc[1]
			if end < len(text) && ((text[end] >= '0' && text[end] <= '9') || text[end] == '.' || text[end] == '-') {
				continue
			}
			if strings.HasPrefix(text[end:], "．") {
				afterFullDot := end + len("．")
				if afterFullDot < len(text) && text[afterFullDot] >= '0' && text[afterFullDot] <= '9' {
					continue
				}
			}
			rest := text[end:]
			if m := regexp.MustCompile(`^(?:\*{1,2}|_{1,2})?(?:\s*[：:、.．)）])?(?:\*{1,2}|_{1,2})?`).FindStringIndex(rest); m != nil {
				end += m[1]
			}
			return loc[0], end, true
		}
		return 0, 0, false
	}

	// 单级数字题号
	nInt, _ := strconv.Atoi(key)
	zhNum := intToChineseNum(nInt)

	// 1. 「第 N 题」或「第 一 题」（允许前面有 ### / ** / >，后面有 ** / ： / :）
	zhAlt := `0*` + key
	if zhNum != "" {
		zhAlt = `(?:0*` + key + `|` + regexp.QuoteMeta(zhNum) + `)`
	}
	reZh := regexp.MustCompile(`(?m)` + mdLinePrefixPattern + `第\s*` + zhAlt + `\s*题(?:\*{1,2}|_{1,2})?(?:\s*[：:])?(?:\*{1,2}|_{1,2})?`)
	if loc := reZh.FindStringIndex(text); loc != nil {
		return loc[0], loc[1], true
	}

	// 2. 「QN」（例如 ### Q1: / **Q1.** / Q1 简答，排除 Q10、Q1.5）
	reQ := regexp.MustCompile(`(?im)^` + mdLinePrefixPattern + `Q\s*0*` + key + `\b`)
	for _, loc := range reQ.FindAllStringIndex(text, -1) {
		end := loc[1]
		if end < len(text) && text[end] >= '0' && text[end] <= '9' {
			continue
		}
		// 排除 Q3.1 / Q3-1 等子题号
		if end < len(text) && (text[end] == '.' || text[end] == '-') && end+1 < len(text) && text[end+1] >= '0' && text[end+1] <= '9' {
			continue
		}
		rest := text[end:]
		if m := regexp.MustCompile(`^(?:\*{1,2}|_{1,2})?\s*([：:、)）]|[.．])(?:\*{1,2}|_{1,2})?`).FindStringSubmatchIndex(rest); m != nil {
			sep := rest[m[2]:m[3]]
			afterSep := end + m[1]
			if (sep == "." || sep == "．") && afterSep < len(text) && text[afterSep] >= '0' && text[afterSep] <= '9' {
				continue
			}
			end = afterSep
		} else if m := regexp.MustCompile(`^(?:\*{1,2}|_{1,2})`).FindStringIndex(rest); m != nil {
			end += m[1]
		}
		return loc[0], end, true
	}

	// 3. 「【N】」「【一】」「一、」「（一）」「(一)」等行首显式题号（支持 Markdown 前缀）
	bracketAlt := `【\s*0*` + key + `\s*】`
	if zhNum != "" {
		escZh := regexp.QuoteMeta(zhNum)
		bracketAlt = `(?:【\s*(?:0*` + key + `|` + escZh + `)\s*】|[（(]\s*` + escZh + `\s*[）)]|` + escZh + `\s*[、.．])`
	}
	reExplicit := regexp.MustCompile(`(?m)^` + mdLinePrefixPattern + bracketAlt + `(?:\*{1,2}|_{1,2})?(?:\s*[：:、.．])?`)
	if loc := reExplicit.FindStringIndex(text); loc != nil {
		return loc[0], loc[1], true
	}

	return 0, 0, false
}

// findWeakQuestionMarkers 匹配行首「N.」「N、」「(N)」「（N）」「**N.**」「### N.」及子题号「3.1.」「2-1、」等，
// 自动排除「3.17」「3.13」等小数/章节号。
func findWeakQuestionMarkers(text, questionNo string) [][2]int {
	trimmed := strings.TrimSpace(questionNo)
	if trimmed == "" {
		return nil
	}
	key, isSub := extractQuestionNumberKey(trimmed)
	if key == "" {
		return nil
	}

	if isSub {
		subPat := subNoRegexPattern(key)
		re := regexp.MustCompile(`(?m)^` + mdLinePrefixPattern + `(?:([（(])\s*` + subPat + `\s*[）)]|` + subPat + `\s*([.、．)）:：]?))` + `(?:\*{1,2}|_{1,2})?`)
		matches := re.FindAllStringSubmatchIndex(text, -1)
		if len(matches) == 0 {
			return nil
		}
		out := make([][2]int, 0, len(matches))
		for _, m := range matches {
			end := m[1]
			isParen := m[2] != -1 && m[3] != -1
			sep := ""
			if m[4] != -1 && m[5] != -1 {
				sep = text[m[4]:m[5]]
			}
			// 避免 "3.1" 误匹配 "3.10" 或 "3.1.2"，同时放行 "3.1：101101"、"(3.1)148K" 等紧跟数值答案的场景
			if !isParen && (sep == "" || sep == "." || sep == "．") && end < len(text) && ((text[end] >= '0' && text[end] <= '9') || text[end] == '.' || text[end] == '-') {
				continue
			}
			out = append(out, [2]int{m[0], end})
		}
		return out
	}

	// 单级数字弱锚点：
	// A) 括号题号：(1) / （1） / **（1）**
	// B) 标点列表题号：1. / 1、 / 1) / 1） / **1.** / ### 1.
	re := regexp.MustCompile(`(?m)^` + mdLinePrefixPattern + `(?:[（(]\s*0*` + key + `\s*[）)](?:\*{1,2}|_{1,2})?(?:\s*[：:、.．])?|0*` + key + `(?:\*{1,2}|_{1,2})?\s*([.、．)）:：])(?:\*{1,2}|_{1,2})?)`)
	matches := re.FindAllStringSubmatchIndex(text, -1)
	if len(matches) == 0 {
		return nil
	}
	out := make([][2]int, 0, len(matches))
	for _, m := range matches {
		end := m[1]
		if m[2] != -1 && m[3] != -1 {
			sep := text[m[2]:m[3]]
			if (sep == "." || sep == "．") && end < len(text) && text[end] >= '0' && text[end] <= '9' {
				continue
			}
		}
		out = append(out, [2]int{m[0], end})
	}
	return out
}

// shouldIgnoreWeakMarker 判断弱锚点（如 "2."）是否落在强锚点题目的内部子列表中。
func shouldIgnoreWeakMarker(fullText string, pos int, strongHits []markerHit) bool {
	if len(strongHits) == 0 {
		return false
	}
	ownerIdx := -1
	for i, sh := range strongHits {
		if sh.start <= pos {
			ownerIdx = i
		} else {
			break
		}
	}
	if ownerIdx < 0 {
		return false
	}
	// 防御重叠锚点导致 pos < strongHits[ownerIdx].end 触发切片越界 panic
	if pos < strongHits[ownerIdx].end {
		return true
	}
	// 若强锚点正文在 pos 之前已出现 "1. ..." 子列表起始项，则 pos 属于该题内部子列表；
	// 否则允许同一页中混用「第1题 / （二） / (4)」风格。
	segBetween := fullText[strongHits[ownerIdx].end:pos]
	return hasSubListStart(segBetween)
}

func hasSubListStart(seg string) bool {
	matches := reSubListStart.FindAllStringSubmatchIndex(seg, -1)
	for _, m := range matches {
		end := m[1]
		if m[2] != -1 && m[3] != -1 {
			sep := seg[m[2]:m[3]]
			// 排除行首二进制/十进制小数（如 "1.0110"、"01.101"、"1.5"）被误判为 "1." 子列表起始项
			if (sep == "." || sep == "．") && end < len(seg) && seg[end] >= '0' && seg[end] <= '9' {
				continue
			}
		}
		return true
	}
	return false
}

func blockHasOtherQuestionAnchor(blockContent string, questions []model.AssignmentQuestion, selfIdx int) bool {
	for k := range questions {
		if k == selfIdx {
			continue
		}
		if _, _, ok := findStrongQuestionMarker(blockContent, questions[k].QuestionNo); ok {
			return true
		}
		if len(findWeakQuestionMarkers(blockContent, questions[k].QuestionNo)) > 0 {
			return true
		}
	}
	return false
}

type blockTextSpan struct {
	start int
	end   int
	valid bool
}

// computeBlockSpans 按顺序记录每个 ParsingBlock 在 fullText 中的精确字符区间 [start, end)，
// 避免多处出现相同短块（「解：」「1.」等）时子串首匹配导致错位。
func computeBlockSpans(fullText string, blocks []ParsingBlock) []blockTextSpan {
	spans := make([]blockTextSpan, len(blocks))
	cursor := 0
	for i, b := range blocks {
		bt := strings.TrimSpace(b.BlockContent)
		if bt == "" {
			continue
		}
		if cursor < len(fullText) {
			if rel := strings.Index(fullText[cursor:], bt); rel >= 0 {
				s := cursor + rel
				spans[i] = blockTextSpan{start: s, end: s + len(bt), valid: true}
				cursor = s + len(bt)
				continue
			}
		}
		// 兜底：若块顺序与 fullText 不一致，回退全局查找
		if abs := strings.Index(fullText, bt); abs >= 0 {
			spans[i] = blockTextSpan{start: abs, end: abs + len(bt), valid: true}
		}
	}
	return spans
}

// bboxForSpan 优先按字符区间包含/重叠定位题号锚点所在版面块；若无区间匹配则回退文本包含。
func bboxForSpan(blocks []ParsingBlock, spans []blockTextSpan, start, end int, marker string) ([]float64, int) {
	for i, sp := range spans {
		if sp.valid && sp.start <= start && sp.end >= end {
			return blocks[i].BlockBBox, i
		}
	}
	for i, sp := range spans {
		if sp.valid && sp.start < end && sp.end > start {
			return blocks[i].BlockBBox, i
		}
	}
	return bboxForMarker(blocks, marker)
}

// bboxForMarker 返回包含题号锚点的版面块坐标与块下标（-1 表示未找到）。
func bboxForMarker(blocks []ParsingBlock, marker string) ([]float64, int) {
	marker = strings.TrimSpace(marker)
	if marker == "" {
		return nil, -1
	}
	for i, b := range blocks {
		if strings.Contains(b.BlockContent, marker) {
			return b.BlockBBox, i
		}
	}
	return nil, -1
}

// assignUnclaimedBlocks 把尚未被其他题占用的版面块，按顺序分配给未定位到题号的题目。
// 每道题只取自己那一块，块不足的题给空文本（Matched=false），避免跨题复用同一段 OCR。
func assignUnclaimedBlocks(
	questions []model.AssignmentQuestion,
	blocks []ParsingBlock,
	claimed map[int]bool,
	out []questionTextSlice,
) {
	unclaimed := make([]int, 0, len(blocks))
	for i := range blocks {
		if !claimed[i] && strings.TrimSpace(blocks[i].BlockContent) != "" {
			unclaimed = append(unclaimed, i)
		}
	}
	used := make([]bool, len(unclaimed))
	for i := range questions {
		if out[i].Matched {
			continue
		}
		assigned := false
		for uIdx, bIdx := range unclaimed {
			if used[uIdx] {
				continue
			}
			b := blocks[bIdx]
			if blockHasOtherQuestionAnchor(b.BlockContent, questions, i) {
				continue
			}
			used[uIdx] = true
			out[i] = questionTextSlice{Text: strings.TrimSpace(b.BlockContent), BBox: b.BlockBBox}
			assigned = true
			break
		}
		if assigned {
			continue
		}
		out[i] = questionTextSlice{Text: ""}
	}
}
