package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"smartgrader/backend/internal/config"
	"smartgrader/backend/internal/model"
)

// ErrPageIndexOutOfRange 表示逐题改判指定的答卷页码越界。
var ErrPageIndexOutOfRange = errors.New("page index out of range")

// RegradeGradePage 逐题「作答页」绑定改判：默认复用 OCR 缓存，重判单题分数并事务更新总分与复核优先级。
func RegradeGradePage(
	ctx context.Context,
	conn *sql.DB,
	cfg *config.Config,
	storageDir string,
	sub model.Submission,
	gradeID int64,
	pageIndex int,
	rt *model.RuntimeSettings,
) error {
	return RegradeGradePageWithOptions(ctx, conn, cfg, storageDir, sub, gradeID, pageIndex, rt, false)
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

// RegradeGradePageWithOptions 逐题「作答页」绑定改判（支持 forceOCR 跳过缓存强制重跑 OCR）。
func RegradeGradePageWithOptions(
	ctx context.Context,
	conn *sql.DB,
	cfg *config.Config,
	storageDir string,
	sub model.Submission,
	gradeID int64,
	pageIndex int,
	rt *model.RuntimeSettings,
	forceOCR bool,
) error {
	var questionID int64
	var oldCropPath sql.NullString
	if err := conn.QueryRow(
		`SELECT question_id, cropped_diagram_path FROM submission_question_grades WHERE id = ? AND submission_id = ?`, gradeID, sub.ID,
	).Scan(&questionID, &oldCropPath); err != nil {
		return fmt.Errorf("load grade: %w", err)
	}

	questions, err := loadAssignmentQuestions(conn, sub.AssignmentID)
	if err != nil {
		return err
	}
	var target *model.AssignmentQuestion
	targetIdx := -1
	for i := range questions {
		if questions[i].ID == questionID {
			target = &questions[i]
			targetIdx = i
			break
		}
	}
	if target == nil {
		return fmt.Errorf("question %d not found", questionID)
	}

	var pagesRaw string
	if err := conn.QueryRow(
		`SELECT page_image_ids_json FROM submissions WHERE id = ?`, sub.ID,
	).Scan(&pagesRaw); err != nil {
		return fmt.Errorf("load submission pages: %w", err)
	}
	var pageIDs []int64
	if strings.TrimSpace(pagesRaw) != "" {
		if err := json.Unmarshal([]byte(pagesRaw), &pageIDs); err != nil {
			return fmt.Errorf("decode submission pages: %w", err)
		}
	}
	if pageIndex < 0 || pageIndex >= len(pageIDs) {
		return fmt.Errorf("%w: %d (%d pages)", ErrPageIndexOutOfRange, pageIndex, len(pageIDs))
	}
	asset, err := findImageAssetByID(conn, pageIDs[pageIndex])
	if err != nil {
		return err
	}
	if asset == nil {
		return fmt.Errorf("page image asset %d not found", pageIDs[pageIndex])
	}

	if strings.TrimSpace(storageDir) == "" {
		if cfg != nil && strings.TrimSpace(cfg.StorageDir) != "" {
			storageDir = cfg.StorageDir
		} else {
			storageDir = "./data/storage"
		}
	}

	ocrClient := BuildOCRClientFromSettings(cfg, rt)
	llmClient := BuildLLMClientFromSettings(cfg, rt)
	ocrResp, err := parseSubmissionPageImage(ctx, conn, storageDir, ocrClient, asset, sub.StudentNo, !forceOCR)
	if err != nil {
		return err
	}

	blocks, pageW, pageH, fullText, logID := extractPageTextAndBlocks(ocrResp)
	// 复用共享的无锚点多题页切段与 LLM 兜底拆分逻辑
	slices := splitPageQuestionsWithLLMFallback(ctx, questions, blocks, fullText, llmClient)
	sec := slices[targetIdx]
	fallbackWholePage := false
	if !sec.Matched && strings.TrimSpace(fullText) != "" {
		// 教师已手动指定该页为本题作答页：即使页内含其他题号锚点或无锚点，
		// 也回退为整页文本交由 LLM/验算器在该页中定位本题作答，避免误判 0 分。
		var bbox []float64
		if len(blocks) > 0 {
			bbox = blocks[0].BlockBBox
		}
		sec = questionTextSlice{Text: strings.TrimSpace(fullText), BBox: bbox, Matched: false}
		fallbackWholePage = true
	}

	// 跨页无锚点续写合并：当本题是当前页末题（或整页归属本题）时，自动合并紧随其后且不含新题号锚点的续写页。
	isLastActiveOnPage := fallbackWholePage
	if !isLastActiveOnPage && strings.TrimSpace(sec.Text) != "" {
		lastActive := -1
		for i := range slices {
			if strings.TrimSpace(slices[i].Text) != "" {
				lastActive = i
			}
		}
		isLastActiveOnPage = (lastActive == targetIdx)
	}
	if isLastActiveOnPage && strings.TrimSpace(sec.Text) != "" && pageIndex+1 < len(pageIDs) {
		for nextP := pageIndex + 1; nextP < len(pageIDs); nextP++ {
			nextAsset, nErr := findImageAssetByID(conn, pageIDs[nextP])
			if nErr != nil || nextAsset == nil {
				break
			}
			nextResp, nErr := parseSubmissionPageImage(ctx, conn, storageDir, ocrClient, nextAsset, sub.StudentNo, !forceOCR)
			if nErr != nil || nextResp == nil {
				break
			}
			nextBlocks, _, _, nextFullText, _ := extractPageTextAndBlocks(nextResp)
			contText := strings.TrimSpace(nextFullText)
			if contText == "" {
				break
			}
			nextSlices := splitQuestionTexts(questions, nextBlocks, nextFullText)
			if hasAnyMatchedAnchor(nextSlices) {
				// 下一页出现新题号锚点，续写结束
				break
			}
			sec.Text = strings.TrimSpace(sec.Text) + "\n" + contText
		}
	}

	out := gradeSingleQuestion(AnalysisContext{
		Ctx:           ctx,
		Conn:          conn,
		LLMClient:     llmClient,
		Question:      target,
		Text:          sec.Text,
		RegionMatched: sec.Matched,
		Asset:         asset,
		BBox:          sec.BBox,
		PageW:         pageW,
		PageH:         pageH,
		StorageDir:    storageDir,
		SubmissionID:  sub.ID,
		PageIndex:     pageIndex,
		IsRegrade:     true,
	})
	if out.Diff == nil {
		out.Diff = map[string]any{}
	}
	out.Diff["regraded_page"] = pageIndex

	extracted, _ := json.Marshal(map[string]any{
		"ocr_text":   sec.Text,
		"bbox":       sec.BBox,
		"ocr_log_id": logID,
	})
	diffBytes, _ := json.Marshal(out.Diff)
	checklist := out.ChecklistState
	if checklist == nil {
		checklist = []model.ChecklistItem{}
	}
	checklistBytes, _ := json.Marshal(checklist)

	needsAttn := 0
	if out.NeedsAttention {
		needsAttn = 1
	}
	var croppedVal any
	if out.CroppedDiagramPath != nil {
		croppedVal = *out.CroppedDiagramPath
	}

	newCrop := ""
	if out.CroppedDiagramPath != nil {
		newCrop = strings.TrimSpace(*out.CroppedDiagramPath)
	}
	oldCrop := ""
	if oldCropPath.Valid {
		oldCrop = strings.TrimSpace(oldCropPath.String)
	}
	committed := false
	defer func() {
		if !committed && newCrop != "" && newCrop != oldCrop {
			CleanupOrphanImages(conn, storageDir, nil, []string{newCrop})
		}
	}()

	// 单事务原子更新：分题记录 + 提交总分 + priority_score / priority_tags_json 重算
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin regrade tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	// 查询提交当前真实复核状态，确保已终审提交重置为 ai_draft 时同步清理 teacher_comment
	var currentReviewStatus string
	_ = tx.QueryRow(`SELECT review_status FROM submissions WHERE id = ?`, sub.ID).Scan(&currentReviewStatus)

	// 在覆盖当前题 diff 前，先收集同提交已有记录中的 partial_ocr_failed_pages
	failedPagesSet := make(map[int]struct{})
	if prevRows, pErr := tx.Query(
		`SELECT verifier_diff_json FROM submission_question_grades WHERE submission_id = ?`, sub.ID,
	); pErr == nil {
		for prevRows.Next() {
			var diffRaw string
			if prevRows.Scan(&diffRaw) == nil {
				collectPartialOCRFailedPages(diffRaw, failedPagesSet)
			}
		}
		_ = prevRows.Close()
	}

	if _, err := tx.Exec(
		`UPDATE submission_question_grades
		    SET extracted_content_json = ?, verifier_diff_json = ?, checklist_state_json = ?,
		        cropped_diagram_path = ?, ai_draft_score = ?, final_score = NULL,
		        needs_attention = ?, attention_reason = ?, feedback = ?,
		        teacher_adjusted = 0, question_page_index = ?
		  WHERE id = ?`,
		string(extracted), string(diffBytes), string(checklistBytes),
		croppedVal, out.Score, needsAttn, out.AttentionReason, out.Feedback, pageIndex, gradeID,
	); err != nil {
		return fmt.Errorf("update grade: %w", err)
	}

	// 重算整份提交的 ai_draft_total、priority_score 与 priority_tags_json
	rows, err := tx.Query(
		`SELECT g.ai_draft_score, g.needs_attention, g.attention_reason, q.capability_tier, g.verifier_diff_json
		   FROM submission_question_grades g
		   JOIN assignment_questions q ON q.id = g.question_id
		  WHERE g.submission_id = ?
		  ORDER BY q.order_index ASC, q.id ASC`,
		sub.ID,
	)
	if err != nil {
		return fmt.Errorf("recompute submission summary: %w", err)
	}
	totalDraft := 0.0
	priorityScore := 0.0
	priorityTags := make([]string, 0, 4)
	for rows.Next() {
		var sc float64
		var na int
		var reason, tier, diffRaw string
		if scanErr := rows.Scan(&sc, &na, &reason, &tier, &diffRaw); scanErr != nil {
			rows.Close()
			return fmt.Errorf("scan grade summary: %w", scanErr)
		}
		collectPartialOCRFailedPages(diffRaw, failedPagesSet)
		totalDraft += sc
		if na != 0 {
			if tier == model.TierL2BinaryVertical {
				priorityScore += 30.0
			} else {
				priorityScore += 20.0
			}
			if reason != "" && len(priorityTags) < 4 {
				priorityTags = append(priorityTags, reason)
			}
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("iterate grade summary: %w", err)
	}
	rows.Close()

	// 若同提交存在 partial_ocr_failed_pages，保留 +80.0 告警权重与置顶告警标签
	if len(failedPagesSet) > 0 {
		failedNums := make([]int, 0, len(failedPagesSet))
		for n := range failedPagesSet {
			failedNums = append(failedNums, n)
		}
		sort.Ints(failedNums)
		labels := make([]string, 0, len(failedNums))
		for _, n := range failedNums {
			labels = append(labels, fmt.Sprintf("第%d页", n))
		}
		partialTag := fmt.Sprintf("部分页OCR失败(%s)", strings.Join(labels, "、"))
		priorityScore += 80.0
		mergedTags := make([]string, 0, 4)
		mergedTags = append(mergedTags, partialTag)
		for _, tg := range priorityTags {
			if tg == partialTag || len(mergedTags) >= 4 {
				continue
			}
			mergedTags = append(mergedTags, tg)
		}
		priorityTags = mergedTags
	}

	totalDraft = round1Service(totalDraft)
	tagsJSON, _ := json.Marshal(priorityTags)
	wasConfirmed := currentReviewStatus == model.StatusTeacherConfirmed || sub.ReviewStatus == model.StatusTeacherConfirmed
	if wasConfirmed {
		if _, err := tx.Exec(
			`UPDATE submissions
			    SET ai_draft_total = ?, final_total = NULL, review_status = ?,
			        priority_score = ?, priority_tags_json = ?,
			        confirmed_at = NULL, teacher_comment = ''
			  WHERE id = ?`,
			totalDraft, model.StatusAIDraft, priorityScore, string(tagsJSON), sub.ID,
		); err != nil {
			return fmt.Errorf("update submission total: %w", err)
		}
	} else {
		if _, err := tx.Exec(
			`UPDATE submissions
			    SET ai_draft_total = ?, final_total = NULL, review_status = ?,
			        priority_score = ?, priority_tags_json = ?, confirmed_at = NULL
			  WHERE id = ?`,
			totalDraft, model.StatusAIDraft, priorityScore, string(tagsJSON), sub.ID,
		); err != nil {
			return fmt.Errorf("update submission total: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit regrade tx: %w", err)
	}
	committed = true
	// 事务提交后回收被覆盖的旧裁切图文件（仅当无其他记录引用时删除）
	if oldCrop != "" && oldCrop != newCrop {
		CleanupOrphanImages(conn, storageDir, nil, []string{oldCrop})
	}
	return nil
}
