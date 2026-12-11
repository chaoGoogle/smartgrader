package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"smartgrader/backend/internal/config"
	"smartgrader/backend/internal/model"
)

// loadAllSubmissionsWithPages 载入任务全部提交（含已确认与页图 ID），供一键 AI 复测使用。
func loadAllSubmissionsWithPages(conn *sql.DB, assignmentID int64) ([]model.Submission, error) {
	rows, err := conn.Query(
		`SELECT id, assignment_id, student_no, student_name, page_image_ids_json,
		        review_status, priority_score, priority_tags_json, ai_draft_total,
		        final_total, teacher_comment
		   FROM submissions
		  WHERE assignment_id = ?
		  ORDER BY id ASC`,
		assignmentID,
	)
	if err != nil {
		return nil, fmt.Errorf("query all submissions: %w", err)
	}
	defer rows.Close()

	var out []model.Submission
	for rows.Next() {
		var s model.Submission
		var pagesRaw, tagsRaw string
		var finalTotal sql.NullFloat64
		if err := rows.Scan(
			&s.ID, &s.AssignmentID, &s.StudentNo, &s.StudentName, &pagesRaw,
			&s.ReviewStatus, &s.PriorityScore, &tagsRaw, &s.AIDraftTotal,
			&finalTotal, &s.TeacherComment,
		); err != nil {
			return nil, fmt.Errorf("scan all submission: %w", err)
		}
		_ = json.Unmarshal([]byte(pagesRaw), &s.PageImageIDs)
		_ = json.Unmarshal([]byte(tagsRaw), &s.PriorityTags)
		if finalTotal.Valid {
			v := finalTotal.Float64
			s.FinalTotal = &v
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// RegradeSubmission 一键 AI 复测（单份）：按最新题目要求（标准答案/自定义提示词/清单/相关性门禁）
// 对该提交的首页图重新 OCR 并重判全部题目，覆写草案分与置顶标记，
// 供教师在复核台只复测当前学生（不必全班重跑）。
func RegradeSubmission(
	ctx context.Context,
	conn *sql.DB,
	cfg *config.Config,
	storageDir string,
	subID int64,
	rt *model.RuntimeSettings,
) error {
	var assignmentID int64
	if err := conn.QueryRow(
		`SELECT assignment_id FROM submissions WHERE id = ?`, subID,
	).Scan(&assignmentID); err != nil {
		return fmt.Errorf("load submission: %w", err)
	}
	questions, err := loadAssignmentQuestions(conn, assignmentID)
	if err != nil {
		return err
	}
	subs, err := loadAllSubmissionsWithPages(conn, assignmentID)
	if err != nil {
		return err
	}
	var target *model.Submission
	for i := range subs {
		if subs[i].ID == subID {
			target = &subs[i]
			break
		}
	}
	if target == nil {
		return fmt.Errorf("submission %d not found", subID)
	}

	assets := make([]*model.ImageAsset, 0, len(target.PageImageIDs))
	for _, pid := range target.PageImageIDs {
		if a, err := findImageAssetByID(conn, pid); err == nil {
			assets = append(assets, a)
		} else {
			assets = append(assets, nil)
		}
	}
	ocrClient := BuildOCRClientFromSettings(cfg, rt)
	llmClient := BuildLLMClientFromSettings(cfg, rt)
	pages, err := ocrSubmissionPages(ctx, ocrClient, assets, target.StudentNo)
	if err != nil {
		return err
	}
	return persistSubmissionGradesMultiPage(ctx, conn, *target, questions, pages, llmClient, storageDir)
}

// RegradeAllAssignments 一键 AI 复测：按最新题目要求（标准答案/自定义提示词/清单/相关性门禁）
// 重判整任务全部提交（含已确认），覆写草案分与置顶标记。
func RegradeAllAssignments(
	ctx context.Context,
	conn *sql.DB,
	cfg *config.Config,
	storageDir string,
	assignmentID int64,
	rt *model.RuntimeSettings,
) (int, error) {
	questions, err := loadAssignmentQuestions(conn, assignmentID)
	if err != nil {
		return 0, err
	}
	subs, err := loadAllSubmissionsWithPages(conn, assignmentID)
	if err != nil {
		return 0, err
	}

	ocrClient := BuildOCRClientFromSettings(cfg, rt)
	llmClient := BuildLLMClientFromSettings(cfg, rt)

	regraded := 0
	for _, sub := range subs {
		assets := make([]*model.ImageAsset, 0, len(sub.PageImageIDs))
		for _, pid := range sub.PageImageIDs {
			if a, err := findImageAssetByID(conn, pid); err == nil {
				assets = append(assets, a)
			} else {
				assets = append(assets, nil)
			}
		}
		pages, err := ocrSubmissionPages(ctx, ocrClient, assets, sub.StudentNo)
		if err != nil {
			return regraded, err
		}
		if err := persistSubmissionGradesMultiPage(ctx, conn, sub, questions, pages, llmClient, storageDir); err != nil {
			return regraded, err
		}
		regraded++
	}
	return regraded, nil
}
