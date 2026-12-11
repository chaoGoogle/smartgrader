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

// RegradeGradePage 逐题「作答页」绑定改判：用指定页图重新 OCR 并重判单题分数。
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
	var questionID int64
	if err := conn.QueryRow(
		`SELECT question_id FROM submission_question_grades WHERE id = ? AND submission_id = ?`, gradeID, sub.ID,
	).Scan(&questionID); err != nil {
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
	_ = json.Unmarshal([]byte(pagesRaw), &pageIDs)
	if pageIndex < 0 || pageIndex >= len(pageIDs) {
		return fmt.Errorf("page index %d out of range (%d pages)", pageIndex, len(pageIDs))
	}
	asset, err := findImageAssetByID(conn, pageIDs[pageIndex])
	if err != nil {
		return err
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
	ocrResp, err := parseSubmissionPageImage(ctx, ocrClient, asset, sub.StudentNo)
	if err != nil {
		return err
	}

	blocks, pageW, pageH, fullText, logID := extractPageTextAndBlocks(ocrResp)
	slices := splitQuestionTexts(questions, blocks, fullText)
	sec := slices[targetIdx]
	anyMatched := false
	for _, sl := range slices {
		if sl.Matched {
			anyMatched = true
			break
		}
	}
	if !sec.Matched {
		if !anyMatched && strings.TrimSpace(fullText) != "" {
			// 该页未检出任何其他题号锚点：视为教师手动指定的续页整页作答。
			var bbox []float64
			if len(blocks) > 0 {
				bbox = blocks[0].BlockBBox
			}
			sec = questionTextSlice{Text: strings.TrimSpace(fullText), BBox: bbox, Matched: false}
		} else if anyMatched {
			// 该页存在其他题号锚点但未命中本题：不得串用其他题内容。
			sec = questionTextSlice{Text: "", BBox: nil, Matched: false}
		}
	}

	var out gradeOutcome
	if strings.TrimSpace(sec.Text) == "" {
		if target.CapabilityTier == model.TierL3CircuitDrawing {
			out = gradeL3CircuitDrawing(target, "", asset, sec.BBox, pageW, pageH, storageDir, sub.ID)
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
				out = gradeL1DiagramCalc(target, sec.Text)
			} else {
				out = gradeL1Text(ctx, target, sec.Text, llmClient)
			}
		case model.TierL2BinaryVertical:
			out = gradeL2BinaryVertical(ctx, target, sec.Text, llmClient)
		default:
			out = gradeL3CircuitDrawing(target, sec.Text, asset, sec.BBox, pageW, pageH, storageDir, sub.ID)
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

	if _, err := conn.Exec(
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

	var totalDraft float64
	if err := conn.QueryRow(
		`SELECT COALESCE(SUM(ai_draft_score), 0) FROM submission_question_grades WHERE submission_id = ?`,
		sub.ID,
	).Scan(&totalDraft); err != nil {
		return fmt.Errorf("recompute total: %w", err)
	}
	totalDraft = round1Service(totalDraft)
	if _, err := conn.Exec(
		`UPDATE submissions
		    SET ai_draft_total = ?, final_total = NULL, review_status = ?, confirmed_at = NULL
		  WHERE id = ?`,
		totalDraft, model.StatusAIDraft, sub.ID,
	); err != nil {
		return fmt.Errorf("update submission total: %w", err)
	}
	return nil
}
