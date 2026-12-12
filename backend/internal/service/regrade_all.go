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

// RegradeOptions 控制一键 AI 复测的行为：
//   - IncludeConfirmed: 默认 false（保护已人工终审成绩不被无意抹除），显式为 true 时才覆写已终审提交；
//   - ForceOCR: 默认 false（优先复用 ocr_cache 缓存，提速 10-30x），为 true 时强制重跑 VLM OCR。
type RegradeOptions struct {
	IncludeConfirmed bool
	ForceOCR         bool
}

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

// RegradeSubmission 一键 AI 复测（单份）：默认复用 OCR 缓存，按最新题目要求重判该提交全部题目。
func RegradeSubmission(
	ctx context.Context,
	conn *sql.DB,
	cfg *config.Config,
	storageDir string,
	subID int64,
	rt *model.RuntimeSettings,
) error {
	return RegradeSubmissionWithOptions(ctx, conn, cfg, storageDir, subID, rt, false)
}

// RegradeSubmissionWithOptions 单份一键 AI 复测（自动获取单份复测并发锁，支持 forceOCR 强制跳过缓存重跑 OCR）。
func RegradeSubmissionWithOptions(
	ctx context.Context,
	conn *sql.DB,
	cfg *config.Config,
	storageDir string,
	subID int64,
	rt *model.RuntimeSettings,
	forceOCR bool,
) error {
	var assignmentID int64
	if err := conn.QueryRow(
		`SELECT assignment_id FROM submissions WHERE id = ?`, subID,
	).Scan(&assignmentID); err != nil {
		return fmt.Errorf("load submission: %w", err)
	}
	if !TryStartSubmissionRegrade(assignmentID, subID) {
		return fmt.Errorf("该任务或答卷正在批改或复测中，请稍候重试")
	}
	defer FinishSubmissionRegrade(assignmentID, subID)
	return RegradeSubmissionWithLockHeld(ctx, conn, cfg, storageDir, assignmentID, subID, rt, forceOCR)
}

// RegradeSubmissionWithLockHeld 在调用方已持有 TryStartSubmissionRegrade 锁的前提下执行单份复测。
func RegradeSubmissionWithLockHeld(
	ctx context.Context,
	conn *sql.DB,
	cfg *config.Config,
	storageDir string,
	assignmentID int64,
	subID int64,
	rt *model.RuntimeSettings,
	forceOCR bool,
) error {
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
	if strings.TrimSpace(storageDir) == "" {
		if cfg != nil && strings.TrimSpace(cfg.StorageDir) != "" {
			storageDir = cfg.StorageDir
		} else {
			storageDir = "./data/storage"
		}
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
	pages, err := ocrSubmissionPages(ctx, conn, storageDir, ocrClient, assets, target.StudentNo, !forceOCR)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		_ = markSubmissionOCRFailed(ctx, conn, *target, questions, err.Error())
		return err
	}
	return persistSubmissionGradesMultiPage(ctx, conn, *target, questions, pages, llmClient, storageDir)
}

// RegradeAllAssignments 全班一键 AI 复测：默认仅重判未终审提交（保护已人工终审成绩），接入进度锁与 OCR 缓存。
func RegradeAllAssignments(
	ctx context.Context,
	conn *sql.DB,
	cfg *config.Config,
	storageDir string,
	assignmentID int64,
	rt *model.RuntimeSettings,
) (int, error) {
	return RegradeAllAssignmentsWithOptions(ctx, conn, cfg, storageDir, assignmentID, rt, RegradeOptions{})
}

// RegradeAllAssignmentsWithOptions 全班一键 AI 复测（支持 IncludeConfirmed 与 ForceOCR）。
func RegradeAllAssignmentsWithOptions(
	ctx context.Context,
	conn *sql.DB,
	cfg *config.Config,
	storageDir string,
	assignmentID int64,
	rt *model.RuntimeSettings,
	opts RegradeOptions,
) (int, error) {
	if !TryStartGradeProgress(assignmentID, 0) {
		return 0, fmt.Errorf("该任务正在批量批改或复测中，请等待当前进度完成")
	}
	return RegradeAllAssignmentsWithLockHeld(ctx, conn, cfg, storageDir, assignmentID, rt, opts)
}

// RegradeAllAssignmentsWithLockHeld 在调用方已通过 TryStartGradeProgress 占位的前提下执行全班复测，
// 函数退出时总是释放进度锁（FinishGradeProgress）。
func RegradeAllAssignmentsWithLockHeld(
	ctx context.Context,
	conn *sql.DB,
	cfg *config.Config,
	storageDir string,
	assignmentID int64,
	rt *model.RuntimeSettings,
	opts RegradeOptions,
) (retRegraded int, retErr error) {
	defer func() {
		if retErr != nil {
			SetGradeError(assignmentID, retErr.Error())
		}
		FinishGradeProgress(assignmentID)
	}()

	questions, err := loadAssignmentQuestions(conn, assignmentID)
	if err != nil {
		return 0, err
	}
	allSubs, err := loadAllSubmissionsWithPages(conn, assignmentID)
	if err != nil {
		return 0, err
	}

	targets := make([]model.Submission, 0, len(allSubs))
	for _, sub := range allSubs {
		if !opts.IncludeConfirmed && sub.ReviewStatus == model.StatusTeacherConfirmed {
			continue
		}
		targets = append(targets, sub)
	}
	SetGradeTotal(assignmentID, len(targets))
	if len(targets) == 0 {
		return 0, nil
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

	regraded := 0
	var firstErr error
	for _, sub := range targets {
		if ctx.Err() != nil {
			if firstErr == nil {
				firstErr = ctx.Err()
			}
			break
		}
		assets := make([]*model.ImageAsset, 0, len(sub.PageImageIDs))
		for _, pid := range sub.PageImageIDs {
			if a, err := findImageAssetByID(conn, pid); err == nil {
				assets = append(assets, a)
			} else {
				assets = append(assets, nil)
			}
		}
		SetGradeCurrent(assignmentID, sub.StudentName, "OCR 转写中")
		pages, ocrErr := ocrSubmissionPages(ctx, conn, storageDir, ocrClient, assets, sub.StudentNo, !opts.ForceOCR)
		if ocrErr != nil {
			if ctx.Err() != nil {
				return regraded, ctx.Err()
			}
			_ = markSubmissionOCRFailed(ctx, conn, sub, questions, ocrErr.Error())
			SetGradeError(assignmentID, ocrErr.Error())
			if firstErr == nil {
				firstErr = ocrErr
			}
			AdvanceGradeProgress(assignmentID, true)
			continue
		}
		if err := ctx.Err(); err != nil {
			return regraded, err
		}
		SetGradeCurrent(assignmentID, sub.StudentName, "AI 复测中")
		if err := persistSubmissionGradesMultiPage(ctx, conn, sub, questions, pages, llmClient, storageDir); err != nil {
			if ctx.Err() != nil {
				return regraded, ctx.Err()
			}
			SetGradeError(assignmentID, err.Error())
			if firstErr == nil {
				firstErr = err
			}
			AdvanceGradeProgress(assignmentID, true)
			continue
		}
		AdvanceGradeProgress(assignmentID, false)
		regraded++
	}
	if err := ctx.Err(); err != nil {
		return regraded, err
	}
	if regraded == 0 && firstErr != nil {
		return 0, firstErr
	}
	return regraded, nil
}
