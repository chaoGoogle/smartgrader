package verifiers

import (
	"math"
	"strings"
	"testing"
)

// TestRound39RouterNormalizationAndNewPlugins 验证插件名大小写/空白归一化与 8 个内置插件注册。
func TestRound39RouterNormalizationAndNewPlugins(t *testing.T) {
	plugins := ListPlugins()
	if len(plugins) != 10 {
		t.Fatalf("期望 10 个内置插件，实际 %d 个", len(plugins))
	}

	// 测试大小写与首尾空格归一化路由到 cache_set_assoc。
	res, err := Verify("  CACHE_SET_ASSOC  ", map[string]any{
		"main_mem_addr_bits":       16,
		"block_size_bytes":         16,
		"cache_lines":              16,
		"ways":                     2,
		"write_back":               true,
		"max_score":                10.0,
		"student_tag_bits":         9,
		"student_set_index_bits":   3,
		"student_offset_bits":      4,
		"student_tag_entry_bits":   12,
		"student_total_capacity":   "2240位",
	})
	if err != nil {
		t.Fatalf("归一化路由 cache_set_assoc 失败：%v", err)
	}
	if res["passed"] != true || res["suggested_score"].(float64) != 10.0 {
		t.Fatalf("期望 cache_set_assoc 满分通过，实际 %+v", res)
	}

	// 测试归一化路由到 memory_expansion。
	memRes, err := Verify(" Memory_Expansion ", map[string]any{
		"target_words":                16384,
		"target_word_bits":            16,
		"chip_words":                  4096,
		"chip_word_bits":              8,
		"max_score":                   10.0,
		"required_fields":             []string{"word_groups", "bit_chips_per_group", "total_chips"},
		"student_word_groups":         4,
		"student_bit_chips_per_group": 2,
		"student_total_chips":         8,
	})
	if err != nil {
		t.Fatalf("归一化路由 memory_expansion 失败：%v", err)
	}
	if memRes["passed"] != true || memRes["suggested_score"].(float64) != 10.0 {
		t.Fatalf("期望 memory_expansion 满分通过，实际 %+v", memRes)
	}
}

// TestRound39IEEE754Float_TolerancePowerNotationDecimalExpAndErrorTags 验证 IEEE 754 重构的各项修复。
func TestRound39IEEE754Float_TolerancePowerNotationDecimalExpAndErrorTags(t *testing.T) {
	// 1. 极小非零数（2^-126）与 0 比较不应受 1e-7 绝对地板误放行；且正负号不同必须判错。
	subTiny := math.Ldexp(1.0, -126)
	if compareIEEE754Float(0.0, subTiny) {
		t.Fatalf("0.0 不应与 2^-126 判定相等")
	}
	if compareIEEE754Float(-subTiny, subTiny) {
		t.Fatalf("异号极小数不应判定相等")
	}
	if !compareIEEE754Float(subTiny*(1+5e-6), subTiny) {
		t.Fatalf("相对误差 5e-6 内的同号极小数应判定相等")
	}
	// expected == 0 时兼容 -0.0 / +0.0。
	negZero := math.Copysign(0, -1)
	if !compareIEEE754Float(negZero, 0.0) || !compareIEEE754Float(0.0, negZero) {
		t.Fatalf("expected == 0 应兼容 +0.0 与 -0.0")
	}

	// 2. parseStudentDecimalValue 支持 a×2^b、a*2^b、a×10^b、a*10^b 写法。
	cases := []struct {
		expr string
		want float64
	}{
		{"-1.25×2^3", -10.0},
		{"1.28125*2^3", 10.25},
		{"-1.025×10^1", -10.25},
		{"5/4*2^(-2)", 0.3125},
		{"1.5*10^(-2)", 0.015},
	}
	for _, tc := range cases {
		got, err := parseStudentDecimalValue(tc.expr)
		if err != nil {
			t.Fatalf("解析 %q 失败：%v", tc.expr, err)
		}
		if !compareIEEE754Float(got, tc.want) {
			t.Fatalf("解析 %q = %g，期望 %g", tc.expr, got, tc.want)
		}
	}

	// 3. student_exponent_bits 支持十进制移码（如 "130"），且可在 ieee_to_dec 接受 a×2^b 写法。
	decExpRes, err := Verify(IEEE754FloatPluginID, map[string]any{
		"precision":             "single",
		"direction":             "dec_to_ieee",
		"input_value":           "-10.25",
		"max_score":             10.0,
		"student_sign_bit":      "1",
		"student_exponent_bits": "130",
		"student_mantissa_bits": "01001000000000000000000",
		"student_hex":           "0xC1240000",
	})
	if err != nil {
		t.Fatalf("十进制移码验算失败：%v", err)
	}
	if decExpRes["passed"] != true || decExpRes["total_score"].(float64) != 10.0 {
		t.Fatalf("十进制移码应满分通过，实际 %+v", decExpRes)
	}

	// 4. error_tags 自动记录未通过项标签（如 sign_error、bias_offset_error、decimal_conversion_error）。
	errRep, err := VerifyIEEE754Float(IEEE754FloatRequest{
		Precision:           "single",
		Direction:           "ieee_to_dec",
		InputValue:          "0xC1240000",
		MaxScore:            10.0,
		StudentSignBit:      strPtr("0"),
		StudentExponentBits: strPtr("131"),
		StudentMantissaBits: strPtr("01001000000000000000000"),
		StudentDecimal:      strPtr("1.25×2^3"),
	})
	if err != nil {
		t.Fatalf("VerifyIEEE754Float 失败：%v", err)
	}
	tagJoined := strings.Join(errRep.ErrorTags, ",")
	for _, wantTag := range []string{"符号位错误", "移码阶码错误", "十进制真值换算错误"} {
		if !strings.Contains(tagJoined, wantTag) {
			t.Fatalf("期望 error_tags 包含 %s，实际 %v", wantTag, errRep.ErrorTags)
		}
	}
}

// TestRound39PipelinePerf_RequiredFieldsBottleneckCarryOverAndUnits 验证流水线性能重构项。
func TestRound39PipelinePerf_RequiredFieldsBottleneckCarryOverAndUnits(t *testing.T) {
	// 1. required_fields：只答 1 项不得拿满分，未答必考项应按 StatusMissing 计 0 分并输出 error_tags。
	reqRep, err := VerifyPipelinePerf(PipelinePerfRequest{
		Stages:              5,
		InstructionCount:    100,
		ClockCycleNs:        2.0,
		RequiredFields:      []string{"total_time_ns", "throughput", "speedup", "cpi"},
		MaxScore:            12.0,
		StudentTotalTimeNs:  "208ns",
	})
	if err != nil {
		t.Fatalf("VerifyPipelinePerf required_fields 失败：%v", err)
	}
	if reqRep.Passed || reqRep.TotalScore != 3.0 || reqRep.TotalIndependentErrors != 3 {
		t.Fatalf("期望仅答 1/4 必考项得 3.0 分且 3 处缺失错误，实际 passed=%v score=%v errs=%d",
			reqRep.Passed, reqRep.TotalScore, reqRep.TotalIndependentErrors)
	}
	if len(reqRep.ErrorTags) != 3 {
		t.Fatalf("期望 3 个 error_tags，实际 %v", reqRep.ErrorTags)
	}

	// 2. bottleneck 模式（T = sum(t_i) + (n-1)*t_max）且自动按 StageDelaysNs 推导段数。
	// 段延迟 [2, 3, 5, 2] ns -> k=4, sum=12ns, t_max=5ns, n=10 -> T = 12 + 9*5 = 57ns
	bnRep, err := VerifyPipelinePerf(PipelinePerfRequest{
		StageDelaysNs:      []float64{2, 3, 5, 2},
		InstructionCount:   10,
		TimingMode:         "bottleneck",
		RequiredFields:     []string{"total_time_ns", "throughput"},
		MaxScore:           10.0,
		StudentTotalTimeNs: "57ns",
		StudentThroughput:  "10/57 条/ns",
	})
	if err != nil {
		t.Fatalf("VerifyPipelinePerf bottleneck 失败：%v", err)
	}
	if !bnRep.Passed || math.Abs(bnRep.ExpectedTotalTimeNs-57.0) > 1e-6 {
		t.Fatalf("期望 bottleneck 总时间 57ns 且通过，实际 passed=%v T=%v", bnRep.Passed, bnRep.ExpectedTotalTimeNs)
	}

	// 3. 显式 stages 与 len(stage_delays_ns) 不一致时返回参数校验错误。
	if _, err := VerifyPipelinePerf(PipelinePerfRequest{
		Stages:           5,
		StageDelaysNs:    []float64{2, 3, 5, 2},
		InstructionCount: 10,
	}); err == nil {
		t.Fatalf("期望 stages 与 stage_delays_ns 长度不一致时返回错误")
	}

	// 4. 等长流水段错算时钟周期时，加速比按学生自算分子 (n*k*stuClk)/(stuTotalTime) 触发连带免扣。
	// k=4, n=10, 标准 clk=2ns -> 标准 T=26ns, 标准 nonPipe=80ns, 标准 speedup=80/26≈3.0769。
	// 假设学生错算 clk=3ns 且总耗时多算 1 拍为 42ns（非标准 39ns），但加速比按 (10*4*3)/42 = 120/42 ≈ 2.8571 推导：
	// 若无等长段学生时钟周期分子基准，标准分子 80/42 ≈ 1.9048 无法命中。
	carryRep, err := VerifyPipelinePerf(PipelinePerfRequest{
		Stages:                  4,
		InstructionCount:        10,
		ClockCycleNs:            2.0,
		MaxScore:                12.0,
		AllowCarryOverTolerance: true,
		StudentClockCycleNs:     "3ns",
		StudentTotalTimeNs:      "42ns",
		StudentSpeedup:          "120/42",
		StudentCPI:              "1.3 周期/指令",
	})
	if err != nil {
		t.Fatalf("VerifyPipelinePerf 等长段连带测试失败：%v", err)
	}
	var speedupStatus FieldStatus
	var cpiStatus FieldStatus
	for _, ck := range carryRep.Checks {
		if ck.FieldName == "speedup" {
			speedupStatus = ck.Status
		}
		if ck.FieldName == "cpi" {
			cpiStatus = ck.Status
		}
	}
	if speedupStatus != StatusCarryOverExempt {
		t.Fatalf("期望等长段错算时钟周期后加速比触发连带免扣，实际 status=%s", speedupStatus)
	}
	if cpiStatus != StatusExactMatch {
		t.Fatalf("期望单位后缀 '周期/指令' 正确解析并判 exact_match，实际 status=%s", cpiStatus)
	}

	// 5. 补充单位后缀解析（周期/条、条/μs、条/us、MIPS、mips）。
	for _, expr := range []string{"1.25 周期/条", "1.25 周期/指令", "0.5 条/μs", "0.5 条/us", "200 MIPS", "200 mips"} {
		if _, _, empty, err := parsePipelineMetric(expr); err != nil || empty {
			t.Fatalf("单位后缀表达式 %q 解析失败：%v", expr, err)
		}
	}
}

// TestRound39CacheDirectMap_PartialDecompAndBroadCarryOver 验证直接映射 Cache 部分缺失地址分解与放宽总容量连带容错。
func TestRound39CacheDirectMap_PartialDecompAndBroadCarryOver(t *testing.T) {
	// 24 位字地址，每块 8 字 (offset=3)，Cache 512 字 -> 64 行 (index=6)，tag=15，回写每行标记项=17
	// 主存地址 4660 -> Tag=9, Index=6, Offset=4
	addr := int64(4660)
	stuTag := int64(9)
	stuIdx := int64(6)
	tagB, idxB, offB := 15, 6, 3
	// 学生把每行标记项错算为 15（非仅漏 1 位脏位，而是同时漏有效位与脏位），但总容量按 512*32 + 64*15 = 17344 位正确套用公式。
	wrongEntryB := 15

	rep, err := VerifyCacheDirectMap(CacheDirectMapRequest{
		MainMemAddrBits:       24,
		WordSizeBits:          32,
		WordsPerBlock:         8,
		CacheDataWords:        512,
		AddressingMode:        "word",
		WriteBack:             true,
		DiagramAsScoringPoint: false,
		MaxScore:              24.0,
		StudentTagBits:        &tagB,
		StudentIndexBits:      &idxB,
		StudentOffsetBits:     &offB,
		StudentTagEntryBits:   &wrongEntryB,
		StudentTotalCapacity:  "17344位",
		StudentAddress:        &addr,
		StudentAddrTag:        &stuTag,
		StudentAddrIndex:      &stuIdx,
		// 故意缺失 StudentAddrOffset
	})
	if err != nil {
		t.Fatalf("VerifyCacheDirectMap 失败：%v", err)
	}
	var capCheck, decompCheck WeightedFieldCheck
	for _, ck := range rep.Checks {
		if ck.FieldName == "total_capacity" {
			capCheck = ck
		}
		if ck.FieldName == "address_decomposition" {
			decompCheck = ck
		}
	}
	if capCheck.Status != StatusCarryOverExempt {
		t.Fatalf("期望 total_capacity 触发放宽后的连带容错，实际 %+v", capCheck)
	}
	if decompCheck.Status != StatusMissing || !decompCheck.Deducted || decompCheck.EarnedPoints >= decompCheck.WeightPoints || decompCheck.EarnedPoints <= 0 {
		t.Fatalf("期望部分缺失地址分解标记 StatusMissing、扣分且按比例给部分分，实际 %+v", decompCheck)
	}
}

// TestRound39ArithmeticFixes_DivSignMagAndBooth 验证原码除、原码一位乘、Booth 乘的 3 项修复。
func TestRound39ArithmeticFixes_DivSignMagAndBooth(t *testing.T) {
	// 1. restoring_div：Step 0 写已恢复余数 absX 不应双重加 |Y|；被除数为 0 放行 ±0；final_quotient OCR 噪声判 StatusOCRUncertain。
	// X = +0.1001 (9/16), Y = +0.1011 (11/16), restoring, scale=4 -> absX=9 (01001), absY=11
	baseDiv, err := VerifyRestoringDiv(RestoringDivRequest{
		X:        "+0.1001",
		Y:        "+0.1011",
		Mode:     "restoring",
		MaxScore: 25.0,
	})
	if err != nil {
		t.Fatalf("VerifyRestoringDiv base 失败：%v", err)
	}
	steps := make([]DivStepInput, 0, len(baseDiv.StepDiffs))
	for _, sd := range baseDiv.StepDiffs {
		remStr := sd.ExpectedRemainder
		if sd.Step == 0 {
			// Step 0 写已恢复余数 absX = 01001（非未恢复的 absX - absY = 11110）。
			remStr = "01001"
		}
		rCopy := remStr
		steps = append(steps, DivStepInput{
			Step:        sd.Step,
			QuotientBit: sd.ExpectedQBit,
			Remainder:   &rCopy,
		})
	}
	fq := baseDiv.ExpectedQuotient
	repDiv, err := VerifyRestoringDiv(RestoringDivRequest{
		X:             "+0.1001",
		Y:             "+0.1011",
		Mode:          "restoring",
		MaxScore:      25.0,
		Steps:         steps,
		FinalQuotient: &fq,
	})
	if err != nil {
		t.Fatalf("VerifyRestoringDiv Step 0 restored 失败：%v", err)
	}
	if !repDiv.Passed || repDiv.TotalScore != 25.0 {
		t.Fatalf("Step 0 已恢复余数应满分通过且不双重加 |Y|，实际 passed=%v score=%v diffs=%+v",
			repDiv.Passed, repDiv.TotalScore, repDiv.StepDiffs)
	}

	// final_quotient 含 OCR 噪声 -> StatusOCRUncertain
	noisyQ := "+0.11?1"
	repDivOCR, err := VerifyRestoringDiv(RestoringDivRequest{
		X:             "+0.1001",
		Y:             "+0.1011",
		Mode:          "restoring",
		MaxScore:      25.0,
		Steps:         steps,
		FinalQuotient: &noisyQ,
	})
	if err != nil {
		t.Fatalf("VerifyRestoringDiv OCR 失败：%v", err)
	}
	if repDivOCR.QuotientCheck == nil || repDivOCR.QuotientCheck.Status != StatusOCRUncertain || repDivOCR.TotalOCRUncertain != 1 {
		t.Fatalf("期望 final_quotient OCR 噪声判 StatusOCRUncertain，实际 %+v", repDivOCR.QuotientCheck)
	}

	// 被除数为 0 时放行 ±0 符号：X = -0.0000, Y = +0.1011 -> 期望符号 1，学生写 "+0.0000" 应放行。
	zeroBase, err := VerifyRestoringDiv(RestoringDivRequest{X: "-0.0000", Y: "+0.1011", Mode: "non_restoring", MaxScore: 10.0})
	if err != nil {
		t.Fatalf("VerifyRestoringDiv zero base 失败：%v", err)
	}
	zSteps := make([]DivStepInput, 0, len(zeroBase.StepDiffs))
	for _, sd := range zeroBase.StepDiffs {
		rCopy := sd.ExpectedRemainder
		zSteps = append(zSteps, DivStepInput{Step: sd.Step, QuotientBit: sd.ExpectedQBit, Remainder: &rCopy})
	}
	plusZeroQ := "+0.0000"
	repDivZero, err := VerifyRestoringDiv(RestoringDivRequest{
		X:             "-0.0000",
		Y:             "+0.1011",
		Mode:          "non_restoring",
		MaxScore:      10.0,
		Steps:         zSteps,
		FinalQuotient: &plusZeroQ,
	})
	if err != nil {
		t.Fatalf("VerifyRestoringDiv zero dividend 失败：%v", err)
	}
	if !repDivZero.Passed || repDivZero.QuotientCheck.Status != StatusExactMatch {
		t.Fatalf("被除数为 0 时应放行 ±0 符号，实际 %+v", repDivZero.QuotientCheck)
	}

	// 2. sign_mag_mul：被乘数为 0 时放行 ±0 符号。
	// X = -0.0000, Y = +0.1011 -> 乘积全 0，学生写符号位 "0" 和最终乘积 "+0.00000000" 应满分通过。
	smBase, err := VerifySignMagMul(SignMagMulRequest{X: "-0.0000", Y: "+0.1011", GuardBits: 2, MaxScore: 20.0})
	if err != nil {
		t.Fatalf("VerifySignMagMul zero base 失败：%v", err)
	}
	smSteps := make([]SignMagMulStepInput, 0, len(smBase.StepDiffs))
	for _, sd := range smBase.StepDiffs {
		p, q, op := sd.ExpectedShiftedP, sd.ExpectedShiftedQ, sd.Operation
		smSteps = append(smSteps, SignMagMulStepInput{
			Step:                  sd.Step,
			Operation:             &op,
			ShiftedPartialProduct: &p,
			ShiftedMultiplierLow:  &q,
		})
	}
	smRepZero, err := VerifySignMagMul(SignMagMulRequest{
		X:            "-0.0000",
		Y:            "+0.1011",
		GuardBits:    2,
		MaxScore:     20.0,
		Steps:        smSteps,
		FinalSignBit: strPtr("0"),
		FinalProduct: strPtr("+0.00000000"),
	})
	if err != nil {
		t.Fatalf("VerifySignMagMul zero 失败：%v", err)
	}
	if !smRepZero.Passed || smRepZero.TotalScore != 20.0 {
		t.Fatalf("乘积为 0 时应放行 ±0 符号，实际 passed=%v score=%v sign=%+v prod=%+v",
			smRepZero.Passed, smRepZero.TotalScore, smRepZero.SignCheck, smRepZero.ProductCheck)
	}

	// 3. booth_mul：final_product 基于前序连带误差推演触发 StatusCarryOverExempt。
	bBase, err := VerifyBoothMul(BoothMulRequest{
		X:        "-0.1101",
		Y:        "+0.1011",
		MaxScore: 30.0,
	})
	if err != nil {
		t.Fatalf("VerifyBoothMul base 失败：%v", err)
	}
	// 故意篡改最后一步（第 5 步，不移位）的 AfterStepP 翻转末位，构造学生最终乘积与该错步连带一致。
	bSteps := make([]BoothStepInput, 0, len(bBase.StepDiffs))
	for _, sd := range bBase.StepDiffs {
		p := sd.ExpectedP
		q := sd.ExpectedQ
		if sd.IsFinalStep {
			if p[len(p)-1] == '0' {
				p = p[:len(p)-1] + "1"
			} else {
				p = p[:len(p)-1] + "0"
			}
		}
		bSteps = append(bSteps, BoothStepInput{
			Step:       sd.Step,
			AfterStepP: p,
			AfterStepQ: &q,
		})
	}
	lastStep := bSteps[len(bSteps)-1]
	coBits := lastStep.AfterStepP[1:] + (*lastStep.AfterStepQ)[:4]
	coFinalTwos := coBits[:1] + "." + coBits[1:]
	bCarryRep, err := VerifyBoothMul(BoothMulRequest{
		X:                       "-0.1101",
		Y:                       "+0.1011",
		MaxScore:                30.0,
		AllowCarryOverTolerance: true,
		Steps:                   bSteps,
		FinalProduct:            &coFinalTwos,
	})
	if err != nil {
		t.Fatalf("VerifyBoothMul carry-over final_product 失败：%v", err)
	}
	if bCarryRep.ProductCheck == nil || bCarryRep.ProductCheck.Status != StatusCarryOverExempt {
		t.Fatalf("期望 Booth final_product 触发连带免扣，实际 %+v", bCarryRep.ProductCheck)
	}
	if bCarryRep.TotalIndependentErrors != 1 || bCarryRep.TotalCarryOverExemptions != 1 {
		t.Fatalf("期望 1 独立错 + 1 连带免扣，实际 %d / %d",
			bCarryRep.TotalIndependentErrors, bCarryRep.TotalCarryOverExemptions)
	}
}

// TestRound39CacheSetAssoc_LRU_FIFO_FullAssocAndCarryOver 验证新验算器 cache_set_assoc 的核心场景。
func TestRound39CacheSetAssoc_LRU_FIFO_FullAssocAndCarryOver(t *testing.T) {
	// 1. 2 路组相联 + LRU 访存模拟：
	// 16 位主存字节地址，块大小 16B (offset=4)，Cache 8 行，2 路组相联 -> 4 组 (set_index=2)，tag=10
	// 回写 + 默认 LRU 1 位/行 -> 每行标记项 = 10 + 1(V) + 1(D) + 1(LRU) = 13 位
	// 总容量 = 8*16*8 + 8*13 = 1024 + 104 = 1128 位
	// 访存序列（同映射到 Set 0 的块：0x0000 块0, 0x0040 块4, 0x0000 块0 命中并刷新LRU, 0x0080 块8 淘汰块4, 0x0000 块0 命中, 0x0040 块4 未命中）
	// 共 6 次访存：LRU 命中 2 次 (2/6 = 1/3)；若为 FIFO，第 3 次访问块 0 不刷新队列，第 4 次访问块 8 淘汰块 0，第 5 次访问块 0 未命中 -> FIFO 仅命中 1 次！
	seq := []any{"0x0000", "0x0040", "0x0000", "0x0080", "0x0000", "0x0040"}
	tagB, setB, offB, entryB, hitCnt := 10, 2, 4, 13, 2
	lruRep, err := VerifyCacheSetAssoc(CacheSetAssocRequest{
		MainMemAddrBits:      16,
		BlockSizeBytes:       16,
		CacheLines:           8,
		Ways:                 2,
		WriteBack:            true,
		ReplacementPolicy:    "lru",
		AccessSequence:       seq,
		MaxScore:             20.0,
		StudentTagBits:       &tagB,
		StudentSetIndexBits:  &setB,
		StudentOffsetBits:    &offB,
		StudentTagEntryBits:  &entryB,
		StudentTotalCapacity: "1128位",
		StudentHitCount:      &hitCnt,
		StudentHitRate:       "33.33%",
	})
	if err != nil {
		t.Fatalf("VerifyCacheSetAssoc LRU 失败：%v", err)
	}
	if !lruRep.Passed || lruRep.SuggestedScore != 20.0 || lruRep.ExpectedHits != 2 {
		t.Fatalf("期望 2 路 LRU 满分通过且命中 2 次，实际 passed=%v score=%v hits=%d checks=%+v",
			lruRep.Passed, lruRep.SuggestedScore, lruRep.ExpectedHits, lruRep.Checks)
	}

	// 2. 相同序列切换 FIFO：期望命中 1 次。
	fifoHits := 1
	fifoRep, err := VerifyCacheSetAssoc(CacheSetAssocRequest{
		MainMemAddrBits:   16,
		BlockSizeBytes:    16,
		CacheLines:        8,
		Ways:              2,
		WriteBack:         true,
		ReplacementPolicy: "fifo",
		AccessSequence:    seq,
		MaxScore:          10.0,
		StudentHitCount:   &fifoHits,
		StudentHitRate:    "1/6",
	})
	if err != nil {
		t.Fatalf("VerifyCacheSetAssoc FIFO 失败：%v", err)
	}
	if !fifoRep.Passed || fifoRep.ExpectedHits != 1 {
		t.Fatalf("期望 FIFO 命中 1 次且通过，实际 passed=%v hits=%d", fifoRep.Passed, fifoRep.ExpectedHits)
	}

	// 3. 全相联（ways == cache_lines -> set_index_bits == 0）+ 总容量连带容错。
	fullTag, fullSet, fullOff, wrongEntry := 12, 0, 4, 14 // 正确每行标记项 = 12 + 1(V) + 0(WT) + 3(LRU for 8 ways) = 16；学生错算 14，总容量 = 1024 + 8*14 = 1136 位
	fullRep, err := VerifyCacheSetAssoc(CacheSetAssocRequest{
		MainMemAddrBits:         16,
		BlockSizeBytes:          16,
		CacheLines:              8,
		Ways:                    8,
		WriteBack:               false,
		ReplacementPolicy:       "lru",
		MaxScore:                20.0,
		AllowCarryOverTolerance: true,
		StudentTagBits:          &fullTag,
		StudentSetIndexBits:     &fullSet,
		StudentOffsetBits:       &fullOff,
		StudentTagEntryBits:     &wrongEntry,
		StudentTotalCapacity:    "1136位",
	})
	if err != nil {
		t.Fatalf("VerifyCacheSetAssoc 全相联失败：%v", err)
	}
	if fullRep.ExpectedSetIndexBits != 0 || fullRep.ExpectedTagBits != 12 || fullRep.ExpectedTagEntryBits != 16 {
		t.Fatalf("全相联参数推导有误：%+v", fullRep)
	}
	if fullRep.TotalIndependentErrors != 1 || fullRep.TotalCarryOverExemptions != 1 {
		t.Fatalf("期望全相联总容量触发连带免扣（1 独立错 + 1 连带免扣），实际 %d / %d",
			fullRep.TotalIndependentErrors, fullRep.TotalCarryOverExemptions)
	}
}

// TestRound39MemoryExpansion_ExactUnorderedRangesAndCarryOver 验证新验算器 memory_expansion 的核心场景。
func TestRound39MemoryExpansion_ExactUnorderedRangesAndCarryOver(t *testing.T) {
	// 1. 64K×16 主存，用 16K×8 芯片按字编址扩展，基址 0x0000：
	// 字扩展 4 组，每组位扩展 2 片，总 8 片；片内地址线 14 根，总地址线 16 根，译码器输入 2 位
	// 4 组地址区间：0x0000~0x3FFF, 0x4000~0x7FFF, 0x8000~0xBFFF, 0xC000~0xFFFF
	wg, bc, tc, cal, tal, dec := 4, 2, 8, 14, 16, 2
	// 故意打乱区间顺序并混用 0x / H / - / ~ 写法，测试归一化与无序集合匹配。
	rep, err := VerifyMemoryExpansion(MemoryExpansionRequest{
		TargetWords:             65536,
		TargetWordBits:          16,
		ChipWords:               16384,
		ChipWordBits:            8,
		BaseAddress:             "0x0000",
		AddressingMode:          "word",
		MaxScore:                20.0,
		StudentWordGroups:       &wg,
		StudentBitChipsPerGroup: &bc,
		StudentTotalChips:       &tc,
		StudentChipAddrLines:    &cal,
		StudentTotalAddrLines:   &tal,
		StudentDecoderInputs:    &dec,
		StudentGroupRanges: []string{
			"C000H-FFFFH",
			"0x0000 ~ 0x3FFF",
			"8000H~BFFFH",
			"4000 - 7FFF",
		},
	})
	if err != nil {
		t.Fatalf("VerifyMemoryExpansion exact 失败：%v", err)
	}
	if !rep.Passed || rep.SuggestedScore != 20.0 {
		t.Fatalf("期望主存扩展满分通过，实际 passed=%v score=%v checks=%+v", rep.Passed, rep.SuggestedScore, rep.Checks)
	}
	if len(rep.ExpectedGroupRanges) != 4 || rep.ExpectedGroupRanges[0] != "0x0000~0x3FFF" || rep.ExpectedGroupRanges[3] != "0xC000~0xFFFF" {
		t.Fatalf("期望标准地址区间不符：%v", rep.ExpectedGroupRanges)
	}

	// 2. 总片数连带容错：学生把字扩展组数错算为 8 组，但总片数按 8×2=16 正确套用公式。
	wrongWG, carryTC := 8, 16
	carryRep, err := VerifyMemoryExpansion(MemoryExpansionRequest{
		TargetWords:             65536,
		TargetWordBits:          16,
		ChipWords:               16384,
		ChipWordBits:            8,
		RequiredFields:          []string{"word_groups", "bit_chips_per_group", "total_chips"},
		MaxScore:                20.0,
		AllowCarryOverTolerance: true,
		StudentWordGroups:       &wrongWG,
		StudentBitChipsPerGroup: &bc,
		StudentTotalChips:       &carryTC,
	})
	if err != nil {
		t.Fatalf("VerifyMemoryExpansion carry-over 失败：%v", err)
	}
	if carryRep.TotalIndependentErrors != 1 || carryRep.TotalCarryOverExemptions != 1 {
		t.Fatalf("期望总片数触发连带免扣（1 独立错 + 1 连带免扣），实际 %d / %d",
			carryRep.TotalIndependentErrors, carryRep.TotalCarryOverExemptions)
	}
	if len(carryRep.ErrorTags) != 1 || carryRep.ErrorTags[0] != "字扩展组数错误" {
		t.Fatalf("期望 error_tags 为 [word_groups_error]，实际 %v", carryRep.ErrorTags)
	}
}
