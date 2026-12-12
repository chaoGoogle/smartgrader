package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"smartgrader/backend/internal/config"
	"smartgrader/backend/internal/model"
)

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
		return fmt.Errorf("page index %d out of range (%d pages)", pageIndex, len(pageIDs))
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
	slices := splitQuestionTexts(questions, blocks, fullText)
	sec := slices[targetIdx]
	if !sec.Matched && strings.TrimSpace(fullText) != "" {
		// 教师已手动指定该页为本题作答页：即使页内含其他题号锚点或无锚点，
		// 也回退为整页文本交由 LLM/验算器在该页中定位本题作答，避免误判 0 分。
		var bbox []float64
		if len(blocks) > 0 {
			bbox = blocks[0].BlockBBox
		}
		sec = questionTextSlice{Text: strings.TrimSpace(fullText), BBox: bbox, Matched: false}
	}

	var out gradeOutcome
	if strings.TrimSpace(sec.Text) == "" {
		if target.CapabilityTier == model.TierL3CircuitDrawing {
			out = gradeL3CircuitDrawing(ctx, conn, llmClient, target, "", asset, sec.BBox, pageW, pageH, storageDir, sub.ID)
			out.NeedsAttention = true
			out.AttentionReason = "未定位到本题作答区域，画图清单待人工勾选"
			out.Diff["ocr_region_matched"] = sec.Matched
		} else {
			out = gradeOutcome{
				Score:           0.0,
				NeedsAttention:  true,
				AttentionReason: "未定位到本题作答区域，待人工核对",
				Feedback: fmt.Sprintf(
					"第 %d 页中未定位到「%s」的作答区域（转写为空），暂评 0 分，请人工确认。",
					pageIndex+1, target.QuestionNo,
				),
				Diff: map[string]any{"ocr_region_matched": false},
			}
		}
	} else {
		switch target.CapabilityTier {
		case model.TierL1Text:
			out = gradeL1Text(ctx, target, sec.Text, llmClient)
		case model.TierL1DiagramCalc:
			if shouldUseCacheVerifier(target) {
				out = gradeL1DiagramCalc(ctx, target, sec.Text, llmClient)
			} else {
				out = gradeL1Text(ctx, target, sec.Text, llmClient)
			}
		case model.TierL2BinaryVertical:
			out = gradeL2BinaryVertical(ctx, target, sec.Text, llmClient)
		default:
			out = gradeL3CircuitDrawing(ctx, conn, llmClient, target, sec.Text, asset, sec.BBox, pageW, pageH, storageDir, sub.ID)
		}
		if out.Diff == nil {
			out.Diff = map[string]any{}
		}
		if shouldApplyTitleRelevanceGate(target, out) && !titleRelevant(target, sec.Text) {
			out = gradeOutcome{
				Score:           0.0,
				NeedsAttention:  true,
				AttentionReason: "疑似答非所问（作答/图片与本题不匹配）",
				Feedback: fmt.Sprintf(
					"OCR 转写与「%s」题目关键词无交集，暂评 0 分；请教师人工核对作答页。",
					target.QuestionNo,
				),
				Diff: map[string]any{"relevance_passed": false, "matched_dimensions": []string{}},
			}
		}
		out.Diff["ocr_region_matched"] = sec.Matched
	}

	if out.Diff == nil {
		out.Diff = map[string]any{}
	}
	out.Diff["regraded_page"] = pageIndex
	annotateScorePoints(target, &out, sec.Text)
	reconcileOutcomeScorePoints(target, &out)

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
		`SELECT g.ai_draft_score, g.needs_attention, g.attention_reason, q.capability_tier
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
		var reason, tier string
		if scanErr := rows.Scan(&sc, &na, &reason, &tier); scanErr != nil {
			rows.Close()
			return fmt.Errorf("scan grade summary: %w", scanErr)
		}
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

	totalDraft = round1Service(totalDraft)
	tagsJSON, _ := json.Marshal(priorityTags)
	if _, err := tx.Exec(
		`UPDATE submissions
		    SET ai_draft_total = ?, final_total = NULL, review_status = ?,
		        priority_score = ?, priority_tags_json = ?, confirmed_at = NULL
		  WHERE id = ?`,
		totalDraft, model.StatusAIDraft, priorityScore, string(tagsJSON), sub.ID,
	); err != nil {
		return fmt.Errorf("update submission total: %w", err)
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
