package service

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"smartgrader/backend/internal/model"
)

func strPtr38(s string) *string { return &s }

func TestClassifyCOQuestionAllMajorTypesAndOverrides(t *testing.T) {
	cases := []struct {
		name       string
		q          *model.AssignmentQuestion
		wantType   COQuestionType
		wantSource string
		minConf    float64
	}{
		{
			name: "显式 RubricFlags 覆盖优先于插件与题干",
			q: &model.AssignmentQuestion{
				Title:          "原码一位乘竖式计算",
				VerifierPlugin: strPtr38("sign_mag_mul"),
				RubricFlags:    map[string]any{"co_question_type": "hamming_ecc"},
			},
			wantType:   COTypeHammingECC,
			wantSource: "explicit_flag",
			minConf:    1.0,
		},
		{
			name: "插件 sign_mag_mul 映射为 binary_vertical",
			q: &model.AssignmentQuestion{
				Title:          "定点乘法",
				VerifierPlugin: strPtr38("sign_mag_mul"),
			},
			wantType:   COTypeBinaryVertical,
			wantSource: "verifier_plugin",
			minConf:    0.95,
		},
		{
			name: "插件 cache_direct_map 遇到 ways>1 改判为 cache_set_assoc",
			q: &model.AssignmentQuestion{
				Title:          "4路组相联 Cache 地址划分",
				VerifierPlugin: strPtr38("cache_direct_map"),
				VerifierParams: map[string]any{"ways": 4},
			},
			wantType:   COTypeCacheSetAssoc,
			wantSource: "verifier_plugin",
			minConf:    0.90,
		},
		{
			name: "插件 ieee754_float 映射为 ieee754_float",
			q: &model.AssignmentQuestion{
				Title:          "浮点数转换",
				VerifierPlugin: strPtr38("ieee754_float"),
			},
			wantType:   COTypeIEEE754Float,
			wantSource: "verifier_plugin",
			minConf:    0.95,
		},
		{
			name: "插件 pipeline_perf 映射为 pipeline_hazard",
			q: &model.AssignmentQuestion{
				Title:          "指令流水线性能计算",
				VerifierPlugin: strPtr38("pipeline_perf"),
			},
			wantType:   COTypePipelineHazard,
			wantSource: "verifier_plugin",
			minConf:    0.95,
		},
		{
			name: "规则分类 IEEE 754 单精度浮点数",
			q: &model.AssignmentQuestion{
				Title:          "将 -12.75 转换为 IEEE 754 单精度浮点数，写出阶码和尾数",
				CapabilityTier: model.TierL1Text,
			},
			wantType:   COTypeIEEE754Float,
			wantSource: "rule_classifier",
			minConf:    0.70,
		},
		{
			name: "规则分类 Cache 组相联",
			q: &model.AssignmentQuestion{
				Title:          "2路组相联 Cache 映射与 LRU 替换策略计算",
				CapabilityTier: model.TierL1DiagramCalc,
			},
			wantType:   COTypeCacheSetAssoc,
			wantSource: "rule_classifier",
			minConf:    0.70,
		},
		{
			name: "规则分类 Cache 直接映射",
			q: &model.AssignmentQuestion{
				Title:          "Cache 直接映射三格地址结构与总容量（回写法含脏位）",
				CapabilityTier: model.TierL1DiagramCalc,
			},
			wantType:   COTypeCacheDirectMap,
			wantSource: "rule_classifier",
			minConf:    0.70,
		},
		{
			name: "规则分类主存字位同时扩展",
			q: &model.AssignmentQuestion{
				Title:          "字位同时扩展及 CPU 连接图（8片 16K×4 与 2/4 译码器）",
				CapabilityTier: model.TierL3CircuitDrawing,
			},
			wantType:   COTypeMemoryExpansion,
			wantSource: "rule_classifier",
			minConf:    0.70,
		},
		{
			name: "规则分类海明码纠错",
			q: &model.AssignmentQuestion{
				Title:          "为 8 位有效数据构造海明码并计算偶校验位与指错字",
				CapabilityTier: model.TierL1Text,
			},
			wantType:   COTypeHammingECC,
			wantSource: "rule_classifier",
			minConf:    0.70,
		},
		{
			name: "规则分类流水线冒险与加速比",
			q: &model.AssignmentQuestion{
				Title:          "五段指令流水线时空图、吞吐率与数据冒险转发分析",
				CapabilityTier: model.TierL1DiagramCalc,
			},
			wantType:   COTypePipelineHazard,
			wantSource: "rule_classifier",
			minConf:    0.70,
		},
		{
			name: "规则分类寻址方式与扩展操作码",
			q: &model.AssignmentQuestion{
				Title:          "比较变址寻址与相对寻址的有效地址计算与扩展操作码设计",
				CapabilityTier: model.TierL1Text,
			},
			wantType:   COTypeISAAddressing,
			wantSource: "rule_classifier",
			minConf:    0.70,
		},
		{
			name: "规则分类数据通路与微程序控制",
			q: &model.AssignmentQuestion{
				Title:          "单总线数据通路与微程序控制器控存容量分析",
				CapabilityTier: model.TierL1Text,
			},
			wantType:   COTypeDatapathControl,
			wantSource: "rule_classifier",
			minConf:    0.70,
		},
		{
			name: "规则分类时序图与状态机",
			q: &model.AssignmentQuestion{
				Title:          "根据触发器电路图画出完整波形图与时序图",
				CapabilityTier: model.TierL3CircuitDrawing,
			},
			wantType:   COTypeCircuitTiming,
			wantSource: "rule_classifier",
			minConf:    0.70,
		},
		{
			name: "规则分类 CISC vs RISC 概念对比",
			q: &model.AssignmentQuestion{
				Title:          "CISC 与 RISC 架构特点对比",
				CapabilityTier: model.TierL1Text,
			},
			wantType:   COTypeConceptCompare,
			wantSource: "rule_classifier",
			minConf:    0.70,
		},
		{
			name: "层级默认 L2_BINARY_VERTICAL -> binary_vertical",
			q: &model.AssignmentQuestion{
				Title:          "第 3 题",
				CapabilityTier: model.TierL2BinaryVertical,
			},
			wantType:   COTypeBinaryVertical,
			wantSource: "tier_default",
			minConf:    0.70,
		},
		{
			name: "层级默认 L3_CIRCUIT_DRAWING -> circuit_timing",
			q: &model.AssignmentQuestion{
				Title:          "第 4 题画图",
				CapabilityTier: model.TierL3CircuitDrawing,
			},
			wantType:   COTypeCircuitTiming,
			wantSource: "tier_default",
			minConf:    0.60,
		},
		{
			name: "层级默认 L1_TEXT -> general",
			q: &model.AssignmentQuestion{
				Title:          "综合应用题",
				CapabilityTier: model.TierL1Text,
			},
			wantType:   COTypeGeneral,
			wantSource: "tier_default",
			minConf:    0.50,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := ClassifyCOQuestion(tc.q)
			if res.QuestionType != tc.wantType {
				t.Fatalf("got type=%q, want %q (res=%+v)", res.QuestionType, tc.wantType, res)
			}
			if res.Source != tc.wantSource {
				t.Fatalf("got source=%q, want %q", res.Source, tc.wantSource)
			}
			if res.Confidence < tc.minConf {
				t.Fatalf("got confidence=%v, want >= %v", res.Confidence, tc.minConf)
			}
			if len(res.MatchedRules) == 0 {
				t.Fatalf("expected non-empty MatchedRules for %s", tc.name)
			}
		})
	}
}

func TestBuildAnalyzeChecklistSystemPromptPreservesJSONSchema(t *testing.T) {
	custom := "请特别关注学生的阶码偏置值是否写对，分值以 2 分为最小粒度。"
	prompt := buildAnalyzeChecklistSystemPrompt(COTypeIEEE754Float, custom)

	if !strings.Contains(prompt, custom) {
		t.Fatalf("expected custom prompt to be appended, got %q", prompt)
	}
	if !strings.Contains(prompt, "IEEE 754") {
		t.Fatalf("expected IEEE 754 addendum in prompt, got %q", prompt)
	}
	if !strings.HasSuffix(prompt, analyzeChecklistJSONFooter) {
		t.Fatalf("expected immutable JSON schema footer at the end of prompt, got %q", prompt)
	}
}

func TestRefineL1TextDegradedRelevantAndIrrelevantZeroScore(t *testing.T) {
	// 1. 降级回退时必须保持 Relevant=true，防止上游清零基准分
	failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("internal error"))
	}))
	defer failSrv.Close()

	failClient := NewLLMClient(LLMConfig{
		Mode:       LLMModeLocal,
		BaseURL:    failSrv.URL + "/v1",
		ModelName:  "test-model",
		MaxRetries: 0,
	}, failSrv.Client())

	resDegraded := failClient.RefineL1Text(
		context.Background(),
		"IEEE 754 单精度转换",
		"",
		"符号位 1，阶码 10000010",
		"符号位 1，阶码 10000010",
		8.0,
		10.0,
		"基准反馈",
		nil,
	)
	if !resDegraded.Degraded {
		t.Fatalf("expected Degraded=true on HTTP 500")
	}
	if !resDegraded.Relevant {
		t.Fatalf("expected Relevant=true on degraded fallback, got false")
	}
	if resDegraded.Score != 8.0 {
		t.Fatalf("expected baseline score 8.0 preserved on degraded fallback, got %v", resDegraded.Score)
	}

	// 2. 模型返回 relevant=false 且误给正分时，必须强制 score=0
	irrelSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"score\": 7.5, \"feedback\": \"答非所问\", \"relevant\": false, \"uncertain\": false, \"matched_dimensions\": [], \"missed_dimensions\": [\"阶码\"]}"}}]}`))
	}))
	defer irrelSrv.Close()

	irrelClient := NewLLMClient(LLMConfig{
		Mode:      LLMModeLocal,
		BaseURL:   irrelSrv.URL + "/v1",
		ModelName: "test-model",
	}, irrelSrv.Client())

	resIrrel := irrelClient.RefineL1Text(
		context.Background(),
		"IEEE 754 单精度转换",
		"",
		"符号位 1，阶码 10000010",
		"今天天气真不错",
		5.0,
		10.0,
		"基准反馈",
		nil,
	)
	if resIrrel.Relevant {
		t.Fatalf("expected Relevant=false")
	}
	if resIrrel.Score != 0 {
		t.Fatalf("expected Score=0 when relevant=false, got %v", resIrrel.Score)
	}
}

func TestGradeSingleQuestionAttachesCOTypeAndAnalysisProfile(t *testing.T) {
	q := &model.AssignmentQuestion{
		ID:             101,
		QuestionNo:     "第 1 题",
		Title:          "将 -12.75 表示为 IEEE 754 单精度浮点数",
		CapabilityTier: model.TierL1Text,
		MaxScore:       10,
		StandardAnswer: "符号位 S=1；阶码 E=10000010；尾数 M=10011000000000000000000；十六进制 C14C0000H",
		ChecklistItems: []model.ChecklistItem{
			{ID: "i1", Label: "符号位", Desc: "负数符号位 S=1", Points: 2, Mode: "l1_semantic"},
			{ID: "i2", Label: "移码阶码", Desc: "阶码 130 即 10000010", Points: 4, Mode: "l1_semantic"},
			{ID: "i3", Label: "规格化尾数与十六进制", Desc: "尾数 10011... 十六进制 C14C0000", Points: 4, Mode: "l1_semantic"},
		},
	}

	out := gradeSingleQuestion(AnalysisContext{
		Ctx:           context.Background(),
		Question:      q,
		Text:          "符号位 S=1，移码阶码 10000010，规格化尾数 10011000000000000000000，十六进制 C14C0000",
		RegionMatched: true,
	})

	if out.Diff == nil {
		t.Fatalf("expected non-nil Diff")
	}
	if got := out.Diff["co_question_type"]; got != string(COTypeIEEE754Float) {
		t.Fatalf("expected co_question_type=%q, got %v", COTypeIEEE754Float, got)
	}
	profile, ok := out.Diff["analysis_profile"].(map[string]any)
	if !ok {
		t.Fatalf("expected analysis_profile map in Diff, got %#v", out.Diff["analysis_profile"])
	}
	for _, field := range []string{"strategy_id", "mode", "classification_source", "confidence", "matched_rules", "prompt_profile"} {
		if _, exists := profile[field]; !exists {
			t.Fatalf("analysis_profile missing required field %q: %+v", field, profile)
		}
	}
	if profile["strategy_id"] != "specialized_l1_llm" || profile["mode"] != string(AnalysisModeSpecializedLLM) {
		t.Fatalf("unexpected analysis_profile strategy/mode: %+v", profile)
	}
	if profile["prompt_profile"] != "co_prompt_ieee754_float" {
		t.Fatalf("unexpected prompt_profile: %v", profile["prompt_profile"])
	}
}

func TestL1DimensionsForNoCISCPoisoning(t *testing.T) {
	qFloat := &model.AssignmentQuestion{
		Title:          "IEEE 754 单精度浮点数编码转换",
		StandardAnswer: "符号位为 1；阶码移码为 10000010；尾数为 1001100",
		CapabilityTier: model.TierL1Text,
		MaxScore:       10,
	}
	dimsFloat := l1DimensionsFor(qFloat)
	if len(dimsFloat) == 0 {
		t.Fatalf("expected derived dimensions for IEEE 754 question")
	}
	for _, d := range dimsFloat {
		if d.Name == "指令长度" || d.Name == "控制器" || d.Name == "访存方式" || d.Name == "寄存器" {
			t.Fatalf("CISC/RISC dimension %q leaked into IEEE 754 question: %+v", d.Name, dimsFloat)
		}
	}

	qPipe := &model.AssignmentQuestion{
		Title:          "五段流水线吞吐率与加速比计算",
		StandardAnswer: "时钟周期 20ns；总时间 280ns；加速比 3.57",
		CapabilityTier: model.TierL1Text,
		MaxScore:       12,
	}
	dimsPipe := l1DimensionsFor(qPipe)
	if len(dimsPipe) != 3 {
		t.Fatalf("expected 3 derived dimensions for Pipeline question, got %d: %+v", len(dimsPipe), dimsPipe)
	}
	for _, d := range dimsPipe {
		if d.Name == "指令长度" || d.Name == "控制器" || d.Name == "访存方式" || d.Name == "寄存器" {
			t.Fatalf("CISC/RISC dimension %q leaked into Pipeline question: %+v", d.Name, dimsPipe)
		}
	}
}

func TestParseBoothStepsColonParenAndGradeL3NonMemExpansion(t *testing.T) {
	// 1. parseBoothSteps 放行 1:0101 | 1010 与 2)0010 | 1101，仍排除 1.5
	text := "1.5 题目说明\n1:0101 | 1010\n2)0010 | 1101\n"
	steps := parseBoothSteps(text)
	if len(steps) != 2 {
		t.Fatalf("expected 2 booth steps parsed, got %d: %+v", len(steps), steps)
	}
	if steps[0]["step"] != 1 || steps[0]["after_step_p"] != "0101" || steps[0]["after_step_q"] != "1010" {
		t.Fatalf("unexpected step 1: %+v", steps[0])
	}
	if steps[1]["step"] != 2 || steps[1]["after_step_p"] != "0010" || steps[1]["after_step_q"] != "1101" {
		t.Fatalf("unexpected step 2: %+v", steps[1])
	}

	// 2. gradeL3CircuitDrawing 对流水线时空图不注入 has_8_chips / has_decoder
	qPipeDiagram := &model.AssignmentQuestion{
		ID:             201,
		Title:          "画出五段流水线时空图并标注旁路转发路径",
		CapabilityTier: model.TierL3CircuitDrawing,
		MaxScore:       15,
		ChecklistItems: []model.ChecklistItem{
			{ID: "p1", Label: "[AI预检] 流水线阶段", Desc: "标出 IF/ID/EX/MEM/WB 五段", Points: 5, Mode: "ai_precheck"},
			{ID: "p2", Label: "[目视核线] 旁路转发线", Desc: "画出 EX 到 EX 转发路径", Points: 10, Mode: "human_visual"},
		},
	}
	outPipe := gradeL3CircuitDrawing(context.Background(), nil, nil, qPipeDiagram, "IF ID EX MEM WB 五段流水线", nil, nil, 0, 0, "", 1)
	if _, exists := outPipe.Diff["has_8_chips"]; exists {
		t.Fatalf("pipeline timing diagram must NOT emit has_8_chips in Diff: %+v", outPipe.Diff)
	}
	if _, exists := outPipe.Diff["has_decoder"]; exists {
		t.Fatalf("pipeline timing diagram must NOT emit has_decoder in Diff: %+v", outPipe.Diff)
	}

	// 3. 8 片主存字位同时扩展题保留 has_8_chips / has_decoder
	qMemExp := &model.AssignmentQuestion{
		ID:             202,
		Title:          "字位同时扩展及 CPU 连接图（8片 16K×4）",
		CapabilityTier: model.TierL3CircuitDrawing,
		MaxScore:       25,
	}
	outMem := gradeL3CircuitDrawing(context.Background(), nil, nil, qMemExp, "8片 16K×4 芯片与 2/4 译码器", nil, nil, 0, 0, "", 1)
	if v, ok := outMem.Diff["has_8_chips"].(bool); !ok || !v {
		t.Fatalf("memory expansion L3 expected has_8_chips=true, got %+v", outMem.Diff)
	}
	if v, ok := outMem.Diff["has_decoder"].(bool); !ok || !v {
		t.Fatalf("memory expansion L3 expected has_decoder=true, got %+v", outMem.Diff)
	}
}

func TestAdditionalSlice2BugFixes(t *testing.T) {
	// 1. shouldUseCacheVerifier 不误路由组相联 Cache 题目
	qSetAssoc := &model.AssignmentQuestion{
		Title:          "4路组相联 Cache 地址划分与总容量",
		CapabilityTier: model.TierL1DiagramCalc,
		VerifierParams: map[string]any{"main_mem_addr_bits": 32, "ways": 4},
	}
	if shouldUseCacheVerifier(qSetAssoc) {
		t.Fatalf("set-associative cache question without explicit cache_direct_map plugin must not route to cache_direct_map")
	}

	// 2. reSubListStart 识别 (1) 与 （1）
	if !hasSubListStart("解题步骤：\n(1) 计算块内偏移") {
		t.Fatalf("expected hasSubListStart to recognize (1)")
	}
	if !hasSubListStart("解题步骤：\n（1）计算块内偏移") {
		t.Fatalf("expected hasSubListStart to recognize （1）")
	}

	// 3. ExtractCacheDirectMap 仅保留 n > 0 的有效位宽（0 值被过滤）
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req map[string]any
		_ = json.Unmarshal(body, &req)
		msgs, _ := req["messages"].([]any)
		if len(msgs) > 1 {
			if um, ok := msgs[1].(map[string]any); ok {
				if content, ok := um["content"].(string); ok && strings.Contains(content, "学生作答 OCR") {
					_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"tag_bits\":28,\"index_bits\":0,\"offset_bits\":4,\"tag_entry_bits\":29,\"total_capacity\":\"16KB\"}"}}]}`))
					return
				}
			}
		}
		// PrecheckL3Drawing 宽容布尔测试
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"items\":[{\"id\":\"c1\",\"checked\":\"true\",\"reason\":\"ok\"},{\"id\":\"c2\",\"checked\":1,\"reason\":\"ok2\"},{\"id\":\"c3\",\"checked\":\"false\",\"reason\":\"no\"}]}"}}]}`))
	}))
	defer srv.Close()

	cli := NewLLMClient(LLMConfig{
		Mode:      LLMModeLocal,
		BaseURL:   srv.URL + "/v1",
		ModelName: "test-model",
	}, srv.Client())

	ext, ok := cli.ExtractCacheDirectMap(context.Background(), &model.AssignmentQuestion{Title: "Cache"}, "Tag=28, Index=0, Offset=4")
	if !ok || ext == nil || ext.IndexBits != nil || ext.TagBits == nil || *ext.TagBits != 28 {
		t.Fatalf("expected IndexBits=0 filtered out and TagBits=28 preserved, got ok=%v ext=%+v", ok, ext)
	}

	checks, ok := cli.PrecheckL3Drawing(
		context.Background(),
		&model.AssignmentQuestion{Title: "电路图", StandardAnswer: "需画出 2/4 译码器"},
		"2/4 译码器",
		[]model.ChecklistItem{
			{ID: "c1", Label: "项1", Mode: "ai_precheck"},
			{ID: "c2", Label: "项2", Mode: "ai_precheck"},
			{ID: "c3", Label: "项3", Mode: "ai_precheck"},
		},
		[]byte("fake-image-bytes"),
		nil,
	)
	if !ok || !checks["c1"].Checked || !checks["c2"].Checked || checks["c3"].Checked {
		t.Fatalf("expected tolerant bool parsing for PrecheckL3Drawing, got ok=%v checks=%+v", ok, checks)
	}
}
