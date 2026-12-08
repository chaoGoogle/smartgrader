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
	sub model.Submission,
	gradeID int64,
	pageIndex int,
) error {
	var questionID int64
	if err := conn.QueryRow(
		`SELECT question_id FROM submission_question_grades WHERE id = ?`, gradeID,
	).Scan(&questionID); err != nil {
		return fmt.Errorf("load grade: %w", err)
	}

	questions, err := loadAssignmentQuestions(conn, sub.AssignmentID)
	if err != nil {
		return err
	}
	var target *model.AssignmentQuestion
	for i := range questions {
		if questions[i].ID == questionID {
			target = &questions[i]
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

	ocrClient := BuildOCRClientFromSettings(cfg, nil)
	llmClient := BuildLLMClientFromSettings(cfg, nil)
	ocrResp, err := parseSubmissionPageImage(ctx, ocrClient, asset, sub.StudentNo)
	if err != nil {
		return err
	}

	var blocks []ParsingBlock
	fullText := ""
	if ocrResp != nil && len(ocrResp.Pages) > 0 {
		p0 := ocrResp.Pages[0]
		blocks = p0.ParsingResList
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
	sec := splitQuestionTexts([]model.AssignmentQuestion{*target}, blocks, fullText)[0]

	var out gradeOutcome
	switch target.CapabilityTier {
	case model.TierL1Text:
		out = gradeL1Text(ctx, target, sec.Text, llmClient)
	case model.TierL1DiagramCalc:
		out = gradeL1DiagramCalc(target, sec.Text)
	case model.TierL2BinaryVertical:
		out = gradeL2BinaryVertical(ctx, target, sec.Text, llmClient)
	default:
		out = gradeL3CircuitDrawing(target, sec.Text, asset, sec.BBox, 0, 0, "", sub.ID)
	}
	// L3 画图题答案在图上，不以转写关键词零交集单独判 0 分。
	if target.CapabilityTier != model.TierL3CircuitDrawing && !titleRelevant(target, sec.Text) {
		out = gradeOutcome{
			Score:           0.0,
			NeedsAttention:  true,
			AttentionReason: "疑似答非所问（作答/图片与本题不匹配）",
			Feedback: fmt.Sprintf(
				"OCR 转写与「%s」题目关键词无交集，暂评 0 分；请教师人工核对作答页。",
				target.QuestionNo,
			),
			Diff: map[string]any{"relevance_passed": false},
		}
	}
	if out.Diff == nil {
		out.Diff = map[string]any{}
	}
	out.Diff["regraded_page"] = pageIndex
	// 得分点明细与一键复测/批量初评同构：带 OCR 证据摘录，供复核台颜色加重。
	annotateScorePoints(target, &out, sec.Text)

	extracted, _ := json.Marshal(map[string]any{
		"ocr_text":   sec.Text,
		"bbox":       sec.BBox,
		"ocr_log_id": ocrResp.LogID,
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
	if _, err := conn.Exec(
		`UPDATE submission_question_grades
		    SET extracted_content_json = ?, verifier_diff_json = ?, checklist_state_json = ?,
		        ai_draft_score = ?, needs_attention = ?, attention_reason = ?, feedback = ?,
		        question_page_index = ?
		  WHERE id = ?`,
		string(extracted), string(diffBytes), string(checklistBytes),
		out.Score, needsAttn, out.AttentionReason, out.Feedback, pageIndex, gradeID,
	); err != nil {
		return fmt.Errorf("update grade: %w", err)
	}

	if _, err := conn.Exec(
		`UPDATE submissions
		    SET ai_draft_total = COALESCE((SELECT SUM(ai_draft_score) FROM submission_question_grades WHERE submission_id = ?), 0)
		  WHERE id = ?`, sub.ID, sub.ID,
	); err != nil {
		return fmt.Errorf("recompute total: %w", err)
	}
	return nil
}
