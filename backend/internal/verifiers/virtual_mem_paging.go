package verifiers

import (
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
)

const (
	// VirtualMemPagingPluginID 是虚拟存储分页与 TLB 验算器的插件标识。
	VirtualMemPagingPluginID = "virtual_mem_paging"
	// VirtualMemPagingPluginName 是虚拟存储分页与 TLB 验算器的展示名称。
	VirtualMemPagingPluginName = "虚拟存储分页与TLB验算器"
)

// VirtualMemPagingRequest 保存虚拟存储分页地址结构、页表容量、虚实地址转换与 TLB 参数及学生作答。
type VirtualMemPagingRequest struct {
	// 虚拟地址位宽（位），如 32。
	VirtualAddrBits int `json:"virtual_addr_bits"`
	// 物理地址位宽（位），如 24 或 32。
	PhysicalAddrBits int `json:"physical_addr_bits"`
	// 页面大小（字节），如 4096（4KB），必须为 2 的整数次幂。
	PageSizeBytes int64 `json:"page_size_bytes"`
	// 页表项大小（字节），如 4。
	PTEBytes int64 `json:"pte_bytes"`
	PTESizeBytesAlias int64 `json:"pte_size_bytes,omitempty"`
	// 页表级数（1 为单级页表，>=2 为多级页表，默认 1）。
	PageTableLevels int `json:"page_table_levels,omitempty"`
	// 可选：多级页表各级页号位宽（从最高级到最末级，总和应等于 VPN 位宽）。
	LevelBits []int `json:"level_bits,omitempty"`
	// 可选：进程实际占用的连续有效页数（>0 时按实际占用页数计算最小多级页表项数）。
	ActivePages int64 `json:"active_pages,omitempty"`

	// 虚实地址转换参数（可选）
	VirtualAddrHex string `json:"virtual_addr_hex,omitempty"`
	MappedPFN      any    `json:"mapped_pfn,omitempty"`

	// TLB 与有效访问时间 EAT 参数（可选）
	TLBHitRate         *float64 `json:"tlb_hit_rate,omitempty"`
	TLBAccessNs        float64  `json:"tlb_access_ns,omitempty"`
	MemAccessNs        float64  `json:"mem_access_ns,omitempty"`
	TLBMode            string   `json:"tlb_mode,omitempty"` // "serial"（默认）或 "parallel"
	PageFaultRate      float64  `json:"page_fault_rate,omitempty"`
	PageFaultPenaltyNs float64  `json:"page_fault_penalty_ns,omitempty"`

	// 评分控制参数
	RequiredFields          []string `json:"required_fields,omitempty"`
	MaxScore                float64  `json:"max_score"`
	AllowCarryOverTolerance bool     `json:"allow_carry_over_tolerance"`

	// 学生作答字段
	StudentOffsetBits         any `json:"student_offset_bits,omitempty"`
	StudentVPNBits            any `json:"student_vpn_bits,omitempty"`
	StudentPFNBits            any `json:"student_pfn_bits,omitempty"`
	StudentPageTableEntries   any `json:"student_page_table_entries,omitempty"`
	StudentPageTableSizeBytes any `json:"student_page_table_size_bytes,omitempty"`
	StudentPageTableSizeStr   any `json:"student_page_table_size_str,omitempty"`
	StudentPAHex              any `json:"student_pa_hex,omitempty"`
	StudentEATNs              any `json:"student_eat_ns,omitempty"`
}

func defaultVirtualMemPagingRequest() VirtualMemPagingRequest {
	return VirtualMemPagingRequest{
		VirtualAddrBits:         32,
		PhysicalAddrBits:        24,
		PageSizeBytes:           4096,
		PTEBytes:                4,
		PageTableLevels:         1,
		TLBMode:                 "serial",
		MaxScore:                12.0,
		AllowCarryOverTolerance: true,
	}
}

// VirtualMemPagingReport 是虚拟存储分页与 TLB 验算器的标准输出报告。
type VirtualMemPagingReport struct {
	PluginID                  string               `json:"plugin_id"`
	PluginName                string               `json:"plugin_name"`
	Passed                    bool                 `json:"passed"`
	NeedsAttention            bool                 `json:"needs_attention"`
	AttentionReason           string               `json:"attention_reason"`
	TotalIndependentErrors    int                  `json:"total_independent_errors"`
	TotalCarryOverExemptions  int                  `json:"total_carry_over_exemptions"`
	TotalOCRUncertain         int                  `json:"total_ocr_uncertain"`
	TotalScore                float64              `json:"total_score"`
	SuggestedScore            float64              `json:"suggested_score"`
	MaxScore                  float64              `json:"max_score"`
	Summary                   string               `json:"summary"`
	ExpectedOffsetBits        int                  `json:"expected_offset_bits,omitempty"`
	ExpectedVPNBits           int                  `json:"expected_vpn_bits,omitempty"`
	ExpectedPFNBits           int                  `json:"expected_pfn_bits,omitempty"`
	ExpectedPageTableEntries  string               `json:"expected_page_table_entries,omitempty"`
	ExpectedPageTableSizeByte string               `json:"expected_page_table_size_bytes,omitempty"`
	ExpectedPAHex             string               `json:"expected_pa_hex,omitempty"`
	ExpectedEATNs             *float64             `json:"expected_eat_ns,omitempty"`
	Checks                    []WeightedFieldCheck `json:"checks"`
	ErrorTags                 []string             `json:"error_tags,omitempty"`
}

// parsePagingBigInt 解析分页验算中的非负大整数（支持整数、2^n 幂次表达式及带逗号/单位的数值）。
func parsePagingBigInt(v any) (*big.Int, string, bool, error) {
	if v == nil {
		return nil, "", true, nil
	}
	switch x := v.(type) {
	case bool:
		return nil, fmt.Sprintf("%v", x), false, fmt.Errorf("非法布尔数值：%v", x)
	case int:
		if x < 0 {
			return nil, strconv.Itoa(x), false, fmt.Errorf("不能为负数：%d", x)
		}
		return big.NewInt(int64(x)), strconv.Itoa(x), false, nil
	case int64:
		if x < 0 {
			return nil, strconv.FormatInt(x, 10), false, fmt.Errorf("不能为负数：%d", x)
		}
		return big.NewInt(x), strconv.FormatInt(x, 10), false, nil
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) || x < 0 || math.Floor(x) != x {
			return nil, formatFloatCompact(x), false, fmt.Errorf("非整数值：%v", x)
		}
		bi, _ := new(big.Float).SetFloat64(x).Int(nil)
		return bi, formatFloatCompact(x), false, nil
	case json.Number:
		return parsePagingBigInt(x.String())
	case string:
		raw := strings.TrimSpace(x)
		if raw == "" {
			return nil, "", true, nil
		}
		cleaned := strings.ReplaceAll(raw, ",", "")
		cleaned = strings.ReplaceAll(cleaned, " ", "")
		for _, suffix := range []string{"项", "个", "条", "entries", "entry"} {
			if strings.HasSuffix(strings.ToLower(cleaned), suffix) {
				cleaned = strings.TrimSpace(cleaned[:len(cleaned)-len(suffix)])
			}
		}
		// 支持 2^20 或 2^(20) 形式
		if strings.HasPrefix(cleaned, "2^") {
			expStr := strings.TrimPrefix(cleaned, "2^")
			expStr = strings.TrimPrefix(expStr, "(")
			expStr = strings.TrimSuffix(expStr, ")")
			expVal, err := strconv.Atoi(expStr)
			if err != nil || expVal < 0 || expVal > 128 {
				return nil, raw, false, fmt.Errorf("非法幂次表达式：%q", raw)
			}
			res := new(big.Int).Lsh(big.NewInt(1), uint(expVal))
			return res, raw, false, nil
		}
		// 支持 K / M / G 数量后缀（如 1M、1024K）
		upper := strings.ToUpper(cleaned)
		mulShift := uint(0)
		numPart := cleaned
		if strings.HasSuffix(upper, "K") {
			mulShift = 10
			numPart = cleaned[:len(cleaned)-1]
		} else if strings.HasSuffix(upper, "M") {
			mulShift = 20
			numPart = cleaned[:len(cleaned)-1]
		} else if strings.HasSuffix(upper, "G") {
			mulShift = 30
			numPart = cleaned[:len(cleaned)-1]
		}
		if mulShift > 0 {
			f, err := strconv.ParseFloat(numPart, 64)
			if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || f < 0 {
				return nil, raw, false, fmt.Errorf("无法解析数量：%q", raw)
			}
			scaled := f * math.Ldexp(1, int(mulShift))
			if math.Floor(scaled) != scaled {
				return nil, raw, false, fmt.Errorf("数量不是整数：%q", raw)
			}
			bi, _ := new(big.Float).SetFloat64(scaled).Int(nil)
			return bi, raw, false, nil
		}
		if bi, ok := new(big.Int).SetString(cleaned, 10); ok && bi.Sign() >= 0 {
			return bi, raw, false, nil
		}
		return nil, raw, false, fmt.Errorf("无法解析非负整数：%q", raw)
	default:
		return nil, fmt.Sprintf("%v", v), false, fmt.Errorf("不支持的数值类型：%T", v)
	}
}

// parsePagingSizeBytes 解析学生作答的页表容量（支持纯字节整数、2^n、或带 KB/MB/GB/B 单位的字符串）。
func parsePagingSizeBytes(v any) (*big.Int, string, bool, error) {
	if v == nil {
		return nil, "", true, nil
	}
	if s, ok := v.(string); ok {
		raw := strings.TrimSpace(s)
		if raw == "" {
			return nil, "", true, nil
		}
		// 先尝试纯大整数或 2^n（默认单位为字节）
		if bi, _, _, err := parsePagingBigInt(raw); err == nil {
			// 若含 K/M/G 但没有 B/字节，parsePagingBigInt 已按数量解析，这里仅在纯数字或 2^n 时直接返回
			upper := strings.ToUpper(strings.ReplaceAll(raw, " ", ""))
			if !strings.HasSuffix(upper, "K") && !strings.HasSuffix(upper, "M") && !strings.HasSuffix(upper, "G") {
				return bi, raw, false, nil
			}
		}
		// 使用公共容量解析器（支持 "4MB"、"4096KB"、"4MiB"、"4194304B"、"4M字节" 等）
		bits, err := ParseCapacityToBits(raw, 0)
		if err != nil {
			return nil, raw, false, err
		}
		if bits%8 != 0 {
			return nil, raw, false, fmt.Errorf("容量不是整字节：%q", raw)
		}
		return big.NewInt(bits / 8), raw, false, nil
	}
	return parsePagingBigInt(v)
}

// parsePagingHexUint64 解析分页虚实地址或页框号（默认按十六进制解析字符串，整数直接采用）。
func parsePagingHexUint64(v any) (uint64, string, bool, error) {
	if v == nil {
		return 0, "", true, nil
	}
	switch x := v.(type) {
	case bool:
		return 0, fmt.Sprintf("%v", x), false, fmt.Errorf("非法布尔地址：%v", x)
	case int:
		if x < 0 {
			return 0, strconv.Itoa(x), false, fmt.Errorf("地址不能为负数：%d", x)
		}
		return uint64(x), strconv.Itoa(x), false, nil
	case int64:
		if x < 0 {
			return 0, strconv.FormatInt(x, 10), false, fmt.Errorf("地址不能为负数：%d", x)
		}
		return uint64(x), strconv.FormatInt(x, 10), false, nil
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) || x < 0 || math.Floor(x) != x {
			return 0, formatFloatCompact(x), false, fmt.Errorf("非法地址数值：%v", x)
		}
		return uint64(x), formatFloatCompact(x), false, nil
	case json.Number:
		return parsePagingHexUint64(x.String())
	case string:
		raw := strings.TrimSpace(x)
		if raw == "" {
			return 0, "", true, nil
		}
		s := strings.ReplaceAll(raw, "_", "")
		s = strings.ReplaceAll(s, " ", "")
		lower := strings.ToLower(s)
		if strings.HasPrefix(lower, "0x") {
			u, err := strconv.ParseUint(lower[2:], 16, 64)
			return u, raw, false, err
		}
		if strings.HasSuffix(lower, "h") {
			u, err := strconv.ParseUint(lower[:len(lower)-1], 16, 64)
			return u, raw, false, err
		}
		u, err := strconv.ParseUint(lower, 16, 64)
		return u, raw, false, err
	default:
		return 0, fmt.Sprintf("%v", v), false, fmt.Errorf("不支持的地址类型：%T", v)
	}
}

// parsePagingFloatNs 解析学生作答的有效访问时间 EAT（支持 ns / μs / us / ms 单位自动换算为 ns）。
func parsePagingFloatNs(v any) (float64, string, bool, error) {
	return parsePipelineMetricWithKind(v, "time", 0)
}

// parseStrictIntField 解析位宽类非负整数字段（支持纯数字与"位"/"bit"/"bits"后缀）。
func parseStrictIntField(v any) (int, string, bool, error) {
	if v == nil {
		return 0, "", true, nil
	}
	switch x := v.(type) {
	case bool:
		return 0, fmt.Sprintf("%v", x), false, fmt.Errorf("非法布尔数值：%v", x)
	case int:
		if x < 0 {
			return 0, strconv.Itoa(x), false, fmt.Errorf("位宽不能为负数：%d", x)
		}
		return x, strconv.Itoa(x), false, nil
	case int64:
		if x < 0 {
			return 0, strconv.FormatInt(x, 10), false, fmt.Errorf("位宽不能为负数：%d", x)
		}
		return int(x), strconv.FormatInt(x, 10), false, nil
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) || x < 0 || math.Floor(x) != x {
			return 0, formatFloatCompact(x), false, fmt.Errorf("非整数位宽：%v", x)
		}
		return int(x), formatFloatCompact(x), false, nil
	case json.Number:
		return parseStrictIntField(x.String())
	case string:
		raw := strings.TrimSpace(x)
		if raw == "" {
			return 0, "", true, nil
		}
		cleaned := strings.ReplaceAll(raw, " ", "")
		lower := strings.ToLower(cleaned)
		for _, suffix := range []string{"bits", "bit", "位", "b"} {
			if strings.HasSuffix(lower, suffix) {
				cleaned = strings.TrimSpace(cleaned[:len(cleaned)-len(suffix)])
				lower = strings.ToLower(cleaned)
			}
		}
		val, err := strconv.Atoi(cleaned)
		if err != nil || val < 0 {
			return 0, raw, false, fmt.Errorf("无法解析位宽：%q", raw)
		}
		return val, raw, false, nil
	default:
		return 0, fmt.Sprintf("%v", v), false, fmt.Errorf("不支持的数值类型：%T", v)
	}
}

// exactLog2Int64 判断正整数 n 是否为 2 的整数次幂并返回其指数。
func exactLog2Int64(n int64) (int, bool) {
	if n <= 0 || (n&(n-1)) != 0 {
		return 0, false
	}
	bits := 0
	for n > 1 {
		n >>= 1
		bits++
	}
	return bits, true
}

// computePageTableEntries 根据 VPN 位宽、页表级数、各级位宽与有效页数计算总页表项数。
func computePageTableEntries(vpnBits int, levels int, levelBits []int, pageSizeBytes int64, pteBytes int64, activePages int64) (*big.Int, error) {
	if vpnBits <= 0 {
		return nil, fmt.Errorf("虚页号位宽必须大于 0：%d", vpnBits)
	}
	if levels <= 1 {
		return new(big.Int).Lsh(big.NewInt(1), uint(vpnBits)), nil
	}

	// 确定各级位宽
	effLevels := make([]int, 0, levels)
	if len(levelBits) > 0 {
		sum := 0
		for _, b := range levelBits {
			if b <= 0 {
				return nil, fmt.Errorf("多级页表各级位宽必须为正整数：%v", levelBits)
			}
			sum += b
			effLevels = append(effLevels, b)
		}
		if sum != vpnBits {
			return nil, fmt.Errorf("多级页表各级位宽之和(%d)与虚页号位宽(%d)不一致", sum, vpnBits)
		}
	} else {
		if pteBytes <= 0 || pageSizeBytes <= 0 || pageSizeBytes%pteBytes != 0 {
			return nil, fmt.Errorf("无法根据页面大小(%d)与页表项大小(%d)自动推导多级页表位宽", pageSizeBytes, pteBytes)
		}
		entriesPerPage := pageSizeBytes / pteBytes
		bitsPerLevel, ok := exactLog2Int64(entriesPerPage)
		if !ok || bitsPerLevel <= 0 {
			return nil, fmt.Errorf("每页可容纳页表项数(%d)不是 2 的整数次幂", entriesPerPage)
		}
		rem := vpnBits
		tail := make([]int, levels)
		for i := levels - 1; i >= 1; i-- {
			if rem <= bitsPerLevel {
				return nil, fmt.Errorf("虚页号位宽(%d)不足以划分 %d 级页表（每级 %d 位）", vpnBits, levels, bitsPerLevel)
			}
			tail[i] = bitsPerLevel
			rem -= bitsPerLevel
		}
		tail[0] = rem
		effLevels = tail
	}

	// 若指定了进程实际占用的连续有效页数，计算所需最小各级页表项总数
	if activePages > 0 {
		total := big.NewInt(0)
		// 顶级页表固定常驻 1 张表
		total.Add(total, new(big.Int).Lsh(big.NewInt(1), uint(effLevels[0])))
		// 统计下一级需要的页表张数：从最末级向上反推
		tablesAtLevel := make([]*big.Int, len(effLevels))
		need := big.NewInt(activePages)
		for i := len(effLevels) - 1; i >= 1; i-- {
			entriesInOneTable := new(big.Int).Lsh(big.NewInt(1), uint(effLevels[i]))
			// ceil(need / entriesInOneTable)
			numTables := new(big.Int).Add(need, new(big.Int).Sub(entriesInOneTable, big.NewInt(1)))
			numTables.Div(numTables, entriesInOneTable)
			if numTables.Sign() == 0 {
				numTables.SetInt64(1)
			}
			tablesAtLevel[i] = numTables
			need = numTables
		}
		for i := 1; i < len(effLevels); i++ {
			entriesInOneTable := new(big.Int).Lsh(big.NewInt(1), uint(effLevels[i]))
			total.Add(total, new(big.Int).Mul(tablesAtLevel[i], entriesInOneTable))
		}
		return total, nil
	}

	// 满配多级页表：sum_{k=0}^{L-1} 2^(sum_{j=0}^{k} effLevels[j])
	total := big.NewInt(0)
	cumBits := 0
	for _, b := range effLevels {
		cumBits += b
		total.Add(total, new(big.Int).Lsh(big.NewInt(1), uint(cumBits)))
	}
	return total, nil
}

// VerifyVirtualMemPaging 对虚拟存储分页地址结构、页表容量、虚实地址转换与 TLB 有效访问时间执行确定性验算。
func VerifyVirtualMemPaging(req VirtualMemPagingRequest) (VirtualMemPagingReport, error) {
	// 兼容前端与提取器别名字段
	if req.PTEBytes <= 0 && req.PTESizeBytesAlias > 0 {
		req.PTEBytes = req.PTESizeBytesAlias
	}
	if req.StudentPageTableSizeBytes == nil && req.StudentPageTableSizeStr != nil {
		req.StudentPageTableSizeBytes = req.StudentPageTableSizeStr
	}
	if req.MaxScore <= 0 {
		req.MaxScore = 12.0
	}
	if req.PageTableLevels <= 0 {
		req.PageTableLevels = 1
	}

	hasAddrStruct := req.VirtualAddrBits > 0 && req.PhysicalAddrBits > 0 && req.PageSizeBytes > 0
	hasTranslation := hasAddrStruct && strings.TrimSpace(req.VirtualAddrHex) != "" && req.MappedPFN != nil
	hasTLB := req.TLBHitRate != nil && req.MemAccessNs > 0

	if !hasAddrStruct && !hasTLB {
		return VirtualMemPagingReport{}, fmt.Errorf("参数不足：需至少提供分页地址参数（virtual_addr_bits/physical_addr_bits/page_size_bytes）或 TLB 参数（tlb_hit_rate/mem_access_ns）")
	}

	var (
		expOffsetBits       int
		expVPNBits          int
		expPFNBits          int
		expPageTableEntries *big.Int
		expPageTableBytes   *big.Int
		expPA               uint64
		expPAHex            string
		vaVal               uint64
		mappedPFNVal        uint64
		expEATNs            *float64
	)

	if hasAddrStruct {
		offBits, ok := exactLog2Int64(req.PageSizeBytes)
		if !ok {
			return VirtualMemPagingReport{}, fmt.Errorf("page_size_bytes 必须是 2 的正整数次幂：%d", req.PageSizeBytes)
		}
		expOffsetBits = offBits
		if req.VirtualAddrBits <= expOffsetBits {
			return VirtualMemPagingReport{}, fmt.Errorf("virtual_addr_bits(%d) 必须大于页内偏移位宽(%d)", req.VirtualAddrBits, expOffsetBits)
		}
		if req.PhysicalAddrBits <= expOffsetBits {
			return VirtualMemPagingReport{}, fmt.Errorf("physical_addr_bits(%d) 必须大于页内偏移位宽(%d)", req.PhysicalAddrBits, expOffsetBits)
		}
		expVPNBits = req.VirtualAddrBits - expOffsetBits
		expPFNBits = req.PhysicalAddrBits - expOffsetBits

		if req.PTEBytes > 0 {
			entries, err := computePageTableEntries(expVPNBits, req.PageTableLevels, req.LevelBits, req.PageSizeBytes, req.PTEBytes, req.ActivePages)
			if err != nil {
				return VirtualMemPagingReport{}, err
			}
			expPageTableEntries = entries
			expPageTableBytes = new(big.Int).Mul(entries, big.NewInt(req.PTEBytes))
		}
	}

	if hasTranslation {
		var err error
		vaVal, _, _, err = parsePagingHexUint64(req.VirtualAddrHex)
		if err != nil {
			return VirtualMemPagingReport{}, fmt.Errorf("virtual_addr_hex 解析失败：%w", err)
		}
		mappedPFNVal, _, _, err = parsePagingHexUint64(req.MappedPFN)
		if err != nil {
			return VirtualMemPagingReport{}, fmt.Errorf("mapped_pfn 解析失败：%w", err)
		}
		offsetMask := (uint64(1) << uint(expOffsetBits)) - 1
		expPA = (mappedPFNVal << uint(expOffsetBits)) | (vaVal & offsetMask)
		hexDigits := (req.PhysicalAddrBits + 3) / 4
		if hexDigits < 1 {
			hexDigits = 1
		}
		expPAHex = fmt.Sprintf("0x%0*X", hexDigits, expPA)
	}

	if hasTLB {
		h := *req.TLBHitRate
		if h < 0 || h > 1 {
			return VirtualMemPagingReport{}, fmt.Errorf("tlb_hit_rate 必须在 [0, 1] 范围内：%v", h)
		}
		if req.TLBAccessNs < 0 || req.MemAccessNs <= 0 {
			return VirtualMemPagingReport{}, fmt.Errorf("TLB 与访存时间参数非法：tlb=%v, mem=%v", req.TLBAccessNs, req.MemAccessNs)
		}
		if req.PageFaultRate < 0 || req.PageFaultRate > 1 || req.PageFaultPenaltyNs < 0 {
			return VirtualMemPagingReport{}, fmt.Errorf("缺页率或缺页代价参数非法：rate=%v, penalty=%v", req.PageFaultRate, req.PageFaultPenaltyNs)
		}
		mode := strings.ToLower(strings.TrimSpace(req.TLBMode))
		if mode == "" {
			mode = "serial"
		}
		levels := float64(req.PageTableLevels)
		var eat float64
		switch mode {
		case "serial", "串行":
			hitTime := req.TLBAccessNs + req.MemAccessNs
			missTime := req.TLBAccessNs + (levels+1)*req.MemAccessNs + req.PageFaultRate*req.PageFaultPenaltyNs
			eat = h*hitTime + (1.0-h)*missTime
		case "parallel", "并行":
			hitTime := req.TLBAccessNs + req.MemAccessNs
			firstLookup := math.Max(req.TLBAccessNs, req.MemAccessNs)
			missTime := firstLookup + levels*req.MemAccessNs + req.PageFaultRate*req.PageFaultPenaltyNs
			eat = h*hitTime + (1.0-h)*missTime
		default:
			return VirtualMemPagingReport{}, fmt.Errorf("不支持的 tlb_mode：%q（仅支持 serial 或 parallel）", req.TLBMode)
		}
		expEATNs = &eat
	}

	// 确定必答字段集合（固定基准分母，杜绝权重膨胀漏洞）
	reqSet := make(map[string]bool)
	if len(req.RequiredFields) > 0 {
		for _, f := range req.RequiredFields {
			reqSet[strings.ToLower(strings.TrimSpace(f))] = true
		}
	} else {
		if hasAddrStruct {
			reqSet["offset_bits"] = true
			reqSet["vpn_bits"] = true
			reqSet["pfn_bits"] = true
			if expPageTableEntries != nil {
				reqSet["page_table_entries"] = true
				reqSet["page_table_size_bytes"] = true
			}
		}
		if hasTranslation {
			reqSet["pa_hex"] = true
		}
		if hasTLB {
			reqSet["eat_ns"] = true
		}
	}

	activeOrder := []string{
		"offset_bits",
		"vpn_bits",
		"pfn_bits",
		"page_table_entries",
		"page_table_size_bytes",
		"pa_hex",
		"eat_ns",
	}
	baseWeights := map[string]float64{
		"offset_bits":           0.15,
		"vpn_bits":              0.15,
		"pfn_bits":              0.15,
		"page_table_entries":    0.15,
		"page_table_size_bytes": 0.15,
		"pa_hex":                0.15,
		"eat_ns":                0.15,
	}

	activeFields := make([]string, 0, len(activeOrder))
	totalWeight := 0.0
	for _, f := range activeOrder {
		if !reqSet[f] {
			continue
		}
		// 跳过题目本身未提供前置参数的字段
		switch f {
		case "offset_bits", "vpn_bits", "pfn_bits":
			if !hasAddrStruct {
				continue
			}
		case "page_table_entries", "page_table_size_bytes":
			if expPageTableEntries == nil {
				continue
			}
		case "pa_hex":
			if !hasTranslation {
				continue
			}
		case "eat_ns":
			if expEATNs == nil {
				continue
			}
		}
		activeFields = append(activeFields, f)
		totalWeight += baseWeights[f]
	}
	if len(activeFields) == 0 || totalWeight <= 0 {
		return VirtualMemPagingReport{}, fmt.Errorf("未匹配到任何有效必答校验字段")
	}

	checks := make([]WeightedFieldCheck, 0, len(activeFields))
	errorTags := make([]string, 0)
	independentErrors := 0
	carryExemptions := 0
	ocrUncertainCount := 0
	earnedScore := 0.0

	// 记录学生的中间量用于下游连带容错推导
	effOffsetBits := expOffsetBits
	offsetErrored := false
	effVPNBits := expVPNBits
	vpnErrored := false
	var stuEntriesVal *big.Int
	entriesErrored := false

	for _, field := range activeFields {
		w := req.MaxScore * (baseWeights[field] / totalWeight)
		switch field {
		case "offset_bits":
			expStr := strconv.Itoa(expOffsetBits)
			val, raw, empty, err := parseStrictIntField(req.StudentOffsetBits)
			if empty {
				independentErrors++
				errorTags = append(errorTags, "page_offset_error")
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        field,
						Status:           StatusMissing,
						ExpectedStandard: strPtr(expStr),
						Deducted:         true,
						Message:          fmt.Sprintf("未作答页内偏移位宽（标准应为 %d 位）。", expOffsetBits),
					},
					WeightPoints: w,
					EarnedPoints: 0,
				})
				continue
			}
			if err != nil {
				ocrUncertainCount++
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        field,
						Status:           StatusOCRUncertain,
						ExpectedStandard: strPtr(expStr),
						Actual:           strPtr(raw),
						Deducted:         false,
						Message:          fmt.Sprintf("页内偏移位宽作答 %q 无法解析（疑似 OCR 噪声），暂不扣分并转人工复核。", raw),
					},
					WeightPoints: w,
					EarnedPoints: w,
				})
				continue
			}
			if val == expOffsetBits {
				earnedScore += w
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        field,
						Status:           StatusExactMatch,
						ExpectedStandard: strPtr(expStr),
						Actual:           strPtr(raw),
						Deducted:         false,
						Message:          fmt.Sprintf("页内偏移位宽正确（%d 位）。", expOffsetBits),
					},
					WeightPoints: w,
					EarnedPoints: w,
				})
			} else {
				independentErrors++
				offsetErrored = true
				if val > 0 && val < req.VirtualAddrBits && val < req.PhysicalAddrBits {
					effOffsetBits = val
					effVPNBits = req.VirtualAddrBits - val
				}
				errorTags = append(errorTags, "page_offset_error")
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        field,
						Status:           StatusIndependentError,
						ExpectedStandard: strPtr(expStr),
						Actual:           strPtr(raw),
						Deducted:         true,
						Message:          fmt.Sprintf("页内偏移位宽错误：标准为 %d 位（log2(%d)），学生答 %d 位。", expOffsetBits, req.PageSizeBytes, val),
					},
					WeightPoints: w,
					EarnedPoints: 0,
				})
			}

		case "vpn_bits":
			expStr := strconv.Itoa(expVPNBits)
			val, raw, empty, err := parseStrictIntField(req.StudentVPNBits)
			if empty {
				independentErrors++
				errorTags = append(errorTags, "vpn_bits_error")
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        field,
						Status:           StatusMissing,
						ExpectedStandard: strPtr(expStr),
						Deducted:         true,
						Message:          fmt.Sprintf("未作答虚页号位宽（标准应为 %d 位）。", expVPNBits),
					},
					WeightPoints: w,
					EarnedPoints: 0,
				})
				continue
			}
			if err != nil {
				ocrUncertainCount++
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        field,
						Status:           StatusOCRUncertain,
						ExpectedStandard: strPtr(expStr),
						Actual:           strPtr(raw),
						Deducted:         false,
						Message:          fmt.Sprintf("虚页号位宽作答 %q 无法解析（疑似 OCR 噪声），暂不扣分并转人工复核。", raw),
					},
					WeightPoints: w,
					EarnedPoints: w,
				})
				continue
			}
			carryVPN := req.VirtualAddrBits - effOffsetBits
			if val == expVPNBits {
				earnedScore += w
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        field,
						Status:           StatusExactMatch,
						ExpectedStandard: strPtr(expStr),
						Actual:           strPtr(raw),
						Deducted:         false,
						Message:          fmt.Sprintf("虚页号位宽正确（%d 位）。", expVPNBits),
					},
					WeightPoints: w,
					EarnedPoints: w,
				})
			} else if req.AllowCarryOverTolerance && offsetErrored && val == carryVPN {
				carryExemptions++
				earnedScore += w
				effVPNBits = val
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:         field,
						Status:            StatusCarryOverExempt,
						ExpectedStandard:  strPtr(expStr),
						ExpectedCarryOver: strPtr(strconv.Itoa(carryVPN)),
						Actual:            strPtr(raw),
						Deducted:          false,
						Message:           fmt.Sprintf("虚页号位宽按学生页内偏移（%d 位）连带推导为 %d 位，触发连带免扣。", effOffsetBits, carryVPN),
					},
					WeightPoints: w,
					EarnedPoints: w,
				})
			} else {
				independentErrors++
				vpnErrored = true
				if val > 0 && val < req.VirtualAddrBits {
					effVPNBits = val
				}
				errorTags = append(errorTags, "vpn_bits_error")
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        field,
						Status:           StatusIndependentError,
						ExpectedStandard: strPtr(expStr),
						Actual:           strPtr(raw),
						Deducted:         true,
						Message:          fmt.Sprintf("虚页号位宽错误：标准为 %d 位（%d - %d），学生答 %d 位。", expVPNBits, req.VirtualAddrBits, expOffsetBits, val),
					},
					WeightPoints: w,
					EarnedPoints: 0,
				})
			}

		case "pfn_bits":
			expStr := strconv.Itoa(expPFNBits)
			val, raw, empty, err := parseStrictIntField(req.StudentPFNBits)
			if empty {
				independentErrors++
				errorTags = append(errorTags, "pfn_bits_error")
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        field,
						Status:           StatusMissing,
						ExpectedStandard: strPtr(expStr),
						Deducted:         true,
						Message:          fmt.Sprintf("未作答实页号位宽（标准应为 %d 位）。", expPFNBits),
					},
					WeightPoints: w,
					EarnedPoints: 0,
				})
				continue
			}
			if err != nil {
				ocrUncertainCount++
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        field,
						Status:           StatusOCRUncertain,
						ExpectedStandard: strPtr(expStr),
						Actual:           strPtr(raw),
						Deducted:         false,
						Message:          fmt.Sprintf("实页号位宽作答 %q 无法解析（疑似 OCR 噪声），暂不扣分并转人工复核。", raw),
					},
					WeightPoints: w,
					EarnedPoints: w,
				})
				continue
			}
			carryPFN := req.PhysicalAddrBits - effOffsetBits
			if val == expPFNBits {
				earnedScore += w
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        field,
						Status:           StatusExactMatch,
						ExpectedStandard: strPtr(expStr),
						Actual:           strPtr(raw),
						Deducted:         false,
						Message:          fmt.Sprintf("实页号位宽正确（%d 位）。", expPFNBits),
					},
					WeightPoints: w,
					EarnedPoints: w,
				})
			} else if req.AllowCarryOverTolerance && offsetErrored && val == carryPFN {
				carryExemptions++
				earnedScore += w
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:         field,
						Status:            StatusCarryOverExempt,
						ExpectedStandard:  strPtr(expStr),
						ExpectedCarryOver: strPtr(strconv.Itoa(carryPFN)),
						Actual:            strPtr(raw),
						Deducted:          false,
						Message:           fmt.Sprintf("实页号位宽按学生页内偏移（%d 位）连带推导为 %d 位，触发连带免扣。", effOffsetBits, carryPFN),
					},
					WeightPoints: w,
					EarnedPoints: w,
				})
			} else {
				independentErrors++
				errorTags = append(errorTags, "pfn_bits_error")
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        field,
						Status:           StatusIndependentError,
						ExpectedStandard: strPtr(expStr),
						Actual:           strPtr(raw),
						Deducted:         true,
						Message:          fmt.Sprintf("实页号位宽错误：标准为 %d 位（%d - %d），学生答 %d 位。", expPFNBits, req.PhysicalAddrBits, expOffsetBits, val),
					},
					WeightPoints: w,
					EarnedPoints: 0,
				})
			}

		case "page_table_entries":
			expStr := expPageTableEntries.String()
			val, raw, empty, err := parsePagingBigInt(req.StudentPageTableEntries)
			if empty {
				independentErrors++
				errorTags = append(errorTags, "page_table_entries_error")
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        field,
						Status:           StatusMissing,
						ExpectedStandard: strPtr(expStr),
						Deducted:         true,
						Message:          fmt.Sprintf("未作答页表项数（标准应为 %s 项）。", expStr),
					},
					WeightPoints: w,
					EarnedPoints: 0,
				})
				continue
			}
			if err != nil {
				ocrUncertainCount++
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        field,
						Status:           StatusOCRUncertain,
						ExpectedStandard: strPtr(expStr),
						Actual:           strPtr(raw),
						Deducted:         false,
						Message:          fmt.Sprintf("页表项数作答 %q 无法解析（疑似 OCR 噪声），暂不扣分并转人工复核。", raw),
					},
					WeightPoints: w,
					EarnedPoints: w,
				})
				continue
			}
			stuEntriesVal = val
			var carryEntries *big.Int
			if req.AllowCarryOverTolerance && (offsetErrored || vpnErrored) && effVPNBits != expVPNBits && effVPNBits > 0 {
				if req.PageTableLevels <= 1 {
					carryEntries = new(big.Int).Lsh(big.NewInt(1), uint(effVPNBits))
				} else if ce, cerr := computePageTableEntries(effVPNBits, req.PageTableLevels, nil, int64(1)<<uint(effOffsetBits), req.PTEBytes, req.ActivePages); cerr == nil {
					carryEntries = ce
				}
			}
			if val.Cmp(expPageTableEntries) == 0 {
				earnedScore += w
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        field,
						Status:           StatusExactMatch,
						ExpectedStandard: strPtr(expStr),
						Actual:           strPtr(raw),
						Deducted:         false,
						Message:          fmt.Sprintf("页表项数正确（%s 项）。", expStr),
					},
					WeightPoints: w,
					EarnedPoints: w,
				})
			} else if carryEntries != nil && val.Cmp(carryEntries) == 0 {
				carryExemptions++
				earnedScore += w
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:         field,
						Status:            StatusCarryOverExempt,
						ExpectedStandard:  strPtr(expStr),
						ExpectedCarryOver: strPtr(carryEntries.String()),
						Actual:            strPtr(raw),
						Deducted:          false,
						Message:           fmt.Sprintf("页表项数按学生虚页号位宽（%d 位）连带推导为 %s 项，触发连带免扣。", effVPNBits, carryEntries.String()),
					},
					WeightPoints: w,
					EarnedPoints: w,
				})
			} else {
				independentErrors++
				entriesErrored = true
				errorTags = append(errorTags, "page_table_entries_error")
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        field,
						Status:           StatusIndependentError,
						ExpectedStandard: strPtr(expStr),
						Actual:           strPtr(raw),
						Deducted:         true,
						Message:          fmt.Sprintf("页表项数错误：标准为 %s 项，学生答 %s 项。", expStr, val.String()),
					},
					WeightPoints: w,
					EarnedPoints: 0,
				})
			}

		case "page_table_size_bytes":
			expStr := expPageTableBytes.String()
			val, raw, empty, err := parsePagingSizeBytes(req.StudentPageTableSizeBytes)
			if empty {
				independentErrors++
				errorTags = append(errorTags, "page_table_size_bytes_error")
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        field,
						Status:           StatusMissing,
						ExpectedStandard: strPtr(expStr),
						Deducted:         true,
						Message:          fmt.Sprintf("未作答页表总容量（标准应为 %s 字节）。", expStr),
					},
					WeightPoints: w,
					EarnedPoints: 0,
				})
				continue
			}
			if err != nil {
				ocrUncertainCount++
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        field,
						Status:           StatusOCRUncertain,
						ExpectedStandard: strPtr(expStr),
						Actual:           strPtr(raw),
						Deducted:         false,
						Message:          fmt.Sprintf("页表总容量作答 %q 无法解析（疑似 OCR 噪声），暂不扣分并转人工复核。", raw),
					},
					WeightPoints: w,
					EarnedPoints: w,
				})
				continue
			}
			var carryBytes *big.Int
			if req.AllowCarryOverTolerance {
				if stuEntriesVal != nil && (entriesErrored || offsetErrored || vpnErrored) && stuEntriesVal.Cmp(expPageTableEntries) != 0 {
					carryBytes = new(big.Int).Mul(stuEntriesVal, big.NewInt(req.PTEBytes))
				} else if (offsetErrored || vpnErrored) && effVPNBits != expVPNBits && effVPNBits > 0 {
					if req.PageTableLevels <= 1 {
						ce := new(big.Int).Lsh(big.NewInt(1), uint(effVPNBits))
						carryBytes = new(big.Int).Mul(ce, big.NewInt(req.PTEBytes))
					} else if ce, cerr := computePageTableEntries(effVPNBits, req.PageTableLevels, nil, int64(1)<<uint(effOffsetBits), req.PTEBytes, req.ActivePages); cerr == nil {
						carryBytes = new(big.Int).Mul(ce, big.NewInt(req.PTEBytes))
					}
				}
			}
			if val.Cmp(expPageTableBytes) == 0 {
				earnedScore += w
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        field,
						Status:           StatusExactMatch,
						ExpectedStandard: strPtr(expStr),
						Actual:           strPtr(raw),
						Deducted:         false,
						Message:          fmt.Sprintf("页表总容量正确（%s 字节）。", expStr),
					},
					WeightPoints: w,
					EarnedPoints: w,
				})
			} else if carryBytes != nil && val.Cmp(carryBytes) == 0 {
				carryExemptions++
				earnedScore += w
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:         field,
						Status:            StatusCarryOverExempt,
						ExpectedStandard:  strPtr(expStr),
						ExpectedCarryOver: strPtr(carryBytes.String()),
						Actual:            strPtr(raw),
						Deducted:          false,
						Message:           fmt.Sprintf("页表总容量按学生前置推导页表项数连带计算为 %s 字节，触发连带免扣。", carryBytes.String()),
					},
					WeightPoints: w,
					EarnedPoints: w,
				})
			} else {
				independentErrors++
				errorTags = append(errorTags, "page_table_size_bytes_error")
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        field,
						Status:           StatusIndependentError,
						ExpectedStandard: strPtr(expStr),
						Actual:           strPtr(raw),
						Deducted:         true,
						Message:          fmt.Sprintf("页表总容量错误：标准为 %s 字节，学生答 %s 字节。", expStr, val.String()),
					},
					WeightPoints: w,
					EarnedPoints: 0,
				})
			}

		case "pa_hex":
			val, raw, empty, err := parsePagingHexUint64(req.StudentPAHex)
			if empty {
				independentErrors++
				errorTags = append(errorTags, "pa_hex_error")
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        field,
						Status:           StatusMissing,
						ExpectedStandard: strPtr(expPAHex),
						Deducted:         true,
						Message:          fmt.Sprintf("未作答转换后的物理地址（标准应为 %s）。", expPAHex),
					},
					WeightPoints: w,
					EarnedPoints: 0,
				})
				continue
			}
			if err != nil {
				ocrUncertainCount++
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        field,
						Status:           StatusOCRUncertain,
						ExpectedStandard: strPtr(expPAHex),
						Actual:           strPtr(raw),
						Deducted:         false,
						Message:          fmt.Sprintf("物理地址作答 %q 无法解析（疑似 OCR 噪声），暂不扣分并转人工复核。", raw),
					},
					WeightPoints: w,
					EarnedPoints: w,
				})
				continue
			}
			carryMask := (uint64(1) << uint(effOffsetBits)) - 1
			carryPA := (mappedPFNVal << uint(effOffsetBits)) | (vaVal & carryMask)
			hexDigits := (req.PhysicalAddrBits + 3) / 4
			if hexDigits < 1 {
				hexDigits = 1
			}
			carryPAHex := fmt.Sprintf("0x%0*X", hexDigits, carryPA)
			if val == expPA {
				earnedScore += w
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        field,
						Status:           StatusExactMatch,
						ExpectedStandard: strPtr(expPAHex),
						Actual:           strPtr(raw),
						Deducted:         false,
						Message:          fmt.Sprintf("虚实地址转换正确（物理地址 %s）。", expPAHex),
					},
					WeightPoints: w,
					EarnedPoints: w,
				})
			} else if req.AllowCarryOverTolerance && offsetErrored && val == carryPA {
				carryExemptions++
				earnedScore += w
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:         field,
						Status:            StatusCarryOverExempt,
						ExpectedStandard:  strPtr(expPAHex),
						ExpectedCarryOver: strPtr(carryPAHex),
						Actual:            strPtr(raw),
						Deducted:          false,
						Message:           fmt.Sprintf("物理地址按学生页内偏移（%d 位）连带拼接为 %s，触发连带免扣。", effOffsetBits, carryPAHex),
					},
					WeightPoints: w,
					EarnedPoints: w,
				})
			} else {
				independentErrors++
				errorTags = append(errorTags, "pa_hex_error")
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        field,
						Status:           StatusIndependentError,
						ExpectedStandard: strPtr(expPAHex),
						Actual:           strPtr(raw),
						Deducted:         true,
						Message:          fmt.Sprintf("物理地址转换错误：标准为 %s，学生答 0x%X。", expPAHex, val),
					},
					WeightPoints: w,
					EarnedPoints: 0,
				})
			}

		case "eat_ns":
			expVal := *expEATNs
			expStr := formatFloatCompact(math.Round(expVal*10000) / 10000)
			val, raw, empty, err := parsePagingFloatNs(req.StudentEATNs)
			if empty {
				independentErrors++
				errorTags = append(errorTags, "eat_ns_error")
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        field,
						Status:           StatusMissing,
						ExpectedStandard: strPtr(expStr),
						Deducted:         true,
						Message:          fmt.Sprintf("未作答有效访问时间 EAT（标准应为 %s ns）。", expStr),
					},
					WeightPoints: w,
					EarnedPoints: 0,
				})
				continue
			}
			if err != nil {
				ocrUncertainCount++
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        field,
						Status:           StatusOCRUncertain,
						ExpectedStandard: strPtr(expStr),
						Actual:           strPtr(raw),
						Deducted:         false,
						Message:          fmt.Sprintf("有效访问时间作答 %q 无法解析（疑似 OCR 噪声），暂不扣分并转人工复核。", raw),
					},
					WeightPoints: w,
					EarnedPoints: w,
				})
				continue
			}
			if withinPipelineTol(expVal, val) {
				earnedScore += w
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        field,
						Status:           StatusExactMatch,
						ExpectedStandard: strPtr(expStr),
						Actual:           strPtr(raw),
						Deducted:         false,
						Message:          fmt.Sprintf("有效访问时间 EAT 正确（%s ns）。", expStr),
					},
					WeightPoints: w,
					EarnedPoints: w,
				})
			} else {
				independentErrors++
				errorTags = append(errorTags, "eat_ns_error")
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        field,
						Status:           StatusIndependentError,
						ExpectedStandard: strPtr(expStr),
						Actual:           strPtr(raw),
						Deducted:         true,
						Message:          fmt.Sprintf("有效访问时间 EAT 错误：标准为 %s ns，学生答 %s ns。", expStr, formatFloatCompact(val)),
					},
					WeightPoints: w,
					EarnedPoints: 0,
				})
			}
		}
	}

	suggested := round1(earnedScore)
	if suggested < 0 {
		suggested = 0
	}
	if suggested > req.MaxScore {
		suggested = req.MaxScore
	}

	needsAttention := ocrUncertainCount > 0 || carryExemptions > 0
	attentionReasons := make([]string, 0, 2)
	if ocrUncertainCount > 0 {
		attentionReasons = append(attentionReasons, fmt.Sprintf("存在 %d 处 OCR 存疑作答待人工复核", ocrUncertainCount))
	}
	if carryExemptions > 0 {
		attentionReasons = append(attentionReasons, fmt.Sprintf("触发 %d 处连带免扣", carryExemptions))
	}

	normTags := NormalizeErrorTags(errorTags)
	passed := independentErrors == 0 && ocrUncertainCount == 0

	summary := fmt.Sprintf(
		"虚拟存储分页验算完成：共核验 %d 项，独立错误 %d 处，连带免扣 %d 处，OCR 存疑 %d 处，建议得分 %.1f / %.1f。",
		len(checks), independentErrors, carryExemptions, ocrUncertainCount, suggested, req.MaxScore,
	)

	report := VirtualMemPagingReport{
		PluginID:                 VirtualMemPagingPluginID,
		PluginName:               VirtualMemPagingPluginName,
		Passed:                   passed,
		NeedsAttention:           needsAttention,
		AttentionReason:          strings.Join(attentionReasons, "；"),
		TotalIndependentErrors:   independentErrors,
		TotalCarryOverExemptions: carryExemptions,
		TotalOCRUncertain:        ocrUncertainCount,
		TotalScore:               req.MaxScore,
		SuggestedScore:           suggested,
		MaxScore:                 req.MaxScore,
		Summary:                  summary,
		ExpectedOffsetBits:       expOffsetBits,
		ExpectedVPNBits:          expVPNBits,
		ExpectedPFNBits:          expPFNBits,
		ExpectedPAHex:            expPAHex,
		ExpectedEATNs:            expEATNs,
		Checks:                   checks,
		ErrorTags:                normTags,
	}
	if expPageTableEntries != nil {
		report.ExpectedPageTableEntries = expPageTableEntries.String()
	}
	if expPageTableBytes != nil {
		report.ExpectedPageTableSizeByte = expPageTableBytes.String()
	}
	return report, nil
}
