package service

import (
	"regexp"
	"sort"
	"strings"

	"smartgrader/backend/internal/model"
)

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

	type markerHit struct {
		qIdx       int
		start, end int
	}
	hits := make([]markerHit, 0, len(questions))

	for i := range questions {
		marker := questionMarkerRegexp(questions[i].QuestionNo)
		if marker == nil {
			continue
		}
		loc := marker.FindStringIndex(fullText)
		if loc == nil {
			continue
		}
		hits = append(hits, markerHit{qIdx: i, start: loc[0], end: loc[1]})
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

	if len(ordered) >= 2 {
		claimedBlocks := make(map[int]bool, len(ordered))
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
			out[h.qIdx] = questionTextSlice{
				Text:    strings.TrimSpace(fullText[h.end:sectionEnd]),
				BBox:    bbox,
				Matched: true,
			}
		}
		assignUnclaimedBlocks(questions, blocks, claimedBlocks, out)
		return out
	}

	// 锚点不足：全部按版面块顺序分配，不做整页复用。
	assignUnclaimedBlocks(questions, blocks, map[int]bool{}, out)
	return out
}

// questionMarkerRegexp 根据题号生成锚点正则，例如「第 1 题」「1.」「1、」。
func questionMarkerRegexp(questionNo string) *regexp.Regexp {
	trimmed := strings.TrimSpace(questionNo)
	if trimmed == "" {
		return nil
	}
	if num := reQuestionNoDigits.FindString(trimmed); num != "" {
		pattern := `(?m)第\s*0*` + num + `\s*题|^\s*0*` + num + `\s*[.、．)）]`
		return regexp.MustCompile(pattern)
	}
	return regexp.MustCompile(`(?m)` + regexp.QuoteMeta(trimmed))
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
	next := 0
	for i := range questions {
		if out[i].Matched {
			continue
		}
		if next < len(unclaimed) {
			b := blocks[unclaimed[next]]
			next++
			out[i] = questionTextSlice{Text: strings.TrimSpace(b.BlockContent), BBox: b.BlockBBox}
			continue
		}
		// 没有可分配文本：留空并标记未匹配，由判分环节转人工，而不是把整页文本塞进来。
		out[i] = questionTextSlice{Text: ""}
	}
}
