package service

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"smartgrader/backend/internal/model"
)

// TestRound40ClassifierAll14TypesAndFixes 验证 14 种 CO 题型分类准确路由与全部审计缺陷修复。
func TestRound40ClassifierAll14TypesAndFixes(t *testing.T) {
	// 1. 验证 14 种题型全部可路由
	cases := []struct {
		name string
		q    *model.AssignmentQuestion
		want COQuestionType
	}{
		{
			name: "cache_direct_map",
			q: &model.AssignmentQuestion{
				Title:          "直接映射 Cache 地址划分与总容量计算",
				StandardAnswer: "直接映射主存地址分为主存字块标记、Cache行号与块内地址",
			},
			want: COTypeCacheDirectMap,
		},
		{
			name: "cache_set_assoc_via_checklist",
			q: &model.AssignmentQuestion{
				Title: "Cache 地址结构与容量计算",
				ChecklistItems: []model.ChecklistItem{
					{Label: "4路组相联组号位宽计算", Points: 4},
					{Label: "LRU替换位与标记阵列总容量", Points: 6},
				},
			},
			want: COTypeCacheSetAssoc,
		},
		{
			name: "memory_expansion_generic_capacity",
			q: &model.AssignmentQuestion{
				Title:          "用 32K×16 芯片扩展构建 128K×32 主存储器",
				StandardAnswer: "字扩展 4 组、位扩展 2 片，共需 8 片芯片",
			},
			want: COTypeMemoryExpansion,
		},
		{
			name: "binary_vertical_mul",
			q: &model.AssignmentQuestion{
				Title:          "用原码一位乘法计算 X*Y 竖式过程",
				StandardAnswer: "写出部分积右移步骤与最终乘积",
			},
			want: COTypeBinaryVertical,
		},
		{
			name: "ieee754_float",
			q: &model.AssignmentQuestion{
				Title:          "将十进制数 -12.75 转换为 IEEE 754 单精度浮点数机器码",
				StandardAnswer: "符号位1，阶码移码10000010，23位尾数",
			},
			want: COTypeIEEE754Float,
		},
		{
			name: "number_system_double_sign_guard",
			q: &model.AssignmentQuestion{
				Title:          "采用双符号位变形补码计算 [X+Y]补 并判断溢出",
				StandardAnswer: "双符号位为 01 表示正溢出，10 表示负溢出",
			},
			want: COTypeGeneral,
		},
		{
			name: "number_system_custom_float_guard",
			q: &model.AssignmentQuestion{
				Title:          "某自定义浮点格式共 16 位：阶码 6 位（补码）、尾数 10 位（原码），求规格化表示",
				StandardAnswer: "非 IEEE754 浮点格式，按自定义阶码与尾数编码",
			},
			want: COTypeGeneral,
		},
		{
			name: "pipeline_hazard",
			q: &model.AssignmentQuestion{
				Title:          "5段指令流水线性能计算与数据冒险分析",
				StandardAnswer: "求流水线吞吐率、加速比、效率及转发解决 RAW 相关",
			},
			want: COTypePipelineHazard,
		},
		{
			name: "instruction_isa_vs_datapath",
			q: &model.AssignmentQuestion{
				Title:          "扩展操作码编码设计与寻址方式有效地址 EA 计算",
				StandardAnswer: "给定二地址指令条数，求最多一地址指令和零地址指令条数，并计算变址寻址 EA",
			},
			want: COTypeISAAddressing,
		},
		{
			name: "cpu_datapath",
			q: &model.AssignmentQuestion{
				Title:          "单周期 CPU 数据通路与微程序控制器微指令格式设计",
				StandardAnswer: "写出取指周期微操作序列及硬布线控制信号",
			},
			want: COTypeDatapathControl,
		},
		{
			name: "bus_io",
			q: &model.AssignmentQuestion{
				Title:          "同步总线与异步总线通信及总线仲裁与总线带宽计算",
				StandardAnswer: "计算突发传输总线带宽并比较链式查询与独立请求",
			},
			want: COTypeIODMAInterrupt,
		},
		{
			name: "io_dma_interrupt",
			q: &model.AssignmentQuestion{
				Title:          "DMA 传送方式与程序中断 I/O 处理流程对比",
				StandardAnswer: "说明周期窃取、DMA 控制器预处理/数据传送/后处理三阶段与中断隐指令",
			},
			want: COTypeIODMAInterrupt,
		},
		{
			name: "virtual_memory",
			q: &model.AssignmentQuestion{
				Title:          "分页虚拟存储器地址变换与 TLB 有效访问时间 EAT 计算",
				StandardAnswer: "按页大小 4KB 划分虚页号 VPN 与页内偏移，计算页表大小和物理地址 PA",
			},
			want: COTypeVirtualMem,
		},
		{
			name: "circuit_diagram",
			q: &model.AssignmentQuestion{
				Title:          "画出主存与 CPU 的芯片片选逻辑电路连接图",
				CapabilityTier: model.TierL3CircuitDrawing,
			},
			want: COTypeCircuitTiming,
		},
		{
			name: "concept_compare_not_hijacked",
			q: &model.AssignmentQuestion{
				Title:          "简述并比较 CISC 与 RISC 在指令格式与寄存器方面的异同",
				StandardAnswer: "比较两者的指令长度、寻址方式、通用寄存器数量与控制器实现优缺点",
			},
			want: COTypeConceptCompare,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := ClassifyCOQuestion(tc.q)
			if res.QuestionType != tc.want {
				t.Fatalf("ClassifyCOQuestion(%s) = %s (source=%s, conf=%.2f), want %s",
					tc.name, res.QuestionType, res.Source, res.Confidence, tc.want)
			}
			if !ValidCOQuestionType(res.QuestionType) {
				t.Fatalf("ValidCOQuestionType(%s) returned false", res.QuestionType)
			}
		})
	}

	// 2. 词边界防误命中：包含 "isa" 子串的英文普通词 "visa"/"display" 不应命中 instruction_isa；
	//    "tlb" / "dma" / "lru" 等仅在完整单词出现时计分。
	wordBoundaryQ := &model.AssignmentQuestion{
		Title:          "请说明 display 与 visa 账单系统中的基本概念",
		StandardAnswer: "无特定硬件缩写",
	}
	wbRes := ClassifyCOQuestion(wordBoundaryQ)
	if wbRes.QuestionType == COTypeISAAddressing || wbRes.QuestionType == COTypeVirtualMem {
		t.Fatalf("word boundary guard failed: got %s for non-CO substring words", wbRes.QuestionType)
	}

	// 3. Margin 置信度：明确单一领域题目置信度应明显高于双领域势均力敌的混合题目
	clearQ := &model.AssignmentQuestion{
		Title:          "分页虚拟存储器页表大小与 TLB 命中率有效访问时间 EAT 地址变换",
		StandardAnswer: "计算虚页号 VPN、页框号 PFN、页内偏移与物理地址",
	}
	mixedQ := &model.AssignmentQuestion{
		Title:          "比较总线仲裁与中断屏蔽字",
		StandardAnswer: "简述总线与中断机制",
	}
	clearRes := ClassifyCOQuestion(clearQ)
	mixedRes := ClassifyCOQuestion(mixedQ)
	if clearRes.Confidence <= mixedRes.Confidence {
		t.Fatalf("expected clear single-domain confidence (%.3f) > ambiguous mixed confidence (%.3f)",
			clearRes.Confidence, mixedRes.Confidence)
	}
}

// TestRound40ExtractorsFixedAndNew 验证 co_extractors.go 全部修复正则及 virtual_mem_paging / isa_addressing 新提取器。
func TestRound40ExtractorsFixedAndNew(t *testing.T) {
	// 1. IEEE754：尾数空格分组 + 科学计数法 / ×2^ 形式
	ieeeText1 := "符号位 S = 1，阶码 E = 1000 0010，尾数 M = 1011 0000 0000 0000 0000 000，十六进制 = 0xC1580000"
	f1 := extractIEEE754Fields(ieeeText1)
	if f1["student_mantissa_bits"] != "10110000000000000000000" {
		t.Fatalf("reIEEE754Mant space-separated failed: got %v", f1["student_mantissa_bits"])
	}
	if f1["student_exponent_bits"] != "10000010" {
		t.Fatalf("reIEEE754Exp space-separated failed: got %v", f1["student_exponent_bits"])
	}

	ieeeText2 := "十进制真值 = -1.375 × 2^(-3)"
	f2 := extractIEEE754Fields(ieeeText2)
	if f2["student_decimal"] != "-1.375 × 2^(-3)" {
		t.Fatalf("reIEEE754Dec ×2^ failed: got %v", f2["student_decimal"])
	}
	ieeeText3 := "十进制 = 3.25e-2"
	f3 := extractIEEE754Fields(ieeeText3)
	if f3["student_decimal"] != "3.25e-2" {
		t.Fatalf("reIEEE754Dec scientific notation failed: got %v", f3["student_decimal"])
	}

	// 2. 存储器扩展：防止贪婪匹配误捕获推导中间数字（如 "64K / 16K = 4 组" 应取最终结果 4 而非 64）
	memText := "字扩展组数 = 64K / 16K = 4 组；位扩展每组片数 = 8 / 4 = 2 片；总芯片数 = 4 × 2 = 8 片；片内地址线 = 14 根；片选地址线 = 2 根。"
	mf := extractMemoryExpansionFields(memText)
	if mf["student_word_groups"] != 4 {
		t.Fatalf("reMemWordGroups captured intermediate number: got %v, want 4", mf["student_word_groups"])
	}
	if mf["student_bit_chips_per_group"] != 2 {
		t.Fatalf("reMemBitChips captured intermediate number: got %v, want 2", mf["student_bit_chips_per_group"])
	}
	if mf["student_total_chips"] != 8 {
		t.Fatalf("student_total_chips = %v, want 8", mf["student_total_chips"])
	}

	// 3. 流水线：排除非流水线总时间/总周期，且保留吞吐率单位（MIPS、条/μs）
	pipeText1 := "非流水线总执行时间 = 500ns；流水线总执行时间 = 140ns；吞吐率 TP = 71.43 MIPS；加速比 S = 3.57；效率 E = 71.4%。"
	pf1 := extractPipelinePerfFields(pipeText1)
	if pf1["student_total_time_ns"] != "140ns" {
		t.Fatalf("rePipeTotal captured non-pipeline time: got %v, want 140ns", pf1["student_total_time_ns"])
	}
	if pf1["student_throughput"] != "71.43 MIPS" {
		t.Fatalf("rePipeTP lost MIPS unit: got %v, want '71.43 MIPS'", pf1["student_throughput"])
	}

	pipeText2 := "顺序执行总周期数 = 40 个周期。总周期数 = 13 个周期，吞吐率 = 0.77 条/μs。"
	pf2 := extractPipelinePerfFields(pipeText2)
	if pf2["student_total_time_ns"] != "13 个周期" {
		t.Fatalf("rePipeTotal non-pipeline clause stripping failed: got %v, want '13 个周期'", pf2["student_total_time_ns"])
	}
	if pf2["student_throughput"] != "0.77 条/μs" {
		t.Fatalf("rePipeTP lost 条/μs unit: got %v, want '0.77 条/μs'", pf2["student_throughput"])
	}

	// 4. 新增：virtual_mem_paging Stage-1 提取器
	vmText := "页内偏移 = 12 位，虚页号 VPN = 20 位，页框号 PFN = 16 位，页表大小 = 4MB，物理地址 PA = 0x3A5C0，有效访问时间 EAT = 112.5 ns。"
	vmf := extractVirtualMemPagingFields(vmText)
	if vmf["student_offset_bits"] != 12 || vmf["student_vpn_bits"] != 20 || vmf["student_pfn_bits"] != 16 {
		t.Fatalf("virtual_mem_paging bit widths mismatch: %+v", vmf)
	}
	if vmf["student_page_table_size_str"] != "4MB" {
		t.Fatalf("page_table_size_str = %v, want 4MB", vmf["student_page_table_size_str"])
	}
	if vmf["student_pa_hex"] != "0x3A5C0" {
		t.Fatalf("pa_hex = %v, want 0x3A5C0", vmf["student_pa_hex"])
	}
	if vmf["student_eat_ns"] != "112.5 ns" {
		t.Fatalf("eat_ns = %v, want '112.5 ns'", vmf["student_eat_ns"])
	}

	// 5. 新增：isa_addressing Stage-1 提取器
	isaText := "最多一地址指令 = 126 条，最多零地址指令 = 32 条，有效地址 EA = 0x1F40。"
	isaf := extractISAAddressingFields(isaText)
	if isaf["student_max_one_addr_count"] != 126 || isaf["student_max_zero_addr_count"] != 32 {
		t.Fatalf("isa_addressing opcode counts mismatch: %+v", isaf)
	}
	if isaf["student_ea_hex"] != "0x1F40" {
		t.Fatalf("ea_hex = %v, want 0x1F40", isaf["student_ea_hex"])
	}
}

// TestRound40HybridPipelineFallbackAndProfile 验证 3 阶段混合流水线半提取降级 L1、sign_mag_mul 空步骤保乘积、
// 相关性门控保留 error_tags/ocr_truncated 以及 analysis_profile 标准字段持久化。
func TestRound40HybridPipelineFallbackAndProfile(t *testing.T) {
	// Mock LLM：结构化补抽接口返回无效 JSON（模拟 Stage-2 补抽失败），而 L1 语义精修接口返回正常语义判分。
	callCount := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callCount++
		var reqBody map[string]any
		_ = json.NewDecoder(r.Body).Decode(&reqBody)
		rawBytes, _ := json.Marshal(reqBody)
		bodyStr := string(rawBytes)

		var content string
		if strings.Contains(bodyStr, "结构化抽取") || strings.Contains(bodyStr, "提取") {
			// Stage-2 结构化补抽故意返回非法 JSON 触发补抽失败
			content = "not-valid-json"
		} else {
			// Stage-3 L1 语义批改返回合理得分
			content = `{"relevant":true,"score":7.5,"matched":["阶码推导"],"missed":["尾数截断"],"feedback":"语义批改兜底：思路正确，尾数少写几位","error_tags":["ieee754_mantissa_error","ieee754_mantissa_error"],"uncertain":false}`
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]any{"content": content}},
			},
		})
	}))
	defer srv.Close()

	llm := NewLLMClient(LLMConfig{Mode: LLMModeLocal, 
		BaseURL:  srv.URL,
		APIKey:    "test-key",
		ModelName: "test-model",
	}, nil)

	// 1. IEEE754 半提取（仅命中符号位）+ Stage-2 LLM 补抽失败 -> 必须优雅降级至 Stage-3 L1，不得强行送验算器错判低分
	qIEEE := &model.AssignmentQuestion{
		Title:    "将 -12.75 转换为 IEEE 754 单精度浮点数",
		MaxScore: 10,
		VerifierParams: map[string]any{
			"direction":   "dec_to_ieee",
			"input_value": "-12.75",
		},
	}
	cls := ClassifyCOQuestion(qIEEE)
	out := runHybridVerifyPipeline(AnalysisContext{
		Ctx:            context.Background(),
		LLMClient:      llm,
		Question:       qIEEE,
		Text:           "符号位 S = 1，其余步骤见下方手写文字推导",
		Classification: cls,
	}, hybridVerifyConfig{
		StrategyID: "ieee754_float",
		PluginID:     "ieee754_float",
		ExtractRegex: extractIEEE754Fields,
		IsIncomplete: isIEEE754Incomplete,
		ExtractLLM: func(ctx context.Context, client *LLMClient, q *model.AssignmentQuestion, text string) (map[string]any, bool, bool) {
			return client.extractIEEE754WithTruncate(ctx, q, text)
		},
	})
	attachAnalysisProfile(&out, cls, "ieee754_float", AnalysisModeHybridExtractVerify)

	if out.PipelineStage != PipelineStageLLMFallback {
		t.Fatalf("expected Stage-3 fallback (%s), got %s", PipelineStageLLMFallback, out.PipelineStage)
	}
	if out.Score != 7.5 {
		t.Fatalf("expected L1 fallback score 7.5, got %v", out.Score)
	}
	profile, ok := out.Diff["analysis_profile"].(map[string]any)
	if !ok {
		t.Fatalf("missing analysis_profile in Diff: %+v", out.Diff)
	}
	requiredKeys := []string{
		"co_question_type", "analysis_mode", "classification_source",
		"classification_confidence", "confidence", "grading_confidence",
		"pipeline_stage", "fallback_reason", "verifier_plugin", "ocr_truncated",
	}
	for _, k := range requiredKeys {
		if _, exists := profile[k]; !exists {
			t.Fatalf("analysis_profile missing required key %q: %+v", k, profile)
		}
	}
	if profile["pipeline_stage"] != PipelineStageLLMFallback {
		t.Fatalf("analysis_profile.pipeline_stage = %v, want %s", profile["pipeline_stage"], PipelineStageLLMFallback)
	}
	if strings.TrimSpace(asString(profile["fallback_reason"])) == "" {
		t.Fatalf("analysis_profile.fallback_reason should be non-empty")
	}
	if gc := safeFloat(profile["grading_confidence"], 0); gc <= 0 || gc > 1 {
		t.Fatalf("analysis_profile.grading_confidence out of range: %v", gc)
	}

	// 2. Cache 直接映射半提取 + LLM 补抽失败 -> 同样优雅降级 L1
	qCache := &model.AssignmentQuestion{
		Title:    "直接映射 Cache 地址划分",
		MaxScore: 10,
		VerifierParams: map[string]any{
			"main_mem_addr_bits": 32,
			"word_size_bits":     32,
			"words_per_block":    4,
			"cache_data_words":   1024,
		},
	}
	cacheOut := gradeL1DiagramCalcWithContext(AnalysisContext{
		Ctx:            context.Background(),
		LLMClient:      llm,
		Question:       qCache,
		Text:           "Tag = 18 位，其余文字说明未按格式写",
		Classification: ClassifyCOQuestion(qCache),
	})
	if cacheOut.PipelineStage != PipelineStageLLMFallback {
		t.Fatalf("cache_direct_map partial extract should fallback to L1, got stage=%s", cacheOut.PipelineStage)
	}

	// 3. 相关性门控 !Relevant 提前返回时必须保留 error_tags 与 ocr_truncated
	irrelevantSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]any{
					"content": `{"relevant":false,"score":0,"matched":[],"missed":["核心要点"],"feedback":"答非所问","error_tags":["off_topic","off_topic"],"uncertain":false}`,
				}},
			},
		})
	}))
	defer irrelevantSrv.Close()
	irrLLM := NewLLMClient(LLMConfig{Mode: LLMModeLocal, BaseURL: irrelevantSrv.URL, APIKey: "k", ModelName: "m"}, nil)
	longText := strings.Repeat("这是一段与题目无关的超长作答文本。", 350) // 超过 4000 rune 触发 OCR 截断
	irrOut := applyLLMRefinementWithCOType(
		context.Background(),
		&model.AssignmentQuestion{Title: "简述总线仲裁", MaxScore: 10},
		longText,
		gradeOutcome{Score: 0, Diff: map[string]any{}},
		irrLLM,
		COTypeIODMAInterrupt,
	)
	tags := asStringSlice(irrOut.Diff["error_tags"])
	if len(tags) != 1 || tags[0] != "off_topic" {
		t.Fatalf("!Relevant early return dropped/unnormalized error_tags: %+v", irrOut.Diff["error_tags"])
	}
	if trunc, _ := irrOut.Diff["ocr_truncated"].(bool); !trunc || !irrOut.OCRTruncated {
		t.Fatalf("!Relevant early return dropped ocr_truncated flag")
	}
}

func asString(v any) string {
	s, _ := v.(string)
	return s
}

// TestRound40ScorePointsFourBugFixes 回归验证 score_points.go 的全部 4 处缺陷修复。
func TestRound40ScorePointsFourBugFixes(t *testing.T) {
	// 1. maxScore <= 0 守卫：不得产生 NaN 或 Inf
	qZero := &model.AssignmentQuestion{
		Title:    "测试零满分题目",
		MaxScore: 0,
		ChecklistItems: []model.ChecklistItem{
			{Label: "要点A", Points: 5},
		},
	}
	outZero := &gradeOutcome{
		Score: 5,
		Diff: map[string]any{
			"score_points": []ScorePoint{
				{Label: "要点A", Points: 5, EarnedPoints: 5, Status: "hit"},
			},
		},
	}
	reconcileOutcomeScorePoints(qZero, outZero)
	if math.IsNaN(outZero.Score) || math.IsInf(outZero.Score, 0) || outZero.Score != 0 {
		t.Fatalf("maxScore <= 0 guard failed: score=%v", outZero.Score)
	}

	// 2. 不原地修改原始 rubric Points 切片
	origPts := []ScorePoint{
		{Label: "步骤1", Points: 6, EarnedPoints: 6, Status: "hit"},
		{Label: "步骤2", Points: 6, EarnedPoints: 6, Status: "hit"},
	}
	qMut := &model.AssignmentQuestion{Title: "测试拷贝保护", MaxScore: 10}
	outMut := &gradeOutcome{
		Score: 8,
		Diff: map[string]any{
			"score_points": origPts,
		},
	}
	reconcileOutcomeScorePoints(qMut, outMut)
	if origPts[0].Points != 6 || origPts[0].EarnedPoints != 6 || origPts[1].Points != 6 {
		t.Fatalf("reconcileOutcomeScorePoints mutated original slice in place: %+v", origPts)
	}

	// 3. 向下缩放总分时同步更新 matched_dimensions / missed_dimensions
	qScale := &model.AssignmentQuestion{Title: "测试缩放同步", MaxScore: 10}
	outScale := &gradeOutcome{
		Score: 0, // 缩放至 0 分后所有命中项变为 miss
		Diff: map[string]any{
			"score_points": []ScorePoint{
				{Label: "维度甲", Points: 5, EarnedPoints: 5, Status: "hit"},
				{Label: "维度乙", Points: 5, EarnedPoints: 5, Status: "hit"},
			},
			"matched_dimensions": []string{"维度甲", "维度乙"},
			"missed_dimensions":  []string{},
		},
	}
	reconcileOutcomeScorePoints(qScale, outScale)
	matchedAfter := asStringSlice(outScale.Diff["matched_dimensions"])
	missedAfter := asStringSlice(outScale.Diff["missed_dimensions"])
	if len(matchedAfter) != 0 || len(missedAfter) != 2 {
		t.Fatalf("downward scale did not sync matched/missed dimensions: matched=%v missed=%v", matchedAfter, missedAfter)
	}

	// 4. dimension_scores 漏掉未提及的 checklist 维度项时，必须保留并标为 0 分 / miss
	qDim := &model.AssignmentQuestion{
		Title:    "三要点简答题",
		MaxScore: 15,
		ChecklistItems: []model.ChecklistItem{
			{Label: "指令长度", Points: 5},
			{Label: "寻址方式", Points: 5},
			{Label: "通用寄存器数量", Points: 5},
		},
	}
	diffDim := map[string]any{
		"dimension_scores": []DimensionScore{
			{Label: "指令长度", Status: "hit", EarnedPoints: 5},
		},
	}
	sps := dimensionScorePoints(qDim, diffDim, "CISC 指令长度可变，RISC 定长")
	if len(sps) != 3 {
		t.Fatalf("dimension_scores dropped unmentioned checklist items: got %d items, want 3", len(sps))
	}
	missedCount := 0
	for _, sp := range sps {
		if sp.Label == "寻址方式" || sp.Label == "通用寄存器数量" {
			if sp.EarnedPoints != 0 || sp.Status != "miss" {
				t.Fatalf("unmentioned checklist item %q should be 0/miss, got earned=%v status=%s", sp.Label, sp.EarnedPoints, sp.Status)
			}
			missedCount++
		}
	}
	if missedCount != 2 {
		t.Fatalf("expected 2 unmentioned checklist items preserved as miss, got %d", missedCount)
	}
}

// TestRound40LLMClientDegradedOnMissingScoreAndTruncation 验证 llm_client.go 缺少 score 返回 Degraded:true、
// 截断标志、通用 L3 预检描述以及 virtual_mem_paging / isa_addressing Stage-2 提取。
func TestRound40LLMClientDegradedOnMissingScoreAndTruncation(t *testing.T) {
	// 1. 缺少 score 字段时必须返回 Degraded: true
	missingScoreSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]any{
					"content": `{"relevant":true,"matched":["要点1"],"feedback":"忘记返回 score 字段"}`,
				}},
			},
		})
	}))
	defer missingScoreSrv.Close()

	llmMissing := NewLLMClient(LLMConfig{Mode: LLMModeLocal, BaseURL: missingScoreSrv.URL, APIKey: "k", ModelName: "m"}, nil)
	res := llmMissing.RefineL1TextWithCOType(
		context.Background(), COTypeConceptCompare, "比较题", "", "", "学生作答", 5, 10, "", nil,
	)
	if !res.Degraded {
		t.Fatalf("expected Degraded: true when LLM response omits 'score' field")
	}

	// 2. Stage-2 ExtractVirtualMemPaging & ExtractISAAddressing 解析与 OCR 截断告警
	var capturedPrecheckPrompt string
	extractSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		raw, _ := json.Marshal(body)
		s := string(raw)

		var content string
		switch {
		case strings.Contains(s, "offset_bits") && strings.Contains(s, "vpn_bits"):
			content = `{"student_offset_bits":12,"student_vpn_bits":20,"student_pfn_bits":16,"student_page_table_size_str":"4MB","student_pa_hex":"0x12340","student_eat_ns":"105ns"}`
		case strings.Contains(s, "max_one_addr_count"):
			content = `{"student_max_one_addr_count":126,"student_max_zero_addr_count":32,"student_ea_hex":"0x2040"}`
		case strings.Contains(s, "has_diagram"):
			capturedPrecheckPrompt = s
			content = `{"has_diagram":true,"diagram_summary":"数据通路框图"}`
		default:
			content = `{}`
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]any{"content": content}},
			},
		})
	}))
	defer extractSrv.Close()

	llmExt := NewLLMClient(LLMConfig{Mode: LLMModeLocal, BaseURL: extractSrv.URL, APIKey: "k", ModelName: "m"}, nil)
	hugeOCR := strings.Repeat("页表项推导过程记录。", 450) // > 3000 rune 触发截断
	vmFields, okVM, truncVM := llmExt.extractVirtualMemPagingWithTruncate(
		context.Background(), &model.AssignmentQuestion{Title: "虚存分页"}, hugeOCR,
	)
	if !okVM || !truncVM {
		t.Fatalf("extractVirtualMemPagingWithTruncate expected ok=true, truncated=true; got ok=%v trunc=%v", okVM, truncVM)
	}
	if vmFields["student_offset_bits"] != 12 || vmFields["student_pa_hex"] != "0x12340" {
		t.Fatalf("unexpected vmFields: %+v", vmFields)
	}

	isaFields, okISA, truncISA := llmExt.extractISAAddressingWithTruncate(
		context.Background(), &model.AssignmentQuestion{Title: "指令扩展操作码"}, hugeOCR,
	)
	if !okISA || !truncISA {
		t.Fatalf("extractISAAddressingWithTruncate expected ok=true, truncated=true; got ok=%v trunc=%v", okISA, truncISA)
	}
	if isaFields["student_max_one_addr_count"] != 126 || isaFields["student_ea_hex"] != "0x2040" {
		t.Fatalf("unexpected isaFields: %+v", isaFields)
	}

	// 3. PrecheckL3Drawing 不再硬编码 8K×8 / 16K×4 电路芯片示例
	_, _ = llmExt.PrecheckL3Drawing(context.Background(), &model.AssignmentQuestion{Title: "画出流水线时空图"}, "时空图见下", nil, []byte("fakeimg"), nil)
	if strings.Contains(capturedPrecheckPrompt, "8K×8") || strings.Contains(capturedPrecheckPrompt, "16K×4") {
		t.Fatalf("PrecheckL3Drawing still contains hardcoded chip example: %s", capturedPrecheckPrompt)
	}
}
