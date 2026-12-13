package verifiers

import (
	"math"
	"testing"
)

func TestRound38IEEE754Float_DecToIEEEExactCarryOverAndDouble(t *testing.T) {
	// 1. 单精度精确匹配：-10.25 -> 符号位 1，阶码 10000010 (130)，尾数 01001000000000000000000，编码 0xC1240000
	res, err := Verify(IEEE754FloatPluginID, map[string]any{
		"precision":             "single",
		"direction":             "dec_to_ieee",
		"input_value":           "-10.25",
		"max_score":             10.0,
		"student_sign_bit":      "1",
		"student_exponent_bits": "1000 0010",
		"student_mantissa_bits": "01001000000000000000000",
		"student_hex":           "0xC1240000",
	})
	if err != nil {
		t.Fatalf("Verify ieee754_float exact error: %v", err)
	}
	if res["passed"] != true || res["needs_attention"] != false {
		t.Fatalf("expected passed=true, needs_attention=false, got %+v", res)
	}
	if res["total_score"].(float64) != 10.0 {
		t.Fatalf("expected total_score=10.0, got %v", res["total_score"])
	}
	if res["expected_hex"] != "C1240000" {
		t.Fatalf("expected_hex = %v, want C1240000", res["expected_hex"])
	}

	// 2. 连带免扣：学生把移码算错为 10000011 (+1 偏置错)，但十六进制编码按自算位精确打包为 0xC1A40000
	carryRes, err := Verify(IEEE754FloatPluginID, map[string]any{
		"precision":                  "single",
		"direction":                  "dec_to_ieee",
		"input_value":                "-10.25",
		"max_score":                  10.0,
		"allow_carry_over_tolerance": true,
		"student_sign_bit":           "1",
		"student_exponent_bits":      "10000011",
		"student_mantissa_bits":      "01001000000000000000000",
		"student_hex":                "C1A40000H",
	})
	if err != nil {
		t.Fatalf("Verify ieee754_float carry-over error: %v", err)
	}
	if carryRes["total_independent_errors"].(float64) != 1 {
		t.Fatalf("expected 1 independent error, got %v", carryRes["total_independent_errors"])
	}
	if carryRes["total_carry_over_exemptions"].(float64) != 1 {
		t.Fatalf("expected 1 carry-over exemption, got %v", carryRes["total_carry_over_exemptions"])
	}
	// 10 - 3 (biased_exponent) = 7.0，hex_encoding 连带免扣保留 3.0
	if carryRes["total_score"].(float64) != 7.0 {
		t.Fatalf("expected total_score=7.0, got %v", carryRes["total_score"])
	}

	// 3. 双精度 ieee_to_dec：0x4024800000000000 -> 10.25
	decRes, err := Verify(IEEE754FloatPluginID, map[string]any{
		"precision":       "double",
		"direction":       "ieee_to_dec",
		"input_value":     "0x4024800000000000",
		"max_score":       10.0,
		"student_decimal": "41/4",
	})
	if err != nil {
		t.Fatalf("Verify ieee754_float double ieee_to_dec error: %v", err)
	}
	if decRes["passed"] != true || decRes["total_score"].(float64) != 10.0 {
		t.Fatalf("expected double ieee_to_dec exact pass 10.0, got %+v", decRes)
	}
}

func TestRound38PipelinePerf_ExactFlexibleParseAndCarryOver(t *testing.T) {
	// 5 段非等长流水线，延迟 [2, 3, 5, 2, 3] ns -> clock=5ns, sum=15ns
	// 100 条指令，无停顿：totalCycles=104, totalTime=520ns, nonPipe=1500ns
	// throughput=100/520≈0.1923, speedup=1500/520≈2.8846, efficiency=1500/(5*520)=300/520≈0.5769 (57.69%), cpi=104/100=1.04
	res, err := Verify(PipelinePerfPluginID, map[string]any{
		"stages":                 5,
		"instruction_count":      100,
		"stage_delays_ns":        []float64{2, 3, 5, 2, 3},
		"stall_cycles":           0,
		"max_score":              12.0,
		"student_clock_cycle_ns": "5ns",
		"student_total_time_ns":  520,
		"student_throughput":     "100/520",
		"student_speedup":        "2.885",
		"student_efficiency":     "57.7%",
		"student_cpi":            "1.04",
	})
	if err != nil {
		t.Fatalf("Verify pipeline_perf exact error: %v", err)
	}
	if res["passed"] != true || res["total_score"].(float64) != 12.0 {
		t.Fatalf("expected pipeline_perf exact pass 12.0, got %+v", res)
	}
	if math.Abs(res["expected_clock_cycle_ns"].(float64)-5.0) > 1e-6 {
		t.Fatalf("expected_clock_cycle_ns = %v, want 5", res["expected_clock_cycle_ns"])
	}

	// 连带容错：学生漏算 (k-1) 把总时间算成 500ns，但后续吞吐率 100/500=0.2、加速比 1500/500=3、效率 3/5=60% 均按 500ns 一致推导
	carryRes, err := Verify(PipelinePerfPluginID, map[string]any{
		"stages":                     5,
		"instruction_count":          100,
		"stage_delays_ns":            []float64{2, 3, 5, 2, 3},
		"max_score":                  12.0,
		"allow_carry_over_tolerance": true,
		"student_total_time_ns":      "500ns",
		"student_throughput":         "0.2",
		"student_speedup":            "3",
		"student_efficiency":         "60%",
	})
	if err != nil {
		t.Fatalf("Verify pipeline_perf carry-over error: %v", err)
	}
	if carryRes["total_independent_errors"].(float64) != 1 {
		t.Fatalf("expected 1 independent error (total_time_ns), got %v", carryRes["total_independent_errors"])
	}
	if carryRes["total_carry_over_exemptions"].(float64) != 3 {
		t.Fatalf("expected 3 carry-over exemptions, got %v", carryRes["total_carry_over_exemptions"])
	}
	// 4 项每项 3 分，仅 total_time_ns 扣 3 分 -> 9.0
	if carryRes["total_score"].(float64) != 9.0 {
		t.Fatalf("expected total_score=9.0, got %v", carryRes["total_score"])
	}
}

func TestRound38CacheDirectMap_WordAddressingAndAddrDecomposition(t *testing.T) {
	// 按字编址：24 位主存字地址，每块 8 字 (offset=3)，Cache 共 512 字 -> 64 行 (index=6)，tag=15
	// 主存地址 0x1234 = 4660 = 0b0000_0000_0001_0010_0011_0100
	// offset = 4660 & 7 = 4, index = (4660 >> 3) & 63 = 582 & 63 = 6, tag = 4660 >> 9 = 9
	addr := int64(4660)
	stuTag := int64(9)
	stuIdx := int64(6)
	stuOff := int64(4)
	tagB, idxB, offB, entryB := 15, 6, 3, 17 // 15 + 1(V) + 1(Dirty) = 17
	// 总容量 = 512*32 + 64*17 = 16384 + 1088 = 17472 位
	rep, err := VerifyCacheDirectMap(CacheDirectMapRequest{
		MainMemAddrBits:       24,
		WordSizeBits:          32,
		WordsPerBlock:         8,
		CacheDataWords:        512,
		AddressingMode:        "word",
		WriteBack:             true,
		DiagramAsScoringPoint: false,
		MaxScore:              20.0,
		StudentTagBits:        &tagB,
		StudentIndexBits:      &idxB,
		StudentOffsetBits:     &offB,
		StudentTagEntryBits:   &entryB,
		StudentTotalCapacity:  "17472位",
		StudentAddress:        &addr,
		StudentAddrTag:        &stuTag,
		StudentAddrIndex:      &stuIdx,
		StudentAddrOffset:     &stuOff,
	})
	if err != nil {
		t.Fatalf("VerifyCacheDirectMap word addressing error: %v", err)
	}
	if !rep.Passed || rep.TotalScore != 20.0 {
		t.Fatalf("expected word-addressing exact pass 20.0, got passed=%v score=%v checks=%+v", rep.Passed, rep.TotalScore, rep.Checks)
	}
	if rep.ExpectedOffsetBits != 3 || rep.ExpectedIndexBits != 6 || rep.ExpectedTagBits != 15 {
		t.Fatalf("unexpected word-addressing widths: tag=%d idx=%d off=%d", rep.ExpectedTagBits, rep.ExpectedIndexBits, rep.ExpectedOffsetBits)
	}

	// 未提供学生分解字段时，不能循环自证给满分，必须标记 StatusMissing 且扣分
	missingDecompRep, err := VerifyCacheDirectMap(CacheDirectMapRequest{
		MainMemAddrBits:       24,
		WordSizeBits:          32,
		WordsPerBlock:         8,
		CacheDataWords:        512,
		AddressingMode:        "word",
		WriteBack:             true,
		DiagramAsScoringPoint: false,
		MaxScore:              20.0,
		StudentTagBits:        &tagB,
		StudentIndexBits:      &idxB,
		StudentOffsetBits:     &offB,
		StudentTagEntryBits:   &entryB,
		StudentTotalCapacity:  "17472位",
		StudentAddress:        &addr,
	})
	if err != nil {
		t.Fatalf("VerifyCacheDirectMap missing decomp error: %v", err)
	}
	if missingDecompRep.Passed || !missingDecompRep.NeedsAttention {
		t.Fatalf("expected missing address decomposition to fail and need attention, got %+v", missingDecompRep)
	}
	lastCheck := missingDecompRep.Checks[len(missingDecompRep.Checks)-1]
	if lastCheck.FieldName != "address_decomposition" || lastCheck.Status != StatusMissing || lastCheck.EarnedPoints != 0 {
		t.Fatalf("expected address_decomposition StatusMissing with 0 pts, got %+v", lastCheck)
	}
}

func TestRound38RestoringDiv_DoubleSignRemainderAndOCRUncertain(t *testing.T) {
	// X = +0.1011 (11/16), Y = +0.1101 (13/16), non_restoring, scale = 4 -> 双符号位余数为 6 位
	// 先跑空步骤拿到标准单符号位余数，再构造双符号位补码余数（符号位扩展 1 位）
	baseRep, err := VerifyRestoringDiv(RestoringDivRequest{
		X:        "+0.1011",
		Y:        "+0.1101",
		Mode:     "non_restoring",
		MaxScore: 25.0,
	})
	if err != nil {
		t.Fatalf("VerifyRestoringDiv base error: %v", err)
	}
	steps := make([]DivStepInput, 0, len(baseRep.StepDiffs))
	for _, sd := range baseRep.StepDiffs {
		// 构造双符号位余数（例如 11.1110 / 00.1001）
		dbl := sd.ExpectedRemainder[:1] + sd.ExpectedRemainder[:1] + "." + sd.ExpectedRemainder[1:]
		steps = append(steps, DivStepInput{
			Step:        sd.Step,
			QuotientBit: sd.ExpectedQBit,
			Remainder:   &dbl,
		})
	}
	finalQ := "+0.1101"
	rep, err := VerifyRestoringDiv(RestoringDivRequest{
		X:             "+0.1011",
		Y:             "+0.1101",
		Mode:          "non_restoring",
		MaxScore:      25.0,
		Steps:         steps,
		FinalQuotient: &finalQ,
	})
	if err != nil {
		t.Fatalf("VerifyRestoringDiv double-sign error: %v", err)
	}
	if !rep.Passed || rep.TotalScore != 25.0 {
		t.Fatalf("expected double-sign remainders to pass with 25.0, got passed=%v score=%v diffs=%+v", rep.Passed, rep.TotalScore, rep.StepDiffs)
	}

	// OCR 噪声轮次：应标为 StatusOCRUncertain、不扣分、TotalOCRUncertain=1、NeedsAttention=true
	stepsWithOCR := append([]DivStepInput(nil), steps...)
	stepsWithOCR[2].QuotientBit = "模糊?"
	ocrRep, err := VerifyRestoringDiv(RestoringDivRequest{
		X:             "+0.1011",
		Y:             "+0.1101",
		Mode:          "non_restoring",
		MaxScore:      25.0,
		Steps:         stepsWithOCR,
		FinalQuotient: &finalQ,
	})
	if err != nil {
		t.Fatalf("VerifyRestoringDiv ocr error: %v", err)
	}
	if ocrRep.TotalOCRUncertain != 1 || ocrRep.TotalIndependentErrors != 0 {
		t.Fatalf("expected TotalOCRUncertain=1 and TotalIndependentErrors=0, got %d / %d", ocrRep.TotalOCRUncertain, ocrRep.TotalIndependentErrors)
	}
	if ocrRep.StepDiffs[2].Status != StatusOCRUncertain || ocrRep.StepDiffs[2].DeductedPoints != 0 {
		t.Fatalf("expected step 2 StatusOCRUncertain with 0 deduction, got %+v", ocrRep.StepDiffs[2])
	}
	if ocrRep.TotalScore != 25.0 || ocrRep.Passed || !ocrRep.NeedsAttention {
		t.Fatalf("expected OCR uncertain to keep score 25.0, Passed=false, NeedsAttention=true, got score=%v passed=%v attn=%v",
			ocrRep.TotalScore, ocrRep.Passed, ocrRep.NeedsAttention)
	}
}

func TestRound38BoothMul_TotalOCRUncertainAndFinalProduct(t *testing.T) {
	// X = -0.1101, Y = +0.1011 -> 真值 -0.10001111，补码 1.01110001
	baseRep, err := VerifyBoothMul(BoothMulRequest{
		X:        "-0.1101",
		Y:        "+0.1011",
		MaxScore: 30.0,
	})
	if err != nil {
		t.Fatalf("VerifyBoothMul base error: %v", err)
	}
	steps := make([]BoothStepInput, 0, len(baseRep.StepDiffs))
	for _, sd := range baseRep.StepDiffs {
		q := sd.ExpectedQ
		steps = append(steps, BoothStepInput{
			Step:       sd.Step,
			AfterStepP: sd.ExpectedP,
			AfterStepQ: &q,
		})
	}

	// 1. 校验补码格式 final_product
	fpTwos := baseRep.ExpectedProductTwos
	repTwos, err := VerifyBoothMul(BoothMulRequest{
		X:            "-0.1101",
		Y:            "+0.1011",
		MaxScore:     30.0,
		Steps:        steps,
		FinalProduct: &fpTwos,
	})
	if err != nil {
		t.Fatalf("VerifyBoothMul final_product twos error: %v", err)
	}
	if !repTwos.Passed || repTwos.TotalScore != 30.0 || repTwos.ProductCheck == nil || repTwos.ProductCheck.Status != StatusExactMatch {
		t.Fatalf("expected final_product twos exact pass, got %+v", repTwos)
	}

	// 2. 校验真值格式 final_product ("-0.10001111")
	fpTrue := "-0.10001111"
	repTrue, err := VerifyBoothMul(BoothMulRequest{
		X:            "-0.1101",
		Y:            "+0.1011",
		MaxScore:     30.0,
		Steps:        steps,
		FinalProduct: &fpTrue,
	})
	if err != nil {
		t.Fatalf("VerifyBoothMul final_product true value error: %v", err)
	}
	if !repTrue.Passed || repTrue.TotalScore != 30.0 || repTrue.ProductCheck == nil || repTrue.ProductCheck.Status != StatusExactMatch {
		t.Fatalf("expected final_product true value exact pass, got %+v", repTrue)
	}

	// 3. 验证 TotalOCRUncertain 正确计数并序列化
	ocrSteps := append([]BoothStepInput(nil), steps...)
	ocrSteps[0].AfterStepP = "110?10"
	repOCR, err := VerifyBoothMul(BoothMulRequest{
		X:            "-0.1101",
		Y:            "+0.1011",
		MaxScore:     30.0,
		Steps:        ocrSteps,
		FinalProduct: &fpTwos,
	})
	if err != nil {
		t.Fatalf("VerifyBoothMul ocr error: %v", err)
	}
	if repOCR.TotalOCRUncertain != 1 || repOCR.TotalIndependentErrors != 0 || !repOCR.NeedsAttention {
		t.Fatalf("expected TotalOCRUncertain=1, IndependentErrors=0, NeedsAttention=true, got %+v", repOCR)
	}
}
