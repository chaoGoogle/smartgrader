package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"smartgrader/backend/internal/model"
)

// submissionGradeSummaryItem 表示单题用于提交级汇总的最小字段集，供批量批改与逐题改判共用。
type submissionGradeSummaryItem struct {
	Score           float64
	NeedsAttention  bool
	AttentionReason string
	CapabilityTier  string
}

// submissionSummary 表示整份提交的总分、人工复核优先级与告警标签汇总结果。
type submissionSummary struct {
	TotalDraft    float64
	PriorityScore float64
	PriorityTags  []string
}

// collectPartialOCRFailedPages 从 verifier_diff_json 文本中解析 partial_ocr_failed_pages（1-based 页码）并去重收集。
func collectPartialOCRFailedPages(diffRaw string, seen map[int]struct{}) {
	if strings.TrimSpace(diffRaw) == "" {
		return
	}
	var diff map[string]any
	if err := json.Unmarshal([]byte(diffRaw), &diff); err != nil || diff == nil {
		return
	}
	rawList, ok := diff["partial_ocr_failed_pages"].([]any)
	if !ok {
		return
	}
	for _, item := range rawList {
		n := safeInt(item, 0)
		if n > 0 {
			seen[n] = struct{}{}
		}
	}
}

// formatPartialOCRFailedLabel 将 1-based OCR 失败页码切片格式化为“第1页、第3页”中文标签。
func formatPartialOCRFailedLabel(failedPageNums []int) string {
	if len(failedPageNums) == 0 {
		return ""
	}
	nums := make([]int, len(failedPageNums))
	copy(nums, failedPageNums)
	sort.Ints(nums)
	labels := make([]string, 0, len(nums))
	seen := make(map[int]struct{}, len(nums))
	for _, n := range nums {
		if n <= 0 {
			continue
		}
		if _, dup := seen[n]; dup {
			continue
		}
		seen[n] = struct{}{}
		labels = append(labels, fmt.Sprintf("第%d页", n))
	}
	return strings.Join(labels, "、")
}

// computeSubmissionSummary 统一计算整份提交的 ai_draft_total、priority_score 与 priority_tags（最多 4 条），
// 消除 grading_engine.go 与 regrade.go 两处汇总逻辑漂移。
func computeSubmissionSummary(items []submissionGradeSummaryItem, failedPageNums []int) submissionSummary {
	totalDraft := 0.0
	priorityScore := 0.0
	priorityTags := make([]string, 0, 4)
	seenTag := make(map[string]struct{}, 4)

	appendTag := func(tag string) {
		tag = strings.TrimSpace(tag)
		if tag == "" || len(priorityTags) >= 4 {
			return
		}
		if _, dup := seenTag[tag]; dup {
			return
		}
		seenTag[tag] = struct{}{}
		priorityTags = append(priorityTags, tag)
	}

	if label := formatPartialOCRFailedLabel(failedPageNums); label != "" {
		priorityScore += 80.0
		appendTag(fmt.Sprintf("部分页OCR失败(%s)", label))
	}

	for _, it := range items {
		totalDraft += it.Score
		if it.NeedsAttention {
			if it.CapabilityTier == model.TierL2BinaryVertical {
				priorityScore += 30.0
			} else {
				priorityScore += 20.0
			}
			appendTag(it.AttentionReason)
		}
	}

	return submissionSummary{
		TotalDraft:    round1Service(totalDraft),
		PriorityScore: priorityScore,
		PriorityTags:  priorityTags,
	}
}

// recomputeSubmissionSummaryTx 在事务内读取某份提交的全部单题记录并重算提交级汇总信息。
func recomputeSubmissionSummaryTx(tx *sql.Tx, submissionID int64, extraFailedPages map[int]struct{}) (submissionSummary, error) {
	failedSet := make(map[int]struct{}, len(extraFailedPages))
	for n := range extraFailedPages {
		if n > 0 {
			failedSet[n] = struct{}{}
		}
	}

	rows, err := tx.Query(
		`SELECT g.ai_draft_score, g.needs_attention, g.attention_reason, q.capability_tier, g.verifier_diff_json
		   FROM submission_question_grades g
		   JOIN assignment_questions q ON q.id = g.question_id
		  WHERE g.submission_id = ?
		  ORDER BY q.order_index ASC, q.id ASC`,
		submissionID,
	)
	if err != nil {
		return submissionSummary{}, fmt.Errorf("recompute submission summary: %w", err)
	}
	defer rows.Close()

	items := make([]submissionGradeSummaryItem, 0, 8)
	for rows.Next() {
		var sc float64
		var na int
		var reason, tier, diffRaw string
		if scanErr := rows.Scan(&sc, &na, &reason, &tier, &diffRaw); scanErr != nil {
			return submissionSummary{}, fmt.Errorf("scan grade summary: %w", scanErr)
		}
		collectPartialOCRFailedPages(diffRaw, failedSet)
		items = append(items, submissionGradeSummaryItem{
			Score:           sc,
			NeedsAttention:  na != 0,
			AttentionReason: reason,
			CapabilityTier:  tier,
		})
	}
	if err := rows.Err(); err != nil {
		return submissionSummary{}, fmt.Errorf("iterate grade summary: %w", err)
	}

	failedNums := make([]int, 0, len(failedSet))
	for n := range failedSet {
		failedNums = append(failedNums, n)
	}
	return computeSubmissionSummary(items, failedNums), nil
}

// updateSubmissionSummaryTx 在事务内统一写回提交总分、优先级与标签，并在重评已终审提交时重置终审状态与教师评语。
func updateSubmissionSummaryTx(tx *sql.Tx, submissionID int64, summary submissionSummary, resetConfirmed bool) error {
	tags := summary.PriorityTags
	if tags == nil {
		tags = []string{}
	}
	tagsJSON, _ := json.Marshal(tags)
	if resetConfirmed {
		if _, err := tx.Exec(
			`UPDATE submissions
			    SET ai_draft_total = ?, final_total = NULL, review_status = ?,
			        priority_score = ?, priority_tags_json = ?,
			        confirmed_at = NULL, teacher_comment = ''
			  WHERE id = ?`,
			summary.TotalDraft, model.StatusAIDraft, summary.PriorityScore, string(tagsJSON), submissionID,
		); err != nil {
			return fmt.Errorf("update submission summary: %w", err)
		}
		return nil
	}
	if _, err := tx.Exec(
		`UPDATE submissions
		    SET ai_draft_total = ?, final_total = NULL, review_status = ?,
		        priority_score = ?, priority_tags_json = ?, confirmed_at = NULL
		  WHERE id = ?`,
		summary.TotalDraft, model.StatusAIDraft, summary.PriorityScore, string(tagsJSON), submissionID,
	); err != nil {
		return fmt.Errorf("update submission summary: %w", err)
	}
	return nil
}

// resolveQuestionSliceOnPage 在指定页面上统一通过 splitPageQuestionsWithLLMFallback 切分目标题目文本；
// 当 fallbackWholePage 为 true 且未命中明确锚点（或切分为空）时，回退到整页文本，供手动绑定页与逐题改判共用。
func resolveQuestionSliceOnPage(
	ctx context.Context,
	questions []model.AssignmentQuestion,
	targetIdx int,
	blocks []ParsingBlock,
	fullText string,
	llmClient *LLMClient,
	fallbackWholePageOnUnmatched bool,
) ([]questionTextSlice, questionTextSlice, bool) {
	slices := splitPageQuestionsWithLLMFallback(ctx, questions, blocks, fullText, llmClient)
	if targetIdx < 0 || targetIdx >= len(slices) {
		return slices, questionTextSlice{}, false
	}
	sec := slices[targetIdx]
	fallbackWholePage := false
	needFallback := strings.TrimSpace(sec.Text) == ""
	if fallbackWholePageOnUnmatched {
		needFallback = !sec.Matched
	}
	if needFallback && strings.TrimSpace(fullText) != "" {
		var bbox []float64
		if len(blocks) > 0 {
			bbox = blocks[0].BlockBBox
		}
		sec = questionTextSlice{Text: strings.TrimSpace(fullText), BBox: bbox, Matched: false}
		fallbackWholePage = true
	}
	return slices, sec, fallbackWholePage
}

// isLastActiveQuestionOnPage 判断目标题是否为当前页切分出的最后一道非空题目（用于判定是否合并后续无锚点续写页）。
func isLastActiveQuestionOnPage(slices []questionTextSlice, targetIdx int, fallbackWholePage bool) bool {
	if fallbackWholePage {
		return true
	}
	if targetIdx < 0 || targetIdx >= len(slices) || strings.TrimSpace(slices[targetIdx].Text) == "" {
		return false
	}
	lastActive := -1
	for i := range slices {
		if strings.TrimSpace(slices[i].Text) != "" {
			lastActive = i
		}
	}
	return lastActive == targetIdx
}
