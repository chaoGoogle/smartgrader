package verifiers

import (
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"regexp"
	"strconv"
	"strings"
)

// FieldStatus 表示单个字段或计算步骤的确定性验算状态。
type FieldStatus string

const (
	StatusExactMatch       FieldStatus = "exact_match"
	StatusCarryOverExempt  FieldStatus = "carry_over_exempt"
	StatusIndependentError FieldStatus = "independent_error"
	StatusMissing          FieldStatus = "missing"
	// StatusOCRUncertain 表示该行/字段 OCR 未识别到或存在无法解析的识别噪声：
	// 不扣分，但必须转人工确认。
	StatusOCRUncertain FieldStatus = "ocr_uncertain"
)

// BitMismatchDetail 记录单个从 0 开始计数的二进制错位详情。
type BitMismatchDetail struct {
	Index       int    `json:"index"`
	ExpectedBit string `json:"expected_bit"`
	ActualBit   string `json:"actual_bit"`
}

// BitDiffResult 保存两个二进制字符串的逐位比对结果。
type BitDiffResult struct {
	Expected        string              `json:"expected"`
	Actual          string              `json:"actual"`
	IsExactMatch    bool                `json:"is_exact_match"`
	MismatchIndices []int               `json:"mismatch_indices"`
	Mismatches      []BitMismatchDetail `json:"mismatches"`
}

// FieldCheckResult 保存单个命名字段的验算结论。
type FieldCheckResult struct {
	FieldName         string         `json:"field_name"`
	Status            FieldStatus    `json:"status"`
	ExpectedStandard  *string        `json:"expected_standard,omitempty"`
	ExpectedCarryOver *string        `json:"expected_carry_over,omitempty"`
	Actual            *string        `json:"actual,omitempty"`
	BitDiff           *BitDiffResult `json:"bit_diff,omitempty"`
	Deducted          bool           `json:"deducted"`
	Message           string         `json:"message"`
}

var (
	bitNoiseRe   = regexp.MustCompile(`[\s._,]`)
	capacityRe   = regexp.MustCompile(`(?i)^([+-]?\d+(?:\.\d+)?)([kmg]i?)?(字节|bytes|byte|b|比特|位|bits|bit|字|words|word)?$`)
	capParenRe   = regexp.MustCompile(`[（(]([^（）()]+)[）)]`)
	signNormRepl = strings.NewReplacer("−", "-", "–", "-", "—", "-", "－", "-", "＋", "+")
)

// normalizeSignPrefix 将全角或 Unicode 正负号归一化为 ASCII '+'/'-'，便于前缀判断。
func normalizeSignPrefix(raw string) string {
	return signNormRepl.Replace(strings.TrimSpace(raw))
}

func strPtr(s string) *string {
	return &s
}

func round1(v float64) float64 {
	return math.Round(v*10) / 10
}

func formatFloatCompact(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// NormalizeBits 去除空白、小数点、下划线和逗号，并确保剩余字符仅包含 '0'/'1'。
func NormalizeBits(raw string) (string, error) {
	cleaned := bitNoiseRe.ReplaceAllString(strings.TrimSpace(raw), "")
	if cleaned == "" {
		return "", fmt.Errorf("非法二进制字符串：%q", raw)
	}
	for i := 0; i < len(cleaned); i++ {
		if cleaned[i] != '0' && cleaned[i] != '1' {
			return "", fmt.Errorf("非法二进制字符串：%q", raw)
		}
	}
	return cleaned, nil
}

// DiffBits 逐位比对两个二进制字符串，返回所有 0-based 错位下标。
func DiffBits(expected, actual string) (BitDiffResult, error) {
	expN, err := NormalizeBits(expected)
	if err != nil {
		return BitDiffResult{}, err
	}
	actN, err := NormalizeBits(actual)
	if err != nil {
		return BitDiffResult{}, err
	}
	maxLen := len(expN)
	if len(actN) > maxLen {
		maxLen = len(actN)
	}
	mismatches := make([]BitMismatchDetail, 0)
	indices := make([]int, 0)
	for i := 0; i < maxLen; i++ {
		eb := ""
		if i < len(expN) {
			eb = expN[i : i+1]
		}
		ab := ""
		if i < len(actN) {
			ab = actN[i : i+1]
		}
		if eb != ab {
			mismatches = append(mismatches, BitMismatchDetail{
				Index:       i,
				ExpectedBit: eb,
				ActualBit:   ab,
			})
			indices = append(indices, i)
		}
	}
	return BitDiffResult{
		Expected:        expN,
		Actual:          actN,
		IsExactMatch:    len(mismatches) == 0,
		MismatchIndices: indices,
		Mismatches:      mismatches,
	}, nil
}

// ParseSignedFraction 解析带符号二进制定点小数（如 "+0.1101"、"-0.1011"），返回 (符号位, 整数部分, 小数部分)。
func ParseSignedFraction(raw string) (int, string, string, error) {
	replacer := strings.NewReplacer(
		"_", "",
		" ", "",
		"−", "-",
		"–", "-",
		"—", "-",
		"－", "-",
		"＋", "+",
	)
	s := replacer.Replace(strings.TrimSpace(raw))
	signBit := 0
	if strings.HasPrefix(s, "+") {
		s = s[1:]
	} else if strings.HasPrefix(s, "-") {
		signBit = 1
		s = s[1:]
	}
	idx := strings.IndexByte(s, '.')
	if idx < 0 {
		return 0, "", "", fmt.Errorf("定点小数必须包含小数点：%q", raw)
	}
	intPart := s[:idx]
	fracPart := s[idx+1:]
	if intPart == "" {
		intPart = "0"
	}
	if fracPart == "" {
		return 0, "", "", fmt.Errorf("包含非法比特字符：%q", raw)
	}
	combined := intPart + fracPart
	for i := 0; i < len(combined); i++ {
		if combined[i] != '0' && combined[i] != '1' {
			return 0, "", "", fmt.Errorf("包含非法比特字符：%q", raw)
		}
	}
	if len(combined) > 64 {
		return 0, "", "", fmt.Errorf("二进制定点小数位宽超出 64 位安全上限：%d", len(combined))
	}
	return signBit, intPart, fracPart, nil
}

// ParsePureFraction 解析纯定点二进制小数（|真值| < 1），返回 (符号位, 小数部分)。
func ParsePureFraction(raw string) (int, string, error) {
	signBit, intPart, fracPart, err := ParseSignedFraction(raw)
	if err != nil {
		return 0, "", err
	}
	if intPart != "0" {
		return 0, "", fmt.Errorf("定点小数验算要求整数部分为 0（|真值| < 1）：%q", raw)
	}
	return signBit, fracPart, nil
}

// FormatCapacityLabel 将总位数格式化为 G/M/K位（仅在非零且能整除 1024^k 时使用），0 固定返回 "0位"。
func FormatCapacityLabel(totalBits int64) string {
	if totalBits == 0 {
		return "0位"
	}
	type unitDef struct {
		label   string
		divisor int64
	}
	units := []unitDef{
		{"G", 1024 * 1024 * 1024},
		{"M", 1024 * 1024},
		{"K", 1024},
	}
	for _, u := range units {
		if totalBits%u.divisor == 0 {
			return fmt.Sprintf("%d%s位", totalBits/u.divisor, u.label)
		}
	}
	return fmt.Sprintf("%d位", totalBits)
}

// AddBinaryMod 在模 2^width 下对两个二进制字符串求和，返回固定 width 位宽的结果。
func AddBinaryMod(aBits, bBits string, width int) (string, error) {
	if width <= 0 {
		return "", fmt.Errorf("非法二进制位宽：%d", width)
	}
	an, err := NormalizeBits(aBits)
	if err != nil {
		return "", err
	}
	bn, err := NormalizeBits(bBits)
	if err != nil {
		return "", err
	}
	aVal, ok := new(big.Int).SetString(an, 2)
	if !ok {
		return "", fmt.Errorf("非法二进制值：%q", aBits)
	}
	bVal, ok := new(big.Int).SetString(bn, 2)
	if !ok {
		return "", fmt.Errorf("非法二进制值：%q", bBits)
	}
	sum := new(big.Int).Add(aVal, bVal)
	mask := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), uint(width)), big.NewInt(1))
	sum.And(sum, mask)
	return formatBigBinary(sum, width), nil
}

// IntToTwos 将有符号整数转换为 width 位补码二进制字符串。
func IntToTwos(value int64, width int) string {
	if width <= 0 {
		return ""
	}
	v := big.NewInt(value)
	mask := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), uint(width)), big.NewInt(1))
	v.And(v, mask)
	return formatBigBinary(v, width)
}

func formatBigBinary(v *big.Int, width int) string {
	if width <= 0 {
		return ""
	}
	s := v.Text(2)
	if len(s) >= width {
		return s[len(s)-width:]
	}
	return strings.Repeat("0", width-len(s)) + s
}

// ParseCapacityToBits 将容量表达式（如 "148K位"、"148KBit"、"18.5KB"、"4K字" 或非负整数）换算为精确比特数。
// 拒绝负数输入与非整数浮点输入；按字换算时要求 wordSizeBits > 0。
func ParseCapacityToBits(value any, wordSizeBits int) (int64, error) {
	switch v := value.(type) {
	case bool:
		return 0, fmt.Errorf("非法容量值：%v", v)
	case int:
		if v < 0 {
			return 0, fmt.Errorf("容量值不能为负数：%d", v)
		}
		return int64(v), nil
	case int64:
		if v < 0 {
			return 0, fmt.Errorf("容量值不能为负数：%d", v)
		}
		return v, nil
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return 0, fmt.Errorf("非法容量值：%v", v)
		}
		if v < 0 {
			return 0, fmt.Errorf("容量值不能为负数：%v", v)
		}
		if math.Trunc(v) != v {
			return 0, fmt.Errorf("无单位容量数值不能包含小数：%v", v)
		}
		if v > float64(math.MaxInt64) {
			return 0, fmt.Errorf("容量数值超出 64 位整数上限：%v", v)
		}
		return int64(v), nil
	case json.Number:
		return parseSingleCapacityToken(v.String(), wordSizeBits)
	case string:
		raw := strings.TrimSpace(v)
		if raw == "" {
			return 0, fmt.Errorf("容量表达式不能为空")
		}
		if strings.HasPrefix(normalizeSignPrefix(raw), "-") {
			return 0, fmt.Errorf("容量值不能为负数：%q", v)
		}
		if bits, err := parseSingleCapacityToken(raw, wordSizeBits); err == nil {
			return bits, nil
		}
		// 支持等价多单位写法（如 "148K位 = 18.5KB"、"18.5KB (148K位)"、"18.5 KiB（148K 比特）"）
		candidates := splitCapacityCandidates(raw)
		for _, cand := range candidates {
			if strings.HasPrefix(normalizeSignPrefix(cand), "-") {
				return 0, fmt.Errorf("容量值不能为负数：%q", v)
			}
			if bits, err := parseSingleCapacityToken(cand, wordSizeBits); err == nil {
				return bits, nil
			}
		}
		return 0, fmt.Errorf("无法解析容量表达式：%q", v)
	default:
		return 0, fmt.Errorf("无法解析容量表达式：%v", value)
	}
}

func splitCapacityCandidates(raw string) []string {
	var out []string
	if strings.Contains(raw, "=") || strings.Contains(raw, "＝") {
		norm := strings.ReplaceAll(raw, "＝", "=")
		parts := strings.Split(norm, "=")
		for i := len(parts) - 1; i >= 0; i-- {
			if t := strings.TrimSpace(parts[i]); t != "" {
				out = append(out, t)
			}
		}
	}
	for _, m := range capParenRe.FindAllStringSubmatch(raw, -1) {
		if t := strings.TrimSpace(m[1]); t != "" {
			out = append(out, t)
		}
	}
	outside := strings.TrimSpace(capParenRe.ReplaceAllString(raw, " "))
	if outside != "" && outside != raw {
		out = append(out, outside)
	}
	return out
}

func parseSingleCapacityToken(raw string, wordSizeBits int) (int64, error) {
	text := normalizeSignPrefix(raw)
	text = strings.ReplaceAll(strings.ReplaceAll(text, ",", ""), " ", "")
	m := capacityRe.FindStringSubmatch(text)
	if m == nil {
		return 0, fmt.Errorf("无法解析容量表达式：%q", raw)
	}
	numStr, prefix, unit := m[1], m[2], m[3]
	if strings.HasPrefix(numStr, "-") {
		return 0, fmt.Errorf("容量值不能为负数：%q", raw)
	}
	rat, ok := new(big.Rat).SetString(numStr)
	if !ok {
		return 0, fmt.Errorf("无法解析容量表达式：%q", raw)
	}
	if rat.Sign() < 0 {
		return 0, fmt.Errorf("容量值不能为负数：%q", raw)
	}
	var mult int64 = 1
	switch strings.ToUpper(strings.TrimSuffix(strings.ToLower(prefix), "i")) {
	case "K":
		mult = 1024
	case "M":
		mult = 1024 * 1024
	case "G":
		mult = 1024 * 1024 * 1024
	}
	var unitBits int64 = 1
	lowerUnit := strings.ToLower(unit)
	switch {
	case unit == "B" || unit == "字节" || lowerUnit == "byte" || lowerUnit == "bytes":
		unitBits = 8
	case unit == "字" || lowerUnit == "word" || lowerUnit == "words":
		if wordSizeBits <= 0 {
			return 0, fmt.Errorf("按字换算容量时 wordSizeBits 必须为正整数，当前为 %d", wordSizeBits)
		}
		unitBits = int64(wordSizeBits)
	case unit == "" || unit == "b" || unit == "位" || unit == "比特" || lowerUnit == "bit" || lowerUnit == "bits":
		unitBits = 1
	}
	rat.Mul(rat, new(big.Rat).SetInt64(mult*unitBits))
	if !rat.IsInt() {
		return 0, fmt.Errorf("容量换算结果不是整数位：%q", raw)
	}
	if !rat.Num().IsInt64() {
		return 0, fmt.Errorf("容量换算结果超出 64 位整数上限：%q", raw)
	}
	return rat.Num().Int64(), nil
}
