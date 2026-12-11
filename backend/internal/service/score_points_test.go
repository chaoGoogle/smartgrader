package service

import (
	"context"
	"encoding/json"
	"image/color"
	"math"
	"strings"
	"testing"

	"smartgrader/backend/internal/config"
	"smartgrader/backend/internal/db"
	"smartgrader/backend/internal/model"
	"smartgrader/backend/internal/verifiers"
)

func TestFindEvidenceSnippet(t *testing.T) {
	text := "CISC 指令长度可变，程序规整\nRISC 采用精简指令集\n其余无关行"

	// 1. 命中关键词 → 返回所在行
	got := findEvidenceSnippet(text, []string{"精简"})
	if !strings.Contains(got, "RISC 采用精简指令集") {
		t.Fatalf("expected line with keyword, got %q", got)
	}
	// 2. 未命中 → 空串
	if findEvidenceSnippet(text, []string{"硬布线"}) != "" {
		t.Fatalf("expected empty evidence on miss")
	}
	// 3. 超长行 → 以命中点为中心截断并加省略号
	long := strings.Repeat("字", 60) + "变长" + strings.Repeat("字", 60)
	snip := findEvidenceSnippet(long, []string{"变长"})
	if len([]rune(snip)) > 82 {
		t.Fatalf("expected truncated snippet, got len=%d %q", len([]rune(snip)), snip)
	}
	if !strings.Contains(snip, "变长") || !strings.HasPrefix(snip, "…") {
		t.Fatalf("expected centered ellipsis snippet, got %q", snip)
	}
}

func TestAnnotateScorePointsL1Text(t *testing.T) {
	q := &model.AssignmentQuestion{
		ID: 1, QuestionNo: "第1题", Title: "CISC 与 RISC 对比",
		CapabilityTier: model.TierL1Text, MaxScore: 20,
	}
	out := gradeOutcome{
		Diff: map[string]any{
			"relevance_passed":   true,
			"matched_dimensions": []string{"指令长度", "控制器", "寄存器"},
			"missed_dimensions":  []string{"访存方式"},
		},
	}
	qText := "CISC 指令长度可变长，控制器以微程序实现\nRISC 寄存器较多"

	annotateScorePoints(q, &out, qText)
	raw, ok := out.Diff["score_points"].([]ScorePoint)
	if !ok || len(raw) != 4 {
		t.Fatalf("expected 4 score points, got %+v", out.Diff["score_points"])
	}
	byLabel := map[string]ScorePoint{}
	for _, sp := range raw {
		byLabel[sp.Label] = sp
	}
	if sp := byLabel["指令长度"]; sp.Status != ScorePointHit ||
		!strings.Contains(sp.Evidence, "可变长") || sp.Points != 5 {
		t.Fatalf("unexpected 指令长度 point: %+v", sp)
	}
	if sp := byLabel["寄存器"]; sp.Status != ScorePointHit || sp.Evidence == "" {
		t.Fatalf("expected 寄存器 hit with evidence: %+v", sp)
	}
	if sp := byLabel["访存方式"]; sp.Status != ScorePointMiss || sp.Evidence != "" ||
		!strings.Contains(sp.Note, "load") {
		t.Fatalf("unexpected 访存方式 miss point: %+v", sp)
	}
}

func TestAnnotateScorePointsL2AndL3(t *testing.T) {
	// L2：逐轮步骤 + 符号/乘积结论
	l2q := &model.AssignmentQuestion{ID: 2, CapabilityTier: model.TierL2BinaryVertical, MaxScore: 30}
	l2out := gradeOutcome{Diff: map[string]any{
		"step_diffs": []any{
			map[string]any{
				"step": float64(1), "operation": "+X", "status": "exact_match",
				"deducted_points": float64(0), "student_shifted_p": "0011", "student_shifted_q": "1110",
				"expected_shifted_p": "0011", "expected_shifted_q": "1110", "note": "",
			},
			map[string]any{
				"step": float64(2), "operation": "+0", "status": "independent_error",
				"deducted_points": float64(2), "student_shifted_p": "0111", "student_shifted_q": "1111",
				"expected_shifted_p": "0111", "expected_shifted_q": "1110", "note": "低位错位",
			},
		},
		"sign_check": map[string]any{
			"status": "exact_match", "actual": "0", "expected_standard": "0", "message": "符号位正确",
		},
	}}
	annotateScorePoints(l2q, &l2out, "竖式转写")
	l2points := l2out.Diff["score_points"].([]ScorePoint)
	if len(l2points) != 3 {
		t.Fatalf("expected 3 L2 score points, got %+v", l2points)
	}
	if l2points[1].Status != ScorePointMiss || l2points[1].Points != 2 ||
		!strings.Contains(l2points[1].Note, "低位错位") {
		t.Fatalf("unexpected L2 step point: %+v", l2points[1])
	}

	// L3：核查清单 → checked 记 hit，其余记 manual 待人工
	l3q := &model.AssignmentQuestion{ID: 3, CapabilityTier: model.TierL3CircuitDrawing, MaxScore: 25}
	checkedTrue, checkedFalse := true, false
	l3out := gradeOutcome{ChecklistState: []model.ChecklistItem{
		{ID: "c1", Label: "芯片数量与规格", Points: 5, Checked: &checkedTrue, Reason: "AI 已检出"},
		{ID: "c3", Label: "4 组 /CS 片选连线", Points: 5, Checked: &checkedFalse, Reason: "请目视核查"},
	}}
	annotateScorePoints(l3q, &l3out, "8片16K")
	l3points := l3out.Diff["score_points"].([]ScorePoint)
	if len(l3points) != 2 || l3points[0].Status != ScorePointHit || l3points[1].Status != ScorePointManual {
		t.Fatalf("unexpected L3 score points: %+v", l3points)
	}
}

// TestL1RigorousGradingByQuestionChecklist 新增题目（死锁/银行家算法清单）：
// l1DimensionsFor 按题目自身清单逐项建维度，gradeL1Text 逐项计分，
// 得分点明细使用清单 label 与分值——新增题目即按自身要求严谨判分。
func TestL1RigorousGradingByQuestionChecklist(t *testing.T) {
	q := &model.AssignmentQuestion{
		ID: 9, QuestionNo: "新增题", Title: "死锁与银行家算法",
		CapabilityTier: model.TierL1Text, MaxScore: 10,
		ChecklistItems: []model.ChecklistItem{
			{ID: "n1", Label: "死锁四个必要条件", Desc: "互斥、持有并等待、不可剥夺、循环等待", Points: 5},
			{ID: "n2", Label: "银行家算法", Desc: "安全序列与安全状态判定", Points: 5},
		},
	}

	// 1. 维度构建：清单项 label+desc 关键词与逐项分值
	dims := l1DimensionsFor(q)
	if len(dims) != 2 || dims[0].Name != "死锁四个必要条件" || dims[0].Points != 5 {
		t.Fatalf("unexpected dims: %+v", dims)
	}
	// 无清单题目回退内置预置维度
	if fallback := l1DimensionsFor(&model.AssignmentQuestion{}); len(fallback) != len(l1TextDimensions) {
		t.Fatalf("expected preset fallback dims, got %+v", fallback)
	}
	// [AI预检] 前缀标签应剥除
	tagged := &model.AssignmentQuestion{
		MaxScore: 5,
		ChecklistItems: []model.ChecklistItem{
			{ID: "x", Label: "[AI预检] 芯片数量与规格", Points: 5},
		},
	}
	if d := l1DimensionsFor(tagged); len(d) != 1 || d[0].Name != "芯片数量与规格" {
		t.Fatalf("expected label tag stripped, got %+v", d)
	}

	// 2. 逐项计分：命中两项 → 满分
	text := "死锁有四个必要条件：互斥、持有并等待、不可剥夺、循环等待；银行家算法找安全序列判定安全状态。"
	out := gradeL1Text(context.Background(), q, text, nil)
	if out.Score != 10 {
		t.Fatalf("expected full 10 for 2/2 checklist hits, got %v", out.Score)
	}
	if len(asStringSlice(out.Diff["matched_dimensions"])) != 2 {
		t.Fatalf("expected 2 matched dims, got %+v", out.Diff["matched_dimensions"])
	}

	// 3. 跑题预检：未触及任一采分点关键词 → 0 分转人工
	off := gradeL1Text(context.Background(), q, "虚拟内存页表与TLB快速地址翻译", nil)
	if off.Score != 0 || off.Diff["relevance_passed"] != false {
		t.Fatalf("expected off-topic 0 score, got %+v", off)
	}

	// 4. 得分点明细：清单 label + 分值 + 证据摘录
	annotateScorePoints(q, &out, text)
	pts := out.Diff["score_points"].([]ScorePoint)
	if len(pts) != 2 || pts[0].Label != "死锁四个必要条件" || pts[0].Points != 5 ||
		pts[0].Status != ScorePointHit || pts[0].Evidence == "" {
		t.Fatalf("unexpected first score point: %+v", pts)
	}
	if pts[1].Label != "银行家算法" || pts[1].Points != 5 || pts[1].Status != ScorePointHit {
		t.Fatalf("unexpected second score point: %+v", pts[1])
	}
}

// TestRegradeSubmissionSingleCopy 验证单份一键 AI 复测：按最新题目要求重判并提交得分点明细。
func TestRegradeSubmissionSingleCopy(t *testing.T) {
	ctx := context.Background()
	conn, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer conn.Close()

	storageDir := t.TempDir()
	pngBytes := makeTestPNG(t, 200, 200, color.RGBA{R: 240, G: 240, B: 240, A: 255})
	asset, _, err := IngestImage(conn, 1, storageDir, pngBytes, "sub_page.png", 10*1024*1024)
	if err != nil {
		t.Fatalf("ingest image: %v", err)
	}

	res, err := conn.Exec(
		`INSERT INTO assignments (title, course_name, total_score) VALUES (?, ?, ?)`,
		"复测作业", "计算机组成原理", 20.0,
	)
	if err != nil {
		t.Fatalf("insert assignment: %v", err)
	}
	assignmentID, _ := res.LastInsertId()

	// 单题 L1 简答：带采分清单与标准答案
	checklistJSON, _ := json.Marshal([]model.ChecklistItem{
		{ID: "t1", Label: "指令复杂度与字长", Desc: "CISC 复杂变长 vs RISC 精简定长", Points: 10, Mode: "l1_semantic"},
	})
	if _, err := conn.Exec(
		`INSERT INTO assignment_questions (
			assignment_id, order_index, question_no, title, capability_tier,
			max_score, diagram_as_scoring_point, verifier_plugin, verifier_params_json,
			checklist_items_json, custom_prompt, standard_answer
		) VALUES (?, 1, '第1题', 'CISC 与 RISC 对比', ?, 20, 0, NULL, '{}', ?, '', 'CISC 变长、微程序；RISC 定长、硬布线')`,
		assignmentID, model.TierL1Text, string(checklistJSON),
	); err != nil {
		t.Fatalf("insert question: %v", err)
	}

	pagesJSON, _ := json.Marshal([]int64{asset.ID})
	subRes, err := conn.Exec(
		`INSERT INTO submissions (assignment_id, student_no, student_name, page_image_ids_json)
		 VALUES (?, '202601', '张小明', ?)`,
		assignmentID, string(pagesJSON),
	)
	if err != nil {
		t.Fatalf("insert submission: %v", err)
	}
	subID, _ := subRes.LastInsertId()

	cfg := config.Load()
	cfg.StorageDir = storageDir
	// 不可达端点 + 显式开启测试用 AllowMockOCR，复测结果不依赖本机 LM Studio。
	cfg.LLMAPIBaseURL = "http://127.0.0.1:59999/v1"
	cfg.AllowMockOCR = true

	// 先批量初评建立基线
	if _, err := GradeAssignmentConcurrently(ctx, conn, cfg, storageDir, assignmentID, nil, nil, nil); err != nil {
		t.Fatalf("grade: %v", err)
	}

	// 单份一键复测：应成功重判且得分记录仍存在
	if err := RegradeSubmission(ctx, conn, cfg, storageDir, subID, nil); err != nil {
		t.Fatalf("RegradeSubmission: %v", err)
	}
	var diffRaw string
	if err := conn.QueryRow(
		`SELECT verifier_diff_json FROM submission_question_grades WHERE submission_id = ?`, subID,
	).Scan(&diffRaw); err != nil {
		t.Fatalf("query grade diff: %v", err)
	}
	var diff map[string]any
	if err := json.Unmarshal([]byte(diffRaw), &diff); err != nil {
		t.Fatalf("unmarshal diff: %v", err)
	}
	if _, ok := diff["score_points"]; !ok {
		t.Fatalf("expected score_points in verifier_diff_json after regrade, got %s", diffRaw)
	}

	// 不存在的提交应报错
	if err := RegradeSubmission(ctx, conn, cfg, storageDir, 9999, nil); err == nil {
		t.Fatalf("expected error for missing submission")
	}
}

func TestFindEvidenceSnippetUTF8Centering(t *testing.T) {
	// 前 60 个汉字（180 字节）+ 关键词 "变长" + 后 60 个汉字
	long := strings.Repeat("甲", 60) + "变长" + strings.Repeat("乙", 60)
	snip := findEvidenceSnippet(long, []string{"变长"})
	if !strings.Contains(snip, "变长") {
		t.Fatalf("snippet lost keyword: %q", snip)
	}
	// 以变长为中心截取 80 字符：前后应同时出现甲与乙
	if !strings.Contains(snip, "甲") || !strings.Contains(snip, "乙") {
		t.Fatalf("expected centered UTF-8 snippet with both 甲 and 乙, got %q", snip)
	}
}

func TestReconcileOutcomeScorePointsInvariants(t *testing.T) {
	q := &model.AssignmentQuestion{
		ID: 10, QuestionNo: "Q1", Title: "CISC 与 RISC",
		CapabilityTier: model.TierL1Text, MaxScore: 20,
		ChecklistItems: []model.ChecklistItem{
			{ID: "a", Label: "指令长度", Points: 5},
			{ID: "b", Label: "控制器", Points: 5},
			{ID: "c", Label: "访存方式", Points: 5},
			{ID: "d", Label: "寄存器", Points: 5},
		},
	}

	// 1. !relevant 必须清零 earned_points 并清空 matched_dimensions
	off := gradeOutcome{
		Score: 10,
		Diff: map[string]any{
			"llm_relevant":       false,
			"matched_dimensions": []string{"指令长度", "控制器"},
			"missed_dimensions":  []string{"访存方式", "寄存器"},
		},
	}
	annotateScorePoints(q, &off, "指令长度 控制器")
	reconcileOutcomeScorePoints(q, &off)
	if off.Score != 0 {
		t.Fatalf("expected score=0 when !relevant, got %v", off.Score)
	}
	if len(asStringSlice(off.Diff["matched_dimensions"])) != 0 {
		t.Fatalf("expected empty matched_dimensions when !relevant, got %+v", off.Diff["matched_dimensions"])
	}
	for _, sp := range off.Diff["score_points"].([]ScorePoint) {
		if sp.Status != ScorePointMiss || sp.EarnedPoints != 0 {
			t.Fatalf("expected miss & 0 earned when !relevant, got %+v", sp)
		}
	}

	// 2. LLM 分数低于命中维度之和（命中 3 项 = 15 分，但 LLM 给 12.0）
	down := gradeOutcome{
		Score: 12.0,
		Diff: map[string]any{
			"relevance_passed":   true,
			"matched_dimensions": []string{"指令长度", "控制器", "访存方式"},
			"missed_dimensions":  []string{"寄存器"},
		},
	}
	annotateScorePoints(q, &down, "指令长度 控制器 访存方式")
	reconcileOutcomeScorePoints(q, &down)
	sumDown := 0.0
	for _, sp := range down.Diff["score_points"].([]ScorePoint) {
		if sp.EarnedPoints < 0 || sp.EarnedPoints > sp.Points {
			t.Fatalf("out of bounds earned_points: %+v", sp)
		}
		sumDown += sp.EarnedPoints
	}
	if math.Abs(round1Service(sumDown)-12.0) > 1e-6 {
		t.Fatalf("sum(earned_points)=%v, want 12.0", sumDown)
	}

	// 3. LLM 分数高于命中维度之和（命中 1 项 = 5 分，但 LLM 给 8.5）
	up := gradeOutcome{
		Score: 8.5,
		Diff: map[string]any{
			"relevance_passed":   true,
			"matched_dimensions": []string{"指令长度"},
			"missed_dimensions":  []string{"控制器", "访存方式", "寄存器"},
		},
	}
	annotateScorePoints(q, &up, "指令长度")
	reconcileOutcomeScorePoints(q, &up)
	sumUp := 0.0
	hasUnattributed := false
	for _, sp := range up.Diff["score_points"].([]ScorePoint) {
		if sp.EarnedPoints < 0 || sp.EarnedPoints > sp.Points {
			t.Fatalf("out of bounds earned_points: %+v", sp)
		}
		if sp.Label == "控制器" && sp.Status != ScorePointMiss {
			t.Fatalf("miss point must NOT be mutated to %s: %+v", sp.Status, sp)
		}
		if sp.Status == ScorePointManual && sp.Label == "未归属分差（待人工核对）" {
			hasUnattributed = true
		}
		sumUp += sp.EarnedPoints
	}
	if math.Abs(round1Service(sumUp)-8.5) > 1e-6 || !hasUnattributed {
		t.Fatalf("sum(earned_points)=%v hasUnattributed=%v, want 8.5 & unattributed manual item", sumUp, hasUnattributed)
	}
}

func TestSmallMaxScoreWeightPointsZeroPreserved(t *testing.T) {
	// 1. cache_direct_map with MaxScore = 0.2 -> early checks have weight_points: 0.0, last has 0.2
	cacheDiff, err := verifiers.Verify(verifiers.CacheDirectMapPluginID, map[string]any{
		"max_score": 0.2,
		"student_boxes": []map[string]any{
			{"label": "主存字块标记", "bits": 18},
			{"label": "Cache字块标记", "bits": 10},
			{"label": "字块内地址", "bits": 4},
		},
		"student_tag_entry_bits": 20,
		"student_total_capacity": "18.5KB",
	})
	if err != nil {
		t.Fatalf("Verify cache_direct_map error: %v", err)
	}
	cacheQ := &model.AssignmentQuestion{ID: 1, CapabilityTier: model.TierL1DiagramCalc, MaxScore: 0.2}
	cacheOut := gradeOutcome{Score: cacheDiff["suggested_score"].(float64), Diff: cacheDiff}
	annotateScorePoints(cacheQ, &cacheOut, "")
	reconcileOutcomeScorePoints(cacheQ, &cacheOut)
	cPts := cacheOut.Diff["score_points"].([]ScorePoint)
	cWeightSum, cEarnedSum := 0.0, 0.0
	for _, sp := range cPts {
		cWeightSum += sp.Points
		cEarnedSum += sp.EarnedPoints
	}
	if math.Abs(round1Service(cWeightSum)-0.2) > 1e-6 || math.Abs(round1Service(cEarnedSum)-cacheOut.Score) > 1e-6 {
		t.Fatalf("cache MaxScore=0.2 weightSum=%v earnedSum=%v out.Score=%v pts=%+v", cWeightSum, cEarnedSum, cacheOut.Score, cPts)
	}

	// 2. sign_mag_mul with MaxScore = 0.2 -> step_diffs & sign_check have weight_points: 0.0, final_product has 0.2
	smDiff, err := verifiers.Verify(verifiers.SignMagMulPluginID, map[string]any{
		"x":         "+0.1101",
		"y":         "+0.1011",
		"max_score": 0.2,
		"steps": []map[string]any{
			{"step": 1, "operation": "+X", "shifted_partial_product": "000110", "shifted_multiplier_low": "1101"},
			{"step": 2, "operation": "+X", "shifted_partial_product": "001001", "shifted_multiplier_low": "1110"},
			{"step": 3, "operation": "+0", "shifted_partial_product": "000100", "shifted_multiplier_low": "1111"},
			{"step": 4, "operation": "+X", "shifted_partial_product": "001000", "shifted_multiplier_low": "1111"},
		},
		"final_sign_bit": "0",
		"final_product":  "+0.10001111",
	})
	if err != nil {
		t.Fatalf("Verify sign_mag_mul error: %v", err)
	}
	smQ := &model.AssignmentQuestion{ID: 2, CapabilityTier: model.TierL2BinaryVertical, MaxScore: 0.2}
	smOut := gradeOutcome{Score: smDiff["suggested_score"].(float64), Diff: smDiff}
	annotateScorePoints(smQ, &smOut, "")
	reconcileOutcomeScorePoints(smQ, &smOut)
	sPts := smOut.Diff["score_points"].([]ScorePoint)
	sWeightSum, sEarnedSum := 0.0, 0.0
	for _, sp := range sPts {
		sWeightSum += sp.Points
		sEarnedSum += sp.EarnedPoints
	}
	if math.Abs(round1Service(sWeightSum)-0.2) > 1e-6 || math.Abs(round1Service(sEarnedSum)-smOut.Score) > 1e-6 {
		t.Fatalf("sign_mag_mul MaxScore=0.2 weightSum=%v earnedSum=%v out.Score=%v pts=%+v", sWeightSum, sEarnedSum, smOut.Score, sPts)
	}
}