package service

import (
	"regexp"
	"sort"
	"strings"

	"smartgrader/backend/internal/model"
)

type markerHit struct {
	qIdx       int
	start, end int
}

// questionTextSlice 是单题的 OCR 文本切片。
// Matched 表示是否按题号在整页文本中定位到作答区域；
// 未定位到时会退回“按版面块顺序分配”，但绝不与其他题共用同一段文本。
type questionTextSlice struct {
	Text    string
	BBox    []float64
	Matched bool
}

var reQuestionNoDigits = regexp.MustCompile(`\d+`)

// splitQuestionTexts 按题号把整页 OCR 文本切成逐题区域。
// 规则：
//  1. 单题任务直接用整页文本；
//  2. 多题任务优先按「第 N 题 / N. / N、」锚点切段，锚点之间即为该题作答区域；
//  3. 找不到锚点时按版面块顺序分配（块数不足的题给空文本并标记未匹配）；
//  4. 任何情况下都不会把同一段文本同时分配给两道题，避免上一题内容污染下一题判分。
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
		if len(blocks) > 0 {
			bbox = blocks[0].BlockBBox
		}
		return []questionTextSlice{{Text: fullText, BBox: bbox, Matched: true}}
	}

	// Pass 1: 优先匹配显式强锚点「第 N 题」「QN」。
	strongHits := make([]markerHit, 0, len(questions))
	hasStrong := make([]bool, len(questions))
	for i := range questions {
		if s, e, ok := findStrongQuestionMarker(fullText, questions[i].QuestionNo); ok {
			strongHits = append(strongHits, markerHit{qIdx: i, start: s, end: e})
			hasStrong[i] = true
		}
	}
	sort.SliceStable(strongHits, func(a, b int) bool { return strongHits[a].start < strongHits[b].start })

	// Pass 2: 未命中强锚点的题目再尝试弱锚点「N.」「N、」，但禁止把强锚点题干内的
	// 子列表「1. ... 2. ...」或小数「3.17」「3.13」误判为题号。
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
		claimedBlocks := make(map[int]bool, len(blocks))
		for idx, h := range ordered {
			sectionEnd := len(fullText)
			if idx+1 < len(ordered) {
				sectionEnd = ordered[idx+1].start
			}
			if sectionEnd < h.end {
				sectionEnd = h.end
			}
			bbox, blockIdx := bboxForMarker(blocks, fullText[h.start:h.end])
			if blockIdx >= 0 {
				claimedBlocks[blockIdx] = true
			}
			secBody := strings.TrimSpace(fullText[h.end:sectionEnd])
			// 同一段切分覆盖的续块也标记为已占用，避免被 assignUnclaimedBlocks 误分给前面的题。
			for bi, b := range blocks {
				bt := strings.TrimSpace(b.BlockContent)
				if bt == "" {
					continue
				}
				if strings.Contains(fullText[h.start:sectionEnd], bt) {
					claimedBlocks[bi] = true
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

	// 零锚点：按版面块顺序分配，不做整页复用，且跳过携带其他题显式锚点的块。
	assignUnclaimedBlocks(questions, blocks, map[int]bool{}, out)
	return out
}

var reSubListStart = regexp.MustCompile(`(?m)^\s*0*1\s*[.、．)）]`)

// findStrongQuestionMarker 匹配显式题号锚点「第 N 题」「QN」（优先于数字列表 N.）。
func findStrongQuestionMarker(text, questionNo string) (int, int, bool) {
	trimmed := strings.TrimSpace(questionNo)
	if trimmed == "" {
		return 0, 0, false
	}
	num := reQuestionNoDigits.FindString(trimmed)
	if num == "" {
		re := regexp.MustCompile(`(?m)` + regexp.QuoteMeta(trimmed))
		if loc := re.FindStringIndex(text); loc != nil {
			return loc[0], loc[1], true
		}
		return 0, 0, false
	}

	// 1. 「第 N 题」
	reZh := regexp.MustCompile(`(?m)第\s*0*` + num + `\s*题(?:\s*[：:])?`)
	if loc := reZh.FindStringIndex(text); loc != nil {
		return loc[0], loc[1], true
	}

	// 2. 「QN」（例如 Q1: / Q1. / Q1 简答，排除 Q10、Q1.5）
	reQ := regexp.MustCompile(`(?im)^\s*Q\s*0*` + num + `\b`)
	for _, loc := range reQ.FindAllStringIndex(text, -1) {
		end := loc[1]
		if end < len(text) && text[end] >= '0' && text[end] <= '9' {
			continue
		}
		// 消费紧随其后的标点分隔符（但不消费小数点后的数字）。
		rest := text[end:]
		if m := regexp.MustCompile(`^\s*([：:、)）]|[.．])`).FindStringSubmatchIndex(rest); m != nil {
			sep := rest[m[2]:m[3]]
			afterSep := end + m[1]
			if (sep == "." || sep == "．") && afterSep < len(text) && text[afterSep] >= '0' && text[afterSep] <= '9' {
				continue
			}
			end = afterSep
		}
		return loc[0], end, true
	}
	return 0, 0, false
}

// findWeakQuestionMarkers 匹配行首「N.」「N、」列表式题号，自动排除「3.17」「3.13」等小数/章节号。
func findWeakQuestionMarkers(text, questionNo string) [][2]int {
	trimmed := strings.TrimSpace(questionNo)
	if trimmed == "" {
		return nil
	}
	num := reQuestionNoDigits.FindString(trimmed)
	if num == "" {
		return nil
	}
	re := regexp.MustCompile(`(?m)^\s*0*` + num + `\s*([.、．)）])`)
	matches := re.FindAllStringSubmatchIndex(text, -1)
	if len(matches) == 0 {
		return nil
	}
	out := make([][2]int, 0, len(matches))
	for _, m := range matches {
		sep := text[m[2]:m[3]]
		end := m[1]
		if (sep == "." || sep == "．") && end < len(text) && text[end] >= '0' && text[end] <= '9' {
			continue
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
	// 找到包含 pos 的最近前置强锚点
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
	// 页面已使用 >=2 个显式「第 N 题 / QN」强锚点时，不以行首 "2." 强行切分强锚点内部。
	if len(strongHits) >= 2 {
		return true
	}
	// 仅 1 个强锚点时，若该强锚点正文在 pos 之前已出现 "1. ..." 子列表起始项，则视为子列表。
	segBetween := fullText[strongHits[ownerIdx].end:pos]
	return reSubListStart.MatchString(segBetween)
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
		// 没有可分配文本：留空并标记未匹配，由判分环节转人工，而不是把整页文本塞进来。
		out[i] = questionTextSlice{Text: ""}
	}
}
