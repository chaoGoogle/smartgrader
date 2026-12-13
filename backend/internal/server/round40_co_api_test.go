package server

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"smartgrader/backend/internal/db"
	"smartgrader/backend/internal/model"
)

// TestRound40VerifierParamsValidationAndNewPlugins 验证第 40 轮新增校验器参数结构化校验、新插件 ID 与 14 类 CO 题型支持。
func TestRound40VerifierParamsValidationAndNewPlugins(t *testing.T) {
	srv := newTestServer(t)
	tok, prof := registerUser(t, srv, "r40_teacher", "R40 教师", "Pass123456!")

	res, err := srv.db.Exec(
		`INSERT INTO assignments (owner_id, title, course_name, total_score, roster_json) VALUES (?, '第40轮参数校验测试', '计算机组成原理 (408)', 100, '[]')`,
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

	// 1. verifier_params_json 非 JSON 对象应返回 400
	rec := postQuestion(`{
		"order_index": 1,
		"question_no": "第 1 题",
		"title": "非对象参数测试",
		"capability_tier": "L1_DIAGRAM_CALC",
		"max_score": 20,
		"verifier_plugin": "cache_set_assoc",
		"verifier_params_json": [1, 2, 3],
		"checklist_items_json": []
	}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("数组类型的 verifier_params_json 应返回 400，实际 %d: %s", rec.Code, rec.Body.String())
	}

	// 2. cache_set_assoc 非法参数拦截 & 合法规范字段落库
	invalidCases := []struct {
		name   string
		tier   string
		plugin string
		params string
	}{
		{"cache_set_assoc_非2次幂块大小", model.TierL1DiagramCalc, "cache_set_assoc", `{"block_size_bytes": 50, "cache_data_bytes": 32768, "ways": 4}`},
		{"cache_set_assoc_容量小于块大小", model.TierL1DiagramCalc, "cache_set_assoc", `{"block_size_bytes": 128, "cache_data_bytes": 64, "ways": 2}`},
		{"cache_set_assoc_行数小于路数", model.TierL1DiagramCalc, "cache_set_assoc", `{"block_size_bytes": 64, "cache_data_bytes": 128, "ways": 4}`},
		{"memory_expansion_字数不整除", model.TierL1DiagramCalc, "memory_expansion", `{"target_words": 16384, "chip_words": 32768, "target_word_bits": 16, "chip_word_bits": 8}`},
		{"memory_expansion_位宽不整除", model.TierL1DiagramCalc, "memory_expansion", `{"target_words": 65536, "chip_words": 16384, "target_word_bits": 12, "chip_word_bits": 8}`},
		{"virtual_mem_paging_页大小非2次幂", model.TierL1DiagramCalc, "virtual_mem_paging", `{"virtual_addr_bits": 32, "page_size_bytes": 3000}`},
		{"virtual_mem_paging_页偏移大于等于虚地址", model.TierL1DiagramCalc, "virtual_mem_paging", `{"virtual_addr_bits": 12, "page_size_bytes": 4096}`},
		{"isa_addressing_操作码位数不小于指令位宽", model.TierL1Text, "isa_addressing", `{"instruction_bits": 16, "opcode_bits": 16}`},
		{"pipeline_perf_时钟周期非正数", model.TierL1DiagramCalc, "pipeline_perf", `{"stages": 5, "instruction_count": 100, "clock_cycle_ns": 0}`},
		{"pipeline_perf_段延迟含非正数", model.TierL1DiagramCalc, "pipeline_perf", `{"stages": 4, "instruction_count": 50, "stage_delays_ns": [2, -1, 3, 2]}`},
		{"virtual_mem_paging_分级不兼容L2", model.TierL2BinaryVertical, "virtual_mem_paging", `{}`},
		{"isa_addressing_分级不兼容L3", model.TierL3CircuitDrawing, "isa_addressing", `{}`},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			r := postQuestion(fmt.Sprintf(`{
				"order_index": 1,
				"question_no": "测试题",
				"title": "%s",
				"capability_tier": "%s",
				"max_score": 20,
				"verifier_plugin": "%s",
				"verifier_params_json": %s,
				"checklist_items_json": []
			}`, tc.name, tc.tier, tc.plugin, tc.params))
			if r.Code != http.StatusBadRequest {
				t.Fatalf("用例 %s 期望返回 400，实际 %d: %s", tc.name, r.Code, r.Body.String())
			}
		})
	}

	// 3. 合法新插件与 14 类 CO 题型均应通过并持久化
	validCases := []struct {
		name   string
		tier   string
		plugin string
		params string
		coType string
	}{
		{
			name:   "cache_set_assoc_规范字段",
			tier:   model.TierL1DiagramCalc,
			plugin: "cache_set_assoc",
			params: `{"main_mem_addr_bits": 32, "block_size_bytes": 64, "cache_data_bytes": 32768, "ways": 4}`,
			coType: "cache_set_assoc",
		},
		{
			name:   "memory_expansion_规范字段",
			tier:   model.TierL1DiagramCalc,
			plugin: "memory_expansion",
			params: `{"target_words": 65536, "target_word_bits": 16, "chip_words": 16384, "chip_word_bits": 8, "base_address": "0x0000"}`,
			coType: "memory_expansion",
		},
		{
			name:   "virtual_mem_paging_虚存分页",
			tier:   model.TierL1DiagramCalc,
			plugin: "virtual_mem_paging",
			params: `{"virtual_addr_bits": 32, "physical_addr_bits": 24, "page_size_bytes": 4096, "pte_size_bytes": 4, "page_table_levels": 2}`,
			coType: "virtual_memory",
		},
		{
			name:   "isa_addressing_指令寻址",
			tier:   model.TierL1Text,
			plugin: "isa_addressing",
			params: `{"instruction_bits": 16, "opcode_bits": 4, "address_count": 2}`,
			coType: "isa_addressing",
		},
		{
			name:   "pipeline_perf_段延迟与时钟周期",
			tier:   model.TierL1DiagramCalc,
			plugin: "pipeline_perf",
			params: `{"stages": 5, "instruction_count": 100, "clock_cycle_ns": 2.5, "stage_delays_ns": [2, 2.5, 2, 1.5, 2], "stall_cycles": 4}`,
			coType: "pipeline_hazard",
		},
		{
			name:   "io_dma_interrupt_新增题型",
			tier:   model.TierL1Text,
			plugin: "",
			params: `{}`,
			coType: "io_dma_interrupt",
		},
	}
	for idx, tc := range validCases {
		pluginJSON := "null"
		if tc.plugin != "" {
			pluginJSON = fmt.Sprintf("%q", tc.plugin)
		}
		r := postQuestion(fmt.Sprintf(`{
			"order_index": %d,
			"question_no": "第 %d 题",
			"title": "%s",
			"capability_tier": "%s",
			"max_score": 15,
			"verifier_plugin": %s,
			"verifier_params_json": %s,
			"rubric_flags_json": {"co_question_type": "%s"},
			"checklist_items_json": []
		}`, idx+1, idx+1, tc.name, tc.tier, pluginJSON, tc.params, tc.coType))
		if r.Code != http.StatusOK {
			t.Fatalf("合法用例 %s 期望返回 200，实际 %d: %s", tc.name, r.Code, r.Body.String())
		}
		var item QuestionItem
		if err := json.Unmarshal(r.Body.Bytes(), &item); err != nil {
			t.Fatalf("解析返回题目失败: %v", err)
		}
		if got := item.RubricFlagsJSON["co_question_type"]; got != tc.coType {
			t.Fatalf("用例 %s 期望 co_question_type=%s，实际 %v", tc.name, tc.coType, got)
		}
	}
}

// TestRound40AnalyticsPipelineStatsErrorTagsAndWeightedRate 验证 handleAnalytics 的流水线统计、错因频次占比与满分加权得分率。
func TestRound40AnalyticsPipelineStatsErrorTagsAndWeightedRate(t *testing.T) {
	srv := newTestServer(t)
	tok, prof := registerUser(t, srv, "r40_ana", "R40 学情教师", "Pass123456!")

	res, err := srv.db.Exec(
		`INSERT INTO assignments (owner_id, title, course_name, total_score, roster_json) VALUES (?, '第40轮学情分析测试', '计算机组成原理 (408)', 100, '[]')`,
		prof.ID,
	)
	if err != nil {
		t.Fatalf("插入作业失败: %v", err)
	}
	aid, _ := res.LastInsertId()

	// 同属 virtual_memory 题型的两道不同满分题目：10 分（得 10 分，100%）与 30 分（得 15 分，50%）
	// 简单算术平均为 75.0%，按总满分加权应为 (10+15)/(10+30) = 62.5%
	q1Res, _ := srv.db.Exec(
		`INSERT INTO assignment_questions (assignment_id, order_index, question_no, title, capability_tier, max_score, verifier_plugin, verifier_params_json, checklist_items_json, rubric_flags_json)
		 VALUES (?, 1, '第 1 题', '虚存页表项基础题', 'L1_DIAGRAM_CALC', 10, 'virtual_mem_paging', '{}', '[]', '{"co_question_type":"virtual_memory"}')`,
		aid,
	)
	q1ID, _ := q1Res.LastInsertId()

	q2Res, _ := srv.db.Exec(
		`INSERT INTO assignment_questions (assignment_id, order_index, question_no, title, capability_tier, max_score, verifier_plugin, verifier_params_json, checklist_items_json, rubric_flags_json)
		 VALUES (?, 2, '第 2 题', '多级页表地址变换大题', 'L1_DIAGRAM_CALC', 30, 'virtual_mem_paging', '{}', '[]', '{"co_question_type":"virtual_memory"}')`,
		aid,
	)
	q2ID, _ := q2Res.LastInsertId()

	// 第 3 题：I/O 与 DMA 简答题（direct_llm）
	q3Res, _ := srv.db.Exec(
		`INSERT INTO assignment_questions (assignment_id, order_index, question_no, title, capability_tier, max_score, verifier_plugin, verifier_params_json, checklist_items_json, rubric_flags_json)
		 VALUES (?, 3, '第 3 题', 'DMA 与中断方式对比', 'L1_TEXT', 20, NULL, '{}', '[]', '{"co_question_type":"io_dma_interrupt"}')`,
		aid,
	)
	q3ID, _ := q3Res.LastInsertId()

	// 第 4 题：L3 画图题（l3_visual）
	q4Res, _ := srv.db.Exec(
		`INSERT INTO assignment_questions (assignment_id, order_index, question_no, title, capability_tier, max_score, verifier_plugin, verifier_params_json, checklist_items_json, rubric_flags_json)
		 VALUES (?, 4, '第 4 题', '主存扩展电路连线', 'L3_CIRCUIT_DRAWING', 20, NULL, '{}', '[]', '{"co_question_type":"circuit_timing"}')`,
		aid,
	)
	q4ID, _ := q4Res.LastInsertId()

	subRes, _ := srv.db.Exec(
		`INSERT INTO submissions (assignment_id, student_no, student_name, page_image_ids_json, review_status, ai_draft_total, final_total)
		 VALUES (?, '2026001', '陈同学', '[]', 'teacher_confirmed', 55, 55)`,
		aid,
	)
	subID, _ := subRes.LastInsertId()

	// q1: stage1_regex 命中，10/10
	_, _ = srv.db.Exec(
		`INSERT INTO submission_question_grades (submission_id, question_id, extracted_content_json, verifier_diff_json, checklist_state_json, ai_draft_score, final_score)
		 VALUES (?, ?, '{}', ?, '[]', 10, 10)`,
		subID, q1ID, `{"plugin_id":"virtual_mem_paging","analysis_profile":{"mode":"hybrid_extract_verify","pipeline_stage":"stage1_regex"}}`,
	)
	// q2: stage3_llm_fallback 降级，15/30，带错因标签与降级原因
	_, _ = srv.db.Exec(
		`INSERT INTO submission_question_grades (submission_id, question_id, extracted_content_json, verifier_diff_json, checklist_state_json, ai_draft_score, final_score)
		 VALUES (?, ?, '{}', ?, '[]', 15, 15)`,
		subID, q2ID, `{"verifier_fallback_reason":"未抽取到物理页框号","error_tags":["页内偏移位数错误","多级页表级数混淆"],"analysis_profile":{"mode":"specialized_llm","pipeline_stage":"stage3_llm_fallback"}}`,
	)
	// q3: direct_llm，15/20
	_, _ = srv.db.Exec(
		`INSERT INTO submission_question_grades (submission_id, question_id, extracted_content_json, verifier_diff_json, checklist_state_json, ai_draft_score, final_score)
		 VALUES (?, ?, '{}', ?, '[]', 15, 15)`,
		subID, q3ID, `{"error_tags":["周期挪用机制遗漏"],"analysis_profile":{"mode":"specialized_llm","pipeline_stage":"direct_llm"}}`,
	)
	// q4: l3_visual，15/20
	_, _ = srv.db.Exec(
		`INSERT INTO submission_question_grades (submission_id, question_id, extracted_content_json, verifier_diff_json, checklist_state_json, ai_draft_score, final_score)
		 VALUES (?, ?, '{}', ?, '[]', 15, 15)`,
		subID, q4ID, `{"analysis_profile":{"mode":"diagram_visual_check","pipeline_stage":"l3_visual"}}`,
	)

	req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/assignments/%d/analytics", aid), nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /analytics 期望 200，实际 %d: %s", rec.Code, rec.Body.String())
	}

	var resp AnalyticsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("解析 AnalyticsResponse 失败: %v", err)
	}

	// 1. 校验全局加权得分率：(10+15+15+15) / (10+30+20+20) = 55 / 80 = 68.75 -> 68.8%
	if resp.AvgScoreRatePct != 68.8 {
		t.Fatalf("期望全局加权得分率 68.8%%，实际 %.1f%%", resp.AvgScoreRatePct)
	}

	// 2. 校验 virtual_memory 题型的满分加权得分率：25 / 40 = 62.5%（而非简单平均 75.0%）
	var vmStat *AnalyticsCOTypeStat
	for i := range resp.COTypeStats {
		if resp.COTypeStats[i].COQuestionType == "virtual_memory" {
			vmStat = &resp.COTypeStats[i]
			break
		}
	}
	if vmStat == nil {
		t.Fatalf("co_type_stats 缺少 virtual_memory: %+v", resp.COTypeStats)
	}
	if vmStat.AvgScoreRatePct != 62.5 {
		t.Fatalf("virtual_memory 期望加权得分率 62.5%%，实际 %.1f%%", vmStat.AvgScoreRatePct)
	}
	if len(vmStat.ErrorTagStats) != 2 {
		t.Fatalf("virtual_memory 期望 2 条 ErrorTagStats，实际 %+v", vmStat.ErrorTagStats)
	}
	if vmStat.ErrorTagStats[0].Count != 1 || vmStat.ErrorTagStats[0].RatePct != 50.0 {
		t.Fatalf("virtual_memory 错因统计占比应为 count=1, rate_pct=50.0，实际 %+v", vmStat.ErrorTagStats[0])
	}

	// 3. 校验 question_stats 挂载的 ErrorTagStats
	var q2Row *AnalyticsQuestionRow
	for i := range resp.QuestionStats {
		if resp.QuestionStats[i].QuestionID == q2ID {
			q2Row = &resp.QuestionStats[i]
			break
		}
	}
	if q2Row == nil || len(q2Row.ErrorTagStats) != 2 {
		t.Fatalf("第 2 题应挂载 2 条 ErrorTagStats，实际 %+v", q2Row)
	}

	// 4. 校验 pipeline_stats 统计
	if resp.PipelineStats == nil {
		t.Fatalf("analytics 响应缺少 pipeline_stats")
	}
	ps := resp.PipelineStats
	if ps.TotalGradedCount != 4 || ps.VerifierHitCount != 1 || ps.FallbackCount != 1 {
		t.Fatalf("pipeline_stats 计数异常: %+v", ps)
	}
	if ps.VerifierHitRatePct != 25.0 || ps.FallbackRatePct != 25.0 {
		t.Fatalf("pipeline_stats 命中率/降级率异常: hit=%.1f fallback=%.1f", ps.VerifierHitRatePct, ps.FallbackRatePct)
	}
	if ps.StageCounts["stage1_regex"] != 1 ||
		ps.StageCounts["stage2_llm_extract"] != 0 ||
		ps.StageCounts["stage3_llm_fallback"] != 1 ||
		ps.StageCounts["direct_llm"] != 1 ||
		ps.StageCounts["l3_visual"] != 1 {
		t.Fatalf("pipeline_stats 阶段分布异常: %+v", ps.StageCounts)
	}
	if len(ps.TopFallbackReasons) != 1 || ps.TopFallbackReasons[0].Reason != "未抽取到物理页框号" || ps.TopFallbackReasons[0].Count != 1 {
		t.Fatalf("pipeline_stats Top 降级原因异常: %+v", ps.TopFallbackReasons)
	}
}

// TestRound40RubricFlagsIdempotentMigration 验证老库缺少 rubric_flags_json 时 db.Migrate 可幂等补齐该列。
func TestRound40RubricFlagsIdempotentMigration(t *testing.T) {
	conn, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("打开内存 SQLite 失败: %v", err)
	}
	defer conn.Close()

	// 构造缺失 rubric_flags_json 与 standard_answer 的老版本 assignment_questions 表
	legacyDDL := `
	CREATE TABLE assignments (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		owner_id INTEGER NULL,
		title TEXT NOT NULL,
		course_name TEXT NOT NULL DEFAULT '',
		total_score REAL NOT NULL DEFAULT 100.0,
		roster_json TEXT NOT NULL DEFAULT '[]',
		created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
	);
	CREATE TABLE assignment_questions (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		assignment_id INTEGER NOT NULL REFERENCES assignments(id) ON DELETE CASCADE,
		order_index INTEGER NOT NULL DEFAULT 1,
		question_no TEXT NOT NULL,
		title TEXT NOT NULL,
		capability_tier TEXT NOT NULL DEFAULT 'L1_TEXT',
		max_score REAL NOT NULL DEFAULT 20.0,
		reference_image_id INTEGER NULL,
		diagram_as_scoring_point INTEGER NOT NULL DEFAULT 1,
		verifier_plugin TEXT NULL,
		verifier_params_json TEXT NOT NULL DEFAULT '{}',
		checklist_items_json TEXT NOT NULL DEFAULT '[]',
		custom_prompt TEXT NOT NULL DEFAULT ''
	);`
	if _, err := conn.Exec(legacyDDL); err != nil {
		t.Fatalf("初始化老库表结构失败: %v", err)
	}

	// 连续执行两次 Migrate 验证幂等性
	if err := db.Migrate(conn); err != nil {
		t.Fatalf("第一次 Migrate 失败: %v", err)
	}
	if err := db.Migrate(conn); err != nil {
		t.Fatalf("第二次幂等 Migrate 失败: %v", err)
	}

	// 验证 rubric_flags_json 列已补齐且默认值为 '{}'
	rows, err := conn.Query(`PRAGMA table_info(assignment_questions)`)
	if err != nil {
		t.Fatalf("查询表结构失败: %v", err)
	}
	defer rows.Close()

	foundRubricFlags := false
	for rows.Next() {
		var cid, notnull, pk int
		var name, typ string
		var dflt any
		if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
			t.Fatalf("读取列信息失败: %v", err)
		}
		if name == "rubric_flags_json" {
			foundRubricFlags = true
		}
	}
	if !foundRubricFlags {
		t.Fatalf("老库迁移后仍缺少 assignment_questions.rubric_flags_json 列")
	}

	// 验证插入记录时可默认写入 '{}'
	if _, err := conn.Exec(`INSERT INTO assignments (id, title) VALUES (1, '旧库迁移作业')`); err != nil {
		t.Fatalf("插入作业失败: %v", err)
	}
	if _, err := conn.Exec(`INSERT INTO assignment_questions (assignment_id, question_no, title) VALUES (1, '第 1 题', '老库兼容测试')`); err != nil {
		t.Fatalf("插入题目失败: %v", err)
	}
	var gotFlags string
	if err := conn.QueryRow(`SELECT rubric_flags_json FROM assignment_questions WHERE assignment_id = 1`).Scan(&gotFlags); err != nil {
		t.Fatalf("查询 rubric_flags_json 失败: %v", err)
	}
	if gotFlags != "{}" {
		t.Fatalf("期望默认 rubric_flags_json='{}'，实际 %q", gotFlags)
	}
}
