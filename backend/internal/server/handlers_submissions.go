package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"

	"smartgrader/backend/internal/applog"
	"smartgrader/backend/internal/model"
	"smartgrader/backend/internal/security"
	"smartgrader/backend/internal/service"
)

// PageRef represents one uploaded page image attached to a submission.
type PageRef struct {
	AssetID    int64  `json:"asset_id"`
	PreviewURL string `json:"preview_url"`
	ArchiveURL string `json:"archive_url"`
	ThumbURL   string `json:"thumb_url"`
}

// SubmissionQuestionGradeItem matches frontend SubmissionQuestionGrade.
type SubmissionQuestionGradeItem struct {
	ID                   int64                 `json:"id"`
	QuestionID           int64                 `json:"question_id"`
	QuestionNo           string                `json:"question_no"`
	QuestionTitle        string                `json:"question_title"`
	CapabilityTier       string                `json:"capability_tier"`
	MaxScore             float64               `json:"max_score"`
	ReferenceImageURL    *string               `json:"reference_image_url"`
	ExtractedContentJSON map[string]any        `json:"extracted_content_json"`
	VerifierDiffJSON     map[string]any        `json:"verifier_diff_json"`
	ChecklistStateJSON   []model.ChecklistItem `json:"checklist_state_json"`
	CroppedDiagramURL    *string               `json:"cropped_diagram_url"`
	AIDraftScore         float64               `json:"ai_draft_score"`
	FinalScore           float64               `json:"final_score"`
	NeedsAttention       bool                  `json:"needs_attention"`
	AttentionReason      string                `json:"attention_reason"`
	Feedback             string                `json:"feedback"`
	TeacherAdjusted      bool                  `json:"teacher_adjusted"`
	QuestionPageIndex    *int                  `json:"question_page_index"`
}

// SubmissionDetail matches frontend SubmissionDetail.
type SubmissionDetail struct {
	ID             int64                         `json:"id"`
	AssignmentID   int64                         `json:"assignment_id"`
	StudentNo      string                        `json:"student_no"`
	StudentName    string                        `json:"student_name"`
	ReviewStatus   string                        `json:"review_status"`
	PriorityScore  float64                       `json:"priority_score"`
	PriorityTags   []string                      `json:"priority_tags"`
	AIDraftTotal   float64                       `json:"ai_draft_total"`
	FinalTotal     *float64                      `json:"final_total"`
	TeacherComment string                        `json:"teacher_comment"`
	Pages          []PageRef                     `json:"pages"`
	QuestionGrades []SubmissionQuestionGradeItem `json:"question_grades"`
}

// AnalyticsMissedPoint 表示单题高频失分采分点统计。
type AnalyticsMissedPoint struct {
	Label       string  `json:"label"`
	MissCount   int     `json:"miss_count"`
	TotalCount  int     `json:"total_count"`
	MissRatePct float64 `json:"miss_rate_pct"`
}

// AnalyticsTierStat 表示按计组能力分级聚合的学情分布统计。
type AnalyticsTierStat struct {
	CapabilityTier      string  `json:"capability_tier"`
	QuestionCount       int     `json:"question_count"`
	GradedQuestionCount int     `json:"graded_question_count"`
	AvgScoreRatePct     float64 `json:"avg_score_rate_pct"`
	WeakCount           int     `json:"weak_count"`
}

// ErrorTagStat 表示带频次与占比的高频错因标签统计。
type ErrorTagStat struct {
	Tag     string  `json:"tag"`
	Count   int     `json:"count"`
	RatePct float64 `json:"rate_pct"`
}

// AnalyticsPipelineFallbackReason 表示批改流水线中触发降级的 Top 原因及频次。
type AnalyticsPipelineFallbackReason struct {
	Reason string `json:"reason"`
	Count  int    `json:"count"`
}

// AnalyticsPipelineStats 表示批改流水线健康度与三阶段分布统计。
type AnalyticsPipelineStats struct {
	TotalGradedCount   int                               `json:"total_graded_count"`
	VerifierHitCount   int                               `json:"verifier_hit_count"`
	VerifierHitRatePct float64                           `json:"verifier_hit_rate_pct"`
	FallbackCount      int                               `json:"fallback_count"`
	FallbackRatePct    float64                           `json:"fallback_rate_pct"`
	StageCounts        map[string]int                    `json:"stage_counts"`
	TopFallbackReasons []AnalyticsPipelineFallbackReason `json:"top_fallback_reasons"`
}

// AnalyticsCOTypeStat 表示按 14 类计组细分题型聚合的学情分布与高频错因统计。
type AnalyticsCOTypeStat struct {
	COQuestionType      string         `json:"co_question_type"`
	QuestionCount       int            `json:"question_count"`
	GradedQuestionCount int            `json:"graded_question_count"`
	AvgScoreRatePct     float64        `json:"avg_score_rate_pct"`
	WeakQuestionCount   int            `json:"weak_question_count"`
	TopErrorTags        []string       `json:"top_error_tags"`
	ErrorTagStats       []ErrorTagStat `json:"error_tag_stats,omitempty"`
}

// AnalyticsResponse matches frontend AnalyticsResponse.
type AnalyticsResponse struct {
	Summary           AssignmentSummary       `json:"summary"`
	ConfirmedAvgScore float64                 `json:"confirmed_avg_score"`
	AvgScoreRatePct   float64                 `json:"avg_score_rate_pct"`
	StatsScope        string                  `json:"stats_scope"`
	QuestionStats     []AnalyticsQuestionRow  `json:"question_stats"`
	StudentRows       []AnalyticsStudentRow   `json:"student_rows"`
	COTierStats       []AnalyticsTierStat     `json:"co_tier_stats,omitempty"`
	COTypeStats       []AnalyticsCOTypeStat   `json:"co_type_stats"`
	PipelineStats     *AnalyticsPipelineStats `json:"pipeline_stats,omitempty"`
}

type AnalyticsQuestionRow struct {
	QuestionID           int64                  `json:"question_id"`
	QuestionNo           string                 `json:"question_no"`
	Title                string                 `json:"title"`
	CapabilityTier       string                 `json:"capability_tier"`
	COQuestionType       string                 `json:"co_question_type,omitempty"`
	VerifierPlugin       *string                `json:"verifier_plugin,omitempty"`
	MaxScore             float64                `json:"max_score"`
	GradedCount          int                    `json:"graded_count"`
	AvgScore             float64                `json:"avg_score"`
	ScoreRatePct         float64                `json:"score_rate_pct"`
	NeedsAttentionCount  int                    `json:"needs_attention_count,omitempty"`
	TeacherAdjustedCount int                    `json:"teacher_adjusted_count,omitempty"`
	TopMissedPoints      []AnalyticsMissedPoint `json:"top_missed_points,omitempty"`
	TopErrorTags         []string               `json:"top_error_tags,omitempty"`
	ErrorTagStats        []ErrorTagStat         `json:"error_tag_stats,omitempty"`
	Advice               string                 `json:"advice"`
}

type AnalyticsStudentRow struct {
	SubmissionID int64    `json:"submission_id"`
	StudentNo    string   `json:"student_no"`
	StudentName  string   `json:"student_name"`
	AIDraftTotal float64  `json:"ai_draft_total"`
	FinalTotal   *float64 `json:"final_total"`
	ReviewStatus string   `json:"review_status"`
}

func (s *Server) handleUploadImage(w http.ResponseWriter, r *http.Request) {
	user := currentUser(r)

	maxUpload := s.cfg.MaxUploadBytes()
	r.Body = http.MaxBytesReader(w, r.Body, maxUpload+(1<<20))
	if err := r.ParseMultipartForm(maxUpload); err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			writeError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("上传文件超过大小限制（上限 %d MB）", s.cfg.MaxUploadMB))
			return
		}
		writeError(w, http.StatusBadRequest, "解析上传文件失败")
		return
	}
	if r.MultipartForm != nil {
		defer func() { _ = r.MultipartForm.RemoveAll() }()
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "缺少上传文件字段 file")
		return
	}
	defer file.Close()

	rawBytes, err := io.ReadAll(io.LimitReader(file, maxUpload+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "读取上传文件失败")
		return
	}
	if int64(len(rawBytes)) > maxUpload {
		writeError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("上传文件超过大小限制（上限 %d MB）", s.cfg.MaxUploadMB))
		return
	}

	asset, dedup, err := service.IngestImageWithOptions(
		s.db, user.ID, s.storageDir, rawBytes, header.Filename, s.cfg.MaxUploadBytes(),
		service.ImageIngestOptionsFromConfig(s.cfg),
	)
	if err != nil {
		if errors.Is(err, service.ErrInvalidImageInput) {
			writeError(w, http.StatusBadRequest, err.Error())
		} else {
			writeError(w, http.StatusInternalServerError, "图片存储处理失败："+err.Error())
		}
		return
	}

	savedRatio := 0.0
	if asset.OriginalSizeBytes > 0 {
		savedRatio = round2(1.0 - float64(asset.ArchiveSizeBytes)/float64(asset.OriginalSizeBytes))
		if savedRatio < 0 {
			savedRatio = 0
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"asset_id":      asset.ID,
		"sha256":        asset.SHA256,
		"deduplicated":  dedup,
		"saved_ratio":   savedRatio,
		"width":         asset.Width,
		"height":        asset.Height,
		"preview_url":   fmt.Sprintf("/api/images/%d/preview", asset.ID),
		"archive_url":   fmt.Sprintf("/api/images/%d/archive", asset.ID),
		"thumb_url":     fmt.Sprintf("/api/images/%d/thumb", asset.ID),
		"original_size": asset.OriginalSizeBytes,
		"archive_size":  asset.ArchiveSizeBytes,
	})
}

func (s *Server) handleServeImage(w http.ResponseWriter, r *http.Request) {
	user := currentUser(r)
	assetID, err := parsePathID(r, "asset_id")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	variant := strings.TrimSpace(r.PathValue("variant"))

	var sha, archivePath, ocrPath, previewPath, thumbPath, ownersRaw string
	err = s.db.QueryRow(
		`SELECT sha256, archive_path, ocr_path, preview_path, thumb_path, allowed_owner_ids_json
		   FROM image_assets WHERE id = ?`,
		assetID,
	).Scan(&sha, &archivePath, &ocrPath, &previewPath, &thumbPath, &ownersRaw)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "图片资产不存在")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "查询图片资产失败")
		return
	}

	var owners []int64
	_ = json.Unmarshal([]byte(ownersRaw), &owners)
	if !containsInt64(owners, user.ID) {
		writeError(w, http.StatusForbidden, "无权访问该图片资产")
		return
	}

	var targetPath string
	switch variant {
	case "archive":
		targetPath = archivePath
	case "ocr":
		targetPath = ocrPath
	case "preview":
		targetPath = previewPath
	case "thumb":
		targetPath = thumbPath
	default:
		writeError(w, http.StatusBadRequest, "不支持的图片规格："+variant)
		return
	}

	resolvedPath := service.ResolveStoragePath(s.storageDir, targetPath)
	safePath, err := security.AssertSafeStoragePath(resolvedPath, s.storageDir)
	if err != nil {
		writeError(w, http.StatusForbidden, err.Error())
		return
	}

	etag := fmt.Sprintf(`"%s-%s"`, sha, variant)
	if inm := strings.TrimSpace(r.Header.Get("If-None-Match")); inm != "" && inm == etag {
		w.Header().Set("ETag", etag)
		w.WriteHeader(http.StatusNotModified)
		return
	}

	f, err := os.Open(safePath)
	if err != nil {
		writeError(w, http.StatusNotFound, "图片文件不存在")
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		writeError(w, http.StatusNotFound, "图片文件不存在")
		return
	}

	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "private, max-age=86400")
	http.ServeContent(w, r, info.Name(), info.ModTime(), f)
}

func (s *Server) handleServeCroppedDiagram(w http.ResponseWriter, r *http.Request) {
	user := currentUser(r)
	gradeID, err := parsePathID(r, "grade_id")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	var ownerID sql.NullInt64
	var croppedPath sql.NullString
	err = s.db.QueryRow(
		`SELECT a.owner_id, g.cropped_diagram_path
		   FROM submission_question_grades g
		   JOIN submissions sub ON sub.id = g.submission_id
		   JOIN assignments a ON a.id = sub.assignment_id
		  WHERE g.id = ?`,
		gradeID,
	).Scan(&ownerID, &croppedPath)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "评分记录不存在")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "查询裁切图失败")
		return
	}
	if !ownerID.Valid || ownerID.Int64 != user.ID {
		writeError(w, http.StatusForbidden, "无权访问该裁切图")
		return
	}
	if !croppedPath.Valid || strings.TrimSpace(croppedPath.String) == "" {
		writeError(w, http.StatusNotFound, "该题暂无裁切图")
		return
	}

	resolvedCrop := service.ResolveStoragePath(s.storageDir, croppedPath.String)
	safePath, err := security.AssertSafeStoragePath(resolvedCrop, s.storageDir)
	if err != nil {
		writeError(w, http.StatusForbidden, err.Error())
		return
	}

	info, err := os.Stat(safePath)
	if err != nil {
		writeError(w, http.StatusNotFound, "裁切图文件不存在")
		return
	}
	etag := fmt.Sprintf(`"crop-%d-%d-%d"`, gradeID, info.Size(), info.ModTime().Unix())
	if inm := strings.TrimSpace(r.Header.Get("If-None-Match")); inm != "" && inm == etag {
		w.Header().Set("ETag", etag)
		w.WriteHeader(http.StatusNotModified)
		return
	}

	f, err := os.Open(safePath)
	if err != nil {
		writeError(w, http.StatusNotFound, "读取裁切图失败")
		return
	}
	defer f.Close()

	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "private, max-age=3600")
	http.ServeContent(w, r, info.Name(), info.ModTime(), f)
}

type upsertSubmissionRequest struct {
	StudentNo    string  `json:"student_no"`
	StudentName  string  `json:"student_name"`
	PageImageIDs []int64 `json:"page_image_ids"`
	Mode         string  `json:"mode"` // "replace" (默认) 或 "append"（追加页到已有答卷末尾）
}

func (s *Server) handleUpsertSubmission(w http.ResponseWriter, r *http.Request) {
	user := currentUser(r)
	assignmentID, err := parsePathID(r, "assignment_id")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if _, status, msg := s.loadOwnedAssignment(assignmentID, user.ID); status != 0 {
		writeError(w, status, msg)
		return
	}
	if !service.TryStartAssignmentMutation(assignmentID) {
		writeError(w, http.StatusConflict, "该任务正在批量批改/复测中，请等待完成后再上传或覆盖答卷")
		return
	}
	defer service.FinishAssignmentMutation(assignmentID)

	var req upsertSubmissionRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	studentNo := strings.TrimSpace(req.StudentNo)
	studentName := strings.TrimSpace(req.StudentName)
	if studentNo == "" || studentName == "" {
		writeError(w, http.StatusBadRequest, "学号和姓名不能为空")
		return
	}

	// 保序去重，避免前端快速连点或重复提交导致同一页答卷入库多次并重复 OCR
	rawPageIDs := req.PageImageIDs
	pageIDs := make([]int64, 0, len(rawPageIDs))
	seenPageIDs := make(map[int64]struct{}, len(rawPageIDs))
	for _, pid := range rawPageIDs {
		if _, dup := seenPageIDs[pid]; dup {
			continue
		}
		seenPageIDs[pid] = struct{}{}
		ok, err := s.userOwnsImageAsset(pid, user.ID)
		if err != nil || !ok {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("包含无权访问或不存在的图片资产 ID: %d", pid))
			return
		}
		pageIDs = append(pageIDs, pid)
	}
	if len(pageIDs) == 0 && !s.cfg.AllowMockOCR {
		writeError(w, http.StatusBadRequest, "请至少上传 1 张学生答卷图片")
		return
	}
	pageBytes, _ := json.Marshal(pageIDs)

	tx, err := s.db.BeginTx(r.Context(), nil)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "开启事务失败")
		return
	}
	defer func() { _ = tx.Rollback() }()

	var oldAssetIDs []int64
	var oldCropPaths []string
	var subID int64
	err = tx.QueryRow(
		`SELECT id FROM submissions WHERE assignment_id = ? AND LOWER(TRIM(student_no)) = LOWER(?)`,
		assignmentID, studentNo,
	).Scan(&subID)

	if errors.Is(err, sql.ErrNoRows) {
		res, err := tx.Exec(
			`INSERT INTO submissions (
				assignment_id, student_no, student_name, page_image_ids_json,
				review_status, priority_score, priority_tags_json, ai_draft_total,
				final_total, teacher_comment, confirmed_at, created_at
			) VALUES (?, ?, ?, ?, ?, 0.0, '[]', 0.0, NULL, '', NULL, CURRENT_TIMESTAMP)`,
			assignmentID, studentNo, studentName, string(pageBytes), model.StatusPendingOCR,
		)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "创建学生提交失败")
			return
		}
		subID, _ = res.LastInsertId()
	} else if err != nil {
		writeError(w, http.StatusInternalServerError, "查询已有提交失败")
		return
	} else {
		var oldPagesRaw string
		if tx.QueryRow(`SELECT page_image_ids_json FROM submissions WHERE id = ?`, subID).Scan(&oldPagesRaw) == nil {
			_ = json.Unmarshal([]byte(oldPagesRaw), &oldAssetIDs)
		}
		appendMode := strings.EqualFold(strings.TrimSpace(req.Mode), "append")
		if appendMode {
			merged := make([]int64, 0, len(oldAssetIDs)+len(pageIDs))
			seenMerged := make(map[int64]struct{}, len(oldAssetIDs)+len(pageIDs))
			for _, id := range oldAssetIDs {
				if _, dup := seenMerged[id]; !dup {
					seenMerged[id] = struct{}{}
					merged = append(merged, id)
				}
			}
			for _, id := range pageIDs {
				if _, dup := seenMerged[id]; !dup {
					seenMerged[id] = struct{}{}
					merged = append(merged, id)
				}
			}
			mergedBytes, _ := json.Marshal(merged)
			// 追加页保留旧页不触发孤儿回收；重置为 pending_ocr 待补评，同时清空旧 AI 草稿总分与历史手工改分标记，
			// 避免后续重新批改追加页时被旧的 teacher_adjusted=1 分数覆盖。
			oldAssetIDs = nil
			_, err := tx.Exec(
				`UPDATE submissions
				    SET student_name = ?, page_image_ids_json = ?, review_status = ?,
				        priority_score = 0.0, priority_tags_json = '[]',
				        ai_draft_total = 0.0, final_total = NULL, confirmed_at = NULL
				  WHERE id = ?`,
				studentName, string(mergedBytes), model.StatusPendingOCR, subID,
			)
			if err != nil {
				writeError(w, http.StatusInternalServerError, "追加学生答卷页失败")
				return
			}
			if _, err := tx.Exec(
				`UPDATE submission_question_grades
				    SET final_score = NULL, teacher_adjusted = 0
				  WHERE submission_id = ?`,
				subID,
			); err != nil {
				writeError(w, http.StatusInternalServerError, "重置追加页历史手工改分状态失败")
				return
			}
		} else {
			if cRows, cErr := tx.Query(`SELECT cropped_diagram_path FROM submission_question_grades WHERE submission_id = ? AND cropped_diagram_path IS NOT NULL AND cropped_diagram_path != ''`, subID); cErr == nil {
				for cRows.Next() {
					var cp string
					if cRows.Scan(&cp) == nil && cp != "" {
						oldCropPaths = append(oldCropPaths, cp)
					}
				}
				_ = cRows.Close()
			}
			_, err := tx.Exec(
				`UPDATE submissions
				    SET student_name = ?, page_image_ids_json = ?,
				        review_status = ?, priority_score = 0.0, priority_tags_json = '[]',
				        ai_draft_total = 0.0, final_total = NULL, teacher_comment = '', confirmed_at = NULL
				  WHERE id = ?`,
				studentName, string(pageBytes), model.StatusPendingOCR, subID,
			)
			if err != nil {
				writeError(w, http.StatusInternalServerError, "更新学生提交失败")
				return
			}
			if _, err := tx.Exec(`DELETE FROM submission_question_grades WHERE submission_id = ?`, subID); err != nil {
				writeError(w, http.StatusInternalServerError, "清理历史评分记录失败")
				return
			}
		}
	}

	if err := tx.Commit(); err != nil {
		writeError(w, http.StatusInternalServerError, "提交事务失败")
		return
	}
	if len(oldAssetIDs) > 0 || len(oldCropPaths) > 0 {
		service.CleanupOrphanImages(s.db, s.storageDir, oldAssetIDs, oldCropPaths)
	}

	detail, err := s.buildSubmissionDetail(subID)
	if err != nil || detail == nil {
		writeError(w, http.StatusInternalServerError, "读取提交详情失败")
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

func (s *Server) handleDeleteSubmission(w http.ResponseWriter, r *http.Request) {
	user := currentUser(r)
	subID, err := parsePathID(r, "submission_id")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	assignmentID, status, msg := s.findSubmissionParentAssignment(subID, user.ID)
	if status != 0 {
		writeError(w, status, msg)
		return
	}
	if !service.TryStartAssignmentMutation(assignmentID) {
		writeError(w, http.StatusConflict, "该任务正在批量批改/复测中，请等待完成后再删除答卷")
		return
	}
	defer service.FinishAssignmentMutation(assignmentID)

	var candidateAssetIDs []int64
	var candidateCropPaths []string
	var pagesRaw string
	if s.db.QueryRow(`SELECT page_image_ids_json FROM submissions WHERE id = ?`, subID).Scan(&pagesRaw) == nil {
		_ = json.Unmarshal([]byte(pagesRaw), &candidateAssetIDs)
	}
	if cRows, cErr := s.db.Query(`SELECT cropped_diagram_path FROM submission_question_grades WHERE submission_id = ? AND cropped_diagram_path IS NOT NULL AND cropped_diagram_path != ''`, subID); cErr == nil {
		for cRows.Next() {
			var cp string
			if cRows.Scan(&cp) == nil && cp != "" {
				candidateCropPaths = append(candidateCropPaths, cp)
			}
		}
		_ = cRows.Close()
	}

	if _, err := s.db.Exec(`DELETE FROM submissions WHERE id = ?`, subID); err != nil {
		writeError(w, http.StatusInternalServerError, "删除学生提交失败")
		return
	}
	service.CleanupOrphanImages(s.db, s.storageDir, candidateAssetIDs, candidateCropPaths)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"deleted_id": subID,
	})
}

func (s *Server) handleGradeAssignment(w http.ResponseWriter, r *http.Request) {
	user := currentUser(r)
	assignmentID, err := parsePathID(r, "assignment_id")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if _, status, msg := s.loadOwnedAssignment(assignmentID, user.ID); status != 0 {
		writeError(w, status, msg)
		return
	}
	// 原子检查并占位进度锁，消除 TOCTOU 竞态
	if !service.TryStartGradeProgress(assignmentID, 0) {
		writeError(w, http.StatusConflict, "该任务正在批量初评中，请稍候查看进度")
		return
	}

	rt := s.loadRuntimeSettings(true)
	if r.URL.Query().Get("sync") == "true" {
		processed, err := service.GradeAssignmentWithLockHeld(
			r.Context(), s.db, s.cfg, s.storageDir, assignmentID, &rt, nil, nil,
		)
		if err != nil {
			var ocrErr *service.OCRError
			if errors.As(err, &ocrErr) && ocrErr.HTTPStatus >= 400 && ocrErr.HTTPStatus < 600 {
				writeError(w, ocrErr.HTTPStatus, ocrErr.Message)
				return
			}
			writeError(w, http.StatusBadGateway, err.Error())
			return
		}
		sum, err := s.buildAssignmentSummary(assignmentID)
		if err != nil || sum == nil {
			writeError(w, http.StatusInternalServerError, "读取作业摘要失败")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"processed_count": processed,
			"summary":         sum,
		})
		return
	}

	// 默认后台异步执行，立即返回 202 Accepted，前端通过 /grade-progress 轮询实时进度与结果
	go func(rtCopy model.RuntimeSettings) {
		defer func() {
			if rec := recover(); rec != nil {
				msg := fmt.Sprintf("后台批量初评异常中断：%v", rec)
				applog.Error("grading", "后台批量初评 panic", msg)
				service.SetGradeError(assignmentID, msg)
				service.FinishGradeProgress(assignmentID)
			}
		}()
		_, _ = service.GradeAssignmentWithLockHeld(
			context.Background(), s.db, s.cfg, s.storageDir, assignmentID, &rtCopy, nil, nil,
		)
	}(rt)

	writeJSON(w, http.StatusAccepted, map[string]any{
		"accepted":      true,
		"assignment_id": assignmentID,
		"progress":      service.GetGradeProgress(assignmentID),
	})
}

type regradeAllRequest struct {
	IncludeConfirmed bool `json:"include_confirmed"`
	ForceOCR         bool `json:"force_ocr"`
}

type regradeAllResponse struct {
	RegradedCount int                `json:"regraded_count"`
	Summary       *AssignmentSummary `json:"summary"`
}

func (s *Server) handleRegradeAll(w http.ResponseWriter, r *http.Request) {
	user := currentUser(r)
	assignmentID, err := parsePathID(r, "assignment_id")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if _, status, msg := s.loadOwnedAssignment(assignmentID, user.ID); status != 0 {
		writeError(w, status, msg)
		return
	}

	var req regradeAllRequest
	if r.Body != nil {
		raw, _ := io.ReadAll(io.LimitReader(r.Body, 16*1024))
		if len(strings.TrimSpace(string(raw))) > 0 {
			if err := json.Unmarshal(raw, &req); err != nil {
				writeError(w, http.StatusBadRequest, "请求参数解析失败")
				return
			}
		}
	}

	// 原子占位进度锁，防止全班复测与初评并发冲突
	if !service.TryStartGradeProgress(assignmentID, 0) {
		writeError(w, http.StatusConflict, "该任务正在批量初评或复测中，请稍候查看进度")
		return
	}

	opts := service.RegradeOptions{
		IncludeConfirmed: req.IncludeConfirmed,
		ForceOCR:         req.ForceOCR,
	}
	rt := s.loadRuntimeSettings(true)

	if r.URL.Query().Get("sync") == "true" {
		regraded, err := service.RegradeAllAssignmentsWithLockHeld(
			r.Context(), s.db, s.cfg, s.storageDir, assignmentID, &rt, opts,
		)
		if err != nil {
			var ocrErr *service.OCRError
			if errors.As(err, &ocrErr) && ocrErr.HTTPStatus >= 400 && ocrErr.HTTPStatus < 600 {
				writeError(w, ocrErr.HTTPStatus, ocrErr.Message)
				return
			}
			writeError(w, http.StatusBadGateway, err.Error())
			return
		}
		sum, err := s.buildAssignmentSummary(assignmentID)
		if err != nil || sum == nil {
			writeError(w, http.StatusInternalServerError, "读取作业摘要失败")
			return
		}
		writeJSON(w, http.StatusOK, regradeAllResponse{RegradedCount: regraded, Summary: sum})
		return
	}

	go func(rtCopy model.RuntimeSettings, o service.RegradeOptions) {
		defer func() {
			if rec := recover(); rec != nil {
				msg := fmt.Sprintf("后台全班复测异常中断：%v", rec)
				applog.Error("grading", "后台全班复测 panic", msg)
				service.SetGradeError(assignmentID, msg)
				service.FinishGradeProgress(assignmentID)
			}
		}()
		_, _ = service.RegradeAllAssignmentsWithLockHeld(
			context.Background(), s.db, s.cfg, s.storageDir, assignmentID, &rtCopy, o,
		)
	}(rt, opts)

	writeJSON(w, http.StatusAccepted, map[string]any{
		"accepted":      true,
		"assignment_id": assignmentID,
		"progress":      service.GetGradeProgress(assignmentID),
	})
}

func (s *Server) handleGradeProgress(w http.ResponseWriter, r *http.Request) {
	user := currentUser(r)
	assignmentID, err := parsePathID(r, "assignment_id")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if _, status, msg := s.loadOwnedAssignment(assignmentID, user.ID); status != 0 {
		writeError(w, status, msg)
		return
	}
	writeJSON(w, http.StatusOK, service.GetGradeProgress(assignmentID))
}

func (s *Server) handleReviewQueue(w http.ResponseWriter, r *http.Request) {
	user := currentUser(r)
	assignmentID, err := parsePathID(r, "assignment_id")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if _, status, msg := s.loadOwnedAssignment(assignmentID, user.ID); status != 0 {
		writeError(w, status, msg)
		return
	}

	sum, err := s.buildAssignmentSummary(assignmentID)
	if err != nil || sum == nil {
		writeError(w, http.StatusInternalServerError, "读取作业摘要失败")
		return
	}

	items, err := s.listSubmissionDetailsByAssignment(assignmentID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "查询复核队列失败")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"summary": sum,
		"items":   items,
	})
}

// listSubmissionDetailsByAssignment 使用 2 条批量 SQL 预加载整任务的全部提交及分题明细，彻底消除 N+1 查询。
func (s *Server) listSubmissionDetailsByAssignment(assignmentID int64) ([]SubmissionDetail, error) {
	subRows, err := s.db.Query(
		`SELECT id, assignment_id, student_no, student_name, page_image_ids_json,
		        review_status, priority_score, priority_tags_json, ai_draft_total,
		        final_total, teacher_comment
		   FROM submissions
		  WHERE assignment_id = ?
		  ORDER BY CASE WHEN review_status = 'teacher_confirmed' THEN 1 ELSE 0 END ASC,
		           priority_score DESC,
		           id ASC`,
		assignmentID,
	)
	if err != nil {
		return nil, err
	}
	items := make([]SubmissionDetail, 0)
	idxBySubID := make(map[int64]int)
	for subRows.Next() {
		var d SubmissionDetail
		var pagesRaw, tagsRaw string
		var finalTotal sql.NullFloat64
		if scanErr := subRows.Scan(
			&d.ID, &d.AssignmentID, &d.StudentNo, &d.StudentName, &pagesRaw,
			&d.ReviewStatus, &d.PriorityScore, &tagsRaw, &d.AIDraftTotal,
			&finalTotal, &d.TeacherComment,
		); scanErr != nil {
			_ = subRows.Close()
			return nil, scanErr
		}
		d.AIDraftTotal = round1(d.AIDraftTotal)
		if finalTotal.Valid {
			v := round1(finalTotal.Float64)
			d.FinalTotal = &v
		}
		var pageIDs []int64
		_ = json.Unmarshal([]byte(pagesRaw), &pageIDs)
		d.Pages = make([]PageRef, 0, len(pageIDs))
		for _, pid := range pageIDs {
			d.Pages = append(d.Pages, PageRef{
				AssetID:    pid,
				PreviewURL: fmt.Sprintf("/api/images/%d/preview", pid),
				ArchiveURL: fmt.Sprintf("/api/images/%d/archive", pid),
				ThumbURL:   fmt.Sprintf("/api/images/%d/thumb", pid),
			})
		}
		d.PriorityTags = []string{}
		_ = json.Unmarshal([]byte(tagsRaw), &d.PriorityTags)
		d.QuestionGrades = make([]SubmissionQuestionGradeItem, 0)
		idxBySubID[d.ID] = len(items)
		items = append(items, d)
	}
	if err := subRows.Err(); err != nil {
		_ = subRows.Close()
		return nil, err
	}
	_ = subRows.Close()

	if len(items) == 0 {
		return items, nil
	}

	gRows, err := s.db.Query(
		`SELECT g.submission_id, g.id, g.question_id, q.question_no, q.title, q.capability_tier,
		        q.max_score, q.reference_image_id, g.extracted_content_json,
		        g.verifier_diff_json, g.checklist_state_json, g.cropped_diagram_path,
		        g.ai_draft_score, g.final_score, g.needs_attention,
		        g.attention_reason, g.feedback, g.teacher_adjusted, g.question_page_index
		   FROM submission_question_grades g
		   JOIN submissions sub ON sub.id = g.submission_id
		   JOIN assignment_questions q ON q.id = g.question_id
		  WHERE sub.assignment_id = ?
		  ORDER BY q.order_index ASC, q.id ASC`,
		assignmentID,
	)
	if err != nil {
		return nil, err
	}
	defer gRows.Close()

	for gRows.Next() {
		var subID int64
		var g SubmissionQuestionGradeItem
		var refID sql.NullInt64
		var extractedRaw, diffRaw, checklistRaw string
		var croppedPath sql.NullString
		var finalScore sql.NullFloat64
		var needsAttnInt, adjustedInt int
		var pageIdx sql.NullInt64
		if scanErr := gRows.Scan(
			&subID, &g.ID, &g.QuestionID, &g.QuestionNo, &g.QuestionTitle, &g.CapabilityTier,
			&g.MaxScore, &refID, &extractedRaw, &diffRaw, &checklistRaw, &croppedPath,
			&g.AIDraftScore, &finalScore, &needsAttnInt,
			&g.AttentionReason, &g.Feedback, &adjustedInt, &pageIdx,
		); scanErr != nil {
			return nil, scanErr
		}
		idx, ok := idxBySubID[subID]
		if !ok {
			continue
		}
		if refID.Valid {
			u := fmt.Sprintf("/api/images/%d/preview", refID.Int64)
			g.ReferenceImageURL = &u
		}
		g.ExtractedContentJSON = map[string]any{}
		_ = json.Unmarshal([]byte(extractedRaw), &g.ExtractedContentJSON)
		g.VerifierDiffJSON = map[string]any{}
		_ = json.Unmarshal([]byte(diffRaw), &g.VerifierDiffJSON)
		g.ChecklistStateJSON = []model.ChecklistItem{}
		_ = json.Unmarshal([]byte(checklistRaw), &g.ChecklistStateJSON)
		if croppedPath.Valid && strings.TrimSpace(croppedPath.String) != "" {
			u := fmt.Sprintf("/api/grades/%d/cropped-diagram", g.ID)
			g.CroppedDiagramURL = &u
		}
		g.AIDraftScore = round1(g.AIDraftScore)
		if finalScore.Valid {
			g.FinalScore = round1(finalScore.Float64)
		} else {
			g.FinalScore = g.AIDraftScore
		}
		g.NeedsAttention = needsAttnInt != 0
		g.TeacherAdjusted = adjustedInt != 0
		if pageIdx.Valid {
			v := int(pageIdx.Int64)
			g.QuestionPageIndex = &v
		}
		items[idx].QuestionGrades = append(items[idx].QuestionGrades, g)
	}
	return items, gRows.Err()
}

type confirmQuestionScore struct {
	QuestionID         int64                  `json:"question_id"`
	FinalScore         float64                `json:"final_score"`
	ChecklistStateJSON *[]model.ChecklistItem `json:"checklist_state_json,omitempty"`
}

type confirmSubmissionRequest struct {
	QuestionScores []confirmQuestionScore `json:"question_scores"`
	TeacherComment string                 `json:"teacher_comment"`
}

func (s *Server) handleConfirmSubmission(w http.ResponseWriter, r *http.Request) {
	user := currentUser(r)
	subID, err := parsePathID(r, "submission_id")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	assignmentID, status, msg := s.findSubmissionParentAssignment(subID, user.ID)
	if status != 0 {
		writeError(w, status, msg)
		return
	}
	var req confirmSubmissionRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	// 持有答卷级复测互斥锁：同时阻断作业级批量批改/复测以及同答卷的单份/单题复测并发写入
	if !service.TryStartSubmissionRegrade(assignmentID, subID) {
		writeError(w, http.StatusConflict, "该任务或答卷正在批改/复测中，请等待完成后再终审确认")
		return
	}
	defer service.FinishSubmissionRegrade(assignmentID, subID)

	tx, err := s.db.BeginTx(r.Context(), nil)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "开启事务失败")
		return
	}
	defer func() { _ = tx.Rollback() }()

	var reviewStatus string
	if err := tx.QueryRow(`SELECT review_status FROM submissions WHERE id = ?`, subID).Scan(&reviewStatus); err != nil {
		writeError(w, http.StatusNotFound, "学生提交不存在")
		return
	}
	if reviewStatus == model.StatusPendingOCR || reviewStatus == model.StatusOCRFailed {
		writeError(w, http.StatusBadRequest, "答卷尚未完成有效 OCR 初评，无法终审确认")
		return
	}

	// 校验该答卷是否已覆盖当前作业的全部题目（防止增题后漏评新题即通过终审门禁）
	var totalQuestions int
	if err := tx.QueryRow(`SELECT COUNT(1) FROM assignment_questions WHERE assignment_id = ?`, assignmentID).Scan(&totalQuestions); err == nil && totalQuestions > 0 {
		var gradedQuestions int
		if err := tx.QueryRow(
			`SELECT COUNT(DISTINCT g.question_id)
			   FROM submission_question_grades g
			   JOIN assignment_questions q ON q.id = g.question_id
			  WHERE g.submission_id = ? AND q.assignment_id = ?`,
			subID, assignmentID,
		).Scan(&gradedQuestions); err == nil && gradedQuestions < totalQuestions {
			writeError(w, http.StatusConflict, fmt.Sprintf("该答卷缺少 %d 道新增题目的评分记录，请先执行 AI 复测补全后再终审确认", totalQuestions-gradedQuestions))
			return
		}
	}

	// 在同一事务内读取分题评分与满分上限，避免跨事务 TOCTOU 竞争
	type gradeMeta struct {
		gradeID      int64
		questionID   int64
		maxScore     float64
		aiDraftScore float64
		finalScore   *float64
	}
	rows, err := tx.Query(
		`SELECT g.id, g.question_id, q.max_score, g.ai_draft_score, g.final_score
		   FROM submission_question_grades g
		   JOIN assignment_questions q ON q.id = g.question_id
		  WHERE g.submission_id = ?`,
		subID,
	)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "查询分题评分失败")
		return
	}
	gradeByQ := make(map[int64]*gradeMeta)
	for rows.Next() {
		var gm gradeMeta
		var fs sql.NullFloat64
		if err := rows.Scan(&gm.gradeID, &gm.questionID, &gm.maxScore, &gm.aiDraftScore, &fs); err == nil {
			if fs.Valid {
				v := fs.Float64
				gm.finalScore = &v
			}
			gradeByQ[gm.questionID] = &gm
		}
	}
	_ = rows.Close()

	// Validate all incoming scores before mutating DB.
	for _, item := range req.QuestionScores {
		gm, exists := gradeByQ[item.QuestionID]
		if !exists {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("题目 %d 不属于当前答卷", item.QuestionID))
			return
		}
		if math.IsNaN(item.FinalScore) || math.IsInf(item.FinalScore, 0) {
			writeError(w, http.StatusBadRequest, "分数必须为有效数值")
			return
		}
		if item.FinalScore < 0 || item.FinalScore > gm.maxScore+1e-9 {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("题目 %d 分数 %.1f 超出允许范围 [0, %.1f]", item.QuestionID, item.FinalScore, gm.maxScore))
			return
		}
	}

	updatedQs := make(map[int64]float64, len(req.QuestionScores))
	for _, item := range req.QuestionScores {
		gm := gradeByQ[item.QuestionID]
		score := round1(item.FinalScore)
		if score > gm.maxScore {
			score = gm.maxScore
		}
		adjusted := 0
		if math.Abs(score-gm.aiDraftScore) > 1e-6 {
			adjusted = 1
		}
		var execRes sql.Result
		if item.ChecklistStateJSON != nil {
			cl := *item.ChecklistStateJSON
			if cl == nil {
				cl = []model.ChecklistItem{}
			}
			clBytes, _ := json.Marshal(cl)
			execRes, err = tx.Exec(
				`UPDATE submission_question_grades
				    SET final_score = ?, teacher_adjusted = ?, checklist_state_json = ?
				  WHERE id = ?`,
				score, adjusted, string(clBytes), gm.gradeID,
			)
		} else {
			execRes, err = tx.Exec(
				`UPDATE submission_question_grades
				    SET final_score = ?, teacher_adjusted = ?
				  WHERE id = ?`,
				score, adjusted, gm.gradeID,
			)
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, "更新分题终审分失败")
			return
		}
		if affected, _ := execRes.RowsAffected(); affected == 0 {
			writeError(w, http.StatusConflict, "答卷评分记录已发生并发变更，请刷新后重试")
			return
		}
		updatedQs[item.QuestionID] = score
	}

	// Fill any untouched grades with their existing final_score or ai_draft_score and compute total.
	finalTotal := 0.0
	for qid, gm := range gradeByQ {
		if sc, ok := updatedQs[qid]; ok {
			finalTotal += sc
			continue
		}
		sc := gm.aiDraftScore
		if gm.finalScore != nil {
			sc = *gm.finalScore
		}
		if math.IsNaN(sc) || math.IsInf(sc, 0) || sc < 0 || sc > gm.maxScore+1e-9 {
			writeError(w, http.StatusConflict, "存在超出当前题目满分上限的旧分记录，请重新核分或复测后再终审")
			return
		}
		if gm.finalScore == nil {
			execRes, err := tx.Exec(
				`UPDATE submission_question_grades SET final_score = ? WHERE id = ?`,
				sc, gm.gradeID,
			)
			if err != nil {
				writeError(w, http.StatusInternalServerError, "补全未修改题终审分失败")
				return
			}
			if affected, _ := execRes.RowsAffected(); affected == 0 {
				writeError(w, http.StatusConflict, "答卷评分记录已发生并发变更，请刷新后重试")
				return
			}
		}
		finalTotal += sc
	}
	finalTotal = round1(finalTotal)

	_, err = tx.Exec(
		`UPDATE submissions
		    SET final_total = ?, teacher_comment = ?, review_status = ?, confirmed_at = CURRENT_TIMESTAMP
		  WHERE id = ?`,
		finalTotal, req.TeacherComment, model.StatusTeacherConfirmed, subID,
	)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "更新答卷终审状态失败")
		return
	}

	if err := tx.Commit(); err != nil {
		writeError(w, http.StatusInternalServerError, "提交终审确认失败")
		return
	}

	detail, err := s.buildSubmissionDetail(subID)
	if err != nil || detail == nil {
		writeError(w, http.StatusInternalServerError, "读取答卷详情失败")
		return
	}
	sum, err := s.buildAssignmentSummary(assignmentID)
	if err != nil || sum == nil {
		writeError(w, http.StatusInternalServerError, "读取作业摘要失败")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"submission": detail,
		"summary":    sum,
	})
}

type regradeGradeRequest struct {
	PageIndex int  `json:"page_index"`
	ForceOCR  bool `json:"force_ocr"`
}

func (s *Server) handleRegradeGrade(w http.ResponseWriter, r *http.Request) {
	user := currentUser(r)
	subID, err := parsePathID(r, "submission_id")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	gid, err := parsePathID(r, "grade_id")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	assignmentID, status, msg := s.findSubmissionParentAssignment(subID, user.ID)
	if status != 0 {
		writeError(w, status, msg)
		return
	}
	var req regradeGradeRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.PageIndex < 0 {
		writeError(w, http.StatusBadRequest, "page_index 不能为负数")
		return
	}
	if !service.TryStartSubmissionRegrade(assignmentID, subID) {
		writeError(w, http.StatusConflict, "该任务或答卷正在批改/复测中，请稍候重试")
		return
	}
	defer service.FinishSubmissionRegrade(assignmentID, subID)

	var gradeSubID int64
	if err := s.db.QueryRow(
		`SELECT submission_id FROM submission_question_grades WHERE id = ?`, gid,
	).Scan(&gradeSubID); err != nil || gradeSubID != subID {
		writeError(w, http.StatusNotFound, "未找到该答卷对应的题目评分记录")
		return
	}
	var sub model.Submission
	err = s.db.QueryRow(
		`SELECT id, assignment_id, student_no, review_status FROM submissions WHERE id = ?`, subID,
	).Scan(&sub.ID, &sub.AssignmentID, &sub.StudentNo, &sub.ReviewStatus)
	if err != nil {
		writeError(w, http.StatusNotFound, "未找到提交记录")
		return
	}
	if sub.ReviewStatus == model.StatusPendingOCR || sub.ReviewStatus == model.StatusOCRFailed {
		writeError(w, http.StatusConflict, "该答卷尚未完成整份 OCR 初评，请先执行整份 AI 复测后再逐题改判")
		return
	}
	rt := s.loadRuntimeSettings(true)
	if err := service.RegradeGradePageWithOptions(r.Context(), s.db, s.cfg, s.storageDir, sub, gid, req.PageIndex, &rt, req.ForceOCR); err != nil {
		if errors.Is(err, service.ErrPageIndexOutOfRange) {
			writeError(w, http.StatusBadRequest, "指定答卷页码超出范围")
			return
		}
		var ocrErr *service.OCRError
		if errors.As(err, &ocrErr) && ocrErr.HTTPStatus >= 400 && ocrErr.HTTPStatus < 600 {
			writeError(w, ocrErr.HTTPStatus, ocrErr.Message)
			return
		}
		writeError(w, http.StatusInternalServerError, "改判失败："+err.Error())
		return
	}
	detail, err := s.buildSubmissionDetail(subID)
	if err != nil || detail == nil {
		writeError(w, http.StatusInternalServerError, "读取提交详情失败")
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

// handleRegradeSubmission 一键 AI 复测（单份）：按最新题目要求重判当前提交全部题目。
func (s *Server) handleRegradeSubmission(w http.ResponseWriter, r *http.Request) {
	user := currentUser(r)
	subID, err := parsePathID(r, "submission_id")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	assignmentID, status, msg := s.findSubmissionParentAssignment(subID, user.ID)
	if status != 0 {
		writeError(w, status, msg)
		return
	}
	var req struct {
		ForceOCR bool `json:"force_ocr"`
	}
	if r.Body != nil {
		raw, _ := io.ReadAll(io.LimitReader(r.Body, 16*1024))
		if len(strings.TrimSpace(string(raw))) > 0 {
			if err := json.Unmarshal(raw, &req); err != nil {
				writeError(w, http.StatusBadRequest, "请求参数解析失败")
				return
			}
		}
	}
	if !service.TryStartSubmissionRegrade(assignmentID, subID) {
		writeError(w, http.StatusConflict, "该任务或答卷正在批改/复测中，请稍候重试")
		return
	}
	defer service.FinishSubmissionRegrade(assignmentID, subID)
	rt := s.loadRuntimeSettings(true)
	if err := service.RegradeSubmissionWithLockHeld(r.Context(), s.db, s.cfg, s.storageDir, assignmentID, subID, &rt, req.ForceOCR); err != nil {
		var ocrErr *service.OCRError
		if errors.As(err, &ocrErr) && ocrErr.HTTPStatus >= 400 && ocrErr.HTTPStatus < 600 {
			writeError(w, ocrErr.HTTPStatus, ocrErr.Message)
			return
		}
		writeError(w, http.StatusBadGateway, "复测失败："+err.Error())
		return
	}
	detail, err := s.buildSubmissionDetail(subID)
	if err != nil || detail == nil {
		writeError(w, http.StatusInternalServerError, "读取提交详情失败")
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

func (s *Server) handleAnalytics(w http.ResponseWriter, r *http.Request) {
	user := currentUser(r)
	assignmentID, err := parsePathID(r, "assignment_id")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if _, status, msg := s.loadOwnedAssignment(assignmentID, user.ID); status != 0 {
		writeError(w, status, msg)
		return
	}

	sum, err := s.buildAssignmentSummary(assignmentID)
	if err != nil || sum == nil {
		writeError(w, http.StatusInternalServerError, "读取作业摘要失败")
		return
	}

	questions, err := s.listQuestionItems(assignmentID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取题目列表失败")
		return
	}

	// Load student rows.
	subRows, err := s.db.Query(
		`SELECT id, student_no, student_name, ai_draft_total, final_total, review_status
		   FROM submissions
		  WHERE assignment_id = ?
		  ORDER BY student_no ASC, id ASC`,
		assignmentID,
	)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "查询答卷学情失败")
		return
	}
	studentRows := make([]AnalyticsStudentRow, 0)
	confirmedSum := 0.0
	confirmedCnt := 0
	for subRows.Next() {
		var sr AnalyticsStudentRow
		var ft sql.NullFloat64
		if err := subRows.Scan(&sr.SubmissionID, &sr.StudentNo, &sr.StudentName, &sr.AIDraftTotal, &ft, &sr.ReviewStatus); err == nil {
			if ft.Valid {
				v := round1(ft.Float64)
				sr.FinalTotal = &v
			}
			sr.AIDraftTotal = round1(sr.AIDraftTotal)
			if sr.ReviewStatus == model.StatusTeacherConfirmed && sr.FinalTotal != nil {
				confirmedSum += *sr.FinalTotal
				confirmedCnt++
			}
			studentRows = append(studentRows, sr)
		}
	}
	_ = subRows.Close()

	confirmedAvg := 0.0
	if confirmedCnt > 0 {
		confirmedAvg = round2(confirmedSum / float64(confirmedCnt))
	}

	// 支持按 scope=confirmed（仅已终审，与终审均分口径一致）或 scope=all（默认：全部已评，排除待初评/OCR失败）聚合分题均分与失分采分点。
	scopeParam := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("scope")))
	statsScope := "all"
	gradeQuery := `SELECT g.question_id, COALESCE(g.final_score, g.ai_draft_score), g.verifier_diff_json, g.needs_attention, g.teacher_adjusted
		   FROM submission_question_grades g
		   JOIN submissions sub ON sub.id = g.submission_id
		  WHERE sub.assignment_id = ? AND sub.review_status IN ('ai_draft', 'teacher_confirmed')`
	if scopeParam == "confirmed" {
		statsScope = "confirmed"
		gradeQuery = `SELECT g.question_id, COALESCE(g.final_score, g.ai_draft_score), g.verifier_diff_json, g.needs_attention, g.teacher_adjusted
		   FROM submission_question_grades g
		   JOIN submissions sub ON sub.id = g.submission_id
		  WHERE sub.assignment_id = ? AND sub.review_status = 'teacher_confirmed'`
	}

	type pointAgg struct {
		miss  int
		total int
	}
	type diffScorePoints struct {
		ScorePoints []struct {
			Label  string `json:"label"`
			Status string `json:"status"`
		} `json:"score_points"`
		ErrorTags              []string `json:"error_tags"`
		PluginID               string   `json:"plugin_id"`
		PipelineStage          string   `json:"pipeline_stage"`
		VerifierFallbackReason string   `json:"verifier_fallback_reason"`
		AnalysisProfile        *struct {
			Mode                   string `json:"mode"`
			PipelineStage          string `json:"pipeline_stage"`
			ExtractionStage        string `json:"extraction_stage"`
			VerifierFallbackReason string `json:"verifier_fallback_reason"`
		} `json:"analysis_profile"`
	}

	// 建立题目能力分级映射，便于流水线阶段兜底归类
	qTierByID := make(map[int64]string, len(questions))
	for _, q := range questions {
		qTierByID[q.ID] = q.CapabilityTier
	}

	qSum := make(map[int64]float64, len(questions))
	qCnt := make(map[int64]int, len(questions))
	qNeedsAttn := make(map[int64]int, len(questions))
	qTeacherAdj := make(map[int64]int, len(questions))
	qPointMap := make(map[int64]map[string]*pointAgg, len(questions))
	qErrorTagMap := make(map[int64]map[string]int, len(questions))

	// 批改流水线阶段与降级原因统计
	stageCounts := map[string]int{
		"stage1_regex":        0,
		"stage2_llm_extract":  0,
		"stage3_llm_fallback": 0,
		"direct_llm":          0,
		"l3_visual":           0,
	}
	fallbackReasonCounts := make(map[string]int)
	totalGradedRecords := 0
	verifierHitCount := 0
	fallbackCount := 0

	gRows, err := s.db.Query(gradeQuery, assignmentID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "查询分题批改记录失败")
		return
	}
	defer gRows.Close()

	for gRows.Next() {
		var qid int64
		var sc float64
		var diffRaw sql.NullString
		var needsAttnInt, teacherAdjInt int
		if scanErr := gRows.Scan(&qid, &sc, &diffRaw, &needsAttnInt, &teacherAdjInt); scanErr != nil {
			writeError(w, http.StatusInternalServerError, "读取分题批改记录失败")
			return
		}
		qSum[qid] += sc
		qCnt[qid]++
		totalGradedRecords++
		if needsAttnInt != 0 {
			qNeedsAttn[qid]++
		}
		if teacherAdjInt != 0 {
			qTeacherAdj[qid]++
		}

		var parsed diffScorePoints
		parsedOK := false
		if diffRaw.Valid && strings.TrimSpace(diffRaw.String) != "" {
			if json.Unmarshal([]byte(diffRaw.String), &parsed) == nil {
				parsedOK = true
				if len(parsed.ScorePoints) > 0 {
					pm := qPointMap[qid]
					if pm == nil {
						pm = make(map[string]*pointAgg)
						qPointMap[qid] = pm
					}
					for _, sp := range parsed.ScorePoints {
						lbl := strings.TrimSpace(sp.Label)
						if lbl == "" {
							continue
						}
						agg := pm[lbl]
						if agg == nil {
							agg = &pointAgg{}
							pm[lbl] = agg
						}
						agg.total++
						st := strings.ToLower(strings.TrimSpace(sp.Status))
						if st == "miss" || st == "partial" {
							agg.miss++
						}
					}
				}
				if len(parsed.ErrorTags) > 0 {
					tm := qErrorTagMap[qid]
					if tm == nil {
						tm = make(map[string]int)
						qErrorTagMap[qid] = tm
					}
					for _, rawTag := range parsed.ErrorTags {
						tag := strings.TrimSpace(rawTag)
						if tag == "" {
							continue
						}
						tm[tag]++
					}
				}
			}
		}

		// 归类本条评分记录的流水线阶段与降级原因
		fallbackReason := ""
		stage := ""
		if parsedOK {
			fallbackReason = strings.TrimSpace(parsed.VerifierFallbackReason)
			if fallbackReason == "" && parsed.AnalysisProfile != nil {
				fallbackReason = strings.TrimSpace(parsed.AnalysisProfile.VerifierFallbackReason)
			}
			if parsed.AnalysisProfile != nil && strings.TrimSpace(parsed.AnalysisProfile.PipelineStage) != "" {
				stage = strings.ToLower(strings.TrimSpace(parsed.AnalysisProfile.PipelineStage))
			} else if strings.TrimSpace(parsed.PipelineStage) != "" {
				stage = strings.ToLower(strings.TrimSpace(parsed.PipelineStage))
			}
		}
		if _, known := stageCounts[stage]; !known {
			// 按真实运行特征回推阶段，兼容历史批次批改记录
			mode := ""
			extractStage := ""
			if parsedOK && parsed.AnalysisProfile != nil {
				mode = strings.ToLower(strings.TrimSpace(parsed.AnalysisProfile.Mode))
				extractStage = strings.ToLower(strings.TrimSpace(parsed.AnalysisProfile.ExtractionStage))
			}
			switch {
			case fallbackReason != "":
				stage = "stage3_llm_fallback"
			case mode == "diagram_visual_check" || qTierByID[qid] == model.TierL3CircuitDrawing:
				stage = "l3_visual"
			case (parsedOK && strings.TrimSpace(parsed.PluginID) != "") ||
				mode == "deterministic_verifier" || mode == "hybrid_extract_verify":
				if extractStage == "llm" || extractStage == "stage2_llm_extract" {
					stage = "stage2_llm_extract"
				} else {
					stage = "stage1_regex"
				}
			default:
				stage = "direct_llm"
			}
		}
		stageCounts[stage]++
		if stage == "stage1_regex" || stage == "stage2_llm_extract" {
			verifierHitCount++
		}
		if stage == "stage3_llm_fallback" || fallbackReason != "" {
			fallbackCount++
			reasonKey := fallbackReason
			if reasonKey == "" {
				reasonKey = "未记录具体降级原因"
			}
			fallbackReasonCounts[reasonKey]++
		}
	}
	if err := gRows.Err(); err != nil {
		writeError(w, http.StatusInternalServerError, "遍历分题批改记录失败")
		return
	}

	// 构建带频次与占比的 Top 错因统计辅助函数
	buildErrorTagStats := func(counts map[string]int, denom int, limit int) ([]string, []ErrorTagStat) {
		if len(counts) == 0 {
			return []string{}, nil
		}
		type tagFreq struct {
			tag string
			cnt int
		}
		freqs := make([]tagFreq, 0, len(counts))
		for tag, cnt := range counts {
			if cnt > 0 {
				freqs = append(freqs, tagFreq{tag: tag, cnt: cnt})
			}
		}
		sort.Slice(freqs, func(i, j int) bool {
			if freqs[i].cnt != freqs[j].cnt {
				return freqs[i].cnt > freqs[j].cnt
			}
			return freqs[i].tag < freqs[j].tag
		})
		if limit > 0 && len(freqs) > limit {
			freqs = freqs[:limit]
		}
		names := make([]string, 0, len(freqs))
		stats := make([]ErrorTagStat, 0, len(freqs))
		for _, item := range freqs {
			names = append(names, item.tag)
			ratePct := 0.0
			if denom > 0 {
				ratePct = round1(float64(item.cnt) * 100.0 / float64(denom))
				if ratePct > 100.0 {
					ratePct = 100.0
				}
			}
			stats = append(stats, ErrorTagStat{
				Tag:     item.tag,
				Count:   item.cnt,
				RatePct: ratePct,
			})
		}
		return names, stats
	}

	qStats := make([]AnalyticsQuestionRow, 0, len(questions))
	overallEarnedSum := 0.0
	overallPossibleSum := 0.0
	for _, q := range questions {
		cnt := qCnt[q.ID]
		avg := 0.0
		rate := 0.0
		advice := "暂无已评数据"

		// 聚合本题高频失分采分点（按失分次数降序取前 3 项）
		var topMissed []AnalyticsMissedPoint
		if pm := qPointMap[q.ID]; len(pm) > 0 {
			for lbl, agg := range pm {
				if agg.miss <= 0 || agg.total <= 0 {
					continue
				}
				topMissed = append(topMissed, AnalyticsMissedPoint{
					Label:       lbl,
					MissCount:   agg.miss,
					TotalCount:  agg.total,
					MissRatePct: round1(float64(agg.miss) * 100.0 / float64(agg.total)),
				})
			}
			sort.Slice(topMissed, func(i, j int) bool {
				if topMissed[i].MissCount != topMissed[j].MissCount {
					return topMissed[i].MissCount > topMissed[j].MissCount
				}
				if topMissed[i].MissRatePct != topMissed[j].MissRatePct {
					return topMissed[i].MissRatePct > topMissed[j].MissRatePct
				}
				return topMissed[i].Label < topMissed[j].Label
			})
			if len(topMissed) > 3 {
				topMissed = topMissed[:3]
			}
		}

		if cnt > 0 {
			avg = qSum[q.ID] / float64(cnt)
			if q.MaxScore > 0 {
				rate = (avg / q.MaxScore) * 100.0
				overallEarnedSum += qSum[q.ID]
				overallPossibleSum += q.MaxScore * float64(cnt)
			}
			advice = "掌握良好"
			if rate < 70.0 {
				advice = "重点板书精讲"
			} else if rate < 85.0 {
				advice = "易错点辨析"
			}
			if rate < 85.0 && len(topMissed) > 0 {
				advice = fmt.Sprintf("%s（高频失分：%s）", advice, topMissed[0].Label)
			}
		}
		// 调用统一计组题型分类器计算本题细分题型，同时保留第 40 轮新增 2 类显式标记
		coCls := service.ClassifyCOQuestion(&model.AssignmentQuestion{
			ID:             q.ID,
			AssignmentID:   q.AssignmentID,
			OrderIndex:     q.OrderIndex,
			QuestionNo:     q.QuestionNo,
			Title:          q.Title,
			CapabilityTier: q.CapabilityTier,
			MaxScore:       q.MaxScore,
			VerifierPlugin: q.VerifierPlugin,
			VerifierParams: q.VerifierParamsJSON,
			ChecklistItems: q.ChecklistItemsJSON,
			RubricFlags:    q.RubricFlagsJSON,
			CustomPrompt:   q.CustomPrompt,
			StandardAnswer: q.StandardAnswer,
		})
		resolvedCOType := string(coCls.QuestionType)
		if rawFlag, ok := q.RubricFlagsJSON["co_question_type"].(string); ok {
			if parsedCO, valid := parseSupportedCOQuestionType(rawFlag); valid {
				resolvedCOType = parsedCO
			}
		}
		qTopTagNames, qErrorTagStats := buildErrorTagStats(qErrorTagMap[q.ID], cnt, 5)
		qStats = append(qStats, AnalyticsQuestionRow{
			QuestionID:           q.ID,
			QuestionNo:           q.QuestionNo,
			Title:                q.Title,
			CapabilityTier:       q.CapabilityTier,
			COQuestionType:       resolvedCOType,
			VerifierPlugin:       q.VerifierPlugin,
			MaxScore:             q.MaxScore,
			GradedCount:          cnt,
			AvgScore:             round2(avg),
			ScoreRatePct:         round1(rate),
			NeedsAttentionCount:  qNeedsAttn[q.ID],
			TeacherAdjustedCount: qTeacherAdj[q.ID],
			TopMissedPoints:      topMissed,
			TopErrorTags:         qTopTagNames,
			ErrorTagStats:        qErrorTagStats,
			Advice:               advice,
		})
	}

	// 按计组能力分级聚合题型分布与加权平均得分率（按总满分加权）
	type tierAgg struct {
		questionCount int
		gradedQCount  int
		earnedSum     float64
		possibleSum   float64
		weakCount     int
	}
	tierBuckets := make(map[string]*tierAgg)
	for _, qs := range qStats {
		b := tierBuckets[qs.CapabilityTier]
		if b == nil {
			b = &tierAgg{}
			tierBuckets[qs.CapabilityTier] = b
		}
		b.questionCount++
		if qs.GradedCount > 0 {
			b.gradedQCount++
			b.earnedSum += qSum[qs.QuestionID]
			b.possibleSum += qs.MaxScore * float64(qs.GradedCount)
			if qs.ScoreRatePct < 70.0 {
				b.weakCount++
			}
		}
	}
	canonicalTiers := []string{
		model.TierL1Text,
		model.TierL1DiagramCalc,
		model.TierL2BinaryVertical,
		model.TierL3CircuitDrawing,
	}
	seenTier := make(map[string]struct{}, len(canonicalTiers))
	var tierOrder []string
	for _, t := range canonicalTiers {
		if _, ok := tierBuckets[t]; ok {
			tierOrder = append(tierOrder, t)
			seenTier[t] = struct{}{}
		}
	}
	var extraTiers []string
	for t := range tierBuckets {
		if _, ok := seenTier[t]; !ok {
			extraTiers = append(extraTiers, t)
		}
	}
	sort.Strings(extraTiers)
	tierOrder = append(tierOrder, extraTiers...)

	coTierStats := make([]AnalyticsTierStat, 0, len(tierOrder))
	for _, t := range tierOrder {
		b := tierBuckets[t]
		avgRate := 0.0
		if b.possibleSum > 0 {
			avgRate = round1((b.earnedSum / b.possibleSum) * 100.0)
		}
		coTierStats = append(coTierStats, AnalyticsTierStat{
			CapabilityTier:      t,
			QuestionCount:       b.questionCount,
			GradedQuestionCount: b.gradedQCount,
			AvgScoreRatePct:     avgRate,
			WeakCount:           b.weakCount,
		})
	}

	// 按 14 类计组细分题型聚合题量、已评题数、加权得分率、薄弱题数与高频错因标签统计
	type coTypeAgg struct {
		questionCount     int
		gradedQCount      int
		gradedRecordCount int
		earnedSum         float64
		possibleSum       float64
		weakQuestionCount int
		errorTagCounts    map[string]int
	}
	coTypeBuckets := make(map[string]*coTypeAgg)
	for _, qs := range qStats {
		ct := qs.COQuestionType
		if ct == "" {
			ct = string(service.COTypeGeneral)
		}
		b := coTypeBuckets[ct]
		if b == nil {
			b = &coTypeAgg{errorTagCounts: make(map[string]int)}
			coTypeBuckets[ct] = b
		}
		b.questionCount++
		if qs.GradedCount > 0 {
			b.gradedQCount++
			b.gradedRecordCount += qs.GradedCount
			b.earnedSum += qSum[qs.QuestionID]
			b.possibleSum += qs.MaxScore * float64(qs.GradedCount)
			if qs.ScoreRatePct < 70.0 {
				b.weakQuestionCount++
			}
		}
		for tag, cnt := range qErrorTagMap[qs.QuestionID] {
			b.errorTagCounts[tag] += cnt
		}
	}
	canonicalCOTypes := []string{
		string(service.COTypeBinaryVertical),
		string(service.COTypeIEEE754Float),
		string(service.COTypeCacheDirectMap),
		string(service.COTypeCacheSetAssoc),
		string(service.COTypeMemoryExpansion),
		"virtual_memory",
		string(service.COTypePipelineHazard),
		string(service.COTypeHammingECC),
		string(service.COTypeISAAddressing),
		string(service.COTypeDatapathControl),
		"io_dma_interrupt",
		string(service.COTypeConceptCompare),
		string(service.COTypeCircuitTiming),
		string(service.COTypeGeneral),
	}
	seenCOType := make(map[string]struct{}, len(canonicalCOTypes))
	var coTypeOrder []string
	for _, ct := range canonicalCOTypes {
		if _, ok := coTypeBuckets[ct]; ok {
			coTypeOrder = append(coTypeOrder, ct)
			seenCOType[ct] = struct{}{}
		}
	}
	var extraCOTypes []string
	for ct := range coTypeBuckets {
		if _, ok := seenCOType[ct]; !ok {
			extraCOTypes = append(extraCOTypes, ct)
		}
	}
	sort.Strings(extraCOTypes)
	coTypeOrder = append(coTypeOrder, extraCOTypes...)

	coTypeStats := make([]AnalyticsCOTypeStat, 0, len(coTypeOrder))
	for _, ct := range coTypeOrder {
		b := coTypeBuckets[ct]
		avgRate := 0.0
		if b.possibleSum > 0 {
			avgRate = round1((b.earnedSum / b.possibleSum) * 100.0)
		}
		topTags, errorTagStats := buildErrorTagStats(b.errorTagCounts, b.gradedRecordCount, 5)
		if len(topTags) > 3 {
			topTags = topTags[:3]
		}
		coTypeStats = append(coTypeStats, AnalyticsCOTypeStat{
			COQuestionType:      ct,
			QuestionCount:       b.questionCount,
			GradedQuestionCount: b.gradedQCount,
			AvgScoreRatePct:     avgRate,
			WeakQuestionCount:   b.weakQuestionCount,
			TopErrorTags:        topTags,
			ErrorTagStats:       errorTagStats,
		})
	}

	// 组装批改流水线健康度统计
	topFallbacks := make([]AnalyticsPipelineFallbackReason, 0, len(fallbackReasonCounts))
	for reason, cnt := range fallbackReasonCounts {
		topFallbacks = append(topFallbacks, AnalyticsPipelineFallbackReason{
			Reason: reason,
			Count:  cnt,
		})
	}
	sort.Slice(topFallbacks, func(i, j int) bool {
		if topFallbacks[i].Count != topFallbacks[j].Count {
			return topFallbacks[i].Count > topFallbacks[j].Count
		}
		return topFallbacks[i].Reason < topFallbacks[j].Reason
	})
	if len(topFallbacks) > 5 {
		topFallbacks = topFallbacks[:5]
	}

	hitRatePct := 0.0
	fallbackRatePct := 0.0
	if totalGradedRecords > 0 {
		hitRatePct = round1(float64(verifierHitCount) * 100.0 / float64(totalGradedRecords))
		fallbackRatePct = round1(float64(fallbackCount) * 100.0 / float64(totalGradedRecords))
	}
	overallAvgScoreRatePct := 0.0
	if overallPossibleSum > 0 {
		overallAvgScoreRatePct = round1((overallEarnedSum / overallPossibleSum) * 100.0)
	}

	pipelineStats := &AnalyticsPipelineStats{
		TotalGradedCount:   totalGradedRecords,
		VerifierHitCount:   verifierHitCount,
		VerifierHitRatePct: hitRatePct,
		FallbackCount:      fallbackCount,
		FallbackRatePct:    fallbackRatePct,
		StageCounts:        stageCounts,
		TopFallbackReasons: topFallbacks,
	}

	writeJSON(w, http.StatusOK, AnalyticsResponse{
		Summary:           *sum,
		ConfirmedAvgScore: confirmedAvg,
		AvgScoreRatePct:   overallAvgScoreRatePct,
		StatsScope:        statsScope,
		QuestionStats:     qStats,
		StudentRows:       studentRows,
		COTierStats:       coTierStats,
		COTypeStats:       coTypeStats,
		PipelineStats:     pipelineStats,
	})
}

func (s *Server) handleExportExcel(w http.ResponseWriter, r *http.Request) {
	user := currentUser(r)
	assignmentID, err := parsePathID(r, "assignment_id")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if _, status, msg := s.loadOwnedAssignment(assignmentID, user.ID); status != 0 {
		writeError(w, status, msg)
		return
	}

	officialParam := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("official")))
	official := officialParam == "true" || officialParam == "1"

	xlsxBytes, filename, err := service.ExportAssignmentExcel(s.db, assignmentID, official)
	if err != nil {
		if errors.Is(err, service.ErrReviewGateLocked) {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	asciiFallback := sanitizeASCIIFilename(filename)
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"; filename*=UTF-8''%s`, asciiFallback, url.PathEscape(filename)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(xlsxBytes)
}

// sanitizeASCIIFilename 生成符合 RFC 6266 的纯 ASCII 回退文件名，过滤双引号、控制字符与非 ASCII 字节。
func sanitizeASCIIFilename(name string) string {
	var b strings.Builder
	b.Grow(len(name))
	for _, r := range name {
		if r >= 0x20 && r <= 0x7e && r != '"' && r != '\\' && r != ';' {
			b.WriteRune(r)
		}
	}
	res := strings.TrimSpace(b.String())
	if res == "" || res == ".xlsx" || strings.HasPrefix(res, ".") {
		return "smartgrader_export.xlsx"
	}
	return res
}

// Submission & ImageAsset DB helpers

func (s *Server) userOwnsImageAsset(assetID, userID int64) (bool, error) {
	var ownersRaw string
	err := s.db.QueryRow(`SELECT allowed_owner_ids_json FROM image_assets WHERE id = ?`, assetID).Scan(&ownersRaw)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var owners []int64
	_ = json.Unmarshal([]byte(ownersRaw), &owners)
	return containsInt64(owners, userID), nil
}

func (s *Server) findSubmissionParentAssignment(subID, userID int64) (int64, int, string) {
	var assignmentID int64
	var ownerID sql.NullInt64
	err := s.db.QueryRow(
		`SELECT s.assignment_id, a.owner_id
		   FROM submissions s
		   JOIN assignments a ON a.id = s.assignment_id
		  WHERE s.id = ?`,
		subID,
	).Scan(&assignmentID, &ownerID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, http.StatusNotFound, "学生提交不存在"
	}
	if err != nil {
		return 0, http.StatusInternalServerError, "查询学生提交失败"
	}
	if !ownerID.Valid || ownerID.Int64 != userID {
		return 0, http.StatusForbidden, "无权操作该学生提交"
	}
	return assignmentID, 0, ""
}

func (s *Server) buildSubmissionDetail(subID int64) (*SubmissionDetail, error) {
	var d SubmissionDetail
	var pagesRaw, tagsRaw string
	var finalTotal sql.NullFloat64
	err := s.db.QueryRow(
		`SELECT id, assignment_id, student_no, student_name, page_image_ids_json,
		        review_status, priority_score, priority_tags_json, ai_draft_total,
		        final_total, teacher_comment
		   FROM submissions WHERE id = ?`,
		subID,
	).Scan(
		&d.ID, &d.AssignmentID, &d.StudentNo, &d.StudentName, &pagesRaw,
		&d.ReviewStatus, &d.PriorityScore, &tagsRaw, &d.AIDraftTotal,
		&finalTotal, &d.TeacherComment,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	d.AIDraftTotal = round1(d.AIDraftTotal)
	if finalTotal.Valid {
		v := round1(finalTotal.Float64)
		d.FinalTotal = &v
	}

	var pageIDs []int64
	_ = json.Unmarshal([]byte(pagesRaw), &pageIDs)
	d.Pages = make([]PageRef, 0, len(pageIDs))
	for _, pid := range pageIDs {
		d.Pages = append(d.Pages, PageRef{
			AssetID:    pid,
			PreviewURL: fmt.Sprintf("/api/images/%d/preview", pid),
			ArchiveURL: fmt.Sprintf("/api/images/%d/archive", pid),
			ThumbURL:   fmt.Sprintf("/api/images/%d/thumb", pid),
		})
	}

	d.PriorityTags = []string{}
	_ = json.Unmarshal([]byte(tagsRaw), &d.PriorityTags)

	rows, err := s.db.Query(
		`SELECT g.id, g.question_id, q.question_no, q.title, q.capability_tier,
		        q.max_score, q.reference_image_id, g.extracted_content_json,
		        g.verifier_diff_json, g.checklist_state_json, g.cropped_diagram_path,
		        g.ai_draft_score, g.final_score, g.needs_attention,
		        g.attention_reason, g.feedback, g.teacher_adjusted, g.question_page_index
		   FROM submission_question_grades g
		   JOIN assignment_questions q ON q.id = g.question_id
		  WHERE g.submission_id = ?
		  ORDER BY q.order_index ASC, q.id ASC`,
		subID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	d.QuestionGrades = make([]SubmissionQuestionGradeItem, 0)
	for rows.Next() {
		var g SubmissionQuestionGradeItem
		var refID sql.NullInt64
		var extractedRaw, diffRaw, checklistRaw string
		var croppedPath sql.NullString
		var finalScore sql.NullFloat64
		var needsAttnInt, adjustedInt int
		var pageIdx sql.NullInt64
		if err := rows.Scan(
			&g.ID, &g.QuestionID, &g.QuestionNo, &g.QuestionTitle, &g.CapabilityTier,
			&g.MaxScore, &refID, &extractedRaw, &diffRaw, &checklistRaw, &croppedPath,
			&g.AIDraftScore, &finalScore, &needsAttnInt,
			&g.AttentionReason, &g.Feedback, &adjustedInt, &pageIdx,
		); err != nil {
			return nil, err
		}
		if refID.Valid {
			u := fmt.Sprintf("/api/images/%d/preview", refID.Int64)
			g.ReferenceImageURL = &u
		}
		g.ExtractedContentJSON = map[string]any{}
		_ = json.Unmarshal([]byte(extractedRaw), &g.ExtractedContentJSON)
		g.VerifierDiffJSON = map[string]any{}
		_ = json.Unmarshal([]byte(diffRaw), &g.VerifierDiffJSON)
		g.ChecklistStateJSON = []model.ChecklistItem{}
		_ = json.Unmarshal([]byte(checklistRaw), &g.ChecklistStateJSON)
		if croppedPath.Valid && strings.TrimSpace(croppedPath.String) != "" {
			u := fmt.Sprintf("/api/grades/%d/cropped-diagram", g.ID)
			g.CroppedDiagramURL = &u
		}
		g.AIDraftScore = round1(g.AIDraftScore)
		if finalScore.Valid {
			g.FinalScore = round1(finalScore.Float64)
		} else {
			g.FinalScore = g.AIDraftScore
		}
		g.NeedsAttention = needsAttnInt != 0
		g.TeacherAdjusted = adjustedInt != 0
		if pageIdx.Valid {
			v := int(pageIdx.Int64)
			g.QuestionPageIndex = &v
		}
		d.QuestionGrades = append(d.QuestionGrades, g)
	}
	return &d, rows.Err()
}
