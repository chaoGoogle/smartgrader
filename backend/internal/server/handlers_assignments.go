package server

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"strings"

	"smartgrader/backend/internal/model"
	"smartgrader/backend/internal/security"
	"smartgrader/backend/internal/service"
)

// AssignmentSummary matches frontend AssignmentSummary.
type AssignmentSummary struct {
	ID                 int64   `json:"id"`
	Title              string  `json:"title"`
	CourseName         string  `json:"course_name"`
	TotalScore         float64 `json:"total_score"`
	QuestionCount      int     `json:"question_count"`
	RosterCount        int     `json:"roster_count"`
	RosterJSON         []model.RosterEntry `json:"roster_json"`
	SubmittedCount     int     `json:"submitted_count"`
	GradedCount        int     `json:"graded_count"`
	ConfirmedCount     int     `json:"confirmed_count"`
	PendingReviewCount int     `json:"pending_review_count"`
	CanPublishOfficial bool    `json:"can_publish_official"`
}

// QuestionItem matches frontend QuestionItem.
type QuestionItem struct {
	ID                    int64                 `json:"id"`
	AssignmentID          int64                 `json:"assignment_id"`
	OrderIndex            int                   `json:"order_index"`
	QuestionNo            string                `json:"question_no"`
	Title                 string                `json:"title"`
	CapabilityTier        string                `json:"capability_tier"`
	MaxScore              float64               `json:"max_score"`
	ReferenceImageID      *int64                `json:"reference_image_id"`
	ReferenceImageURL     *string               `json:"reference_image_url"`
	DiagramAsScoringPoint bool                  `json:"diagram_as_scoring_point"`
	VerifierPlugin        *string               `json:"verifier_plugin"`
	VerifierParamsJSON    map[string]any        `json:"verifier_params_json"`
	ChecklistItemsJSON    []model.ChecklistItem `json:"checklist_items_json"`
	RubricFlagsJSON       map[string]any        `json:"rubric_flags_json"`
	CustomPrompt          string                `json:"custom_prompt"`
	StandardAnswer        string                `json:"standard_answer"`
}

// AssignmentDetail matches frontend AssignmentDetail.
type AssignmentDetail struct {
	AssignmentSummary
	Questions       []QuestionItem      `json:"questions"`
	MissingStudents []model.RosterEntry `json:"missing_students"`
}

func (s *Server) handleListAssignments(w http.ResponseWriter, r *http.Request) {
	user := currentUser(r)
	// 批量聚合查询消除 N+1：3 次固定 SQL 完成全部任务摘要组装
	rows, err := s.db.Query(
		`SELECT id, title, course_name, total_score, roster_json
		   FROM assignments
		  WHERE owner_id = ?
		  ORDER BY id DESC`,
		user.ID,
	)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "查询作业任务列表失败")
		return
	}
	list := make([]AssignmentSummary, 0)
	idxByID := make(map[int64]int)
	for rows.Next() {
		var sum AssignmentSummary
		var rosterRaw string
		if err := rows.Scan(&sum.ID, &sum.Title, &sum.CourseName, &sum.TotalScore, &rosterRaw); err != nil {
			continue
		}
		var roster []model.RosterEntry
		_ = json.Unmarshal([]byte(rosterRaw), &roster)
		if roster == nil {
			roster = []model.RosterEntry{}
		}
		sum.RosterCount = len(roster)
		sum.RosterJSON = roster
		idxByID[sum.ID] = len(list)
		list = append(list, sum)
	}
	_ = rows.Close()

	if len(list) > 0 {
		if qRows, err := s.db.Query(
			`SELECT q.assignment_id, COUNT(1)
			   FROM assignment_questions q
			   JOIN assignments a ON a.id = q.assignment_id
			  WHERE a.owner_id = ?
			  GROUP BY q.assignment_id`,
			user.ID,
		); err == nil {
			for qRows.Next() {
				var aid int64
				var cnt int
				if qRows.Scan(&aid, &cnt) == nil {
					if idx, ok := idxByID[aid]; ok {
						list[idx].QuestionCount = cnt
					}
				}
			}
			_ = qRows.Close()
		}

		if sRows, err := s.db.Query(
			`SELECT sub.assignment_id,
			        COUNT(1),
			        COALESCE(SUM(CASE WHEN sub.review_status IN ('ai_draft', 'teacher_confirmed') THEN 1 ELSE 0 END), 0),
			        COALESCE(SUM(CASE WHEN sub.review_status = 'teacher_confirmed' THEN 1 ELSE 0 END), 0)
			   FROM submissions sub
			   JOIN assignments a ON a.id = sub.assignment_id
			  WHERE a.owner_id = ?
			  GROUP BY sub.assignment_id`,
			user.ID,
		); err == nil {
			for sRows.Next() {
				var aid int64
				var submitted, graded, confirmed int
				if sRows.Scan(&aid, &submitted, &graded, &confirmed) == nil {
					if idx, ok := idxByID[aid]; ok {
						list[idx].SubmittedCount = submitted
						list[idx].GradedCount = graded
						list[idx].ConfirmedCount = confirmed
						list[idx].PendingReviewCount = submitted - confirmed
						list[idx].CanPublishOfficial = submitted > 0 && (submitted-confirmed) == 0
					}
				}
			}
			_ = sRows.Close()
		}
	}

	writeJSON(w, http.StatusOK, list)
}

type createAssignmentRequest struct {
	Title      string              `json:"title"`
	CourseName string              `json:"course_name"`
	TotalScore *float64            `json:"total_score"`
	RosterJSON []model.RosterEntry `json:"roster_json"`
}

func (s *Server) handleCreateAssignment(w http.ResponseWriter, r *http.Request) {
	user := currentUser(r)
	var req createAssignmentRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	title := strings.TrimSpace(req.Title)
	if title == "" {
		writeError(w, http.StatusBadRequest, "作业标题不能为空")
		return
	}
	courseName := strings.TrimSpace(req.CourseName)
	if courseName == "" {
		courseName = "计算机组成原理 (408)"
	}

	totalScore := 100.0
	if req.TotalScore != nil {
		if math.IsNaN(*req.TotalScore) || math.IsInf(*req.TotalScore, 0) || *req.TotalScore <= 0 {
			writeError(w, http.StatusBadRequest, "作业总分必须大于 0")
			return
		}
		totalScore = *req.TotalScore
	}

	roster := req.RosterJSON
	if roster == nil {
		roster = []model.RosterEntry{}
	}
	rosterBytes, _ := json.Marshal(roster)

	res, err := s.db.Exec(
		`INSERT INTO assignments (owner_id, title, course_name, total_score, roster_json, created_at)
		 VALUES (?, ?, ?, ?, ?, CURRENT_TIMESTAMP)`,
		user.ID, title, courseName, totalScore, string(rosterBytes),
	)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "创建作业任务失败")
		return
	}
	id, _ := res.LastInsertId()

	sum, err := s.buildAssignmentSummary(id)
	if err != nil || sum == nil {
		writeError(w, http.StatusInternalServerError, "读取新建作业失败")
		return
	}
	writeJSON(w, http.StatusOK, sum)
}

type patchAssignmentRequest struct {
	Title      *string              `json:"title"`
	CourseName *string              `json:"course_name"`
	TotalScore *float64             `json:"total_score"`
	RosterJSON *[]model.RosterEntry `json:"roster_json"`
}

func (s *Server) handlePatchAssignment(w http.ResponseWriter, r *http.Request) {
	user := currentUser(r)
	assignmentID, err := parsePathID(r, "assignment_id")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	asg, status, msg := s.loadOwnedAssignment(assignmentID, user.ID)
	if status != 0 {
		writeError(w, status, msg)
		return
	}

	var req patchAssignmentRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	if req.Title != nil {
		t := strings.TrimSpace(*req.Title)
		if t == "" {
			writeError(w, http.StatusBadRequest, "作业标题不能为空")
			return
		}
		asg.Title = t
	}
	if req.CourseName != nil {
		c := strings.TrimSpace(*req.CourseName)
		if c != "" {
			asg.CourseName = c
		}
	}
	if req.TotalScore != nil {
		if math.IsNaN(*req.TotalScore) || math.IsInf(*req.TotalScore, 0) || *req.TotalScore <= 0 {
			writeError(w, http.StatusBadRequest, "作业总分必须大于 0")
			return
		}
		asg.TotalScore = *req.TotalScore
	}
	if req.RosterJSON != nil {
		if *req.RosterJSON == nil {
			asg.Roster = []model.RosterEntry{}
		} else {
			asg.Roster = *req.RosterJSON
		}
	}

	rosterBytes, _ := json.Marshal(asg.Roster)
	_, err = s.db.Exec(
		`UPDATE assignments SET title = ?, course_name = ?, total_score = ?, roster_json = ? WHERE id = ?`,
		asg.Title, asg.CourseName, asg.TotalScore, string(rosterBytes), asg.ID,
	)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "更新作业任务失败")
		return
	}

	sum, err := s.buildAssignmentSummary(asg.ID)
	if err != nil || sum == nil {
		writeError(w, http.StatusInternalServerError, "读取作业摘要失败")
		return
	}
	writeJSON(w, http.StatusOK, sum)
}

// handleImportRoster 解析上传的 Excel / CSV 学生名单为草案（不落库）：
// 前端回填名单弹窗，教师确认后经 PATCH 保存。
func (s *Server) handleImportRoster(w http.ResponseWriter, r *http.Request) {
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
	maxUpload := s.cfg.MaxUploadBytes()
	r.Body = http.MaxBytesReader(w, r.Body, maxUpload+(1<<20))
	if err := r.ParseMultipartForm(maxUpload); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeError(w, http.StatusRequestEntityTooLarge, "名单文件体积超出上传上限")
			return
		}
		writeError(w, http.StatusBadRequest, "解析上传文件失败")
		return
	}
	defer func() {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
	}()
	file, header, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "缺少上传文件字段 file")
		return
	}
	defer file.Close()
	rawBytes, err := io.ReadAll(io.LimitReader(file, s.cfg.MaxUploadBytes()+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "读取名单文件失败")
		return
	}
	if int64(len(rawBytes)) > s.cfg.MaxUploadBytes() {
		writeError(w, http.StatusRequestEntityTooLarge, "名单文件体积超出上传上限")
		return
	}
	entries, err := service.ParseRosterFile(header.Filename, rawBytes)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"roster_json": entries,
		"count":       len(entries),
	})
}

// analyzeRubricRequest 是一键 AI 分析采分点的请求体：
// 题目内容（含未保存的新增表单）+ 选填参考图 ID + 现有清单。
type analyzeRubricRequest struct {
	QuestionNo       string                `json:"question_no"`
	Title            string                `json:"title"`
	CapabilityTier   string                `json:"capability_tier"`
	MaxScore         float64               `json:"max_score"`
	CustomPrompt     string                `json:"custom_prompt"`
	StandardAnswer   string                `json:"standard_answer"`
	ReferenceImageID *int64                `json:"reference_image_id"`
	ChecklistItems   []model.ChecklistItem `json:"checklist_items_json"`
}

// handleAnalyzeRubric 一键 AI 分析采分点：由题目/标准答案/（可选）参考图
// 推导采分核查清单草案返回（不落库），前端回填清单编辑器供教师确认保存。
func (s *Server) handleAnalyzeRubric(w http.ResponseWriter, r *http.Request) {
	user := currentUser(r)
	var req analyzeRubricRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if strings.TrimSpace(req.Title) == "" && strings.TrimSpace(req.StandardAnswer) == "" &&
		req.ReferenceImageID == nil {
		writeError(w, http.StatusBadRequest, "请先填写题目标题或标准答案（或上传参考图），再分析采分点")
		return
	}

	var imageBytes []byte
	if req.ReferenceImageID != nil {
		owned, err := s.userOwnsImageAsset(*req.ReferenceImageID, user.ID)
		if err != nil || !owned {
			writeError(w, http.StatusBadRequest, "无效的标准参考图资产 ID")
			return
		}
		var ocrPath, archivePath string
		if err := s.db.QueryRow(
			`SELECT ocr_path, archive_path FROM image_assets WHERE id = ?`, *req.ReferenceImageID,
		).Scan(&ocrPath, &archivePath); err != nil {
			writeError(w, http.StatusBadRequest, "无效的标准参考图资产 ID")
			return
		}
		path := strings.TrimSpace(ocrPath)
		if path == "" {
			path = strings.TrimSpace(archivePath)
		}
		if path == "" {
			writeError(w, http.StatusBadRequest, "标准参考图文件路径为空")
			return
		}
		resolvedPath := service.ResolveStoragePath(s.storageDir, path)
		safePath, err := security.AssertSafeStoragePath(resolvedPath, s.storageDir)
		if err != nil {
			writeError(w, http.StatusBadRequest, "无效的标准参考图资产路径")
			return
		}
		data, err := os.ReadFile(safePath)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "读取标准参考图文件失败")
			return
		}
		imageBytes = data
	}

	rt := s.loadRuntimeSettings(true)
	llmClient := service.BuildLLMClientFromSettings(s.cfg, &rt)
	llmClient.Config.AnalyzeRubricPrompt = strings.TrimSpace(rt.AnalyzeRubricPrompt)
	items, note, degraded := llmClient.AnalyzeChecklist(r.Context(), service.RubricAnalysisInput{
		QuestionNo:     req.QuestionNo,
		Title:          req.Title,
		CapabilityTier: req.CapabilityTier,
		MaxScore:       req.MaxScore,
		CustomPrompt:   req.CustomPrompt,
		StandardAnswer: req.StandardAnswer,
		CurrentItems:   req.ChecklistItems,
		ImageBytes:     imageBytes,
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"checklist_items": items,
		"note":            note,
		"degraded":        degraded,
	})
}

func (s *Server) handleDeleteAssignment(w http.ResponseWriter, r *http.Request) {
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
		writeError(w, http.StatusConflict, "该任务正在批量批改/复测中，请等待完成后再删除")
		return
	}
	defer service.FinishAssignmentMutation(assignmentID)

	// 收集关联图片资产 ID 与裁切图路径，删除任务后回收孤儿磁盘文件
	var candidateAssetIDs []int64
	var candidateCropPaths []string
	if qRows, qErr := s.db.Query(`SELECT reference_image_id FROM assignment_questions WHERE assignment_id = ? AND reference_image_id IS NOT NULL`, assignmentID); qErr == nil {
		for qRows.Next() {
			var aid int64
			if qRows.Scan(&aid) == nil && aid > 0 {
				candidateAssetIDs = append(candidateAssetIDs, aid)
			}
		}
		_ = qRows.Close()
	}
	if sRows, sErr := s.db.Query(`SELECT page_image_ids_json FROM submissions WHERE assignment_id = ?`, assignmentID); sErr == nil {
		for sRows.Next() {
			var raw string
			if sRows.Scan(&raw) == nil {
				var pids []int64
				if json.Unmarshal([]byte(raw), &pids) == nil {
					candidateAssetIDs = append(candidateAssetIDs, pids...)
				}
			}
		}
		_ = sRows.Close()
	}
	if cRows, cErr := s.db.Query(
		`SELECT g.cropped_diagram_path
		   FROM submission_question_grades g
		   JOIN submissions sub ON sub.id = g.submission_id
		  WHERE sub.assignment_id = ? AND g.cropped_diagram_path IS NOT NULL AND g.cropped_diagram_path != ''`,
		assignmentID,
	); cErr == nil {
		for cRows.Next() {
			var cp string
			if cRows.Scan(&cp) == nil && cp != "" {
				candidateCropPaths = append(candidateCropPaths, cp)
			}
		}
		_ = cRows.Close()
	}

	if _, err := s.db.Exec(`DELETE FROM assignments WHERE id = ?`, assignmentID); err != nil {
		writeError(w, http.StatusInternalServerError, "删除作业任务失败")
		return
	}
	service.CleanupOrphanImages(s.db, s.storageDir, candidateAssetIDs, candidateCropPaths)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"deleted_id": assignmentID,
	})
}

func (s *Server) handleGetAssignment(w http.ResponseWriter, r *http.Request) {
	user := currentUser(r)
	assignmentID, err := parsePathID(r, "assignment_id")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	asg, status, msg := s.loadOwnedAssignment(assignmentID, user.ID)
	if status != 0 {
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

	submittedNos := make(map[string]struct{})
	rows, err := s.db.Query(`SELECT student_no FROM submissions WHERE assignment_id = ?`, assignmentID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "查询已提交学号失败")
		return
	}
	for rows.Next() {
		var sno string
		if rows.Scan(&sno) == nil {
			submittedNos[strings.ToLower(strings.TrimSpace(sno))] = struct{}{}
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		writeError(w, http.StatusInternalServerError, "读取已提交学号失败")
		return
	}
	_ = rows.Close()

	missing := make([]model.RosterEntry, 0)
	for _, entry := range asg.Roster {
		normNo := strings.ToLower(strings.TrimSpace(entry.StudentNo))
		if _, ok := submittedNos[normNo]; !ok {
			missing = append(missing, entry)
		}
	}

	writeJSON(w, http.StatusOK, AssignmentDetail{
		AssignmentSummary: *sum,
		Questions:         questions,
		MissingStudents:   missing,
	})
}

type questionPayloadRequest struct {
	OrderIndex            int                   `json:"order_index"`
	QuestionNo            string                `json:"question_no"`
	Title                 string                `json:"title"`
	CapabilityTier        string                `json:"capability_tier"`
	MaxScore              float64               `json:"max_score"`
	ReferenceImageID      *int64                `json:"reference_image_id"`
	DiagramAsScoringPoint bool                  `json:"diagram_as_scoring_point"`
	VerifierPlugin        *string               `json:"verifier_plugin"`
	VerifierParamsJSON    map[string]any        `json:"verifier_params_json"`
	ChecklistItemsJSON    []model.ChecklistItem `json:"checklist_items_json"`
	RubricFlagsJSON       map[string]any        `json:"rubric_flags_json"`
	CustomPrompt          string                `json:"custom_prompt"`
	StandardAnswer        string                `json:"standard_answer"`
}


// parseSupportedCOQuestionType 校验并规范化 14 类计组细分题型（兼容后端已注册 12 类及第 40 轮新增 2 类）。
func parseSupportedCOQuestionType(raw string) (string, bool) {
	norm := strings.ToLower(strings.TrimSpace(raw))
	if norm == "" {
		return "", false
	}
	if parsed, valid := service.ParseCOQuestionType(norm); valid {
		return string(parsed), true
	}
	switch norm {
	case "virtual_memory", "io_dma_interrupt":
		return norm, true
	default:
		return "", false
	}
}

// validateVerifierPluginForTier 校验程序验算器插件是否受支持且与题型能力分级匹配。
func validateVerifierPluginForTier(tier, plugin string) (int, string) {
	switch plugin {
	case "cache_direct_map":
		if tier != model.TierL1DiagramCalc {
			return http.StatusBadRequest, fmt.Sprintf("题型分级 %s 不支持验算器插件 %s（仅适用于 L1_DIAGRAM_CALC）", tier, plugin)
		}
		return 0, ""
	case "cache_set_assoc", "memory_expansion", "ieee754_float", "pipeline_perf", "virtual_mem_paging", "isa_addressing":
		if tier != model.TierL1DiagramCalc && tier != model.TierL1Text {
			return http.StatusBadRequest, fmt.Sprintf("题型分级 %s 不支持验算器插件 %s（仅适用于 L1_DIAGRAM_CALC / L1_TEXT）", tier, plugin)
		}
		return 0, ""
	case "sign_mag_mul", "booth_mul", "restoring_div":
		if tier != model.TierL2BinaryVertical {
			return http.StatusBadRequest, fmt.Sprintf("题型分级 %s 不支持验算器插件 %s（仅适用于 L2_BINARY_VERTICAL）", tier, plugin)
		}
		return 0, ""
	default:
		return http.StatusBadRequest, fmt.Sprintf("不支持的验算器插件：%s", plugin)
	}
}

// paramAsInt64 将 JSON 解码后的数值字段解析为精确整数，拒绝浮点小数、NaN/Inf、布尔值或非法字符串。
func paramAsInt64(v any) (int64, bool) {
	switch x := v.(type) {
	case int:
		return int64(x), true
	case int64:
		return x, true
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) || math.Trunc(x) != x {
			return 0, false
		}
		return int64(x), true
	case json.Number:
		i, err := x.Int64()
		return i, err == nil
	default:
		return 0, false
	}
}

// paramAsFloat64 将 JSON 解码后的数值字段解析为有限浮点数。
func paramAsFloat64(v any) (float64, bool) {
	switch x := v.(type) {
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return 0, false
		}
		return x, true
	case json.Number:
		f, err := x.Float64()
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, false
		}
		return f, true
	default:
		return 0, false
	}
}

// isPowerOfTwo64 判断正整数是否为 2 的非负整数次幂。
func isPowerOfTwo64(n int64) bool {
	return n > 0 && (n&(n-1)) == 0
}

// log2Int64 计算 2 的整数次幂对应的位宽。
func log2Int64(n int64) int64 {
	var bits int64
	for n > 1 {
		n >>= 1
		bits++
	}
	return bits
}

// firstPresentParam 按优先级从 params 中提取首个非 nil 键值（用于兼容旧参数别名）。
func firstPresentParam(params map[string]any, keys ...string) (string, any, bool) {
	for _, k := range keys {
		if v, ok := params[k]; ok && v != nil {
			return k, v, true
		}
	}
	return "", nil, false
}

// validateVerifierParams 对题目配置的 verifier_params_json 执行结构化参数校验，
// 防止非法数值静默落库导致批改阶段 100% 降级。空对象 {} 允许通过以兼容渐进配置。
func validateVerifierParams(plugin string, params map[string]any) (int, string) {
	if len(params) == 0 {
		return 0, ""
	}
	switch plugin {
	case "cache_direct_map":
		if _, v, ok := firstPresentParam(params, "main_mem_addr_bits", "main_memory_addr_bits"); ok {
			bits, valid := paramAsInt64(v)
			if !valid || bits < 1 || bits > 64 {
				return http.StatusBadRequest, "cache_direct_map 参数 main_mem_addr_bits 必须为 1~64 之间的整数"
			}
		}
		var wpb, cdw int64
		hasWpb, hasCdw := false, false
		if v, ok := params["words_per_block"]; ok && v != nil {
			n, valid := paramAsInt64(v)
			if !valid || n <= 0 {
				return http.StatusBadRequest, "cache_direct_map 参数 words_per_block 必须为正整数"
			}
			wpb, hasWpb = n, true
		}
		if v, ok := params["word_size_bits"]; ok && v != nil {
			n, valid := paramAsInt64(v)
			if !valid || n <= 0 || n%8 != 0 {
				return http.StatusBadRequest, "cache_direct_map 参数 word_size_bits 必须为 8 的正整数倍"
			}
		}
		if v, ok := params["cache_data_words"]; ok && v != nil {
			n, valid := paramAsInt64(v)
			if !valid || n <= 0 {
				return http.StatusBadRequest, "cache_direct_map 参数 cache_data_words 必须为正整数"
			}
			cdw, hasCdw = n, true
		}
		if hasWpb && hasCdw {
			if cdw%wpb != 0 || !isPowerOfTwo64(cdw/wpb) {
				return http.StatusBadRequest, "cache_direct_map 参数 cache_data_words 须能被 words_per_block 整除且 Cache 行数为 2 的整数次幂"
			}
		}
	case "cache_set_assoc":
		if v, ok := params["main_mem_addr_bits"]; ok && v != nil {
			bits, valid := paramAsInt64(v)
			if !valid || bits < 1 || bits > 64 {
				return http.StatusBadRequest, "cache_set_assoc 参数 main_mem_addr_bits 必须为 1~64 之间的整数"
			}
		}
		var blockBytes, cacheBytes, ways int64
		hasBlock, hasCache, hasWays := false, false, false
		if key, v, ok := firstPresentParam(params, "block_size_bytes", "block_bytes"); ok {
			n, valid := paramAsInt64(v)
			if !valid || !isPowerOfTwo64(n) {
				return http.StatusBadRequest, fmt.Sprintf("cache_set_assoc 参数 %s 必须为 2 的正整数次幂", key)
			}
			blockBytes, hasBlock = n, true
		}
		if key, v, ok := firstPresentParam(params, "cache_data_bytes", "cache_bytes"); ok {
			n, valid := paramAsInt64(v)
			if !valid || !isPowerOfTwo64(n) {
				return http.StatusBadRequest, fmt.Sprintf("cache_set_assoc 参数 %s 必须为 2 的正整数次幂", key)
			}
			cacheBytes, hasCache = n, true
		}
		if v, ok := params["cache_lines"]; ok && v != nil {
			n, valid := paramAsInt64(v)
			if !valid || !isPowerOfTwo64(n) {
				return http.StatusBadRequest, "cache_set_assoc 参数 cache_lines 必须为 2 的正整数次幂"
			}
		}
		if v, ok := params["ways"]; ok && v != nil {
			n, valid := paramAsInt64(v)
			if !valid || !isPowerOfTwo64(n) {
				return http.StatusBadRequest, "cache_set_assoc 参数 ways（相联度）必须为 2 的正整数次幂"
			}
			ways, hasWays = n, true
		}
		if v, ok := params["word_size_bits"]; ok && v != nil {
			n, valid := paramAsInt64(v)
			if !valid || n <= 0 || n%8 != 0 {
				return http.StatusBadRequest, "cache_set_assoc 参数 word_size_bits 必须为 8 的正整数倍"
			}
		}
		if hasBlock && hasCache {
			if cacheBytes < blockBytes || cacheBytes%blockBytes != 0 {
				return http.StatusBadRequest, "cache_set_assoc 参数 cache_data_bytes 必须大于等于且整除 block_size_bytes"
			}
			lines := cacheBytes / blockBytes
			if hasWays && (lines < ways || lines%ways != 0) {
				return http.StatusBadRequest, fmt.Sprintf("cache_set_assoc 总行数（%d）不能小于相联度 ways（%d）且须整除", lines, ways)
			}
		}
	case "memory_expansion":
		var targetWords, chipWords, targetBits, chipBits int64
		hasTW, hasCW, hasTB, hasCB := false, false, false, false
		if v, ok := params["target_words"]; ok && v != nil {
			n, valid := paramAsInt64(v)
			if !valid || !isPowerOfTwo64(n) {
				return http.StatusBadRequest, "memory_expansion 参数 target_words 必须为 2 的正整数次幂"
			}
			targetWords, hasTW = n, true
		}
		if v, ok := params["chip_words"]; ok && v != nil {
			n, valid := paramAsInt64(v)
			if !valid || !isPowerOfTwo64(n) {
				return http.StatusBadRequest, "memory_expansion 参数 chip_words 必须为 2 的正整数次幂"
			}
			chipWords, hasCW = n, true
		}
		if hasTW && hasCW && (targetWords < chipWords || targetWords%chipWords != 0) {
			return http.StatusBadRequest, "memory_expansion 参数 target_words 必须大于等于且整除 chip_words"
		}
		if key, v, ok := firstPresentParam(params, "target_word_bits", "target_bits"); ok {
			n, valid := paramAsInt64(v)
			if !valid || n <= 0 {
				return http.StatusBadRequest, fmt.Sprintf("memory_expansion 参数 %s 必须为正整数", key)
			}
			targetBits, hasTB = n, true
		}
		if key, v, ok := firstPresentParam(params, "chip_word_bits", "chip_bits"); ok {
			n, valid := paramAsInt64(v)
			if !valid || n <= 0 {
				return http.StatusBadRequest, fmt.Sprintf("memory_expansion 参数 %s 必须为正整数", key)
			}
			chipBits, hasCB = n, true
		}
		if hasTB && hasCB && (targetBits < chipBits || targetBits%chipBits != 0) {
			return http.StatusBadRequest, "memory_expansion 参数 target_word_bits 必须大于等于且整除 chip_word_bits"
		}
	case "virtual_mem_paging":
		var vaBits, pageSize int64
		hasVA, hasPage := false, false
		if v, ok := params["virtual_addr_bits"]; ok && v != nil {
			n, valid := paramAsInt64(v)
			if !valid || n < 1 || n > 64 {
				return http.StatusBadRequest, "virtual_mem_paging 参数 virtual_addr_bits 必须为 1~64 之间的整数"
			}
			vaBits, hasVA = n, true
		}
		if v, ok := params["physical_addr_bits"]; ok && v != nil {
			n, valid := paramAsInt64(v)
			if !valid || n < 1 || n > 64 {
				return http.StatusBadRequest, "virtual_mem_paging 参数 physical_addr_bits 必须为 1~64 之间的整数"
			}
		}
		if v, ok := params["page_size_bytes"]; ok && v != nil {
			n, valid := paramAsInt64(v)
			if !valid || !isPowerOfTwo64(n) {
				return http.StatusBadRequest, "virtual_mem_paging 参数 page_size_bytes 必须为 2 的正整数次幂"
			}
			pageSize, hasPage = n, true
		}
		if hasVA && hasPage && log2Int64(pageSize) >= vaBits {
			return http.StatusBadRequest, "virtual_mem_paging 页内偏移位数必须小于虚拟地址总位数 virtual_addr_bits"
		}
		if v, ok := params["pte_size_bytes"]; ok && v != nil {
			n, valid := paramAsInt64(v)
			if !valid || n <= 0 {
				return http.StatusBadRequest, "virtual_mem_paging 参数 pte_size_bytes 必须为正整数"
			}
		}
		if v, ok := params["page_table_levels"]; ok && v != nil {
			n, valid := paramAsInt64(v)
			if !valid || n < 1 || n > 5 {
				return http.StatusBadRequest, "virtual_mem_paging 参数 page_table_levels 必须为 1~5 之间的整数"
			}
		}
		if v, ok := params["tlb_entries"]; ok && v != nil {
			n, valid := paramAsInt64(v)
			if !valid || n <= 0 {
				return http.StatusBadRequest, "virtual_mem_paging 参数 tlb_entries 必须为正整数"
			}
		}
	case "isa_addressing":
		var instBits, opBits int64
		hasInst, hasOp := false, false
		if v, ok := params["instruction_bits"]; ok && v != nil {
			n, valid := paramAsInt64(v)
			if !valid || n < 4 || n > 128 {
				return http.StatusBadRequest, "isa_addressing 参数 instruction_bits 必须为 4~128 之间的整数"
			}
			instBits, hasInst = n, true
		}
		if v, ok := params["opcode_bits"]; ok && v != nil {
			n, valid := paramAsInt64(v)
			if !valid || n < 1 || n > 64 {
				return http.StatusBadRequest, "isa_addressing 参数 opcode_bits 必须为 1~64 之间的整数"
			}
			opBits, hasOp = n, true
		}
		if hasInst && hasOp && opBits >= instBits {
			return http.StatusBadRequest, "isa_addressing 参数 opcode_bits 必须小于 instruction_bits"
		}
		if v, ok := params["address_count"]; ok && v != nil {
			n, valid := paramAsInt64(v)
			if !valid || n < 0 || n > 4 {
				return http.StatusBadRequest, "isa_addressing 参数 address_count 必须为 0~4 之间的整数"
			}
		}
	case "pipeline_perf":
		if v, ok := params["stages"]; ok && v != nil {
			n, valid := paramAsInt64(v)
			if !valid || n < 1 || n > 64 {
				return http.StatusBadRequest, "pipeline_perf 参数 stages 必须为 1~64 之间的整数"
			}
		}
		if v, ok := params["instruction_count"]; ok && v != nil {
			n, valid := paramAsInt64(v)
			if !valid || n <= 0 {
				return http.StatusBadRequest, "pipeline_perf 参数 instruction_count 必须为正整数"
			}
		}
		if v, ok := params["stall_cycles"]; ok && v != nil {
			n, valid := paramAsInt64(v)
			if !valid || n < 0 {
				return http.StatusBadRequest, "pipeline_perf 参数 stall_cycles 必须为非负整数"
			}
		}
		if v, ok := params["clock_cycle_ns"]; ok && v != nil {
			f, valid := paramAsFloat64(v)
			if !valid || f <= 0 {
				return http.StatusBadRequest, "pipeline_perf 参数 clock_cycle_ns 必须为大于 0 的有限数值"
			}
		}
		if v, ok := params["stage_delays_ns"]; ok && v != nil {
			arr, isArr := v.([]any)
			if !isArr || len(arr) == 0 {
				return http.StatusBadRequest, "pipeline_perf 参数 stage_delays_ns 必须为非空正数数组"
			}
			for idx, elem := range arr {
				f, valid := paramAsFloat64(elem)
				if !valid || f <= 0 {
					return http.StatusBadRequest, fmt.Sprintf("pipeline_perf 参数 stage_delays_ns[%d] 必须为大于 0 的有限数值", idx)
				}
			}
		}
	case "ieee754_float":
		if v, ok := params["precision"]; ok && v != nil {
			s, okStr := v.(string)
			norm := strings.ToLower(strings.TrimSpace(s))
			if !okStr || (norm != "single" && norm != "float32" && norm != "double" && norm != "float64") {
				return http.StatusBadRequest, "ieee754_float 参数 precision 仅支持 single / float32 / double / float64"
			}
		}
	case "sign_mag_mul":
		if v, ok := params["guard_bits"]; ok && v != nil {
			n, valid := paramAsInt64(v)
			if !valid || (n != 1 && n != 2) {
				return http.StatusBadRequest, "sign_mag_mul 参数 guard_bits 仅支持 1 或 2"
			}
		}
	}
	return 0, ""
}

func (s *Server) validateQuestionPayload(req *questionPayloadRequest, ownerID int64) (int, string) {
	req.QuestionNo = strings.TrimSpace(req.QuestionNo)
	req.Title = strings.TrimSpace(req.Title)
	req.CapabilityTier = strings.TrimSpace(req.CapabilityTier)
	if req.QuestionNo == "" {
		return http.StatusBadRequest, "题号不能为空"
	}
	if req.Title == "" {
		return http.StatusBadRequest, "题目标题不能为空"
	}
	if !model.ValidCapabilityTier(req.CapabilityTier) {
		return http.StatusBadRequest, "不支持的能力分级：" + req.CapabilityTier
	}
	if math.IsNaN(req.MaxScore) || math.IsInf(req.MaxScore, 0) || req.MaxScore <= 0 || req.MaxScore > 1000 {
		return http.StatusBadRequest, "题目满分必须在 0 ~ 1000 之间"
	}
	if req.OrderIndex <= 0 {
		req.OrderIndex = 1
	}
	if req.ReferenceImageID != nil {
		ok, err := s.userOwnsImageAsset(*req.ReferenceImageID, ownerID)
		if err != nil || !ok {
			return http.StatusBadRequest, "无效的标准参考图资产 ID"
		}
	}
	if req.VerifierPlugin != nil {
		trimmed := strings.TrimSpace(*req.VerifierPlugin)
		if trimmed == "" {
			req.VerifierPlugin = nil
		} else {
			req.VerifierPlugin = &trimmed
			if st, msg := validateVerifierPluginForTier(req.CapabilityTier, trimmed); st != 0 {
				return st, msg
			}
		}
	}
	if req.VerifierParamsJSON == nil {
		req.VerifierParamsJSON = map[string]any{}
	}
	if req.VerifierPlugin != nil {
		if st, msg := validateVerifierParams(*req.VerifierPlugin, req.VerifierParamsJSON); st != 0 {
			return st, msg
		}
	}
	if req.ChecklistItemsJSON == nil {
		req.ChecklistItemsJSON = []model.ChecklistItem{}
	}
	if req.RubricFlagsJSON == nil {
		req.RubricFlagsJSON = map[string]any{}
	}
	// 校验教师显式指定的计组细分题型覆盖值（支持 14 类计组题型，空字符串视为自动识别并清除覆盖）
	if rawCO, exists := req.RubricFlagsJSON["co_question_type"]; exists && rawCO != nil {
		rawStr, ok := rawCO.(string)
		if !ok {
			return http.StatusBadRequest, "rubric_flags_json.co_question_type 必须为字符串"
		}
		trimmed := strings.TrimSpace(rawStr)
		if trimmed == "" {
			delete(req.RubricFlagsJSON, "co_question_type")
		} else {
			parsed, valid := parseSupportedCOQuestionType(trimmed)
			if !valid {
				return http.StatusBadRequest, fmt.Sprintf("不支持的计组细分题型：%s", trimmed)
			}
			req.RubricFlagsJSON["co_question_type"] = parsed
		}
	}
	if len(req.ChecklistItemsJSON) > 0 {
		sumPoints := 0.0
		usedIDs := make(map[string]struct{}, len(req.ChecklistItemsJSON))
		// 先裁剪并校验显式传入的采分点 ID，防止重复 ID 导致前端复核勾选状态串项
		for i := range req.ChecklistItemsJSON {
			trimmedID := strings.TrimSpace(req.ChecklistItemsJSON[i].ID)
			req.ChecklistItemsJSON[i].ID = trimmedID
			if trimmedID != "" {
				if _, dup := usedIDs[trimmedID]; dup {
					return http.StatusBadRequest, fmt.Sprintf("采分点 ID「%s」重复", trimmedID)
				}
				usedIDs[trimmedID] = struct{}{}
			}
		}
		autoSeq := 1
		for i := range req.ChecklistItemsJSON {
			label := strings.TrimSpace(req.ChecklistItemsJSON[i].Label)
			if label == "" {
				return http.StatusBadRequest, fmt.Sprintf("第 %d 个采分点名称不能为空", i+1)
			}
			req.ChecklistItemsJSON[i].Label = label
			req.ChecklistItemsJSON[i].Desc = strings.TrimSpace(req.ChecklistItemsJSON[i].Desc)
			if req.ChecklistItemsJSON[i].ID == "" {
				for {
					candidate := fmt.Sprintf("c%d", autoSeq)
					autoSeq++
					if _, exists := usedIDs[candidate]; !exists {
						req.ChecklistItemsJSON[i].ID = candidate
						usedIDs[candidate] = struct{}{}
						break
					}
				}
			}

			pts := req.ChecklistItemsJSON[i].Points
			if math.IsNaN(pts) || math.IsInf(pts, 0) || pts < 0 {
				return http.StatusBadRequest, fmt.Sprintf("采分点「%s」分值无效，必须为非负有限数值", label)
			}
			sumPoints += pts

			mode := strings.TrimSpace(req.ChecklistItemsJSON[i].Mode)
			if mode == "" {
				switch req.CapabilityTier {
				case model.TierL2BinaryVertical, model.TierL1DiagramCalc:
					mode = "code_verify"
				case model.TierL3CircuitDrawing:
					mode = "human_visual"
				default:
					mode = "l1_semantic"
				}
			} else if mode != "ai_precheck" && mode != "human_visual" && mode != "code_verify" && mode != "l1_semantic" {
				return http.StatusBadRequest, fmt.Sprintf("采分点「%s」核查方式不支持：%s", label, mode)
			}
			req.ChecklistItemsJSON[i].Mode = mode
		}
		if sumPoints > req.MaxScore+0.01 {
			return http.StatusBadRequest, fmt.Sprintf("采分点分值合计（%.1f）不能超过题目满分（%.1f）", sumPoints, req.MaxScore)
		}
	}
	return 0, ""
}

func (s *Server) handleCreateQuestion(w http.ResponseWriter, r *http.Request) {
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
		writeError(w, http.StatusConflict, "该任务正在批量批改/复测中，请等待完成后再新增题目")
		return
	}
	defer service.FinishAssignmentMutation(assignmentID)

	var req questionPayloadRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if st, msg := s.validateQuestionPayload(&req, user.ID); st != 0 {
		writeError(w, st, msg)
		return
	}

	diagInt := 0
	if req.DiagramAsScoringPoint {
		diagInt = 1
	}
	paramsBytes, _ := json.Marshal(req.VerifierParamsJSON)
	checklistBytes, _ := json.Marshal(req.ChecklistItemsJSON)
	rubricFlagsBytes, _ := json.Marshal(req.RubricFlagsJSON)

	tx, err := s.db.BeginTx(r.Context(), nil)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "开启事务失败")
		return
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.Exec(
		`INSERT INTO assignment_questions (
			assignment_id, order_index, question_no, title, capability_tier,
			max_score, reference_image_id, diagram_as_scoring_point, verifier_plugin,
			verifier_params_json, checklist_items_json, rubric_flags_json, custom_prompt, standard_answer
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		assignmentID, req.OrderIndex, req.QuestionNo, req.Title, req.CapabilityTier,
		req.MaxScore, req.ReferenceImageID, diagInt, req.VerifierPlugin,
		string(paramsBytes), string(checklistBytes), string(rubricFlagsBytes), req.CustomPrompt, req.StandardAnswer,
	)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "创建题目失败")
		return
	}
	// 新增题目后，已终审答卷缺少新题评分，必须在同一事务内降级为待人工复核并清空终审总分，防止绕过正式导出门禁
	if _, err := tx.Exec(
		`UPDATE submissions
		    SET review_status = ?, final_total = NULL, confirmed_at = NULL
		  WHERE assignment_id = ? AND review_status = ?`,
		model.StatusAIDraft, assignmentID, model.StatusTeacherConfirmed,
	); err != nil {
		writeError(w, http.StatusInternalServerError, "同步重置已终审答卷状态失败")
		return
	}
	if err := tx.Commit(); err != nil {
		writeError(w, http.StatusInternalServerError, "提交创建题目事务失败")
		return
	}
	qid, _ := res.LastInsertId()
	q, err := s.getQuestionItem(qid)
	if err != nil || q == nil {
		writeError(w, http.StatusInternalServerError, "读取新建题目失败")
		return
	}
	writeJSON(w, http.StatusOK, q)
}

func (s *Server) handleUpdateQuestion(w http.ResponseWriter, r *http.Request) {
	user := currentUser(r)
	questionID, err := parsePathID(r, "question_id")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	assignmentID, status, msg := s.findQuestionParentAssignment(questionID, user.ID)
	if status != 0 {
		writeError(w, status, msg)
		return
	}
	if !service.TryStartAssignmentMutation(assignmentID) {
		writeError(w, http.StatusConflict, "该任务正在批量批改/复测中，请等待完成后再修改题目")
		return
	}
	defer service.FinishAssignmentMutation(assignmentID)

	var req questionPayloadRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if st, msg := s.validateQuestionPayload(&req, user.ID); st != 0 {
		writeError(w, st, msg)
		return
	}

	diagInt := 0
	if req.DiagramAsScoringPoint {
		diagInt = 1
	}
	paramsBytes, _ := json.Marshal(req.VerifierParamsJSON)
	checklistBytes, _ := json.Marshal(req.ChecklistItemsJSON)
	rubricFlagsBytes, _ := json.Marshal(req.RubricFlagsJSON)

	tx, err := s.db.Begin()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "开启题目更新事务失败")
		return
	}
	defer func() { _ = tx.Rollback() }()

	var oldRefID sql.NullInt64
	var oldMaxScore float64
	if err := tx.QueryRow(
		`SELECT reference_image_id, max_score FROM assignment_questions WHERE id = ?`,
		questionID,
	).Scan(&oldRefID, &oldMaxScore); err != nil {
		writeError(w, http.StatusInternalServerError, "读取原题目信息失败")
		return
	}

	_, err = tx.Exec(
		`UPDATE assignment_questions
		    SET order_index = ?, question_no = ?, title = ?, capability_tier = ?,
		        max_score = ?, reference_image_id = ?, diagram_as_scoring_point = ?,
		        verifier_plugin = ?, verifier_params_json = ?, checklist_items_json = ?,
		        rubric_flags_json = ?, custom_prompt = ?, standard_answer = ?
		  WHERE id = ?`,
		req.OrderIndex, req.QuestionNo, req.Title, req.CapabilityTier,
		req.MaxScore, req.ReferenceImageID, diagInt,
		req.VerifierPlugin, string(paramsBytes), string(checklistBytes),
		string(rubricFlagsBytes), req.CustomPrompt, req.StandardAnswer, questionID,
	)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "更新题目失败")
		return
	}

	// 若题目满分下调，将已终审答卷降级回待复核并清空终审总分，防止超满分成绩进入正式导出
	if req.MaxScore < oldMaxScore-1e-9 {
		if _, err := tx.Exec(
			`UPDATE submissions
			    SET review_status = ?, final_total = NULL, confirmed_at = NULL
			  WHERE assignment_id = ? AND review_status = ?`,
			model.StatusAIDraft, assignmentID, model.StatusTeacherConfirmed,
		); err != nil {
			writeError(w, http.StatusInternalServerError, "同步重置终审状态失败")
			return
		}
	}

	if err := tx.Commit(); err != nil {
		writeError(w, http.StatusInternalServerError, "提交题目更新失败")
		return
	}

	newRefID := int64(0)
	if req.ReferenceImageID != nil {
		newRefID = *req.ReferenceImageID
	}
	if oldRefID.Valid && oldRefID.Int64 > 0 && oldRefID.Int64 != newRefID {
		service.CleanupOrphanImages(s.db, s.storageDir, []int64{oldRefID.Int64}, nil)
	}

	q, err := s.getQuestionItem(questionID)
	if err != nil || q == nil {
		writeError(w, http.StatusInternalServerError, "读取更新后的题目失败")
		return
	}
	writeJSON(w, http.StatusOK, q)
}

func (s *Server) handleDeleteQuestion(w http.ResponseWriter, r *http.Request) {
	user := currentUser(r)
	questionID, err := parsePathID(r, "question_id")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	assignmentID, status, msg := s.findQuestionParentAssignment(questionID, user.ID)
	if status != 0 {
		writeError(w, status, msg)
		return
	}
	if !service.TryStartAssignmentMutation(assignmentID) {
		writeError(w, http.StatusConflict, "该任务正在批量批改/复测中，请等待完成后再删除题目")
		return
	}
	defer service.FinishAssignmentMutation(assignmentID)

	// 收集关联参考图资产 ID 与裁切图路径，删除题目后回收孤儿磁盘文件
	var candidateAssetIDs []int64
	var candidateCropPaths []string
	var refAssetID sql.NullInt64
	if err := s.db.QueryRow(`SELECT reference_image_id FROM assignment_questions WHERE id = ?`, questionID).Scan(&refAssetID); err == nil && refAssetID.Valid && refAssetID.Int64 > 0 {
		candidateAssetIDs = append(candidateAssetIDs, refAssetID.Int64)
	}
	if cRows, cErr := s.db.Query(
		`SELECT cropped_diagram_path
		   FROM submission_question_grades
		  WHERE question_id = ? AND cropped_diagram_path IS NOT NULL AND cropped_diagram_path != ''`,
		questionID,
	); cErr == nil {
		for cRows.Next() {
			var cp string
			if cRows.Scan(&cp) == nil && cp != "" {
				candidateCropPaths = append(candidateCropPaths, cp)
			}
		}
		_ = cRows.Close()
	}

	tx, err := s.db.BeginTx(r.Context(), nil)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "开启事务失败")
		return
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.Exec(`DELETE FROM assignment_questions WHERE id = ?`, questionID); err != nil {
		writeError(w, http.StatusInternalServerError, "删除题目失败")
		return
	}

	// Recalculate ai_draft_total and final_total for all submissions in this assignment.
	subRows, err := tx.Query(
		`SELECT id, review_status, final_total FROM submissions WHERE assignment_id = ?`,
		assignmentID,
	)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "查询受影响答卷失败")
		return
	}
	type subRec struct {
		id         int64
		status     string
		hasFinal   bool
	}
	var affected []subRec
	for subRows.Next() {
		var sr subRec
		var ft sql.NullFloat64
		if err := subRows.Scan(&sr.id, &sr.status, &ft); err == nil {
			sr.hasFinal = ft.Valid
			affected = append(affected, sr)
		}
	}
	_ = subRows.Close()

	for _, sr := range affected {
		var draftSum, finalSum float64
		err := tx.QueryRow(
			`SELECT COALESCE(SUM(ai_draft_score), 0.0),
			        COALESCE(SUM(COALESCE(final_score, ai_draft_score)), 0.0)
			   FROM submission_question_grades
			  WHERE submission_id = ?`,
			sr.id,
		).Scan(&draftSum, &finalSum)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "重算答卷总分失败")
			return
		}
		draftSum = round1(draftSum)
		finalSum = round1(finalSum)

		// ocr_failed 答卷在 submission_question_grades 中无记录，需保留其高优先级告警分与标签
		if sr.status == model.StatusOCRFailed {
			_, err = tx.Exec(
				`UPDATE submissions SET ai_draft_total = ? WHERE id = ?`,
				draftSum, sr.id,
			)
			if err != nil {
				writeError(w, http.StatusInternalServerError, "更新答卷总分失败")
				return
			}
			continue
		}

		// 同步重算 priority_score 与 priority_tags_json，避免删除题目后复核队列残留过期标签
		priorityScore := 0.0
		priorityTags := make([]string, 0, 4)
		if pRows, pErr := tx.Query(
			`SELECT g.needs_attention, g.attention_reason, q.capability_tier
			   FROM submission_question_grades g
			   JOIN assignment_questions q ON q.id = g.question_id
			  WHERE g.submission_id = ?
			  ORDER BY q.order_index ASC, q.id ASC`,
			sr.id,
		); pErr == nil {
			for pRows.Next() {
				var na int
				var reason, tier string
				if pRows.Scan(&na, &reason, &tier) == nil && na != 0 {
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
			_ = pRows.Close()
		}
		tagsJSON, _ := json.Marshal(priorityTags)

		if sr.status == model.StatusTeacherConfirmed || sr.hasFinal {
			_, err = tx.Exec(
				`UPDATE submissions SET ai_draft_total = ?, final_total = ?, priority_score = ?, priority_tags_json = ? WHERE id = ?`,
				draftSum, finalSum, priorityScore, string(tagsJSON), sr.id,
			)
		} else {
			_, err = tx.Exec(
				`UPDATE submissions SET ai_draft_total = ?, priority_score = ?, priority_tags_json = ? WHERE id = ?`,
				draftSum, priorityScore, string(tagsJSON), sr.id,
			)
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, "更新答卷总分失败")
			return
		}
	}

	if err := tx.Commit(); err != nil {
		writeError(w, http.StatusInternalServerError, "提交删除事务失败")
		return
	}
	if len(candidateAssetIDs) > 0 || len(candidateCropPaths) > 0 {
		service.CleanupOrphanImages(s.db, s.storageDir, candidateAssetIDs, candidateCropPaths)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"deleted_id": questionID,
	})
}

func (s *Server) handleReverseRubric(w http.ResponseWriter, r *http.Request) {
	user := currentUser(r)

	maxMem := s.cfg.MaxUploadBytes()
	r.Body = http.MaxBytesReader(w, r.Body, maxMem+(1<<20))
	if err := r.ParseMultipartForm(maxMem); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeError(w, http.StatusRequestEntityTooLarge, "参考图体积超出上传上限")
			return
		}
		writeError(w, http.StatusBadRequest, "解析上传表单失败")
		return
	}
	defer func() {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
	}()

	tier := strings.TrimSpace(r.FormValue("capability_tier"))
	if tier == "" {
		tier = model.TierL3CircuitDrawing
	}
	if !model.ValidCapabilityTier(tier) {
		writeError(w, http.StatusBadRequest, "不支持的能力分级："+tier)
		return
	}

	file, header, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "请上传标准参考图文件 (file)")
		return
	}
	defer file.Close()

	maxUpload := s.cfg.MaxUploadBytes()
	rawBytes, err := io.ReadAll(io.LimitReader(file, maxUpload+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "读取上传图片失败")
		return
	}
	if int64(len(rawBytes)) > maxUpload {
		writeError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("参考图超过大小限制（上限 %d MB）", s.cfg.MaxUploadMB))
		return
	}

	asset, _, err := service.IngestImageWithOptions(
		s.db, user.ID, s.storageDir, rawBytes, header.Filename,
		s.cfg.MaxUploadBytes(), service.ImageIngestOptionsFromConfig(s.cfg),
	)
	if err != nil {
		if errors.Is(err, service.ErrInvalidImageInput) {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, "图片入库失败："+err.Error())
		return
	}

	draft := service.ReverseEngineerRubricFromTier(tier)
	refURL := fmt.Sprintf("/api/images/%d/preview", asset.ID)

	resp := map[string]any{
		"reference_image_id":       asset.ID,
		"reference_image_url":      refURL,
		"suggested_title":          draft["suggested_title"],
		"verifier_plugin":          draft["verifier_plugin"],
		"verifier_params":          draft["verifier_params"],
		"diagram_as_scoring_point": draft["diagram_as_scoring_point"],
		"checklist_items":          draft["checklist_items"],
		"note":                     draft["note"],
		"draft":                    draft,
	}
	writeJSON(w, http.StatusOK, resp)
}

// Assignment & Question DB helpers

func (s *Server) loadOwnedAssignment(assignmentID, userID int64) (*model.Assignment, int, string) {
	var a model.Assignment
	var ownerID sql.NullInt64
	var rosterRaw string
	err := s.db.QueryRow(
		`SELECT id, owner_id, title, course_name, total_score, roster_json FROM assignments WHERE id = ?`,
		assignmentID,
	).Scan(&a.ID, &ownerID, &a.Title, &a.CourseName, &a.TotalScore, &rosterRaw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, http.StatusNotFound, "作业任务不存在"
	}
	if err != nil {
		return nil, http.StatusInternalServerError, "查询作业任务失败"
	}
	if !ownerID.Valid || ownerID.Int64 != userID {
		return nil, http.StatusForbidden, "无权访问该作业任务"
	}
	v := ownerID.Int64
	a.OwnerID = &v
	a.Roster = []model.RosterEntry{}
	_ = json.Unmarshal([]byte(rosterRaw), &a.Roster)
	return &a, 0, ""
}

func (s *Server) findQuestionParentAssignment(questionID, userID int64) (int64, int, string) {
	var assignmentID int64
	var ownerID sql.NullInt64
	err := s.db.QueryRow(
		`SELECT q.assignment_id, a.owner_id
		   FROM assignment_questions q
		   JOIN assignments a ON a.id = q.assignment_id
		  WHERE q.id = ?`,
		questionID,
	).Scan(&assignmentID, &ownerID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, http.StatusNotFound, "题目不存在"
	}
	if err != nil {
		return 0, http.StatusInternalServerError, "查询题目失败"
	}
	if !ownerID.Valid || ownerID.Int64 != userID {
		return 0, http.StatusForbidden, "无权操作该题目"
	}
	return assignmentID, 0, ""
}

func (s *Server) buildAssignmentSummary(assignmentID int64) (*AssignmentSummary, error) {
	var sum AssignmentSummary
	var rosterRaw string
	err := s.db.QueryRow(
		`SELECT id, title, course_name, total_score, roster_json FROM assignments WHERE id = ?`,
		assignmentID,
	).Scan(&sum.ID, &sum.Title, &sum.CourseName, &sum.TotalScore, &rosterRaw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	var roster []model.RosterEntry
	_ = json.Unmarshal([]byte(rosterRaw), &roster)
	if roster == nil {
		roster = []model.RosterEntry{}
	}
	sum.RosterCount = len(roster)
	// 名单全量下发：收图页学生搜索/批量绑定与名单导入回显共用。
	sum.RosterJSON = roster

	_ = s.db.QueryRow(`SELECT COUNT(1) FROM assignment_questions WHERE assignment_id = ?`, assignmentID).Scan(&sum.QuestionCount)

	_ = s.db.QueryRow(
		`SELECT COUNT(1),
		        COALESCE(SUM(CASE WHEN review_status IN ('ai_draft', 'teacher_confirmed') THEN 1 ELSE 0 END), 0),
		        COALESCE(SUM(CASE WHEN review_status = 'teacher_confirmed' THEN 1 ELSE 0 END), 0)
		   FROM submissions
		  WHERE assignment_id = ?`,
		assignmentID,
	).Scan(&sum.SubmittedCount, &sum.GradedCount, &sum.ConfirmedCount)

	sum.PendingReviewCount = sum.SubmittedCount - sum.ConfirmedCount
	sum.CanPublishOfficial = sum.SubmittedCount > 0 && sum.PendingReviewCount == 0
	return &sum, nil
}

func (s *Server) listQuestionItems(assignmentID int64) ([]QuestionItem, error) {
	rows, err := s.db.Query(
		`SELECT id, assignment_id, order_index, question_no, title, capability_tier,
		        max_score, reference_image_id, diagram_as_scoring_point, verifier_plugin,
		        verifier_params_json, checklist_items_json, rubric_flags_json, custom_prompt, standard_answer
		   FROM assignment_questions
		  WHERE assignment_id = ?
		  ORDER BY order_index ASC, id ASC`,
		assignmentID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]QuestionItem, 0)
	for rows.Next() {
		q, err := scanQuestionItem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, q)
	}
	return out, rows.Err()
}

func (s *Server) getQuestionItem(questionID int64) (*QuestionItem, error) {
	rows, err := s.db.Query(
		`SELECT id, assignment_id, order_index, question_no, title, capability_tier,
		        max_score, reference_image_id, diagram_as_scoring_point, verifier_plugin,
		        verifier_params_json, checklist_items_json, rubric_flags_json, custom_prompt, standard_answer
		   FROM assignment_questions
		  WHERE id = ?`,
		questionID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	if !rows.Next() {
		return nil, nil
	}
	q, err := scanQuestionItem(rows)
	if err != nil {
		return nil, err
	}
	return &q, nil
}

func scanQuestionItem(rows *sql.Rows) (QuestionItem, error) {
	var q QuestionItem
	var refID sql.NullInt64
	var diagInt int
	var plugin sql.NullString
	var paramsRaw, checklistRaw string
	var rubricFlagsRaw sql.NullString
	if err := rows.Scan(
		&q.ID, &q.AssignmentID, &q.OrderIndex, &q.QuestionNo, &q.Title, &q.CapabilityTier,
		&q.MaxScore, &refID, &diagInt, &plugin,
		&paramsRaw, &checklistRaw, &rubricFlagsRaw, &q.CustomPrompt, &q.StandardAnswer,
	); err != nil {
		return q, err
	}
	if refID.Valid {
		v := refID.Int64
		q.ReferenceImageID = &v
		u := fmt.Sprintf("/api/images/%d/preview", v)
		q.ReferenceImageURL = &u
	}
	q.DiagramAsScoringPoint = diagInt != 0
	if plugin.Valid && strings.TrimSpace(plugin.String) != "" {
		v := plugin.String
		q.VerifierPlugin = &v
	}
	q.VerifierParamsJSON = map[string]any{}
	_ = json.Unmarshal([]byte(paramsRaw), &q.VerifierParamsJSON)
	q.ChecklistItemsJSON = []model.ChecklistItem{}
	_ = json.Unmarshal([]byte(checklistRaw), &q.ChecklistItemsJSON)
	q.RubricFlagsJSON = map[string]any{}
	if rubricFlagsRaw.Valid && strings.TrimSpace(rubricFlagsRaw.String) != "" {
		_ = json.Unmarshal([]byte(rubricFlagsRaw.String), &q.RubricFlagsJSON)
		if q.RubricFlagsJSON == nil {
			q.RubricFlagsJSON = map[string]any{}
		}
	}
	return q, nil
}
