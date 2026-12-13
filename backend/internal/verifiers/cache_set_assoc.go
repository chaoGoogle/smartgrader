package verifiers

import (
	"encoding/json"
	"fmt"
	"math"
	"math/bits"
	"strconv"
	"strings"
)

const (
	// CacheSetAssocPluginID 是 Cache 组相联 / 全相联验算器的插件标识。
	CacheSetAssocPluginID = "cache_set_assoc"
	// CacheSetAssocPluginName 是 Cache 组相联 / 全相联验算器的展示名称。
	CacheSetAssocPluginName = "Cache 组相联 / 全相联结构与访存命中率验算器"
)

// CacheSetAssocRequest 保存 k 路组相联或全相联 Cache 题目参数与学生作答字段。
type CacheSetAssocRequest struct {
	MainMemAddrBits         int      `json:"main_mem_addr_bits"`
	WordSizeBits            int      `json:"word_size_bits"`
	AddressingMode          string   `json:"addressing_mode,omitempty"`
	BlockSizeBytes          int      `json:"block_size_bytes,omitempty"`
	WordsPerBlock           int      `json:"words_per_block,omitempty"`
	CacheDataBytes          int      `json:"cache_data_bytes,omitempty"`
	CacheLines              int      `json:"cache_lines,omitempty"`
	Ways                    int      `json:"ways"`
	WriteBack               bool     `json:"write_back"`
	ReplacementPolicy       string   `json:"replacement_policy,omitempty"`
	LRUBitsPerLine          *int     `json:"lru_bits_per_line,omitempty"`
	AccessSequence          []any    `json:"access_sequence,omitempty"`
	RequiredFields          []string `json:"required_fields,omitempty"`
	MaxScore                float64  `json:"max_score"`
	AllowCarryOverTolerance bool     `json:"allow_carry_over_tolerance"`
	StudentTagBits          *int     `json:"student_tag_bits,omitempty"`
	StudentSetIndexBits     *int     `json:"student_set_index_bits,omitempty"`
	StudentOffsetBits       *int     `json:"student_offset_bits,omitempty"`
	StudentTagEntryBits     *int     `json:"student_tag_entry_bits,omitempty"`
	StudentTotalCapacity    any      `json:"student_total_capacity,omitempty"`
	StudentHitCount         *int     `json:"student_hit_count,omitempty"`
	StudentHitRate          any      `json:"student_hit_rate,omitempty"`
}

// UnmarshalJSON 向后兼容旧前端参数别名（block_bytes -> block_size_bytes，cache_bytes -> cache_data_bytes）。
func (r *CacheSetAssocRequest) UnmarshalJSON(data []byte) error {
	type alias CacheSetAssocRequest
	aux := struct {
		*alias
		BlockBytesAlias *int `json:"block_bytes,omitempty"`
		CacheBytesAlias *int `json:"cache_bytes,omitempty"`
	}{
		alias: (*alias)(r),
	}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	if r.BlockSizeBytes == 0 && aux.BlockBytesAlias != nil {
		r.BlockSizeBytes = *aux.BlockBytesAlias
	}
	if r.CacheDataBytes == 0 && aux.CacheBytesAlias != nil {
		r.CacheDataBytes = *aux.CacheBytesAlias
	}
	return nil
}

func defaultCacheSetAssocRequest() CacheSetAssocRequest {
	return CacheSetAssocRequest{
		MainMemAddrBits:         32,
		WordSizeBits:            32,
		AddressingMode:          "byte",
		Ways:                    2,
		WriteBack:               true,
		ReplacementPolicy:       "lru",
		MaxScore:                20.0,
		AllowCarryOverTolerance: true,
	}
}

// CacheSetAssocReport 是 Cache 组相联 / 全相联验算器的统一报告结构。
type CacheSetAssocReport struct {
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
	ExpectedTagBits           int                  `json:"expected_tag_bits"`
	ExpectedSetIndexBits      int                  `json:"expected_set_index_bits"`
	ExpectedOffsetBits        int                  `json:"expected_offset_bits"`
	ExpectedTagEntryBits      int                  `json:"expected_tag_entry_bits"`
	ExpectedTotalCapacityBits int64                `json:"expected_total_capacity_bits"`
	ExpectedHits              int                  `json:"expected_hits"`
	ExpectedHitRate           float64              `json:"expected_hit_rate"`
	Checks                    []WeightedFieldCheck `json:"checks"`
	ErrorTags                 []string             `json:"error_tags,omitempty"`
}

// detectHexSequence 预扫描访存地址序列：若任意字符串元素包含 0x/H、十六进制字母 A~F 或定宽前导零（如 "0010"），
// 则整条序列统一按十六进制解析，避免 ["0010", "001A"] 中 "0010" 被误解析为十进制 10。
func detectHexSequence(seq []any) bool {
	for _, item := range seq {
		s, ok := item.(string)
		if !ok {
			continue
		}
		clean := strings.ToUpper(strings.ReplaceAll(strings.ReplaceAll(strings.TrimSpace(s), " ", ""), "_", ""))
		if clean == "" {
			continue
		}
		if strings.HasPrefix(clean, "0X") || strings.HasSuffix(clean, "H") {
			return true
		}
		if len(clean) >= 2 && clean[0] == '0' {
			return true
		}
		for i := 0; i < len(clean); i++ {
			if clean[i] >= 'A' && clean[i] <= 'F' {
				return true
			}
		}
	}
	return false
}

// parseUint64Addr 解析访存地址或基址（支持整数、0x 前缀十六进制、H 后缀十六进制或十进制字符串）。
func parseUint64Addr(v any) (uint64, error) {
	return parseUint64AddrWithBase(v, false)
}

// parseUint64AddrWithBase 按指定基数策略解析访存地址；当 forceHex 为 true 时，无前缀纯数字字符串亦按十六进制解析。
func parseUint64AddrWithBase(v any, forceHex bool) (uint64, error) {
	switch x := v.(type) {
	case int:
		if x < 0 {
			return 0, fmt.Errorf("地址不能为负数：%d", x)
		}
		return uint64(x), nil
	case int64:
		if x < 0 {
			return 0, fmt.Errorf("地址不能为负数：%d", x)
		}
		return uint64(x), nil
	case uint64:
		return x, nil
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) || x < 0 || math.Trunc(x) != x {
			return 0, fmt.Errorf("地址必须为非负整数：%v", x)
		}
		return uint64(x), nil
	case json.Number:
		if i, err := x.Int64(); err == nil {
			if i < 0 {
				return 0, fmt.Errorf("地址不能为负数：%d", i)
			}
			return uint64(i), nil
		}
		return 0, fmt.Errorf("无法解析整数地址：%s", x.String())
	case string:
		s := strings.TrimSpace(x)
		s = strings.ReplaceAll(s, " ", "")
		s = strings.ReplaceAll(s, "_", "")
		if s == "" {
			return 0, fmt.Errorf("地址字符串为空")
		}
		upper := strings.ToUpper(s)
		if strings.HasPrefix(upper, "0X") {
			return strconv.ParseUint(upper[2:], 16, 64)
		}
		if strings.HasSuffix(upper, "H") {
			return strconv.ParseUint(upper[:len(upper)-1], 16, 64)
		}
		if forceHex {
			return strconv.ParseUint(upper, 16, 64)
		}
		// 若包含 A~F 十六进制字母则按十六进制解析，否则按十进制解析。
		hasHexAlpha := false
		for i := 0; i < len(upper); i++ {
			if upper[i] >= 'A' && upper[i] <= 'F' {
				hasHexAlpha = true
				break
			}
		}
		if hasHexAlpha {
			return strconv.ParseUint(upper, 16, 64)
		}
		return strconv.ParseUint(s, 10, 64)
	default:
		return 0, fmt.Errorf("不支持的地址类型：%T", v)
	}
}

// simulateSetAssocCache 按指定替换策略（LRU / FIFO）模拟访存地址序列并返回命中次数。
func simulateSetAssocCache(addrs []uint64, numSets, ways, offsetBits, setIndexBits int, policy string) int {
	type cacheSlot struct {
		valid      bool
		tag        uint64
		insertedAt int
		lastUsedAt int
	}
	sets := make([][]cacheSlot, numSets)
	for i := range sets {
		sets[i] = make([]cacheSlot, ways)
	}
	setMask := uint64(numSets - 1)
	hits := 0
	for tick, addr := range addrs {
		blockAddr := addr >> uint(offsetBits)
		setIdx := int(blockAddr & setMask)
		tag := blockAddr >> uint(setIndexBits)

		slots := sets[setIdx]
		hitIdx := -1
		emptyIdx := -1
		for j := range slots {
			if slots[j].valid && slots[j].tag == tag {
				hitIdx = j
				break
			}
			if !slots[j].valid && emptyIdx == -1 {
				emptyIdx = j
			}
		}
		if hitIdx >= 0 {
			hits++
			slots[hitIdx].lastUsedAt = tick
			continue
		}
		if emptyIdx >= 0 {
			slots[emptyIdx] = cacheSlot{
				valid:      true,
				tag:        tag,
				insertedAt: tick,
				lastUsedAt: tick,
			}
			continue
		}
		// 组满时按策略选择淘汰槽位：FIFO 淘汰最早装入者，LRU 淘汰最久未访问者。
		victim := 0
		for j := 1; j < len(slots); j++ {
			if policy == "fifo" {
				if slots[j].insertedAt < slots[victim].insertedAt {
					victim = j
				}
			} else {
				if slots[j].lastUsedAt < slots[victim].lastUsedAt {
					victim = j
				}
			}
		}
		slots[victim] = cacheSlot{
			valid:      true,
			tag:        tag,
			insertedAt: tick,
			lastUsedAt: tick,
		}
	}
	return hits
}

// VerifyCacheSetAssoc 对 k 路组相联 / 全相联 Cache 的地址位宽、每行标记项、总容量与访存命中率执行确定性验算。
func VerifyCacheSetAssoc(req CacheSetAssocRequest) (*CacheSetAssocReport, error) {
	if math.IsNaN(req.MaxScore) || math.IsInf(req.MaxScore, 0) || req.MaxScore < 0 {
		req.MaxScore = 0
	}
	if req.MainMemAddrBits <= 0 || req.MainMemAddrBits > 64 {
		return nil, fmt.Errorf("主存地址位宽 main_mem_addr_bits(%d) 必须为 1~64 之间的正整数", req.MainMemAddrBits)
	}
	if req.WordSizeBits <= 0 {
		req.WordSizeBits = 32
	}

	addrMode := strings.ToLower(strings.TrimSpace(req.AddressingMode))
	if addrMode == "" {
		addrMode = "byte"
	}
	if addrMode != "byte" && addrMode != "word" {
		return nil, fmt.Errorf("addressing_mode 必须为 byte 或 word，当前为 %q", req.AddressingMode)
	}

	policy := strings.ToLower(strings.TrimSpace(req.ReplacementPolicy))
	if policy == "" {
		policy = "lru"
	}
	if policy != "lru" && policy != "fifo" && policy != "none" {
		return nil, fmt.Errorf("replacement_policy 必须为 lru、fifo 或 none，当前为 %q", req.ReplacementPolicy)
	}

	// 推导块大小（字节与字）及块内偏移位宽。
	blockBytes := req.BlockSizeBytes
	wordsPerBlock := req.WordsPerBlock
	if blockBytes <= 0 && wordsPerBlock > 0 {
		if (wordsPerBlock*req.WordSizeBits)%8 == 0 {
			blockBytes = (wordsPerBlock * req.WordSizeBits) / 8
		}
	} else if wordsPerBlock <= 0 && blockBytes > 0 {
		if (blockBytes*8)%req.WordSizeBits == 0 {
			wordsPerBlock = (blockBytes * 8) / req.WordSizeBits
		}
	}
	if blockBytes <= 0 && wordsPerBlock <= 0 {
		return nil, fmt.Errorf("必须指定有效的 block_size_bytes 或 words_per_block")
	}
	if blockBytes > 0 && wordsPerBlock > 0 && blockBytes*8 != wordsPerBlock*req.WordSizeBits {
		return nil, fmt.Errorf("block_size_bytes(%d) 与 words_per_block(%d)*word_size_bits(%d) 不一致", blockBytes, wordsPerBlock, req.WordSizeBits)
	}

	var expOffset int
	var blockBits int64
	if addrMode == "word" {
		if wordsPerBlock <= 0 || (wordsPerBlock&(wordsPerBlock-1)) != 0 {
			return nil, fmt.Errorf("按字编址时 words_per_block(%d) 必须为 2 的正整数次幂", wordsPerBlock)
		}
		expOffset = bits.Len(uint(wordsPerBlock)) - 1
		blockBits = int64(wordsPerBlock) * int64(req.WordSizeBits)
	} else {
		if blockBytes <= 0 || (blockBytes&(blockBytes-1)) != 0 {
			return nil, fmt.Errorf("按字节编址时 block_size_bytes(%d) 必须为 2 的正整数次幂", blockBytes)
		}
		expOffset = bits.Len(uint(blockBytes)) - 1
		blockBits = int64(blockBytes) * 8
	}

	// 推导 Cache 总行数与数据区总位数。
	cacheLines := req.CacheLines
	if cacheLines <= 0 {
		if req.CacheDataBytes <= 0 || blockBytes <= 0 {
			return nil, fmt.Errorf("必须指定有效的 cache_lines 或 cache_data_bytes")
		}
		if req.CacheDataBytes%blockBytes != 0 {
			return nil, fmt.Errorf("cache_data_bytes(%d) 不能整除 block_size_bytes(%d)", req.CacheDataBytes, blockBytes)
		}
		cacheLines = req.CacheDataBytes / blockBytes
	} else if req.CacheDataBytes > 0 && blockBytes > 0 && cacheLines*blockBytes != req.CacheDataBytes {
		return nil, fmt.Errorf("cache_lines(%d) * block_size_bytes(%d) 与 cache_data_bytes(%d) 不一致", cacheLines, blockBytes, req.CacheDataBytes)
	}
	if cacheLines <= 0 {
		return nil, fmt.Errorf("Cache 行数(%d)必须为正整数", cacheLines)
	}

	// 推导路数与组数（当 ways == cacheLines 时为全相联，numSets == 1，setIndexBits == 0）。
	if req.Ways <= 0 {
		return nil, fmt.Errorf("相联度 ways(%d) 必须为正整数", req.Ways)
	}
	if cacheLines%req.Ways != 0 {
		return nil, fmt.Errorf("Cache 总行数(%d) 无法整除相联度 ways(%d)", cacheLines, req.Ways)
	}
	numSets := cacheLines / req.Ways
	if numSets <= 0 || (numSets&(numSets-1)) != 0 {
		return nil, fmt.Errorf("Cache 组数(%d) 必须为 2 的正整数次幂", numSets)
	}

	expSetIndex := bits.Len(uint(numSets)) - 1
	expTag := req.MainMemAddrBits - expSetIndex - expOffset
	if expTag < 0 {
		return nil, fmt.Errorf("主存地址位宽(%d)小于组索引(%d)与块内偏移(%d)之和", req.MainMemAddrBits, expSetIndex, expOffset)
	}

	// 计算每行标记项位宽（Tag + 1 位有效位 + 可选回写脏位 + 替换位）。
	dirtyBits := 0
	if req.WriteBack {
		dirtyBits = 1
	}
	lruBits := 0
	if req.LRUBitsPerLine != nil {
		if *req.LRUBitsPerLine < 0 {
			return nil, fmt.Errorf("lru_bits_per_line(%d) 不能为负数", *req.LRUBitsPerLine)
		}
		lruBits = *req.LRUBitsPerLine
	} else if req.Ways > 1 && policy != "none" {
		// 默认每行替换控制位为 ceil(log2(ways))。
		lruBits = bits.Len(uint(req.Ways - 1))
	}

	expTagEntryBits := expTag + 1 + dirtyBits + lruBits
	dataBits := int64(cacheLines) * blockBits
	expTotalCapBits := dataBits + int64(cacheLines)*int64(expTagEntryBits)
	expCapLabel := FormatCapacityLabel(expTotalCapBits)

	// 若提供访存地址序列，先统一判断进制特征，再执行确定性 LRU / FIFO 模拟。
	hasAccessSeq := len(req.AccessSequence) > 0
	expHits := 0
	expHitRate := 0.0
	if hasAccessSeq {
		forceHex := detectHexSequence(req.AccessSequence)
		parsedAddrs := make([]uint64, len(req.AccessSequence))
		for i, item := range req.AccessSequence {
			a, err := parseUint64AddrWithBase(item, forceHex)
			if err != nil {
				return nil, fmt.Errorf("访存序列第 %d 项地址解析失败：%w", i+1, err)
			}
			parsedAddrs[i] = a
		}
		expHits = simulateSetAssocCache(parsedAddrs, numSets, req.Ways, expOffset, expSetIndex, policy)
		expHitRate = float64(expHits) / float64(len(parsedAddrs))
	}

	// 决定纳入评分的检查项集合：优先使用 required_fields；未指定时按固定默认必答集合计分，杜绝只答 1 项归一化拿满分。
	validFields := map[string]bool{
		"tag_bits":       true,
		"set_index_bits": true,
		"offset_bits":    true,
		"tag_entry_bits": true,
		"total_capacity": true,
		"hit_count":      true,
		"hit_rate":       true,
	}
	requiredSet := make(map[string]bool, len(req.RequiredFields))
	for _, rf := range req.RequiredFields {
		normRF := strings.ToLower(strings.TrimSpace(rf))
		if normRF == "" {
			continue
		}
		if !validFields[normRF] {
			return nil, fmt.Errorf("required_fields 包含未知字段：%q", rf)
		}
		requiredSet[normRF] = true
	}

	anyStructProvided := req.StudentTagBits != nil || req.StudentSetIndexBits != nil || req.StudentOffsetBits != nil ||
		req.StudentTagEntryBits != nil || req.StudentTotalCapacity != nil
	anyHitProvided := req.StudentHitCount != nil || req.StudentHitRate != nil

	if len(requiredSet) == 0 {
		if hasAccessSeq && anyHitProvided && !anyStructProvided {
			// 纯访存命中率题型：默认必答命中次数与命中率两项，防止只答其一拿满分。
			requiredSet["hit_count"] = true
			requiredSet["hit_rate"] = true
		} else {
			// 结构题型或综合题型：默认必答全部 5 项结构字段（若有访存序列则同时必答命中次数与命中率）。
			requiredSet["tag_bits"] = true
			requiredSet["set_index_bits"] = true
			requiredSet["offset_bits"] = true
			requiredSet["tag_entry_bits"] = true
			requiredSet["total_capacity"] = true
			if hasAccessSeq {
				requiredSet["hit_count"] = true
				requiredSet["hit_rate"] = true
			}
		}
	}

	type checkItem struct {
		name     string
		nominal  float64
		provided bool
		allowed  bool
	}
	allItems := []checkItem{
		{"tag_bits", 2.0, req.StudentTagBits != nil, true},
		{"set_index_bits", 2.0, req.StudentSetIndexBits != nil, true},
		{"offset_bits", 2.0, req.StudentOffsetBits != nil, true},
		{"tag_entry_bits", 3.0, req.StudentTagEntryBits != nil, true},
		{"total_capacity", 3.0, req.StudentTotalCapacity != nil, true},
		{"hit_count", 4.0, req.StudentHitCount != nil, hasAccessSeq},
		{"hit_rate", 4.0, req.StudentHitRate != nil, hasAccessSeq},
	}
	plan := make([]checkItem, 0, len(allItems))
	for _, it := range allItems {
		if !it.allowed {
			continue
		}
		if requiredSet[it.name] || it.provided {
			plan = append(plan, it)
		}
	}

	nominals := make([]float64, len(plan))
	for i, p := range plan {
		nominals[i] = p.nominal
	}
	weights := scaleWeights(nominals, req.MaxScore)

	checks := make([]WeightedFieldCheck, 0, len(plan))
	errorTags := make([]string, 0, len(plan))
	independentErrors := 0
	carryExemptions := 0
	ocrUncertain := 0
	totalEarned := 0.0

	checkIntField := func(fieldName, cnName, errTag string, expected int, student *int, w float64) {
		expStr := strconv.Itoa(expected)
		if student == nil {
			independentErrors++
			errorTags = appendUniqueTag(errorTags, errTag)
			checks = append(checks, WeightedFieldCheck{
				FieldCheckResult: FieldCheckResult{
					FieldName:        fieldName,
					Status:           StatusMissing,
					ExpectedStandard: strPtr(expStr),
					Deducted:         true,
					Message:          fmt.Sprintf("未给出%s（标准答案 %d）", cnName, expected),
				},
				WeightPoints: w,
				EarnedPoints: 0.0,
			})
			return
		}
		if *student == expected {
			totalEarned += w
			checks = append(checks, WeightedFieldCheck{
				FieldCheckResult: FieldCheckResult{
					FieldName:        fieldName,
					Status:           StatusExactMatch,
					ExpectedStandard: strPtr(expStr),
					Actual:           strPtr(strconv.Itoa(*student)),
					Deducted:         false,
					Message:          fmt.Sprintf("%s正确（%d）", cnName, expected),
				},
				WeightPoints: w,
				EarnedPoints: w,
			})
			return
		}
		independentErrors++
		errorTags = appendUniqueTag(errorTags, errTag)
		checks = append(checks, WeightedFieldCheck{
			FieldCheckResult: FieldCheckResult{
				FieldName:        fieldName,
				Status:           StatusIndependentError,
				ExpectedStandard: strPtr(expStr),
				Actual:           strPtr(strconv.Itoa(*student)),
				Deducted:         true,
				Message:          fmt.Sprintf("%s错误（期望 %d，实填 %d）", cnName, expected, *student),
			},
			WeightPoints: w,
			EarnedPoints: 0.0,
		})
	}

	// 计算每行标记项位宽与总容量的连带基准：
	// 1) 若学生错算 Tag 位宽，则连带每行标记项位宽 = stuTag + 1 + dirtyBits + lruBits。
	// 2) 若学生自算每行标记项位宽，则连带总容量 = dataBits + cacheLines * stuEntryBits。
	hasCarryTagEntry := req.StudentTagBits != nil && *req.StudentTagBits >= 0 && *req.StudentTagBits != expTag
	carryTagEntryBits := expTagEntryBits
	if hasCarryTagEntry {
		carryTagEntryBits = *req.StudentTagBits + 1 + dirtyBits + lruBits
	}

	stuEntryBits := req.StudentTagEntryBits
	if stuEntryBits != nil && *stuEntryBits <= 0 {
		stuEntryBits = nil
	}
	carryTotalCapBits := expTotalCapBits
	if stuEntryBits != nil {
		carryTotalCapBits = dataBits + int64(cacheLines)*int64(*stuEntryBits)
	}

	for i, item := range plan {
		w := weights[i]
		switch item.name {
		case "tag_bits":
			checkIntField("tag_bits", "主存标记 Tag 位宽", "tag_bits_error", expTag, req.StudentTagBits, w)
		case "set_index_bits":
			checkIntField("set_index_bits", "组索引 Set Index 位宽", "set_index_bits_error", expSetIndex, req.StudentSetIndexBits, w)
		case "offset_bits":
			checkIntField("offset_bits", "块内偏移 Offset 位宽", "offset_bits_error", expOffset, req.StudentOffsetBits, w)
		case "tag_entry_bits":
			expStr := strconv.Itoa(expTagEntryBits)
			if stuEntryBits == nil {
				independentErrors++
				errorTags = appendUniqueTag(errorTags, "tag_entry_bits_error")
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        "tag_entry_bits",
						Status:           StatusMissing,
						ExpectedStandard: strPtr(expStr),
						Deducted:         true,
						Message:          fmt.Sprintf("未给出每行标记项位宽（标准答案 %d）", expTagEntryBits),
					},
					WeightPoints: w,
					EarnedPoints: 0.0,
				})
			} else if *stuEntryBits == expTagEntryBits {
				totalEarned += w
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        "tag_entry_bits",
						Status:           StatusExactMatch,
						ExpectedStandard: strPtr(expStr),
						Actual:           strPtr(strconv.Itoa(*stuEntryBits)),
						Deducted:         false,
						Message:          fmt.Sprintf("每行标记项位宽正确（%d）", expTagEntryBits),
					},
					WeightPoints: w,
					EarnedPoints: w,
				})
			} else if req.AllowCarryOverTolerance && hasCarryTagEntry && carryTagEntryBits != expTagEntryBits && *stuEntryBits == carryTagEntryBits {
				carryExemptions++
				totalEarned += w
				carryStr := strconv.Itoa(carryTagEntryBits)
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:         "tag_entry_bits",
						Status:            StatusCarryOverExempt,
						ExpectedStandard:  strPtr(expStr),
						ExpectedCarryOver: strPtr(carryStr),
						Actual:            strPtr(strconv.Itoa(*stuEntryBits)),
						Deducted:          false,
						Message:           fmt.Sprintf("按学生自算 Tag 位宽(%d)推导每行标记项为 %d 位，公式正确触发连带免扣", *req.StudentTagBits, carryTagEntryBits),
					},
					WeightPoints: w,
					EarnedPoints: w,
				})
			} else {
				independentErrors++
				errorTags = appendUniqueTag(errorTags, "tag_entry_bits_error")
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        "tag_entry_bits",
						Status:           StatusIndependentError,
						ExpectedStandard: strPtr(expStr),
						Actual:           strPtr(strconv.Itoa(*stuEntryBits)),
						Deducted:         true,
						Message:          fmt.Sprintf("每行标记项位宽错误（期望 %d，实填 %d）", expTagEntryBits, *stuEntryBits),
					},
					WeightPoints: w,
					EarnedPoints: 0.0,
				})
			}
		case "total_capacity":
			if req.StudentTotalCapacity == nil {
				independentErrors++
				errorTags = appendUniqueTag(errorTags, "total_capacity_error")
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        "total_capacity",
						Status:           StatusMissing,
						ExpectedStandard: strPtr(expCapLabel),
						Deducted:         true,
						Message:          fmt.Sprintf("未给出总容量（标准答案 %s）", expCapLabel),
					},
					WeightPoints: w,
					EarnedPoints: 0.0,
				})
			} else {
				capStr := fmt.Sprintf("%v", req.StudentTotalCapacity)
				stuBits, err := ParseCapacityToBits(req.StudentTotalCapacity, req.WordSizeBits)
				if err != nil {
					ocrUncertain++
					totalEarned += w
					checks = append(checks, WeightedFieldCheck{
						FieldCheckResult: FieldCheckResult{
							FieldName:        "total_capacity",
							Status:           StatusOCRUncertain,
							ExpectedStandard: strPtr(expCapLabel),
							Actual:           strPtr(capStr),
							Deducted:         false,
							Message:          fmt.Sprintf("总容量表达式 %q 无法自动解析，暂不扣分，待人工核对", capStr),
						},
						WeightPoints: w,
						EarnedPoints: w,
					})
				} else if stuBits == expTotalCapBits {
					totalEarned += w
					checks = append(checks, WeightedFieldCheck{
						FieldCheckResult: FieldCheckResult{
							FieldName:        "total_capacity",
							Status:           StatusExactMatch,
							ExpectedStandard: strPtr(expCapLabel),
							Actual:           strPtr(capStr),
							Deducted:         false,
							Message:          fmt.Sprintf("总容量核算正确（等价 %s）", expCapLabel),
						},
						WeightPoints: w,
						EarnedPoints: w,
					})
				} else if req.AllowCarryOverTolerance && stuEntryBits != nil && *stuEntryBits != expTagEntryBits && stuBits == carryTotalCapBits {
					carryExemptions++
					totalEarned += w
					carryLabel := FormatCapacityLabel(carryTotalCapBits)
					checks = append(checks, WeightedFieldCheck{
						FieldCheckResult: FieldCheckResult{
							FieldName:         "total_capacity",
							Status:            StatusCarryOverExempt,
							ExpectedStandard:  strPtr(expCapLabel),
							ExpectedCarryOver: strPtr(carryLabel),
							Actual:            strPtr(capStr),
							Deducted:          false,
							Message:           fmt.Sprintf("按自算每行标记项位宽(%d位/行)推导总容量为 %s，公式正确触发连带免扣", *stuEntryBits, carryLabel),
						},
						WeightPoints: w,
						EarnedPoints: w,
					})
				} else {
					independentErrors++
					errorTags = appendUniqueTag(errorTags, "total_capacity_error")
					checks = append(checks, WeightedFieldCheck{
						FieldCheckResult: FieldCheckResult{
							FieldName:        "total_capacity",
							Status:           StatusIndependentError,
							ExpectedStandard: strPtr(expCapLabel),
							Actual:           strPtr(capStr),
							Deducted:         true,
							Message:          fmt.Sprintf("总容量错误（期望 %s，实填 %s）", expCapLabel, capStr),
						},
						WeightPoints: w,
						EarnedPoints: 0.0,
					})
				}
			}
		case "hit_count":
			checkIntField("hit_count", "访存命中次数", "hit_count_error", expHits, req.StudentHitCount, w)
		case "hit_rate":
			expRateStr := formatPipelineNum(expHitRate)
			val, raw, empty, perr := parsePipelineMetricWithKind(req.StudentHitRate, "ratio", 0)
			if empty {
				independentErrors++
				errorTags = appendUniqueTag(errorTags, "hit_rate_error")
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        "hit_rate",
						Status:           StatusMissing,
						ExpectedStandard: strPtr(expRateStr),
						Deducted:         true,
						Message:          fmt.Sprintf("未给出访存命中率（标准答案 %s）", expRateStr),
					},
					WeightPoints: w,
					EarnedPoints: 0.0,
				})
			} else if perr != nil {
				ocrUncertain++
				totalEarned += w
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        "hit_rate",
						Status:           StatusOCRUncertain,
						ExpectedStandard: strPtr(expRateStr),
						Actual:           strPtr(raw),
						Deducted:         false,
						Message:          fmt.Sprintf("命中率表达式 %q 无法自动解析，暂不扣分，待人工核对", raw),
					},
					WeightPoints: w,
					EarnedPoints: w,
				})
			} else if withinPipelineTol(val, expHitRate) {
				totalEarned += w
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        "hit_rate",
						Status:           StatusExactMatch,
						ExpectedStandard: strPtr(expRateStr),
						Actual:           strPtr(raw),
						Deducted:         false,
						Message:          "访存命中率核算准确",
					},
					WeightPoints: w,
					EarnedPoints: w,
				})
			} else if req.AllowCarryOverTolerance && req.StudentHitCount != nil && *req.StudentHitCount != expHits &&
				len(req.AccessSequence) > 0 && withinPipelineTol(val, float64(*req.StudentHitCount)/float64(len(req.AccessSequence))) {
				carryRate := float64(*req.StudentHitCount) / float64(len(req.AccessSequence))
				carryRateStr := formatPipelineNum(carryRate)
				carryExemptions++
				totalEarned += w
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:         "hit_rate",
						Status:            StatusCarryOverExempt,
						ExpectedStandard:  strPtr(expRateStr),
						ExpectedCarryOver: strPtr(carryRateStr),
						Actual:            strPtr(raw),
						Deducted:          false,
						Message:           fmt.Sprintf("命中率与学生自算命中次数(%d/%d=%s)一致，触发连带免扣", *req.StudentHitCount, len(req.AccessSequence), carryRateStr),
					},
					WeightPoints: w,
					EarnedPoints: w,
				})
			} else {
				independentErrors++
				errorTags = appendUniqueTag(errorTags, "hit_rate_error")
				checks = append(checks, WeightedFieldCheck{
					FieldCheckResult: FieldCheckResult{
						FieldName:        "hit_rate",
						Status:           StatusIndependentError,
						ExpectedStandard: strPtr(expRateStr),
						Actual:           strPtr(raw),
						Deducted:         true,
						Message:          fmt.Sprintf("访存命中率错误（期望 %s，实填 %s）", expRateStr, raw),
					},
					WeightPoints: w,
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
		attentionReason = fmt.Sprintf("Cache 组相联验算检出 %d 处独立错误，另有 %d 项存在 OCR 噪声待人工核对", independentErrors, ocrUncertain)
	} else if independentErrors > 0 {
		attentionReason = fmt.Sprintf("Cache 组相联验算检出 %d 处独立错误", independentErrors)
	} else if ocrUncertain > 0 {
		attentionReason = fmt.Sprintf("Cache 组相联验算有 %d 项无法自动解析，暂不扣分，待人工核对", ocrUncertain)
	}

	assocLabel := fmt.Sprintf("%d路组相联", req.Ways)
	if numSets == 1 {
		assocLabel = "全相联"
	}

	return &CacheSetAssocReport{
		PluginID:                  CacheSetAssocPluginID,
		PluginName:                CacheSetAssocPluginName,
		Passed:                    passed,
		NeedsAttention:            !passed,
		AttentionReason:           attentionReason,
		TotalIndependentErrors:    independentErrors,
		TotalCarryOverExemptions:  carryExemptions,
		TotalOCRUncertain:         ocrUncertain,
		TotalScore:                suggested,
		SuggestedScore:            suggested,
		MaxScore:                  req.MaxScore,
		Summary: fmt.Sprintf(
			"Cache %s验算完成：地址位宽 %d|%d|%d，每行标记项 %d 位，总容量 %s；建议得分 %s/%s。",
			assocLabel, expTag, expSetIndex, expOffset, expTagEntryBits, expCapLabel,
			formatFloatCompact(suggested), formatFloatCompact(req.MaxScore),
		),
		ExpectedTagBits:           expTag,
		ExpectedSetIndexBits:      expSetIndex,
		ExpectedOffsetBits:        expOffset,
		ExpectedTagEntryBits:      expTagEntryBits,
		ExpectedTotalCapacityBits: expTotalCapBits,
		ExpectedHits:              expHits,
		ExpectedHitRate:           expHitRate,
		Checks:                    checks,
		ErrorTags:                 NormalizeErrorTags(errorTags),
	}, nil
}
