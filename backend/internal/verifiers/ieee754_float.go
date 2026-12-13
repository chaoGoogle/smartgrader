package verifiers

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

const (
	// IEEE754FloatPluginID 是 IEEE 754 浮点数验算器的插件标识。
	IEEE754FloatPluginID = "ieee754_float"
	// IEEE754FloatPluginName 是 IEEE 754 浮点数验算器的展示名称。
	IEEE754FloatPluginName = "IEEE 754 浮点数编码与真值换算验算器"
)

// IEEE754FloatRequest 保存 IEEE 754 浮点数换算题目参数及学生作答字段。
type IEEE754FloatRequest struct {
	Precision               string  `json:"precision"`
	Direction               string  `json:"direction"`
	InputValue              string  `json:"input_value"`
	MaxScore                float64 `json:"max_score"`
	AllowCarryOverTolerance bool    `json:"allow_carry_over_tolerance"`
	StudentSignBit          *string `json:"student_sign_bit,omitempty"`
	StudentExponentBits     *string `json:"student_exponent_bits,omitempty"`
	StudentMantissaBits     *string `json:"student_mantissa_bits,omitempty"`
	StudentHex              *string `json:"student_hex,omitempty"`
	StudentDecimal          *string `json:"student_decimal,omitempty"`
}

func defaultIEEE754FloatRequest() IEEE754FloatRequest {
	return IEEE754FloatRequest{
		Precision:               "single",
		Direction:               "dec_to_ieee",
		MaxScore:                10.0,
		AllowCarryOverTolerance: true,
	}
}

// IEEE754FloatReport 是 IEEE 754 浮点数验算器的统一报告结构。
type IEEE754FloatReport struct {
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
	Precision                string               `json:"precision"`
	Direction                string               `json:"direction"`
	ExpectedSignBit          string               `json:"expected_sign_bit"`
	ExpectedExponentBits     string               `json:"expected_exponent_bits"`
	ExpectedMantissaBits     string               `json:"expected_mantissa_bits"`
	ExpectedHex              string               `json:"expected_hex"`
	ExpectedDecimal          string               `json:"expected_decimal"`
	Checks                   []WeightedFieldCheck `json:"checks"`
	ErrorTags                []string             `json:"error_tags,omitempty"`
}

// cleanHexString 归一化十六进制字符串（去除空白、下划线、0x 前缀与 H 后缀），返回大写十六进制串。
func cleanHexString(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	s = strings.ReplaceAll(s, " ", "")
	s = strings.ReplaceAll(s, "_", "")
	s = strings.ReplaceAll(s, ",", "")
	s = strings.ToUpper(s)
	s = strings.TrimPrefix(s, "0X")
	s = strings.TrimSuffix(s, "H")
	if s == "" {
		return "", fmt.Errorf("十六进制字符串为空")
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'A' && c <= 'F')) {
			return "", fmt.Errorf("包含非法十六进制字符：%q", raw)
		}
	}
	return s, nil
}

// parseIEEE754InputBits 解析 ieee_to_dec 方向的十六进制或二进制输入。
func parseIEEE754InputBits(raw string, totalBits int) (uint64, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 0, fmt.Errorf("输入值不能为空")
	}
	// 若为纯二进制且恰好等于总位宽（32 或 64 位），直接按二进制解析。
	if bitsOnly, err := NormalizeBits(trimmed); err == nil && len(bitsOnly) == totalBits {
		val, parseErr := strconv.ParseUint(bitsOnly, 2, totalBits)
		if parseErr != nil {
			return 0, fmt.Errorf("二进制输入解析失败：%w", parseErr)
		}
		return val, nil
	}
	hexClean, err := cleanHexString(trimmed)
	if err != nil {
		return 0, fmt.Errorf("IEEE 754 输入格式非法：%w", err)
	}
	hexDigits := totalBits / 4
	if len(hexClean) > hexDigits {
		return 0, fmt.Errorf("十六进制输入 %q 超出 %d 位位宽上限", raw, totalBits)
	}
	val, err := strconv.ParseUint(hexClean, 16, totalBits)
	if err != nil {
		return 0, fmt.Errorf("十六进制输入解析失败：%w", err)
	}
	return val, nil
}

// stripOuterParens 剥离表达式外层成对圆括号（兼容中文全角括号）。
func stripOuterParens(s string) string {
	s = strings.TrimSpace(s)
	for len(s) >= 2 {
		if (strings.HasPrefix(s, "(") && strings.HasSuffix(s, ")")) ||
			(strings.HasPrefix(s, "（") && strings.HasSuffix(s, "）")) {
			inner := strings.TrimPrefix(strings.TrimPrefix(s, "("), "（")
			inner = strings.TrimSuffix(strings.TrimSuffix(inner, ")"), "）")
			s = strings.TrimSpace(inner)
		} else {
			break
		}
	}
	return s
}

// parseSimpleDecimalOrFraction 解析不含幂次乘法的十进制小数、科学计数法或分数 a/b。
func parseSimpleDecimalOrFraction(s string) (float64, error) {
	s = stripOuterParens(s)
	if s == "" {
		return 0, fmt.Errorf("十进制值为空")
	}
	if strings.Contains(s, "/") {
		parts := strings.Split(s, "/")
		if len(parts) != 2 {
			return 0, fmt.Errorf("无法解析分数：%q", s)
		}
		num, err1 := strconv.ParseFloat(stripOuterParens(parts[0]), 64)
		den, err2 := strconv.ParseFloat(stripOuterParens(parts[1]), 64)
		if err1 != nil || err2 != nil || den == 0 || math.IsNaN(num) || math.IsNaN(den) {
			return 0, fmt.Errorf("无法解析分数：%q", s)
		}
		return num / den, nil
	}
	val, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, fmt.Errorf("无法解析十进制数：%q", s)
	}
	return val, nil
}

// parseStudentDecimalValue 解析十进制真值（支持小数、科学计数法、分数 a/b、±∞/NaN、纯幂次 2^-3/2^(-3) 及 a×2^b、a*10^b）。
func parseStudentDecimalValue(raw string) (float64, error) {
	s := normalizeSignPrefix(raw)
	s = strings.ReplaceAll(s, " ", "")
	s = strings.ReplaceAll(s, ",", "")
	s = strings.ReplaceAll(s, "×", "*")
	s = strings.ReplaceAll(s, "＊", "*")
	s = strings.ReplaceAll(s, "·", "*")
	s = strings.ReplaceAll(s, "⋅", "*")
	if s == "" {
		return 0, fmt.Errorf("十进制值为空")
	}

	// 支持正负无穷与 NaN 的中英文常见写法（如 "+∞"、"-∞"、"∞"、"+Inf"、"-Inf"、"NaN"）。
	lowerS := strings.ToLower(s)
	switch lowerS {
	case "∞", "+∞", "inf", "+inf", "infinity", "+infinity":
		return math.Inf(1), nil
	case "-∞", "-inf", "-infinity":
		return math.Inf(-1), nil
	case "nan", "+nan", "-nan":
		return math.NaN(), nil
	}

	// 优先支持 a*2^b 与 a*10^b 写法（含 × 归一化后的 *）。
	for _, sep := range []struct {
		token string
		base  float64
	}{
		{"*10^", 10.0},
		{"*2^", 2.0},
	} {
		if idx := strings.Index(s, sep.token); idx > 0 {
			left := s[:idx]
			right := stripOuterParens(s[idx+len(sep.token):])
			coeff, err1 := parseSimpleDecimalOrFraction(left)
			expVal, err2 := strconv.ParseFloat(right, 64)
			if err1 != nil || err2 != nil || math.IsNaN(coeff) || math.IsNaN(expVal) || math.IsInf(expVal, 0) {
				return 0, fmt.Errorf("无法解析幂次表达式：%q", raw)
			}
			res := coeff * math.Pow(sep.base, expVal)
			if math.IsNaN(res) {
				return 0, fmt.Errorf("幂次表达式结果非法：%q", raw)
			}
			return res, nil
		}
	}

	// 支持无显式系数的纯幂次写法（如 "2^-3"、"2^(-3)"、"-2^-3"、"10^(-2)"）。
	signMult := 1.0
	unsigned := s
	if strings.HasPrefix(unsigned, "+") {
		unsigned = unsigned[1:]
	} else if strings.HasPrefix(unsigned, "-") {
		signMult = -1.0
		unsigned = unsigned[1:]
	}
	for _, pfx := range []struct {
		token string
		base  float64
	}{
		{"10^", 10.0},
		{"2^", 2.0},
	} {
		if strings.HasPrefix(unsigned, pfx.token) {
			right := stripOuterParens(unsigned[len(pfx.token):])
			expVal, err := strconv.ParseFloat(right, 64)
			if err != nil || math.IsNaN(expVal) || math.IsInf(expVal, 0) {
				return 0, fmt.Errorf("无法解析幂次表达式：%q", raw)
			}
			res := signMult * math.Pow(pfx.base, expVal)
			if math.IsNaN(res) {
				return 0, fmt.Errorf("幂次表达式结果非法：%q", raw)
			}
			return res, nil
		}
	}

	return parseSimpleDecimalOrFraction(s)
}

// compareIEEE754Float 比较两个 IEEE 754 真值（支持 NaN、无穷大、±0 校验，以及非零纯相对误差与同号校验）。
func compareIEEE754Float(actual, expected float64) bool {
	if math.IsNaN(expected) {
		return math.IsNaN(actual)
	}
	if math.IsInf(expected, 1) {
		return math.IsInf(actual, 1)
	}
	if math.IsInf(expected, -1) {
		return math.IsInf(actual, -1)
	}
	if math.IsNaN(actual) || math.IsInf(actual, 0) {
		return false
	}
	if expected == 0 {
		// 期望值为 0 时仅要求数值为 0，同时兼容 -0.0 与 +0.0。
		return actual == 0
	}
	if math.Signbit(actual) != math.Signbit(expected) {
		return false
	}
	return math.Abs(actual-expected) <= 1e-5*math.Abs(expected)
}

// appendUniqueTag 向错误标签切片追加去重标签。
func appendUniqueTag(tags []string, tag string) []string {
	for _, existing := range tags {
		if existing == tag {
			return tags
		}
	}
	return append(tags, tag)
}

// VerifyIEEE754Float 对 IEEE 754 单/双精度浮点数的符号位、阶码、尾数、十六进制编码与十进制真值进行确定性验算。
func VerifyIEEE754Float(req IEEE754FloatRequest) (*IEEE754FloatReport, error) {
	if math.IsNaN(req.MaxScore) || math.IsInf(req.MaxScore, 0) || req.MaxScore < 0 {
		req.MaxScore = 0
	}
	precision := strings.ToLower(strings.TrimSpace(req.Precision))
	if precision == "" {
		precision = "single"
	}
	if precision != "single" && precision != "double" {
		return nil, fmt.Errorf("precision 必须为 single 或 double，当前为 %q", req.Precision)
	}

	direction := strings.ToLower(strings.TrimSpace(req.Direction))
	if direction == "" {
		direction = "dec_to_ieee"
	}
	if direction != "dec_to_ieee" && direction != "ieee_to_dec" {
		return nil, fmt.Errorf("direction 必须为 dec_to_ieee 或 ieee_to_dec，当前为 %q", req.Direction)
	}

	totalBits := 32
	expWidth := 8
	mantWidth := 23
	hexDigits := 8
	if precision == "double" {
		totalBits = 64
		expWidth = 11
		mantWidth = 52
		hexDigits = 16
	}

	var (
		bitsVal     uint64
		expectedVal float64
	)

	if direction == "dec_to_ieee" {
		cleaned := normalizeSignPrefix(req.InputValue)
		cleaned = strings.ReplaceAll(cleaned, " ", "")
		if cleaned == "" {
			return nil, fmt.Errorf("input_value 不能为空")
		}
		// 支持小数、科学计数法、分数（如 "-27/32"）、±∞ 及 2^-3 / 2^(-3) 等表达式输入。
		parsedVal, err := parseStudentDecimalValue(cleaned)
		if err != nil {
			return nil, fmt.Errorf("十进制输入 %q 解析失败：%w", req.InputValue, err)
		}
		if precision == "single" {
			u32 := math.Float32bits(float32(parsedVal))
			bitsVal = uint64(u32)
			expectedVal = float64(math.Float32frombits(u32))
		} else {
			bitsVal = math.Float64bits(parsedVal)
			expectedVal = math.Float64frombits(bitsVal)
		}
	} else {
		parsedBits, err := parseIEEE754InputBits(req.InputValue, totalBits)
		if err != nil {
			return nil, err
		}
		bitsVal = parsedBits
		if precision == "single" {
			expectedVal = float64(math.Float32frombits(uint32(bitsVal)))
		} else {
			expectedVal = math.Float64frombits(bitsVal)
		}
	}

	var (
		expSignBit  string
		expExpBits  string
		expMantBits string
		expHex      string
		expDecStr   string
	)
	if precision == "single" {
		expSignBit = fmt.Sprintf("%d", (bitsVal>>31)&1)
		expExpBits = fmt.Sprintf("%08b", (bitsVal>>23)&0xFF)
		expMantBits = fmt.Sprintf("%023b", bitsVal&0x7FFFFF)
		expHex = fmt.Sprintf("%08X", uint32(bitsVal))
		expDecStr = strconv.FormatFloat(expectedVal, 'g', -1, 32)
	} else {
		expSignBit = fmt.Sprintf("%d", (bitsVal>>63)&1)
		expExpBits = fmt.Sprintf("%011b", (bitsVal>>52)&0x7FF)
		expMantBits = fmt.Sprintf("%052b", bitsVal&0xFFFFFFFFFFFFF)
		expHex = fmt.Sprintf("%016X", bitsVal)
		expDecStr = strconv.FormatFloat(expectedVal, 'g', -1, 64)
	}

	// 预先解析学生提交的符号位、阶码、尾数，用于逐项核对及连带打包校验。
	parseBitField := func(raw *string) (provided bool, normalized string, rawTrimmed string, ocrErr bool) {
		if raw == nil {
			return false, "", "", false
		}
		rawTrimmed = strings.TrimSpace(*raw)
		if rawTrimmed == "" {
			return false, "", "", false
		}
		norm, err := NormalizeBits(rawTrimmed)
		if err != nil {
			return true, "", rawTrimmed, true
		}
		return true, norm, rawTrimmed, false
	}

	// 解析移码阶码字段：
	// 1) 若去除分隔符后恰好为 expWidth 位纯 0/1 串，按二进制移码解析；
	// 2) 否则若为无前导零（除单字符 "0" 外）的合法十进制移码整数（0 <= val < 1<<expWidth），
	//    即使仅含数字 0/1（如单精度 "100"、双精度 "1010"）也正确按十进制移码转为 expWidth 位二进制；
	// 3) 其余纯 0/1 串按错误位宽二进制返回供 DiffBits 报错。
	parseExponentField := func(raw *string) (provided bool, normalized string, rawTrimmed string, ocrErr bool) {
		if raw == nil {
			return false, "", "", false
		}
		rawTrimmed = strings.TrimSpace(*raw)
		if rawTrimmed == "" {
			return false, "", "", false
		}
		normBits, bitErr := NormalizeBits(rawTrimmed)
		if bitErr == nil && len(normBits) == expWidth {
			return true, normBits, rawTrimmed, false
		}
		decStr := strings.ReplaceAll(rawTrimmed, " ", "")
		hasLeadingZero := len(decStr) > 1 && decStr[0] == '0'
		if !hasLeadingZero {
			if val, err := strconv.Atoi(decStr); err == nil && val >= 0 && val < (1<<uint(expWidth)) {
				return true, fmt.Sprintf("%0*b", expWidth, val), rawTrimmed, false
			}
		}
		if bitErr == nil {
			return true, normBits, rawTrimmed, false
		}
		return true, "", rawTrimmed, true
	}

	signProvided, stuSign, stuSignRaw, signOCR := parseBitField(req.StudentSignBit)
	expProvided, stuExp, stuExpRaw, expOCR := parseExponentField(req.StudentExponentBits)
	mantProvided, stuMant, stuMantRaw, mantOCR := parseBitField(req.StudentMantissaBits)

	// 检查学生是否给出了一组完整合法的二进制三段位，用于计算连带打包结果。
	hasValidStuPack := signProvided && !signOCR && len(stuSign) == 1 &&
		expProvided && !expOCR && len(stuExp) == expWidth &&
		mantProvided && !mantOCR && len(stuMant) == mantWidth
	var (
		carryBitsVal uint64
		carryHex     string
		carryVal     float64
	)
	if hasValidStuPack {
		packedStr := stuSign + stuExp + stuMant
		if v, err := strconv.ParseUint(packedStr, 2, totalBits); err == nil {
			carryBitsVal = v
			if precision == "single" {
				carryHex = fmt.Sprintf("%08X", uint32(carryBitsVal))
				carryVal = float64(math.Float32frombits(uint32(carryBitsVal)))
			} else {
				carryHex = fmt.Sprintf("%016X", carryBitsVal)
				carryVal = math.Float64frombits(carryBitsVal)
			}
		} else {
			hasValidStuPack = false
		}
	}

	independentErrors := 0
	carryExemptions := 0
	ocrUncertain := 0
	totalEarned := 0.0
	checks := make([]WeightedFieldCheck, 0, 5)
	errorTags := make([]string, 0, 5)

	checkBitSection := func(fieldName, cnName, errTag, expected string, provided bool, stuNorm, stuRaw string, isOCR bool, w float64) {
		if !provided {
			independentErrors++
			errorTags = appendUniqueTag(errorTags, errTag)
			checks = append(checks, WeightedFieldCheck{
				FieldCheckResult: FieldCheckResult{
					FieldName:        fieldName,
					Status:           StatusMissing,
					ExpectedStandard: strPtr(expected),
					Deducted:         true,
					Message:          fmt.Sprintf("未给出%s（标准答案 %s）", cnName, expected),
				},
				WeightPoints: w,
				EarnedPoints: 0.0,
			})
			return
		}
		if isOCR {
			ocrUncertain++
			totalEarned += w
			checks = append(checks, WeightedFieldCheck{
				FieldCheckResult: FieldCheckResult{
					FieldName:        fieldName,
					Status:           StatusOCRUncertain,
					ExpectedStandard: strPtr(expected),
					Actual:           strPtr(stuRaw),
					Deducted:         false,
					Message:          fmt.Sprintf("%s包含非二进制 OCR 噪声字符，暂不扣分，待人工核对", cnName),
				},
				WeightPoints: w,
				EarnedPoints: w,
			})
			return
		}
		bd, _ := DiffBits(expected, stuNorm)
		if bd.IsExactMatch {
			totalEarned += w
			checks = append(checks, WeightedFieldCheck{
				FieldCheckResult: FieldCheckResult{
					FieldName:        fieldName,
					Status:           StatusExactMatch,
					ExpectedStandard: strPtr(expected),
					Actual:           strPtr(stuNorm),
					BitDiff:          &bd,
					Deducted:         false,
					Message:          fmt.Sprintf("%s精确匹配", cnName),
				},
				WeightPoints: w,
				EarnedPoints: w,
			})
		} else {
			independentErrors++
			errorTags = appendUniqueTag(errorTags, errTag)
			checks = append(checks, WeightedFieldCheck{
				FieldCheckResult: FieldCheckResult{
					FieldName:        fieldName,
					Status:           StatusIndependentError,
					ExpectedStandard: strPtr(expected),
					Actual:           strPtr(stuNorm),
					BitDiff:          &bd,
					Deducted:         true,
					Message:          fmt.Sprintf("%s错误（期望 %s，实填 %s）", cnName, expected, stuNorm),
				},
				WeightPoints: w,
				EarnedPoints: 0.0,
			})
		}
	}

	if direction == "dec_to_ieee" {
		// 十进制转 IEEE 754：符号位 10%、阶码 30%、尾数 30%、十六进制编码 30%。
		weights := scaleWeights([]float64{1.0, 3.0, 3.0, 3.0}, req.MaxScore)
		checkBitSection("sign_bit", "符号位", "sign_error", expSignBit, signProvided, stuSign, stuSignRaw, signOCR, weights[0])
		checkBitSection("biased_exponent", "移码阶码", "bias_offset_error", expExpBits, expProvided, stuExp, stuExpRaw, expOCR, weights[1])
		checkBitSection("mantissa", "尾数位", "mantissa_error", expMantBits, mantProvided, stuMant, stuMantRaw, mantOCR, weights[2])

		// 核对十六进制编码，支持基于学生自身合法三段位的连带免扣。
		wHex := weights[3]
		if req.StudentHex == nil || strings.TrimSpace(*req.StudentHex) == "" {
			independentErrors++
			errorTags = appendUniqueTag(errorTags, "hex_pack_error")
			checks = append(checks, WeightedFieldCheck{
				FieldCheckResult: FieldCheckResult{
					FieldName:        "hex_encoding",
					Status:           StatusMissing,
					ExpectedStandard: strPtr("0x" + expHex),
					Deducted:         true,
					Message:          fmt.Sprintf("未给出十六进制编码（标准答案 0x%s）", expHex),
				},
				WeightPoints: wHex,
				EarnedPoints: 0.0,
			})
		} else {
			rawHex := strings.TrimSpace(*req.StudentHex)
			cleanHex, hexErr := cleanHexString(rawHex)
			if hexErr != nil {
				ocrUncertain++
				totalEarned += wHex
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        "hex_encoding",
						Status:           StatusOCRUncertain,
						ExpectedStandard: strPtr("0x" + expHex),
						Actual:           strPtr(rawHex),
						Deducted:         false,
						Message:          "十六进制编码存在 OCR 噪声字符，暂不扣分，待人工核对",
					},
					WeightPoints: wHex,
					EarnedPoints: wHex,
				})
			} else if len(cleanHex) == hexDigits && cleanHex == expHex {
				totalEarned += wHex
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        "hex_encoding",
						Status:           StatusExactMatch,
						ExpectedStandard: strPtr("0x" + expHex),
						Actual:           strPtr("0x" + cleanHex),
						Deducted:         false,
						Message:          "十六进制编码精确匹配",
					},
					WeightPoints: wHex,
					EarnedPoints: wHex,
				})
			} else if req.AllowCarryOverTolerance && hasValidStuPack && carryHex != expHex && len(cleanHex) == hexDigits && cleanHex == carryHex {
				carryExemptions++
				totalEarned += wHex
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:         "hex_encoding",
						Status:            StatusCarryOverExempt,
						ExpectedStandard:  strPtr("0x" + expHex),
						ExpectedCarryOver: strPtr("0x" + carryHex),
						Actual:            strPtr("0x" + cleanHex),
						Deducted:          false,
						Message:           fmt.Sprintf("十六进制编码与学生自算的符号位/阶码/尾数打包结果 0x%s 一致，触发连带免扣", carryHex),
					},
					WeightPoints: wHex,
					EarnedPoints: wHex,
				})
			} else {
				independentErrors++
				errorTags = appendUniqueTag(errorTags, "hex_pack_error")
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        "hex_encoding",
						Status:           StatusIndependentError,
						ExpectedStandard: strPtr("0x" + expHex),
						Actual:           strPtr("0x" + cleanHex),
						Deducted:         true,
						Message:          fmt.Sprintf("十六进制编码错误（期望 0x%s，实填 0x%s）", expHex, cleanHex),
					},
					WeightPoints: wHex,
					EarnedPoints: 0.0,
				})
			}
		}
	} else {
		// IEEE 754 转十进制真值：若学生提供了拆解位则一并核对，最终十进制真值必检。
		checkSign := req.StudentSignBit != nil
		checkExp := req.StudentExponentBits != nil
		checkMant := req.StudentMantissaBits != nil

		nominals := make([]float64, 0, 4)
		if checkSign {
			nominals = append(nominals, 1.0)
		}
		if checkExp {
			nominals = append(nominals, 2.5)
		}
		if checkMant {
			nominals = append(nominals, 2.5)
		}
		if len(nominals) > 0 {
			nominals = append(nominals, 4.0)
		} else {
			nominals = append(nominals, 10.0)
		}
		weights := scaleWeights(nominals, req.MaxScore)
		wIdx := 0
		nextW := func() float64 {
			w := weights[wIdx]
			wIdx++
			return w
		}

		if checkSign {
			checkBitSection("sign_bit", "符号位", "sign_error", expSignBit, signProvided, stuSign, stuSignRaw, signOCR, nextW())
		}
		if checkExp {
			checkBitSection("biased_exponent", "移码阶码", "bias_offset_error", expExpBits, expProvided, stuExp, stuExpRaw, expOCR, nextW())
		}
		if checkMant {
			checkBitSection("mantissa", "尾数位", "mantissa_error", expMantBits, mantProvided, stuMant, stuMantRaw, mantOCR, nextW())
		}

		wDec := nextW()
		if req.StudentDecimal == nil || strings.TrimSpace(*req.StudentDecimal) == "" {
			independentErrors++
			errorTags = appendUniqueTag(errorTags, "decimal_conversion_error")
			checks = append(checks, WeightedFieldCheck{
				FieldCheckResult: FieldCheckResult{
					FieldName:        "decimal_value",
					Status:           StatusMissing,
					ExpectedStandard: strPtr(expDecStr),
					Deducted:         true,
					Message:          fmt.Sprintf("未给出十进制真值（标准答案 %s）", expDecStr),
				},
				WeightPoints: wDec,
				EarnedPoints: 0.0,
			})
		} else {
			rawDec := strings.TrimSpace(*req.StudentDecimal)
			stuVal, decErr := parseStudentDecimalValue(rawDec)
			if decErr != nil {
				ocrUncertain++
				totalEarned += wDec
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        "decimal_value",
						Status:           StatusOCRUncertain,
						ExpectedStandard: strPtr(expDecStr),
						Actual:           strPtr(rawDec),
						Deducted:         false,
						Message:          "十进制真值存在无法解析字符，暂不扣分，待人工核对",
					},
					WeightPoints: wDec,
					EarnedPoints: wDec,
				})
			} else if compareIEEE754Float(stuVal, expectedVal) {
				totalEarned += wDec
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        "decimal_value",
						Status:           StatusExactMatch,
						ExpectedStandard: strPtr(expDecStr),
						Actual:           strPtr(rawDec),
						Deducted:         false,
						Message:          "十进制真值换算准确",
					},
					WeightPoints: wDec,
					EarnedPoints: wDec,
				})
			} else if req.AllowCarryOverTolerance && hasValidStuPack && carryBitsVal != bitsVal && compareIEEE754Float(stuVal, carryVal) {
				carryExemptions++
				totalEarned += wDec
				carryDecStr := formatFloatCompact(carryVal)
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:         "decimal_value",
						Status:            StatusCarryOverExempt,
						ExpectedStandard:  strPtr(expDecStr),
						ExpectedCarryOver: strPtr(carryDecStr),
						Actual:            strPtr(rawDec),
						Deducted:          false,
						Message:           fmt.Sprintf("十进制真值与学生拆解位推演值 %s 一致，触发连带免扣", carryDecStr),
					},
					WeightPoints: wDec,
					EarnedPoints: wDec,
				})
			} else {
				independentErrors++
				errorTags = appendUniqueTag(errorTags, "decimal_conversion_error")
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        "decimal_value",
						Status:           StatusIndependentError,
						ExpectedStandard: strPtr(expDecStr),
						Actual:           strPtr(rawDec),
						Deducted:         true,
						Message:          fmt.Sprintf("十进制真值错误（期望 %s，实填 %s）", expDecStr, rawDec),
					},
					WeightPoints: wDec,
					EarnedPoints: 0.0,
				})
			}
		}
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
		attentionReason = fmt.Sprintf("IEEE 754 验算检出 %d 处独立错误，另有 %d 项存在 OCR 噪声待人工核对", independentErrors, ocrUncertain)
	} else if independentErrors > 0 {
		attentionReason = fmt.Sprintf("IEEE 754 验算检出 %d 处独立错误", independentErrors)
	} else if ocrUncertain > 0 {
		attentionReason = fmt.Sprintf("IEEE 754 验算有 %d 项存在 OCR 噪声字符，暂不扣分，待人工核对", ocrUncertain)
	}

	return &IEEE754FloatReport{
		PluginID:                 IEEE754FloatPluginID,
		PluginName:               IEEE754FloatPluginName,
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
			"IEEE 754（%s）验算完成：标准编码 0x%s，真值 %s，独立错误 %d 处，连带免扣 %d 项，建议得分 %s/%s。",
			precision, expHex, expDecStr, independentErrors, carryExemptions,
			formatFloatCompact(suggested), formatFloatCompact(req.MaxScore),
		),
		Precision:            precision,
		Direction:            direction,
		ExpectedSignBit:      expSignBit,
		ExpectedExponentBits: expExpBits,
		ExpectedMantissaBits: expMantBits,
		ExpectedHex:          expHex,
		ExpectedDecimal:      expDecStr,
		Checks:               checks,
		ErrorTags:            NormalizeErrorTags(errorTags),
	}, nil
}
