package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"smartgrader/backend/internal/model"
)

// TestRound39RubricFlagsAndPluginTightening 验证 rubric_flags_json 的 CRUD 与校验，以及验算器插件兼容性收紧规则。
func TestRound39RubricFlagsAndPluginTightening(t *testing.T) {
	srv := newTestServer(t)
	tok, prof := registerUser(t, srv, "r39_teacher", "R39 教师", "Pass123456!")

	res, err := srv.db.Exec(
		`INSERT INTO assignments (owner_id, title, course_name, total_score, roster_json) VALUES (?, '第39轮计组API测试', '计算机组成原理 (408)', 100, '[]')`,
		prof.ID,
	)
	if err != nil {
		t.Fatalf("插入测试作业失败: %v", err)
	}
	aid, _ := res.LastInsertId()

	postQuestion := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/assignments/%d/questions", aid), strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec
	}

	putQuestion := func(qid int64, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPut, fmt.Sprintf("/api/questions/%d", qid), strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec
	}

	// 1. 创建题目时持久化合法的 rubric_flags_json.co_question_type
	rec := postQuestion(`{
		"order_index": 1,
		"question_no": "第 1 题",
		"title": "海明码校验位计算",
		"capability_tier": "L1_TEXT",
		"max_score": 15,
		"rubric_flags_json": {"co_question_type": "hamming_ecc", "strict_unit": true},
		"verifier_params_json": {},
		"checklist_items_json": []
	}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("创建合法 rubric_flags_json 题目应返回 200，实际 %d: %s", rec.Code, rec.Body.String())
	}
	var created QuestionItem
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("解析新建题目失败: %v", err)
	}
	if got := created.RubricFlagsJSON["co_question_type"]; got != "hamming_ecc" {
		t.Fatalf("期望 co_question_type=hamming_ecc，实际 %v", got)
	}
	if got := created.RubricFlagsJSON["strict_unit"]; got != true {
		t.Fatalf("期望保留其他 flag strict_unit=true，实际 %v", got)
	}

	// 2. 更新题目时规范化大小写并持久化
	rec = putQuestion(created.ID, `{
		"order_index": 1,
		"question_no": "第 1 题",
		"title": "寻址方式计算",
		"capability_tier": "L1_TEXT",
		"max_score": 15,
		"rubric_flags_json": {"co_question_type": "  ISA_ADDRESSING  "},
		"verifier_params_json": {},
		"checklist_items_json": []
	}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("更新合法 rubric_flags_json 题目应返回 200，实际 %d: %s", rec.Code, rec.Body.String())
	}
	var updated QuestionItem
	if err := json.Unmarshal(rec.Body.Bytes(), &updated); err != nil {
		t.Fatalf("解析更新题目失败: %v", err)
	}
	if got := updated.RubricFlagsJSON["co_question_type"]; got != "isa_addressing" {
		t.Fatalf("期望规范化后 co_question_type=isa_addressing，实际 %v", got)
	}

	// 3. 更新题目传空字符串应清除 co_question_type 覆盖
	rec = putQuestion(created.ID, `{
		"order_index": 1,
		"question_no": "第 1 题",
		"title": "寻址方式计算",
		"capability_tier": "L1_TEXT",
		"max_score": 15,
		"rubric_flags_json": {"co_question_type": "   "},
		"verifier_params_json": {},
		"checklist_items_json": []
	}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("清空 co_question_type 应返回 200，实际 %d: %s", rec.Code, rec.Body.String())
	}
	var cleared QuestionItem
	if err := json.Unmarshal(rec.Body.Bytes(), &cleared); err != nil {
		t.Fatalf("解析清空覆盖后的题目失败: %v", err)
	}
	if _, exists := cleared.RubricFlagsJSON["co_question_type"]; exists {
		t.Fatalf("期望清除 co_question_type 键，实际仍存在: %v", cleared.RubricFlagsJSON)
	}

	// 4. 非法 co_question_type 与非字符串类型均返回 400
	rec = postQuestion(`{
		"order_index": 2,
		"question_no": "第 2 题",
		"title": "非法题型",
		"capability_tier": "L1_TEXT",
		"max_score": 10,
		"rubric_flags_json": {"co_question_type": "unknown_co_type"},
		"verifier_params_json": {},
		"checklist_items_json": []
	}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("非法 co_question_type 应返回 400，实际 %d: %s", rec.Code, rec.Body.String())
	}

	rec = postQuestion(`{
		"order_index": 2,
		"question_no": "第 2 题",
		"title": "非法类型",
		"capability_tier": "L1_TEXT",
		"max_score": 10,
		"rubric_flags_json": {"co_question_type": 123},
		"verifier_params_json": {},
		"checklist_items_json": []
	}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("非字符串 co_question_type 应返回 400，实际 %d: %s", rec.Code, rec.Body.String())
	}

	// 5. 收紧规则：L1_TEXT + cache_direct_map -> 400；L1_DIAGRAM_CALC + cache_direct_map -> 200
	rec = postQuestion(`{
		"order_index": 3,
		"question_no": "第 3 题",
		"title": "Cache 直接映射错配",
		"capability_tier": "L1_TEXT",
		"max_score": 15,
		"verifier_plugin": "cache_direct_map",
		"verifier_params_json": {},
		"checklist_items_json": []
	}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("L1_TEXT + cache_direct_map 应返回 400，实际 %d: %s", rec.Code, rec.Body.String())
	}

	rec = postQuestion(`{
		"order_index": 3,
		"question_no": "第 3 题",
		"title": "Cache 直接映射",
		"capability_tier": "L1_DIAGRAM_CALC",
		"max_score": 15,
		"verifier_plugin": "cache_direct_map",
		"verifier_params_json": {},
		"checklist_items_json": []
	}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("L1_DIAGRAM_CALC + cache_direct_map 应返回 200，实际 %d: %s", rec.Code, rec.Body.String())
	}

	// 6. 新增插件兼容矩阵：cache_set_assoc / memory_expansion 允许 L1_TEXT 与 L1_DIAGRAM_CALC，拒绝 L2/L3
	for _, tc := range []struct {
		tier       string
		plugin     string
		expectCode int
	}{
		{model.TierL1Text, "cache_set_assoc", http.StatusOK},
		{model.TierL1DiagramCalc, "cache_set_assoc", http.StatusOK},
		{model.TierL1Text, "memory_expansion", http.StatusOK},
		{model.TierL1DiagramCalc, "memory_expansion", http.StatusOK},
		{model.TierL2BinaryVertical, "cache_set_assoc", http.StatusBadRequest},
		{model.TierL3CircuitDrawing, "memory_expansion", http.StatusBadRequest},
	} {
		rec = postQuestion(fmt.Sprintf(`{
			"order_index": 4,
			"question_no": "测试题",
			"title": "插件兼容测试",
			"capability_tier": "%s",
			"max_score": 10,
			"verifier_plugin": "%s",
			"verifier_params_json": {},
			"checklist_items_json": []
		}`, tc.tier, tc.plugin))
		if rec.Code != tc.expectCode {
			t.Fatalf("组合 (%s, %s) 期望状态码 %d，实际 %d: %s", tc.tier, tc.plugin, tc.expectCode, rec.Code, rec.Body.String())
		}
	}
}

// TestRound39AnalyticsCOTypeStatsAndGradedCount 验证学情统计中 co_type_stats、graded_question_count 与 top_error_tags 聚合逻辑。
func TestRound39AnalyticsCOTypeStatsAndGradedCount(t *testing.T) {
	srv := newTestServer(t)
	tok, prof := registerUser(t, srv, "r39_ana", "R39 学情教师", "Pass123456!")

	res, err := srv.db.Exec(
		`INSERT INTO assignments (owner_id, title, course_name, total_score, roster_json) VALUES (?, '计组学情聚合测试', '计算机组成原理 (408)', 100, '[]')`,
		prof.ID,
	)
	if err != nil {
		t.Fatalf("插入作业失败: %v", err)
	}
	aid, _ := res.LastInsertId()

	// 题目 1：Cache 直接映射（已评，薄弱）
	q1Res, _ := srv.db.Exec(
		`INSERT INTO assignment_questions (assignment_id, order_index, question_no, title, capability_tier, max_score, verifier_plugin, verifier_params_json, checklist_items_json, rubric_flags_json)
		 VALUES (?, 1, '第 1 题', 'Cache 直接映射地址划分', 'L1_DIAGRAM_CALC', 20, 'cache_direct_map', '{}', '[]', '{}')`,
		aid,
	)
	q1ID, _ := q1Res.LastInsertId()

	// 题目 2：显式覆盖为 hamming_ecc（已评，掌握良好）
	q2Res, _ := srv.db.Exec(
		`INSERT INTO assignment_questions (assignment_id, order_index, question_no, title, capability_tier, max_score, verifier_plugin, verifier_params_json, checklist_items_json, rubric_flags_json)
		 VALUES (?, 2, '第 2 题', '简答题测试', 'L1_TEXT', 20, NULL, '{}', '[]', '{"co_question_type":"hamming_ecc"}')`,
		aid,
	)
	q2ID, _ := q2Res.LastInsertId()

	// 题目 3：L3 电路图（未评，验证 graded_question_count == 0）
	_, _ = srv.db.Exec(
		`INSERT INTO assignment_questions (assignment_id, order_index, question_no, title, capability_tier, max_score, verifier_plugin, verifier_params_json, checklist_items_json, rubric_flags_json)
		 VALUES (?, 3, '第 3 题', '时序图与连线', 'L3_CIRCUIT_DRAWING', 20, NULL, '{}', '[]', '{"co_question_type":"circuit_timing"}')`,
		aid,
	)

	// 两位学生的已评答卷
	sub1Res, _ := srv.db.Exec(
		`INSERT INTO submissions (assignment_id, student_no, student_name, page_image_ids_json, review_status, ai_draft_total, final_total)
		 VALUES (?, '2025001', '张三', '[]', 'teacher_confirmed', 28, 28)`,
		aid,
	)
	sub1ID, _ := sub1Res.LastInsertId()

	sub2Res, _ := srv.db.Exec(
		`INSERT INTO submissions (assignment_id, student_no, student_name, page_image_ids_json, review_status, ai_draft_total, final_total)
		 VALUES (?, '2025002', '李四', '[]', 'teacher_confirmed', 30, 30)`,
		aid,
	)
	sub2ID, _ := sub2Res.LastInsertId()

	// 题目 1 两次批改均带 error_tags：tag_bits_mismatch(2), dirty_bit_omitted(2), index_bits_mismatch(1), offset_bits_mismatch(1)
	diff1 := `{"error_tags":["tag_bits_mismatch","dirty_bit_omitted","index_bits_mismatch"]}`
	diff2 := `{"error_tags":["tag_bits_mismatch","dirty_bit_omitted","offset_bits_mismatch"]}`
	_, _ = srv.db.Exec(
		`INSERT INTO submission_question_grades (submission_id, question_id, ai_draft_score, final_score, verifier_diff_json) VALUES (?, ?, 10, 10, ?)`,
		sub1ID, q1ID, diff1,
	)
	_, _ = srv.db.Exec(
		`INSERT INTO submission_question_grades (submission_id, question_id, ai_draft_score, final_score, verifier_diff_json) VALUES (?, ?, 12, 12, ?)`,
		sub2ID, q1ID, diff2,
	)
	// 题目 2 两次批改得分率 90%
	_, _ = srv.db.Exec(
		`INSERT INTO submission_question_grades (submission_id, question_id, ai_draft_score, final_score, verifier_diff_json) VALUES (?, ?, 18, 18, '{}')`,
		sub1ID, q2ID,
	)
	_, _ = srv.db.Exec(
		`INSERT INTO submission_question_grades (submission_id, question_id, ai_draft_score, final_score, verifier_diff_json) VALUES (?, ?, 18, 18, '{}')`,
		sub2ID, q2ID,
	)

	req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/assignments/%d/analytics", aid), nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("学情接口应返回 200，实际 %d: %s", rec.Code, rec.Body.String())
	}

	var resp AnalyticsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("解析学情响应失败: %v", err)
	}

	// 验证逐题 co_question_type
	qByNo := make(map[string]AnalyticsQuestionRow)
	for _, row := range resp.QuestionStats {
		qByNo[row.QuestionNo] = row
	}
	if qByNo["第 1 题"].COQuestionType != "cache_direct_map" {
		t.Fatalf("第 1 题期望 co_question_type=cache_direct_map，实际 %q", qByNo["第 1 题"].COQuestionType)
	}
	if qByNo["第 2 题"].COQuestionType != "hamming_ecc" {
		t.Fatalf("第 2 题期望显式覆盖 co_question_type=hamming_ecc，实际 %q", qByNo["第 2 题"].COQuestionType)
	}

	// 验证 co_tier_stats 的 graded_question_count
	tierMap := make(map[string]AnalyticsTierStat)
	for _, ts := range resp.COTierStats {
		tierMap[ts.CapabilityTier] = ts
	}
	if tierMap[model.TierL1DiagramCalc].GradedQuestionCount != 1 {
		t.Fatalf("L1_DIAGRAM_CALC 期望 graded_question_count=1，实际 %d", tierMap[model.TierL1DiagramCalc].GradedQuestionCount)
	}
	if tierMap[model.TierL3CircuitDrawing].GradedQuestionCount != 0 {
		t.Fatalf("L3_CIRCUIT_DRAWING 期望 graded_question_count=0，实际 %d", tierMap[model.TierL3CircuitDrawing].GradedQuestionCount)
	}

	// 验证 co_type_stats 聚合与 Top 3 错因标签
	coMap := make(map[string]AnalyticsCOTypeStat)
	for _, cs := range resp.COTypeStats {
		coMap[cs.COQuestionType] = cs
	}
	cacheStat, ok := coMap["cache_direct_map"]
	if !ok {
		t.Fatalf("co_type_stats 缺少 cache_direct_map: %+v", resp.COTypeStats)
	}
	if cacheStat.QuestionCount != 1 || cacheStat.GradedQuestionCount != 1 || cacheStat.WeakQuestionCount != 1 {
		t.Fatalf("cache_direct_map 聚合数值异常: %+v", cacheStat)
	}
	if cacheStat.AvgScoreRatePct != 55.0 {
		t.Fatalf("cache_direct_map 期望均率 55.0，实际 %.1f", cacheStat.AvgScoreRatePct)
	}
	if len(cacheStat.TopErrorTags) != 3 {
		t.Fatalf("cache_direct_map 期望 Top 3 错因标签，实际 %v", cacheStat.TopErrorTags)
	}
	// dirty_bit_omitted(2) 和 tag_bits_mismatch(2) 排前二（同频次按字典序），index_bits_mismatch(1) 排第三
	if cacheStat.TopErrorTags[0] != "dirty_bit_omitted" || cacheStat.TopErrorTags[1] != "tag_bits_mismatch" || cacheStat.TopErrorTags[2] != "index_bits_mismatch" {
		t.Fatalf("Top 3 错因标签排序不符预期: %v", cacheStat.TopErrorTags)
	}

	circuitStat, ok := coMap["circuit_timing"]
	if !ok || circuitStat.GradedQuestionCount != 0 || circuitStat.QuestionCount != 1 {
		t.Fatalf("circuit_timing 未评题型聚合异常: %+v", circuitStat)
	}
}
