package verifiers

import (
	"fmt"
	"math"
	"math/big"
	"regexp"
	"strconv"
	"strings"
)

// FieldStatus represents the deterministic verification status of a field or step.
type FieldStatus string

const (
	StatusExactMatch       FieldStatus = "exact_match"
	StatusCarryOverExempt  FieldStatus = "carry_over_exempt"
	StatusIndependentError FieldStatus = "independent_error"
	StatusMissing          FieldStatus = "missing"
	// StatusOCRUncertain 表示该行/字段 OCR 未识别到，无法判断是学生漏写还是转写丢失：
	// 不扣分，但必须转人工确认。
	StatusOCRUncertain FieldStatus = "ocr_uncertain"
)

// BitMismatchDetail records a single 0-based bit mismatch.
type BitMismatchDetail struct {
	Index       int    `json:"index"`
	ExpectedBit string `json:"expected_bit"`
	ActualBit   string `json:"actual_bit"`
}

// BitDiffResult holds the bit-by-bit comparison of two binary strings.
type BitDiffResult struct {
	Expected        string              `json:"expected"`
	Actual          string              `json:"actual"`
	IsExactMatch    bool                `json:"is_exact_match"`
	MismatchIndices []int               `json:"mismatch_indices"`
	Mismatches      []BitMismatchDetail `json:"mismatches"`
}

// FieldCheckResult holds the verification outcome for a single named field.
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
	bitNoiseRe    = regexp.MustCompile(`[\s._,]`)
	capacityRe    = regexp.MustCompile(`^(\d+(?:\.\d+)?)([KkMmGg]i?)?(字节|Bytes|Byte|bytes|byte|B|比特|位|bits|bit|b|字|words|word)?$`)
	capParenRe    = regexp.MustCompile(`[（(]([^（）()]+)[）)]`)
	signNormRepl  = strings.NewReplacer("−", "-", "–", "-", "—", "-", "－", "-", "＋", "+")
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

// NormalizeBits strips whitespace, dots, underscores, and commas, and ensures only '0'/'1' remain.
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

// DiffBits compares two binary strings bit by bit and returns all 0-based mismatch indices.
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

// ParseSignedFraction parses a fixed-point binary fraction (e.g. "+0.1101", "-0.1011")
// and returns (signBit, intPart, fracPart).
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

// ParsePureFraction parses a pure fixed-point binary fraction (|value| < 1) and returns (signBit, fracPart).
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

// FormatCapacityLabel formats totalBits as G/M/K位 only when evenly divisible by 1024^k, else "<n>位".
func FormatCapacityLabel(totalBits int64) string {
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

// AddBinaryMod adds two binary strings modulo 2^width and returns a width-bit binary string.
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

// IntToTwos converts a signed integer to a width-bit two's-complement binary string.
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

// ParseCapacityToBits converts a capacity expression (e.g. "148K位", "18.5KB", "4K字", or number) to exact bits.
func ParseCapacityToBits(value any, wordSizeBits int) (int64, error) {
	switch v := value.(type) {
	case bool:
		return 0, fmt.Errorf("非法容量值：%v", v)
	case int:
		return int64(v), nil
	case int64:
		return v, nil
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return 0, fmt.Errorf("非法容量值：%v", v)
		}
		return int64(v), nil
	case string:
		raw := strings.TrimSpace(v)
		if bits, err := parseSingleCapacityToken(raw, wordSizeBits); err == nil {
			return bits, nil
		}
		// 支持等价多单位写法（如 "148K位 = 18.5KB"、"18.5KB (148K位)"、"18.5 KiB（148K 比特）"）
		candidates := splitCapacityCandidates(raw)
		for _, cand := range candidates {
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
	text := strings.ReplaceAll(strings.ReplaceAll(strings.TrimSpace(raw), ",", ""), " ", "")
	m := capacityRe.FindStringSubmatch(text)
	if m == nil {
		return 0, fmt.Errorf("无法解析容量表达式：%q", raw)
	}
	numStr, prefix, unit := m[1], m[2], m[3]
	rat, ok := new(big.Rat).SetString(numStr)
	if !ok {
		return 0, fmt.Errorf("无法解析容量表达式：%q", raw)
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
	switch unit {
	case "B", "字节", "Byte", "Bytes", "byte", "bytes":
		unitBits = 8
	case "字", "word", "words":
		unitBits = int64(wordSizeBits)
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
