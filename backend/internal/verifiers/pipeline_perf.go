package verifiers

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
)

const (
	// PipelinePerfPluginID 是指令流水线性能指标验算器的插件标识。
	PipelinePerfPluginID = "pipeline_perf"
	// PipelinePerfPluginName 是指令流水线性能指标验算器的展示名称。
	PipelinePerfPluginName = "指令流水线性能指标验算器"
)

// PipelinePerfRequest 保存流水线参数与学生作答的各项性能指标。
type PipelinePerfRequest struct {
	Stages                  int       `json:"stages"`
	InstructionCount        int       `json:"instruction_count"`
	StageDelaysNs           []float64 `json:"stage_delays_ns,omitempty"`
	ClockCycleNs            float64   `json:"clock_cycle_ns"`
	StallCycles             int       `json:"stall_cycles"`
	RequiredFields          []string  `json:"required_fields,omitempty"`
	TimingMode              string    `json:"timing_mode,omitempty"`
	MaxScore                float64   `json:"max_score"`
	AllowCarryOverTolerance bool      `json:"allow_carry_over_tolerance"`
	StudentClockCycleNs     any       `json:"student_clock_cycle_ns,omitempty"`
	StudentTotalTimeNs      any       `json:"student_total_time_ns,omitempty"`
	StudentThroughput       any       `json:"student_throughput,omitempty"`
	StudentSpeedup          any       `json:"student_speedup,omitempty"`
	StudentEfficiency       any       `json:"student_efficiency,omitempty"`
	StudentCPI              any       `json:"student_cpi,omitempty"`
}

func defaultPipelinePerfRequest() PipelinePerfRequest {
	return PipelinePerfRequest{
		Stages:                  5,
		InstructionCount:        100,
		ClockCycleNs:            1.0,
		StallCycles:             0,
		TimingMode:              "clocked",
		MaxScore:                12.0,
		AllowCarryOverTolerance: true,
	}
}

// PipelinePerfReport 是流水线性能验算器的统一报告结构。
type PipelinePerfReport struct {
	PluginID                 string               `json:"plugin_id"`
	PluginName               string               `json:"plugin_name"`
	Passed                   bool                 `json:"passed"`
	NeedsAttention           bool                 `json:"needs_attention"`
	AttentionReason          string               `json:"attention_reason"`
	TotalIndependentErrors   int                  `json:"total_independent_errors"`
	TotalCarryOverExemptions int                  `json:"total_carry_over_exemptions"`
	TotalOCRUncertain        int                  `json:"total_ocr_uncertain"`
	TotalScore               float64              `json:"total_score"`
	SuggestedScore           float64              `json:"suggested_score"`
	MaxScore                 float64              `json:"max_score"`
	Summary                  string               `json:"summary"`
	ExpectedClockCycleNs     float64              `json:"expected_clock_cycle_ns"`
	ExpectedTotalTimeNs      float64              `json:"expected_total_time_ns"`
	ExpectedThroughput       float64              `json:"expected_throughput"`
	ExpectedSpeedup          float64              `json:"expected_speedup"`
	ExpectedEfficiency       float64              `json:"expected_efficiency"`
	ExpectedCPI              float64              `json:"expected_cpi"`
	Checks                   []WeightedFieldCheck `json:"checks"`
	ErrorTags                []string             `json:"error_tags,omitempty"`
}

// parsePipelineMetric 灵活解析学生作答的数值表达式（支持数字、小数、分数 a/b、百分数 57.5% 及常见单位后缀）。
func parsePipelineMetric(v any) (val float64, rawStr string, empty bool, err error) {
	if v == nil {
		return 0, "", true, nil
	}
	switch x := v.(type) {
	case bool:
		return 0, fmt.Sprintf("%v", x), false, fmt.Errorf("非法布尔数值：%v", x)
	case int:
		return float64(x), strconv.Itoa(x), false, nil
	case int64:
		return float64(x), strconv.FormatInt(x, 10), false, nil
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return 0, fmt.Sprintf("%v", x), false, fmt.Errorf("非法浮点数值：%v", x)
		}
		return x, formatFloatCompact(x), false, nil
	case json.Number:
		f, perr := x.Float64()
		if perr != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, x.String(), false, fmt.Errorf("无法解析数值：%s", x.String())
		}
		return f, x.String(), false, nil
	case string:
		raw := strings.TrimSpace(x)
		if raw == "" {
			return 0, "", true, nil
		}
		s := normalizeSignPrefix(raw)
		s = strings.ReplaceAll(s, " ", "")
		s = strings.ReplaceAll(s, ",", "")
		isPercent := false
		if strings.HasSuffix(s, "%") || strings.HasSuffix(s, "％") {
			isPercent = true
			s = strings.TrimSuffix(strings.TrimSuffix(s, "%"), "％")
		}
		// 去除常见中文/英文物理单位后缀（仅在非百分数时处理，按后缀长度从长到短匹配避免误截断）。
		if !isPercent {
			unitSuffixes := []string{
				"条指令/ns", "周期/指令", "inst/ns", "周期/条",
				"条/ns", "条/μs", "条/us", "MIPS", "mips",
				"ns", "周期", "拍", "倍",
			}
			lowerS := strings.ToLower(s)
			for _, suffix := range unitSuffixes {
				lowerSuffix := strings.ToLower(suffix)
				if strings.HasSuffix(lowerS, lowerSuffix) {
					s = s[:len(s)-len(suffix)]
					break
				}
			}
		}
		if s == "" {
			return 0, raw, false, fmt.Errorf("无法解析数值：%q", raw)
		}
		var parsed float64
		if strings.Contains(s, "/") {
			parts := strings.Split(s, "/")
			if len(parts) != 2 {
				return 0, raw, false, fmt.Errorf("无法解析分数：%q", raw)
			}
			num, err1 := strconv.ParseFloat(parts[0], 64)
			den, err2 := strconv.ParseFloat(parts[1], 64)
			if err1 != nil || err2 != nil || den == 0 || math.IsNaN(num) || math.IsNaN(den) || math.IsInf(num, 0) || math.IsInf(den, 0) {
				return 0, raw, false, fmt.Errorf("无法解析分数：%q", raw)
			}
			parsed = num / den
		} else {
			f, perr := strconv.ParseFloat(s, 64)
			if perr != nil || math.IsNaN(f) || math.IsInf(f, 0) {
				return 0, raw, false, fmt.Errorf("无法解析数值：%q", raw)
			}
			parsed = f
		}
		if isPercent {
			parsed /= 100.0
		}
		return parsed, raw, false, nil
	default:
		raw := fmt.Sprintf("%v", v)
		return 0, raw, false, fmt.Errorf("不支持的数值类型：%T", v)
	}
}

// withinPipelineTol 判断实测值与期望值是否在 1% 相对误差或 1e-3 绝对误差容限内。
func withinPipelineTol(actual, expected float64) bool {
	diff := math.Abs(actual - expected)
	return diff <= 1e-3 || diff <= 1e-2*math.Abs(expected)
}

func formatPipelineNum(v float64) string {
	return strconv.FormatFloat(math.Round(v*10000)/10000, 'f', -1, 64)
}

// VerifyPipelinePerf 对指令流水线的时钟周期、总耗时、吞吐率、加速比、效率与 CPI 进行确定性验算。
func VerifyPipelinePerf(req PipelinePerfRequest) (*PipelinePerfReport, error) {
	if math.IsNaN(req.MaxScore) || math.IsInf(req.MaxScore, 0) || req.MaxScore < 0 {
		req.MaxScore = 0
	}

	hasStageDelays := len(req.StageDelaysNs) > 0
	effectiveStages := req.Stages
	if hasStageDelays {
		if req.Stages > 0 && req.Stages != len(req.StageDelaysNs) {
			return nil, fmt.Errorf("流水线段数 stages(%d) 与段延迟数组长度(%d)不一致", req.Stages, len(req.StageDelaysNs))
		}
		effectiveStages = len(req.StageDelaysNs)
	}
	if effectiveStages <= 0 {
		return nil, fmt.Errorf("流水线段数 stages(%d) 必须为正整数", req.Stages)
	}
	if req.InstructionCount <= 0 {
		return nil, fmt.Errorf("指令条数 instruction_count(%d) 必须为正整数", req.InstructionCount)
	}
	if req.StallCycles < 0 {
		return nil, fmt.Errorf("停顿周期数 stall_cycles(%d) 不能为负数", req.StallCycles)
	}

	timingMode := strings.ToLower(strings.TrimSpace(req.TimingMode))
	if timingMode == "" {
		timingMode = "clocked"
	}
	if timingMode != "clocked" && timingMode != "bottleneck" {
		return nil, fmt.Errorf("timing_mode 必须为 clocked 或 bottleneck，当前为 %q", req.TimingMode)
	}

	// 计算时钟周期与非流水线单条指令耗时。
	expClk := req.ClockCycleNs
	nonPipeSingleInstTime := 0.0
	if hasStageDelays {
		maxDelay := 0.0
		sumDelay := 0.0
		for i, d := range req.StageDelaysNs {
			if math.IsNaN(d) || math.IsInf(d, 0) || d <= 0 {
				return nil, fmt.Errorf("第 %d 段延迟(%v)必须为正数", i+1, d)
			}
			if d > maxDelay {
				maxDelay = d
			}
			sumDelay += d
		}
		expClk = maxDelay
		nonPipeSingleInstTime = sumDelay
	} else {
		if math.IsNaN(expClk) || math.IsInf(expClk, 0) || expClk <= 0 {
			return nil, fmt.Errorf("时钟周期 clock_cycle_ns(%v) 必须为正数", req.ClockCycleNs)
		}
		nonPipeSingleInstTime = float64(effectiveStages) * expClk
	}

	k := float64(effectiveStages)
	n := float64(req.InstructionCount)
	totalCycles := float64(effectiveStages + req.InstructionCount - 1 + req.StallCycles)
	var expTotalTime float64
	if timingMode == "bottleneck" {
		// 瓶颈段异步定时公式：T = sum(t_i) + (n - 1 + stall) * t_max。
		expTotalTime = nonPipeSingleInstTime + float64(req.InstructionCount-1+req.StallCycles)*expClk
	} else {
		// 同步时钟流水线公式：T = (k + n - 1 + stall) * t_clk。
		expTotalTime = totalCycles * expClk
	}
	nonPipeTotalTime := n * nonPipeSingleInstTime
	expThroughput := n / expTotalTime
	expSpeedup := nonPipeTotalTime / expTotalTime
	expEfficiency := nonPipeTotalTime / (k * expTotalTime)
	expCPI := (expTotalTime / expClk) / n

	// 先解析学生时钟周期与总耗时，以便为后续派生指标构造连带基准。
	stuClkVal, stuClkRaw, stuClkEmpty, stuClkErr := parsePipelineMetric(req.StudentClockCycleNs)
	stuTimeVal, stuTimeRaw, stuTimeEmpty, stuTimeErr := parsePipelineMetric(req.StudentTotalTimeNs)

	// 计算基于学生时钟周期的总耗时连带基准。
	hasCarryTimeFromClk := !stuClkEmpty && stuClkErr == nil && stuClkVal > 0 && !withinPipelineTol(stuClkVal, expClk)
	carryTimeFromClk := 0.0
	if hasCarryTimeFromClk {
		if timingMode == "bottleneck" && hasStageDelays {
			carryTimeFromClk = nonPipeSingleInstTime + float64(req.InstructionCount-1+req.StallCycles)*stuClkVal
		} else {
			carryTimeFromClk = totalCycles * stuClkVal
		}
	}

	// 计算吞吐率/加速比/效率的连带基准总耗时（优先采用学生自算总耗时，其次采用学生时钟周期推导值）。
	hasCarryTotalTime := false
	carryTotalTime := 0.0
	if !stuTimeEmpty && stuTimeErr == nil && stuTimeVal > 0 && !withinPipelineTol(stuTimeVal, expTotalTime) {
		hasCarryTotalTime = true
		carryTotalTime = stuTimeVal
	} else if hasCarryTimeFromClk {
		hasCarryTotalTime = true
		carryTotalTime = carryTimeFromClk
	}

	type metricSpec struct {
		fieldName string
		cnName    string
		errTag    string
		rawInput  any
		expected  float64
		carryExps []float64
		carryDesc string
		preParsed bool
		pVal      float64
		pRaw      string
		pEmpty    bool
		pErr      error
	}

	var (
		carryTimeList []float64
		carryTPList   []float64
		carrySpdList  []float64
		carryEffList  []float64
	)
	if hasCarryTimeFromClk {
		carryTimeList = append(carryTimeList, carryTimeFromClk)
	}
	if hasCarryTotalTime && carryTotalTime > 0 {
		carryTPList = append(carryTPList, n/carryTotalTime)
		// 基准分子：优先使用标准非流水线总耗时；若为等长流水段且学生错算时钟周期，同时纳入以学生时钟周期推导的分子 n*k*stuClkVal。
		carrySpdList = append(carrySpdList, nonPipeTotalTime/carryTotalTime)
		carryEffList = append(carryEffList, nonPipeTotalTime/(k*carryTotalTime))
		if !hasStageDelays && hasCarryTimeFromClk {
			carryNonPipeTotal := n * k * stuClkVal
			carrySpdList = append(carrySpdList, carryNonPipeTotal/carryTotalTime)
			carryEffList = append(carryEffList, carryNonPipeTotal/(k*carryTotalTime))
		}
	}

	allSpecs := []metricSpec{
		{
			fieldName: "clock_cycle_ns",
			cnName:    "流水线时钟周期",
			errTag:    "clock_cycle_error",
			rawInput:  req.StudentClockCycleNs,
			expected:  expClk,
			preParsed: true,
			pVal:      stuClkVal,
			pRaw:      stuClkRaw,
			pEmpty:    stuClkEmpty,
			pErr:      stuClkErr,
		},
		{
			fieldName: "total_time_ns",
			cnName:    "流水线总执行时间",
			errTag:    "total_time_error",
			rawInput:  req.StudentTotalTimeNs,
			expected:  expTotalTime,
			carryExps: carryTimeList,
			carryDesc: "基于学生自算时钟周期推导的总耗时",
			preParsed: true,
			pVal:      stuTimeVal,
			pRaw:      stuTimeRaw,
			pEmpty:    stuTimeEmpty,
			pErr:      stuTimeErr,
		},
		{
			fieldName: "throughput",
			cnName:    "流水线吞吐率",
			errTag:    "throughput_error",
			rawInput:  req.StudentThroughput,
			expected:  expThroughput,
			carryExps: carryTPList,
			carryDesc: "基于学生自算总耗时推导的吞吐率",
		},
		{
			fieldName: "speedup",
			cnName:    "流水线加速比",
			errTag:    "speedup_error",
			rawInput:  req.StudentSpeedup,
			expected:  expSpeedup,
			carryExps: carrySpdList,
			carryDesc: "基于学生自算总耗时推导的加速比",
		},
		{
			fieldName: "efficiency",
			cnName:    "流水线效率",
			errTag:    "efficiency_error",
			rawInput:  req.StudentEfficiency,
			expected:  expEfficiency,
			carryExps: carryEffList,
			carryDesc: "基于学生自算总耗时推导的效率",
		},
		{
			fieldName: "cpi",
			cnName:    "流水线 CPI",
			errTag:    "cpi_error",
			rawInput:  req.StudentCPI,
			expected:  expCPI,
		},
	}

	// 解析必考字段集合；若指定 required_fields，则必考项即使未作答也参与权重分配并按 missing 计 0 分。
	requiredSet := make(map[string]bool, len(req.RequiredFields))
	validFields := map[string]bool{
		"clock_cycle_ns": true,
		"total_time_ns":  true,
		"throughput":     true,
		"speedup":        true,
		"efficiency":     true,
		"cpi":            true,
	}
	for _, rf := range req.RequiredFields {
		normRF := strings.ToLower(strings.TrimSpace(rf))
		if normRF == "" {
			continue
		}
		if !validFields[normRF] {
			return nil, fmt.Errorf("required_fields 包含未知指标字段：%q", rf)
		}
		requiredSet[normRF] = true
	}

	activeSpecs := make([]metricSpec, 0, len(allSpecs))
	if len(requiredSet) > 0 {
		for _, sp := range allSpecs {
			if requiredSet[sp.fieldName] || sp.rawInput != nil {
				activeSpecs = append(activeSpecs, sp)
			}
		}
	} else {
		// 未显式指定 required_fields 时：若学生至少提供了一个指标字段，则针对已提供字段计分；若全部为空，则全部记为缺失得 0 分。
		for _, sp := range allSpecs {
			if sp.rawInput != nil {
				activeSpecs = append(activeSpecs, sp)
			}
		}
		if len(activeSpecs) == 0 {
			activeSpecs = allSpecs
		}
	}

	nominals := make([]float64, len(activeSpecs))
	for i := range nominals {
		nominals[i] = 1.0
	}
	weights := scaleWeights(nominals, req.MaxScore)

	checks := make([]WeightedFieldCheck, 0, len(activeSpecs))
	errorTags := make([]string, 0, len(activeSpecs))
	independentErrors := 0
	carryExemptions := 0
	ocrUncertain := 0
	totalEarned := 0.0

	for i, sp := range activeSpecs {
		w := weights[i]
		expStr := formatPipelineNum(sp.expected)
		var (
			val   float64
			raw   string
			empty bool
			perr  error
		)
		if sp.preParsed {
			val, raw, empty, perr = sp.pVal, sp.pRaw, sp.pEmpty, sp.pErr
		} else {
			val, raw, empty, perr = parsePipelineMetric(sp.rawInput)
		}

		if empty {
			independentErrors++
			errorTags = appendUniqueTag(errorTags, sp.errTag)
			checks = append(checks, WeightedFieldCheck{
				FieldCheckResult: FieldCheckResult{
					FieldName:        sp.fieldName,
					Status:           StatusMissing,
					ExpectedStandard: strPtr(expStr),
					Deducted:         true,
					Message:          fmt.Sprintf("未给出%s（标准答案 %s）", sp.cnName, expStr),
				},
				WeightPoints: w,
				EarnedPoints: 0.0,
			})
			continue
		}
		if perr != nil {
			ocrUncertain++
			totalEarned += w
			checks = append(checks, WeightedFieldCheck{
				FieldCheckResult: FieldCheckResult{
					FieldName:        sp.fieldName,
					Status:           StatusOCRUncertain,
					ExpectedStandard: strPtr(expStr),
					Actual:           strPtr(raw),
					Deducted:         false,
					Message:          fmt.Sprintf("%s表达式 %q 无法自动解析，暂不扣分，待人工核对", sp.cnName, raw),
				},
				WeightPoints: w,
				EarnedPoints: w,
			})
			continue
		}
		if withinPipelineTol(val, sp.expected) {
			totalEarned += w
			checks = append(checks, WeightedFieldCheck{
				FieldCheckResult: FieldCheckResult{
					FieldName:        sp.fieldName,
					Status:           StatusExactMatch,
					ExpectedStandard: strPtr(expStr),
					Actual:           strPtr(raw),
					Deducted:         false,
					Message:          fmt.Sprintf("%s核算准确", sp.cnName),
				},
				WeightPoints: w,
				EarnedPoints: w,
			})
			continue
		}

		// 检查是否命中任一连带推演基准（需与标准答案有显著差异）。
		matchedCarry := false
		matchedCarryVal := 0.0
		if req.AllowCarryOverTolerance {
			for _, ce := range sp.carryExps {
				if !withinPipelineTol(ce, sp.expected) && withinPipelineTol(val, ce) {
					matchedCarry = true
					matchedCarryVal = ce
					break
				}
			}
		}
		if matchedCarry {
			carryExemptions++
			totalEarned += w
			carryStr := formatPipelineNum(matchedCarryVal)
			checks = append(checks, WeightedFieldCheck{
				FieldCheckResult: FieldCheckResult{
					FieldName:         sp.fieldName,
					Status:            StatusCarryOverExempt,
					ExpectedStandard:  strPtr(expStr),
					ExpectedCarryOver: strPtr(carryStr),
					Actual:            strPtr(raw),
					Deducted:          false,
					Message:           fmt.Sprintf("%s与%s（%s）一致，触发连带免扣", sp.cnName, sp.carryDesc, carryStr),
				},
				WeightPoints: w,
				EarnedPoints: w,
			})
			continue
		}

		independentErrors++
		errorTags = appendUniqueTag(errorTags, sp.errTag)
		checks = append(checks, WeightedFieldCheck{
			FieldCheckResult: FieldCheckResult{
				FieldName:        sp.fieldName,
				Status:           StatusIndependentError,
				ExpectedStandard: strPtr(expStr),
				Actual:           strPtr(raw),
				Deducted:         true,
				Message:          fmt.Sprintf("%s错误（期望 %s，实填 %s）", sp.cnName, expStr, raw),
			},
			WeightPoints: w,
			EarnedPoints: 0.0,
		})
	}

	suggested := math.Max(0.0, round1(totalEarned))
	if req.MaxScore > 0 {
		suggested = math.Min(round1(req.MaxScore), suggested)
	} else {
		suggested = 0.0
	}
	passed := independentErrors == 0 && ocrUncertain == 0
	attentionReason := ""
	if independentErrors > 0 && ocrUncertain > 0 {
		attentionReason = fmt.Sprintf("流水线性能验算检出 %d 处独立错误，另有 %d 项存在 OCR 噪声待人工核对", independentErrors, ocrUncertain)
	} else if independentErrors > 0 {
		attentionReason = fmt.Sprintf("流水线性能验算检出 %d 处独立错误", independentErrors)
	} else if ocrUncertain > 0 {
		attentionReason = fmt.Sprintf("流水线性能验算有 %d 项无法自动解析，暂不扣分，待人工核对", ocrUncertain)
	}

	return &PipelinePerfReport{
		PluginID:                 PipelinePerfPluginID,
		PluginName:               PipelinePerfPluginName,
		Passed:                   passed,
		NeedsAttention:           !passed,
		AttentionReason:          attentionReason,
		TotalIndependentErrors:   independentErrors,
		TotalCarryOverExemptions: carryExemptions,
		TotalOCRUncertain:        ocrUncertain,
		TotalScore:               suggested,
		SuggestedScore:           suggested,
		MaxScore:                 req.MaxScore,
		Summary: fmt.Sprintf(
			"流水线性能验算完成：时钟周期 %sns，总耗时 %sns，吞吐率 %s，加速比 %s，效率 %s，CPI %s；建议得分 %s/%s。",
			formatPipelineNum(expClk), formatPipelineNum(expTotalTime), formatPipelineNum(expThroughput),
			formatPipelineNum(expSpeedup), formatPipelineNum(expEfficiency), formatPipelineNum(expCPI),
			formatFloatCompact(suggested), formatFloatCompact(req.MaxScore),
		),
		ExpectedClockCycleNs: expClk,
		ExpectedTotalTimeNs:  expTotalTime,
		ExpectedThroughput:   expThroughput,
		ExpectedSpeedup:      expSpeedup,
		ExpectedEfficiency:   expEfficiency,
		ExpectedCPI:          expCPI,
		Checks:               checks,
		ErrorTags:            errorTags,
	}, nil
}
