package service

import (
	"regexp"
	"strconv"
	"strings"
)

// ---------- IEEE 754 浮点数 Stage-1 正则抽取 ----------

var (
	reIEEE754Sign = regexp.MustCompile(`(?i)(?:符号位\s*S?|\bS\b)\s*[=：:≈]\s*([01])\b`)
	reIEEE754Exp  = regexp.MustCompile(`(?i)(?:阶码|移码|指数位|\bE\b)\s*[=：:≈]\s*([01](?:[ \t]*[01]){3,11}|\d{1,4})\b`)
	// 支持尾数中的空格/制表符分组分隔（如 "1011 0000 0000 0000 0000 000"）以及可选的 "0." / "1." 前缀。
	reIEEE754Mant = regexp.MustCompile(`(?i)(?:尾数|小数部分|\bM\b)\s*[=：:≈]\s*(?:[01]\.)?([01](?:[ \t]*[01]){3,51})`)
	reIEEE754Hex  = regexp.MustCompile(`(?i)(?:0x([0-9a-f]{8}(?:[0-9a-f]{8})?)\b|\b([0-9a-f]{8}(?:[0-9a-f]{8})?)h\b|(?:十六进制|机器码|编码)\s*[=：:≈]\s*(?:0x)?([0-9a-f]{8}(?:[0-9a-f]{8})?))`)
	// 支持普通小数、分数、科学计数法（e/E）以及 ×2^ / *2^ / ×10^ 形式（允许负指数与括号指数）。
	reIEEE754Dec = regexp.MustCompile(`(?i)(?:十进制真值|十进制|真值|十进制结果|数值)\s*[=：:≈]\s*([+-]?\d+(?:\.\d+)?(?:\s*/\s*\d+(?:\.\d+)?)?(?:(?:\s*[×xX*]\s*(?:2|10)\s*\^\s*(?:\([+-]?\d+\)|[+-]?\d+))|(?:[eE][+-]?\d+))?)`)
)

// compactBinaryDigits 去除二进制串中的空格与制表符，保留纯 0/1 序列。
func compactBinaryDigits(s string) string {
	s = strings.ReplaceAll(s, " ", "")
	s = strings.ReplaceAll(s, "\t", "")
	return strings.TrimSpace(s)
}

// extractIEEE754Fields 从学生作答 OCR 文本中正则抽取 IEEE 754 各字段（键名严格对齐 verifiers.IEEE754FloatRequest）。
func extractIEEE754Fields(text string) map[string]any {
	out := make(map[string]any, 5)
	if m := reIEEE754Sign.FindStringSubmatch(text); len(m) == 2 {
		out["student_sign_bit"] = m[1]
	}
	if m := reIEEE754Exp.FindStringSubmatch(text); len(m) == 2 {
		if cleaned := compactBinaryDigits(m[1]); cleaned != "" {
			out["student_exponent_bits"] = cleaned
		}
	}
	if m := reIEEE754Mant.FindStringSubmatch(text); len(m) == 2 {
		if cleaned := compactBinaryDigits(m[1]); len(cleaned) >= 4 && len(cleaned) <= 52 {
			out["student_mantissa_bits"] = cleaned
		}
	}
	if m := reIEEE754Hex.FindStringSubmatch(text); len(m) == 4 {
		for _, g := range m[1:] {
			if g != "" {
				out["student_hex"] = strings.ToUpper(g)
				break
			}
		}
	}
	if m := reIEEE754Dec.FindStringSubmatch(text); len(m) == 2 {
		out["student_decimal"] = strings.TrimSpace(m[1])
	}
	return out
}

// isIEEE754Incomplete 判断 Stage-1 抽取的 IEEE 754 字段是否不完整，决定是否触发 Stage-2 LLM 补抽。
func isIEEE754Incomplete(fields map[string]any, params map[string]any) bool {
	dir := "dec_to_ieee"
	if params != nil {
		if d, ok := params["direction"].(string); ok && strings.TrimSpace(d) != "" {
			dir = strings.ToLower(strings.TrimSpace(d))
		}
	}
	if dir == "ieee_to_dec" {
		_, hasDec := fields["student_decimal"]
		return !hasDec
	}
	for _, k := range []string{"student_sign_bit", "student_exponent_bits", "student_mantissa_bits", "student_hex"} {
		if _, ok := fields[k]; !ok {
			return true
		}
	}
	return false
}

// ---------- 指令流水线性能 Stage-1 正则抽取 ----------

var (
	// 用于剥离“非流水线/顺序/串行”总时间或总周期子句，防止 rePipeTotal 误捕获非流水线指标。
	rePipeNonPipeClause = regexp.MustCompile(`(?i)(?:非流水线|非流水|顺序执行|串行执行|顺序|串行)[^\n，,。；;]{0,16}(?:总执行时间|总时间|执行时间|总周期数?|周期数?)[^\n，,。；;]{0,30}`)
	rePipeClock         = regexp.MustCompile(`(?i)(?:时钟周期|流水线周期|周期)\s*[Δ△]?t?\s*[=：:≈]\s*(\d+(?:\.\d+)?(?:\s*(?:ns|纳秒|μs|us|微秒))?)`)
	// 优先匹配显式带“流水线”前缀的总时间/总周期，其次匹配剥离非流水线子句后的通用总时间/总周期。
	rePipeTotalExplicit = regexp.MustCompile(`(?i)流水线(?:总执行时间|总时间|执行时间|总周期数?)\s*T?\s*[=：:≈]\s*(\d+(?:\.\d+)?(?:\s*(?:ns|纳秒|μs|us|微秒|个?时钟周期|个?周期|cycles?))?)`)
	rePipeTotal         = regexp.MustCompile(`(?i)(?:总执行时间|总时间|执行时间|总周期数?)\s*T?\s*[=：:≈]\s*(\d+(?:\.\d+)?(?:\s*(?:ns|纳秒|μs|us|微秒|个?时钟周期|个?周期|cycles?))?)`)
	// 保留完整吞吐率单位（MIPS、GIPS、条/ns、条/μs、条/us、条/s、条指令/μs、inst/ns、inst/μs 等）透传给校验器。
	rePipeTP  = regexp.MustCompile(`(?i)(?:吞吐率|\bTP\b)\s*[=：:≈]\s*(\d+(?:\.\d+)?(?:\s*/\s*\d+(?:\.\d+)?)?(?:\s*(?:MIPS|GIPS|KIPS|条(?:指令)?\s*/\s*(?:ns|μs|us|ms|s|纳秒|微秒|毫秒|秒)|inst(?:ructions?)?\s*/\s*(?:ns|μs|us|ms|s)|/\s*(?:ns|μs|us|ms|s)))?)`)
	rePipeSpd = regexp.MustCompile(`(?i)(?:加速比|\bS\b)\s*[=：:≈]\s*(\d+(?:\.\d+)?(?:\s*/\s*\d+(?:\.\d+)?)?(?:\s*倍)?)`)
	rePipeEff = regexp.MustCompile(`(?i)(?:效率|\bE\b)\s*[=：:≈]\s*(\d+(?:\.\d+)?(?:\s*%|\s*％|\s*/\s*\d+(?:\.\d+)?)?)`)
	rePipeCPI = regexp.MustCompile(`(?i)\bCPI\b\s*[=：:≈]\s*(\d+(?:\.\d+)?(?:\s*/\s*\d+(?:\.\d+)?)?)`)
)

// extractPipelinePerfFields 从学生作答 OCR 文本中正则抽取流水线性能指标，
// 剥离非流水线干扰子句并透传原始字符串（保留分数、百分数及单位）给验算器精确解析。
func extractPipelinePerfFields(text string) map[string]any {
	out := make(map[string]any, 6)
	cleanedForPipe := rePipeNonPipeClause.ReplaceAllString(text, " ")

	if m := rePipeClock.FindStringSubmatch(cleanedForPipe); len(m) == 2 {
		if s := strings.TrimSpace(m[1]); s != "" {
			out["student_clock_cycle_ns"] = s
		}
	}
	if m := rePipeTotalExplicit.FindStringSubmatch(cleanedForPipe); len(m) == 2 {
		if s := strings.TrimSpace(m[1]); s != "" {
			out["student_total_time_ns"] = s
		}
	} else if m := rePipeTotal.FindStringSubmatch(cleanedForPipe); len(m) == 2 {
		if s := strings.TrimSpace(m[1]); s != "" {
			out["student_total_time_ns"] = s
		}
	}
	if m := rePipeTP.FindStringSubmatch(text); len(m) == 2 {
		if s := strings.TrimSpace(m[1]); s != "" {
			out["student_throughput"] = s
		}
	}
	if m := rePipeSpd.FindStringSubmatch(text); len(m) == 2 {
		if s := strings.TrimSpace(m[1]); s != "" {
			out["student_speedup"] = s
		}
	}
	if m := rePipeEff.FindStringSubmatch(text); len(m) == 2 {
		if s := strings.TrimSpace(m[1]); s != "" {
			out["student_efficiency"] = s
		}
	}
	if m := rePipeCPI.FindStringSubmatch(text); len(m) == 2 {
		if s := strings.TrimSpace(m[1]); s != "" {
			out["student_cpi"] = s
		}
	}
	return out
}

// ---------- Cache 直接映射与组相联 Stage-1 正则抽取 ----------

var (
	reCacheTag       = regexp.MustCompile(`(?i)(?:主存字块标记|主存标记|块标记|Tag)[^\d\n]{0,10}(\d+)`)
	reCacheIdx       = regexp.MustCompile(`(?i)(?:Cache字块标记|Cache行号|Cache块号|组号|Index)[^\d\n]{0,10}(\d+)`)
	reCacheOff       = regexp.MustCompile(`(?i)(?:字块内地址|块内地址|块内偏移|字节偏移|字内地址|Offset)[^\d\n]{0,10}(\d+)`)
	reCacheEntryLine = regexp.MustCompile(`标记项[^\n，,。；;]{0,60}`)
	reCacheEntryNum  = regexp.MustCompile(`(\d+)\s*位`)
	reCacheCapLine   = regexp.MustCompile(`总容量[^\n，,。；;]{0,80}`)
	reCacheCapVal    = regexp.MustCompile(`(?i)(\d+(?:\.\d+)?\s*[KkMmGg]?(?:位|bit|bits|KB|MB|B|b))`)

	reSetAssocIdx      = regexp.MustCompile(`(?i)(?:组号|组索引|组地址|Set\s*Index|\bSet\b)[^\d\n]{0,10}(\d+)`)
	reSetAssocHitCount = regexp.MustCompile(`(?i)(?:命中次数|命中数|命中)\s*[=：:≈]?\s*(\d+)\s*(?:次)?`)
	reSetAssocHitRate  = regexp.MustCompile(`(?i)(?:命中率|Hit\s*Rate)\s*[=：:≈]\s*(\d+(?:\.\d+)?(?:\s*%|\s*％|\s*/\s*\d+(?:\.\d+)?)?)`)
)

// extractCacheEntryBits 从学生作答中抽取每行标记项总位数（若含多个等号，优先取最右侧最终值）。
func extractCacheEntryBits(text string) (int, bool) {
	clause := reCacheEntryLine.FindString(text)
	if clause == "" {
		return 0, false
	}
	if idx := strings.LastIndex(clause, "="); idx != -1 {
		clause = clause[idx+1:]
	}
	matches := reCacheEntryNum.FindAllStringSubmatch(clause, -1)
	if len(matches) == 0 {
		return 0, false
	}
	v, err := strconv.Atoi(matches[len(matches)-1][1])
	return v, err == nil
}

// extractCacheTotalCap 从学生作答中抽取 Cache 总容量字符串（若含多个等号，优先取最右侧最终值）。
func extractCacheTotalCap(text string) (string, bool) {
	clause := reCacheCapLine.FindString(text)
	if clause == "" {
		return "", false
	}
	if idx := strings.LastIndex(clause, "="); idx != -1 {
		clause = clause[idx+1:]
	}
	matches := reCacheCapVal.FindAllStringSubmatch(clause, -1)
	if len(matches) == 0 {
		return "", false
	}
	return strings.TrimSpace(matches[len(matches)-1][1]), true
}

// extractCacheSetAssocFields 从学生作答 OCR 文本中正则抽取 Cache 组相联/全相联字段。
func extractCacheSetAssocFields(text string) map[string]any {
	out := make(map[string]any, 7)
	// 先剥离组号与 Cache 块号段，避免误命中 reCacheTag
	tagSearchText := reSetAssocIdx.ReplaceAllString(reCacheIdx.ReplaceAllString(text, " "), " ")
	if m := reCacheTag.FindStringSubmatch(tagSearchText); len(m) == 2 {
		if bits, err := strconv.Atoi(m[1]); err == nil && bits > 0 {
			out["student_tag_bits"] = bits
		}
	}
	if m := reSetAssocIdx.FindStringSubmatch(text); len(m) == 2 {
		if bits, err := strconv.Atoi(m[1]); err == nil && bits >= 0 {
			out["student_set_index_bits"] = bits
		}
	}
	if m := reCacheOff.FindStringSubmatch(text); len(m) == 2 {
		if bits, err := strconv.Atoi(m[1]); err == nil && bits > 0 {
			out["student_offset_bits"] = bits
		}
	}
	if v, ok := extractCacheEntryBits(text); ok && v > 0 {
		out["student_tag_entry_bits"] = v
	}
	if capStr, ok := extractCacheTotalCap(text); ok && capStr != "" {
		out["student_total_capacity"] = capStr
	}
	if m := reSetAssocHitRate.FindStringSubmatch(text); len(m) == 2 {
		if s := strings.TrimSpace(m[1]); s != "" {
			out["student_hit_rate"] = s
		}
	}
	// 先剥离命中率子句，避免命中率数字被误抽为命中次数
	hitCountSearch := reSetAssocHitRate.ReplaceAllString(text, " ")
	if m := reSetAssocHitCount.FindStringSubmatch(hitCountSearch); len(m) == 2 {
		if cnt, err := strconv.Atoi(m[1]); err == nil && cnt >= 0 {
			out["student_hit_count"] = cnt
		}
	}
	return out
}

// ---------- 主存扩展 Stage-1 正则抽取 ----------

var (
	// 先按子句截取，再从最右侧等号或带明确单位的数字中抽取最终结论，防止误捕获 "64K/16K=4组" 中的 64 或 "8位/4位=2片" 中的 8。
	reMemWordGroupsClause = regexp.MustCompile(`(?i)(?:字扩展组数|芯片组数|分组数|字扩展)[^\n，,。；;]{0,50}`)
	reMemWordGroups       = regexp.MustCompile(`(?i)(?:字扩展组数|芯片组数|分组数|字扩展)\s*[=：:≈]?\s*(\d+)\s*组`)
	reMemBitChipsClause   = regexp.MustCompile(`(?i)(?:位扩展每组片数|每组片数|位扩展|每组)[^\n，,。；;]{0,50}`)
	reMemBitChips         = regexp.MustCompile(`(?i)(?:位扩展每组片数|每组片数|位扩展|每组)\s*[=：:≈]?\s*(\d+)\s*片`)
	reMemFinalGroupNum    = regexp.MustCompile(`(\d+)\s*组`)
	reMemFinalChipNum     = regexp.MustCompile(`(\d+)\s*片`)
	reMemPlainFinalInt    = regexp.MustCompile(`^\s*(\d+)\s*(?:$|[^\dKkMmGgBb/×*位])`)

	reMemTotalChips  = regexp.MustCompile(`(?i)(?:芯片总数|总芯片数|总片数|共需|需要|共)\s*[=：:≈]?\s*([^\n；;。，,]+)`)
	reMemChipAddr    = regexp.MustCompile(`(?i)(?:片内地址线|芯片地址线|单片地址线)\s*[=：:≈]?\s*(\d+)\s*位?`)
	reMemTotalAddr   = regexp.MustCompile(`(?i)(?:系统总地址线|总地址线|CPU\s*地址线|主存地址线)\s*[=：:≈]?\s*(\d+)\s*位?`)
	reMemDecoderIn   = regexp.MustCompile(`(?i)(?:译码器输入位数|译码器输入|高位地址线)\s*[=：:≈]?\s*(\d+)\s*位?`)
	reMemDecoderSpec = regexp.MustCompile(`(\d)\s*[/\-]\s*(\d+)\s*译码`)
	reMemGroupRange  = regexp.MustCompile(`(?i)\b((?:0x)?[0-9a-f]{2,8}h?\s*[-~～至到]\s*(?:0x)?[0-9a-f]{2,8}h?)\b`)
)

// extractFinalCountFromClause 从含推导算式的子句（如 "字扩展：64K/16K = 4组"）中提取最终计数，避免误吞中间操作数。
func extractFinalCountFromClause(clause string, unitRe *regexp.Regexp) (int, bool) {
	if strings.TrimSpace(clause) == "" {
		return 0, false
	}
	target := clause
	if idx := strings.LastIndex(target, "="); idx != -1 {
		target = target[idx+1:]
	} else if idx := strings.LastIndex(target, "≈"); idx != -1 {
		target = target[idx+1:]
	} else if idx := strings.LastIndexAny(target, ":："); idx != -1 {
		target = target[idx+1:]
	}
	if matches := unitRe.FindAllStringSubmatch(target, -1); len(matches) > 0 {
		v, err := strconv.Atoi(matches[len(matches)-1][1])
		return v, err == nil && v > 0
	}
	// 无显式单位时，仅接受等号/冒号右侧独立纯整数（排除紧跟 K/M/位/运算符的推导中间数字）
	if m := reMemPlainFinalInt.FindStringSubmatch(target); len(m) == 2 {
		v, err := strconv.Atoi(m[1])
		return v, err == nil && v > 0
	}
	return 0, false
}

// extractMemoryExpansionFields 从学生作答 OCR 文本中正则抽取主存扩展结构化字段。
func extractMemoryExpansionFields(text string) map[string]any {
	out := make(map[string]any, 7)
	if clause := reMemWordGroupsClause.FindString(text); clause != "" {
		if n, ok := extractFinalCountFromClause(clause, reMemFinalGroupNum); ok {
			out["student_word_groups"] = n
		}
	}
	if _, ok := out["student_word_groups"]; !ok {
		if m := reMemWordGroups.FindStringSubmatch(text); len(m) == 2 {
			if n, err := strconv.Atoi(m[1]); err == nil && n > 0 {
				out["student_word_groups"] = n
			}
		}
	}

	if clause := reMemBitChipsClause.FindString(text); clause != "" {
		if n, ok := extractFinalCountFromClause(clause, reMemFinalChipNum); ok {
			out["student_bit_chips_per_group"] = n
		}
	}
	if _, ok := out["student_bit_chips_per_group"]; !ok {
		if m := reMemBitChips.FindStringSubmatch(text); len(m) == 2 {
			if n, err := strconv.Atoi(m[1]); err == nil && n > 0 {
				out["student_bit_chips_per_group"] = n
			}
		}
	}

	if m := reMemTotalChips.FindStringSubmatch(text); len(m) == 2 {
		if n, ok := extractFinalCountFromClause(m[1], reMemFinalChipNum); ok && n > 0 {
			out["student_total_chips"] = n
		}
	}
	if m := reMemChipAddr.FindStringSubmatch(text); len(m) == 2 {
		if n, err := strconv.Atoi(m[1]); err == nil && n > 0 {
			out["student_chip_addr_lines"] = n
		}
	}
	if m := reMemTotalAddr.FindStringSubmatch(text); len(m) == 2 {
		if n, err := strconv.Atoi(m[1]); err == nil && n > 0 {
			out["student_total_addr_lines"] = n
		}
	}
	if m := reMemDecoderIn.FindStringSubmatch(text); len(m) == 2 {
		if n, err := strconv.Atoi(m[1]); err == nil && n >= 0 {
			out["student_decoder_inputs"] = n
		}
	} else if m := reMemDecoderSpec.FindStringSubmatch(text); len(m) == 3 {
		if n, err := strconv.Atoi(m[1]); err == nil && n > 0 {
			out["student_decoder_inputs"] = n
		}
	}
	if matches := reMemGroupRange.FindAllStringSubmatch(text, -1); len(matches) > 0 {
		ranges := make([]string, 0, len(matches))
		seen := make(map[string]bool, len(matches))
		for _, m := range matches {
			r := strings.TrimSpace(m[1])
			if r != "" && !seen[r] {
				seen[r] = true
				ranges = append(ranges, r)
			}
		}
		if len(ranges) > 0 {
			out["student_group_ranges"] = ranges
		}
	}
	return out
}

// ---------- 虚拟存储分页（virtual_mem_paging）Stage-1 正则抽取 ----------

var (
	reVMOffsetBits = regexp.MustCompile(`(?i)(?:页内偏移|页内地址|页偏移|Offset)[^\d\n]{0,10}(\d+)\s*(?:位|bit|b)?`)
	reVMVPNBits    = regexp.MustCompile(`(?i)(?:虚页号|虚拟页号|逻辑页号|\bVPN\b)[^\d\n]{0,10}(\d+)\s*(?:位|bit|b)?`)
	reVMPFNBits    = regexp.MustCompile(`(?i)(?:页框号|物理页号|实页号|页帧号|\bPFN\b|\bPPN\b)[^\d\n]{0,10}(\d+)\s*(?:位|bit|b)?`)
	reVMPTSizeLine = regexp.MustCompile(`(?:页表大小|页表总大小|页表容量|页表占(?:用)?(?:空间)?)[^\n，,。；;]{0,60}`)
	reVMPTSizeVal  = regexp.MustCompile(`(?i)(\d+(?:\.\d+)?\s*[KkMmGg]?(?:B|Bytes?|字节|KB|MB|GB|位|bit|bits))`)
	reVMPAHex      = regexp.MustCompile(`(?i)(?:物理地址|实地址|\bPA\b)[^\n，,。；;]{0,20}[=：:≈]\s*(?:0x([0-9a-f]{2,16})\b|([0-9a-f]{2,16})h\b|([0-9a-f]{2,16})\b)`)
	reVMEATLine    = regexp.MustCompile(`(?i)(?:有效访存时间|平均访存时间|\bEAT\b)[^\n，,。；;]{0,60}`)
	reVMEATVal     = regexp.MustCompile(`(?i)(\d+(?:\.\d+)?\s*(?:ns|纳秒|μs|us|微秒)?)`)
)

// normalizeHexToken 统一规范化十六进制地址字符串（去除 0x/H/空格并转大写）。
func normalizeHexToken(s string) string {
	clean := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(s), " ", ""))
	clean = strings.TrimPrefix(clean, "0X")
	clean = strings.TrimSuffix(clean, "H")
	return clean
}

// extractVirtualMemPagingFields 从学生作答 OCR 文本中正则抽取虚拟存储分页核心字段。
func extractVirtualMemPagingFields(text string) map[string]any {
	out := make(map[string]any, 6)
	if m := reVMOffsetBits.FindStringSubmatch(text); len(m) == 2 {
		if n, err := strconv.Atoi(m[1]); err == nil && n > 0 {
			out["student_offset_bits"] = n
		}
	}
	if m := reVMVPNBits.FindStringSubmatch(text); len(m) == 2 {
		if n, err := strconv.Atoi(m[1]); err == nil && n > 0 {
			out["student_vpn_bits"] = n
		}
	}
	if m := reVMPFNBits.FindStringSubmatch(text); len(m) == 2 {
		if n, err := strconv.Atoi(m[1]); err == nil && n > 0 {
			out["student_pfn_bits"] = n
		}
	}
	if clause := reVMPTSizeLine.FindString(text); clause != "" {
		if idx := strings.LastIndex(clause, "="); idx != -1 {
			clause = clause[idx+1:]
		}
		if matches := reVMPTSizeVal.FindAllStringSubmatch(clause, -1); len(matches) > 0 {
			out["student_page_table_size_str"] = strings.TrimSpace(matches[len(matches)-1][1])
		}
	}
	if m := reVMPAHex.FindStringSubmatch(text); len(m) == 4 {
		for _, g := range m[1:] {
			if g != "" {
				out["student_pa_hex"] = "0x" + normalizeHexToken(g)
				break
			}
		}
	}
	if clause := reVMEATLine.FindString(text); clause != "" {
		if idx := strings.LastIndex(clause, "="); idx != -1 {
			clause = clause[idx+1:]
		}
		if matches := reVMEATVal.FindAllStringSubmatch(clause, -1); len(matches) > 0 {
			if s := strings.TrimSpace(matches[len(matches)-1][1]); s != "" {
				out["student_eat_ns"] = s
			}
		}
	}
	return out
}

// isVirtualMemPagingIncomplete 判断虚拟存储分页 Stage-1 抽取字段是否不完整。
func isVirtualMemPagingIncomplete(fields map[string]any, params map[string]any) bool {
	if len(fields) < 3 {
		return true
	}
	// 若题目参数包含 TLB/访存延迟，则检查是否抽到了 EAT
	if params != nil {
		if _, hasTLB := params["tlb_hit_rate"]; hasTLB {
			if _, ok := fields["student_eat_ns"]; !ok {
				return true
			}
		}
		if _, hasVA := params["va_hex"]; hasVA {
			if _, ok := fields["student_pa_hex"]; !ok {
				return true
			}
		}
	}
	return len(fields) < 6
}

// ---------- 指令系统与寻址方式（isa_addressing）Stage-1 正则抽取 ----------

var (
	reISAOneAddrClause  = regexp.MustCompile(`(?i)(?:最多(?:可安排|有)?|最大)?(?:一地址|1地址|单地址)指令(?:条数|数|最多)?[^\n，,。；;]{0,45}`)
	reISAZeroAddrClause = regexp.MustCompile(`(?i)(?:最多(?:可安排|有)?|最大)?(?:零地址|0地址)指令(?:条数|数|最多)?[^\n，,。；;]{0,45}`)
	reISACountUnit      = regexp.MustCompile(`(\d+)\s*(?:条|种|个)`)
	reISAEAHex          = regexp.MustCompile(`(?i)(?:有效地址|\bEA\b)[^\n，,。；;]{0,20}[=：:≈]\s*(?:0x([0-9a-f]{1,16})\b|([0-9a-f]{1,16})h\b|([0-9a-f]{2,16})\b)`)
)

// extractISAAddressingFields 从学生作答 OCR 文本中正则抽取指令系统与寻址方式核心字段。
func extractISAAddressingFields(text string) map[string]any {
	out := make(map[string]any, 3)
	if clause := reISAOneAddrClause.FindString(text); clause != "" {
		if n, ok := extractFinalCountFromClause(clause, reISACountUnit); ok {
			out["student_max_one_addr_count"] = n
		}
	}
	if clause := reISAZeroAddrClause.FindString(text); clause != "" {
		if n, ok := extractFinalCountFromClause(clause, reISACountUnit); ok {
			out["student_max_zero_addr_count"] = n
		}
	}
	if m := reISAEAHex.FindStringSubmatch(text); len(m) == 4 {
		for _, g := range m[1:] {
			if g != "" {
				out["student_ea_hex"] = "0x" + normalizeHexToken(g)
				break
			}
		}
	}
	return out
}

// isISAAddressingIncomplete 判断指令系统与寻址方式 Stage-1 抽取字段是否不完整。
func isISAAddressingIncomplete(fields map[string]any, params map[string]any) bool {
	if len(fields) == 0 {
		return true
	}
	if params != nil {
		if _, hasMode := params["addressing_mode"]; hasMode {
			if _, ok := fields["student_ea_hex"]; !ok {
				return true
			}
		}
		if _, hasTwo := params["two_addr_count"]; hasTwo {
			if _, ok := fields["student_max_one_addr_count"]; !ok {
				return true
			}
		}
	}
	return len(fields) < 3
}
