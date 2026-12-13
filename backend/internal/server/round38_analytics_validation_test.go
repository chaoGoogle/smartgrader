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

// TestRound38QuestionVerifierPluginValidation 校验新增/修改题目时验算器插件与题型分级的匹配校验。
func TestRound38QuestionVerifierPluginValidation(t *testing.T) {
	srv := newTestServer(t)
	tok, prof := registerUser(t, srv, "r38_teacher", "R38 教师", "Pass123456!")

	res, err := srv.db.Exec(
		`INSERT INTO assignments (owner_id, title, course_name, total_score, roster_json) VALUES (?, '第38轮校验测试', '计组', 100, '[]')`,
		prof.ID,
	)
	if err != nil {
		t.Fatalf("insert assignment: %v", err)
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

	// 1. 合法组合：L1_TEXT + ieee754_float -> 200
	rec := postQuestion(`{
		"order_index": 1,
		"question_no": "第 1 题",
		"title": "IEEE 754 浮点转换",
		"capability_tier": "L1_TEXT",
		"max_score": 15,
		"verifier_plugin": "ieee754_float",
		"verifier_params_json": {"precision": "single", "input_value": "-12.625"},
		"checklist_items_json": []
	}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for L1_TEXT + ieee754_float, got %d %s", rec.Code, rec.Body.String())
	}
	var createdQ QuestionItem
	if err := json.Unmarshal(rec.Body.Bytes(), &createdQ); err != nil {
		t.Fatalf("decode created question: %v", err)
	}

	// 2. 合法组合：L1_DIAGRAM_CALC + pipeline_perf -> 200
	rec = postQuestion(`{
		"order_index": 2,
		"question_no": "第 2 题",
		"title": "五段流水线性能计算",
		"capability_tier": "L1_DIAGRAM_CALC",
		"max_score": 20,
		"verifier_plugin": "pipeline_perf",
		"verifier_params_json": {"stages": 5, "instruction_count": 100, "stall_cycles": 10},
		"checklist_items_json": []
	}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for L1_DIAGRAM_CALC + pipeline_perf, got %d %s", rec.Code, rec.Body.String())
	}

	// 3. 合法组合：L2_BINARY_VERTICAL + booth_mul -> 200
	rec = postQuestion(`{
		"order_index": 3,
		"question_no": "第 3 题",
		"title": "Booth 补码一位乘",
		"capability_tier": "L2_BINARY_VERTICAL",
		"max_score": 20,
		"verifier_plugin": "booth_mul",
		"verifier_params_json": {"x": "-0.1101", "y": "0.1011"},
		"checklist_items_json": []
	}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for L2_BINARY_VERTICAL + booth_mul, got %d %s", rec.Code, rec.Body.String())
	}

	// 4. 题型不匹配：L1_TEXT + booth_mul -> 400
	rec = postQuestion(`{
		"order_index": 4,
		"question_no": "第 4 题",
		"title": "错配测试1",
		"capability_tier": "L1_TEXT",
		"max_score": 10,
		"verifier_plugin": "booth_mul",
		"verifier_params_json": {},
		"checklist_items_json": []
	}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for L1_TEXT + booth_mul, got %d %s", rec.Code, rec.Body.String())
	}

	// 5. 题型不匹配：L2_BINARY_VERTICAL + cache_direct_map -> 400
	rec = postQuestion(`{
		"order_index": 5,
		"question_no": "第 5 题",
		"title": "错配测试2",
		"capability_tier": "L2_BINARY_VERTICAL",
		"max_score": 10,
		"verifier_plugin": "cache_direct_map",
		"verifier_params_json": {},
		"checklist_items_json": []
	}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for L2_BINARY_VERTICAL + cache_direct_map, got %d %s", rec.Code, rec.Body.String())
	}

	// 6. 题型不匹配：L3_CIRCUIT_DRAWING + cache_direct_map -> 400
	rec = postQuestion(`{
		"order_index": 6,
		"question_no": "第 6 题",
		"title": "错配测试3",
		"capability_tier": "L3_CIRCUIT_DRAWING",
		"max_score": 20,
		"verifier_plugin": "cache_direct_map",
		"verifier_params_json": {},
		"checklist_items_json": []
	}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for L3_CIRCUIT_DRAWING + cache_direct_map, got %d %s", rec.Code, rec.Body.String())
	}

	// 7. 未知插件名 -> 400
	rec = postQuestion(`{
		"order_index": 7,
		"question_no": "第 7 题",
		"title": "未知插件测试",
		"capability_tier": "L1_DIAGRAM_CALC",
		"max_score": 10,
		"verifier_plugin": "nonexistent_verifier",
		"verifier_params_json": {},
		"checklist_items_json": []
	}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unknown plugin, got %d %s", rec.Code, rec.Body.String())
	}

	// 8. PUT 修改题目为不匹配插件 -> 400
	putBody := `{
		"order_index": 1,
		"question_no": "第 1 题",
		"title": "IEEE 754 浮点转换",
		"capability_tier": "L1_TEXT",
		"max_score": 15,
		"verifier_plugin": "restoring_div",
		"verifier_params_json": {},
		"checklist_items_json": []
	}`
	putReq := httptest.NewRequest(http.MethodPut, fmt.Sprintf("/api/questions/%d", createdQ.ID), strings.NewReader(putBody))
	putReq.Header.Set("Authorization", "Bearer "+tok)
	putReq.Header.Set("Content-Type", "application/json")
	putRec := httptest.NewRecorder()
	srv.ServeHTTP(putRec, putReq)
	if putRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on PUT mismatched plugin, got %d %s", putRec.Code, putRec.Body.String())
	}
}

// TestRound38AnalyticsEnrichedMissedPointsAndTierStats 校验学情接口返回的薄弱采分点、题型分层统计与重点关注计数。
func TestRound38AnalyticsEnrichedMissedPointsAndTierStats(t *testing.T) {
	srv := newTestServer(t)
	tok, prof := registerUser(t, srv, "r38_analytics", "R38 学情教师", "Pass123456!")

	res, err := srv.db.Exec(
		`INSERT INTO assignments (owner_id, title, course_name, total_score, roster_json) VALUES (?, '第38轮学情测试', '计组', 50, '[]')`,
		prof.ID,
	)
	if err != nil {
		t.Fatalf("insert assignment: %v", err)
	}
	aid, _ := res.LastInsertId()

	res, err = srv.db.Exec(
		`INSERT INTO assignment_questions (assignment_id, order_index, question_no, title, capability_tier, max_score, verifier_plugin, verifier_params_json, checklist_items_json, rubric_flags_json)
		 VALUES (?, 1, '第 1 题', 'Cache 直接映射', 'L1_DIAGRAM_CALC', 25, 'cache_direct_map', '{}', '[]', '{}')`,
		aid,
	)
	if err != nil {
		t.Fatalf("insert q1: %v", err)
	}
	q1ID, _ := res.LastInsertId()

	res, err = srv.db.Exec(
		`INSERT INTO assignment_questions (assignment_id, order_index, question_no, title, capability_tier, max_score, verifier_plugin, verifier_params_json, checklist_items_json, rubric_flags_json)
		 VALUES (?, 2, '第 2 题', 'Booth 补码乘', 'L2_BINARY_VERTICAL', 25, 'booth_mul', '{}', '[]', '{}')`,
		aid,
	)
	if err != nil {
		t.Fatalf("insert q2: %v", err)
	}
	q2ID, _ := res.LastInsertId()

	// 插入两份已批改答卷
	res, err = srv.db.Exec(
		`INSERT INTO submissions (assignment_id, student_no, student_name, page_image_ids_json, review_status, ai_draft_total, final_total)
		 VALUES (?, '2026001', '张三', '[]', ?, 35.0, 35.0)`,
		aid, model.StatusTeacherConfirmed,
	)
	if err != nil {
		t.Fatalf("insert sub1: %v", err)
	}
	sub1ID, _ := res.LastInsertId()

	res, err = srv.db.Exec(
		`INSERT INTO submissions (assignment_id, student_no, student_name, page_image_ids_json, review_status, ai_draft_total, final_total)
		 VALUES (?, '2026002', '李四', '[]', ?, 37.0, NULL)`,
		aid, model.StatusAIDraft,
	)
	if err != nil {
		t.Fatalf("insert sub2: %v", err)
	}
	sub2ID, _ := res.LastInsertId()

	// 第 1 题：两份都失分于「总容量计算」，一份部分失分于「Tag 位数」，得分率 = (12 + 16)/2 / 25 = 56% (<70%, weak)
	q1Diff1 := `{"plugin_id":"cache_direct_map","score_points":[
		{"label":"总容量计算","points":10,"status":"miss"},
		{"label":"Tag 位数","points":5,"status":"partial"},
		{"label":"块内偏移","points":5,"status":"hit"},
		{"label":"有效位与脏位","points":5,"status":"miss"}
	]}`
	q1Diff2 := `{"plugin_id":"cache_direct_map","score_points":[
		{"label":"总容量计算","points":10,"status":"miss"},
		{"label":"Tag 位数","points":5,"status":"hit"},
		{"label":"块内偏移","points":5,"status":"hit"},
		{"label":"行号位数","points":5,"status":"miss"}
	]}`
	if _, err := srv.db.Exec(
		`INSERT INTO submission_question_grades (submission_id, question_id, ai_draft_score, final_score, verifier_diff_json, checklist_state_json, needs_attention, teacher_adjusted)
		 VALUES (?, ?, 12.0, 12.0, ?, '[]', 1, 1), (?, ?, 16.0, NULL, ?, '[]', 1, 0)`,
		sub1ID, q1ID, q1Diff1, sub2ID, q1ID, q1Diff2,
	); err != nil {
		t.Fatalf("insert q1 grades: %v", err)
	}

	// 第 2 题：掌握良好（得分率 = (23 + 21)/2 / 25 = 88%）
	q2Diff := `{"plugin_id":"booth_mul","score_points":[{"label":"双符号位补码","points":10,"status":"hit"}]}`
	if _, err := srv.db.Exec(
		`INSERT INTO submission_question_grades (submission_id, question_id, ai_draft_score, final_score, verifier_diff_json, checklist_state_json, needs_attention, teacher_adjusted)
		 VALUES (?, ?, 23.0, 23.0, ?, '[]', 0, 0), (?, ?, 21.0, NULL, ?, '[]', 0, 0)`,
		sub1ID, q2ID, q2Diff, sub2ID, q2ID, q2Diff,
	); err != nil {
		t.Fatalf("insert q2 grades: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/assignments/%d/analytics", aid), nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET analytics failed: %d %s", rec.Code, rec.Body.String())
	}

	var resp AnalyticsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode analytics response: %v", err)
	}

	if len(resp.QuestionStats) != 2 {
		t.Fatalf("expected 2 question stats, got %d", len(resp.QuestionStats))
	}

	q1Stat := resp.QuestionStats[0]
	if q1Stat.VerifierPlugin == nil || *q1Stat.VerifierPlugin != "cache_direct_map" {
		t.Fatalf("expected q1 verifier_plugin=cache_direct_map, got %v", q1Stat.VerifierPlugin)
	}
	if q1Stat.NeedsAttentionCount != 2 {
		t.Fatalf("expected q1 needs_attention_count=2, got %d", q1Stat.NeedsAttentionCount)
	}
	if q1Stat.TeacherAdjustedCount != 1 {
		t.Fatalf("expected q1 teacher_adjusted_count=1, got %d", q1Stat.TeacherAdjustedCount)
	}
	if len(q1Stat.TopMissedPoints) != 3 {
		t.Fatalf("expected q1 top_missed_points capped at 3, got %d (%+v)", len(q1Stat.TopMissedPoints), q1Stat.TopMissedPoints)
	}
	if q1Stat.TopMissedPoints[0].Label != "总容量计算" || q1Stat.TopMissedPoints[0].MissCount != 2 || q1Stat.TopMissedPoints[0].MissRatePct != 100.0 {
		t.Fatalf("unexpected top missed point[0]: %+v", q1Stat.TopMissedPoints[0])
	}
	if !strings.Contains(q1Stat.Advice, "高频失分：总容量计算") {
		t.Fatalf("expected q1 advice to cite top missed point, got %q", q1Stat.Advice)
	}

	// 验证 co_tier_stats
	if len(resp.COTierStats) != 2 {
		t.Fatalf("expected 2 co_tier_stats, got %d (%+v)", len(resp.COTierStats), resp.COTierStats)
	}
	if resp.COTierStats[0].CapabilityTier != model.TierL1DiagramCalc || resp.COTierStats[0].QuestionCount != 1 || resp.COTierStats[0].WeakCount != 1 {
		t.Fatalf("unexpected co_tier_stats[0]: %+v", resp.COTierStats[0])
	}
	if resp.COTierStats[1].CapabilityTier != model.TierL2BinaryVertical || resp.COTierStats[1].QuestionCount != 1 || resp.COTierStats[1].WeakCount != 0 {
		t.Fatalf("unexpected co_tier_stats[1]: %+v", resp.COTierStats[1])
	}
}
