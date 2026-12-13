package verifiers

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
)

// TestRound40BaseCapacityAndFormatLabel 验证 base.go 的容量解析与 0 值格式化修复。
func TestRound40BaseCapacityAndFormatLabel(t *testing.T) {
	// 1. FormatCapacityLabel(0) 应返回 "0位" 而非 "0G位"
	if got := FormatCapacityLabel(0); got != "0位" {
		t.Fatalf("FormatCapacityLabel(0) = %q, want %q", got, "0位")
	}

	// 2. 拒绝小数静默截断与负数输入
	if _, err := ParseCapacityToBits(12.5, 0); err == nil {
		t.Fatalf("期望拒绝小数 float64(12.5)")
	}
	if _, err := ParseCapacityToBits(-64, 0); err == nil {
		t.Fatalf("期望拒绝负数 int(-64)")
	}
	if _, err := ParseCapacityToBits("-64KB", 0); err == nil {
		t.Fatalf("期望拒绝负数字符串 -64KB")
	}

	// 3. 大小写不敏感单位变体支持（区分单字符 B=字节 与 b=位）
	cases := []struct {
		raw      string
		wordBits int
		wantBits int64
	}{
		{"148KBit", 0, 148 * 1024},
		{"64KB", 0, 64 * 1024 * 8},
		{"4Mbit", 0, 4 * 1024 * 1024},
		{"8b", 0, 8},
		{"8B", 0, 64},
		{"16字", 32, 512},
	}
	for _, tc := range cases {
		got, err := ParseCapacityToBits(tc.raw, tc.wordBits)
		if err != nil {
			t.Fatalf("ParseCapacityToBits(%q) 失败：%v", tc.raw, err)
		}
		if got != tc.wantBits {
			t.Fatalf("ParseCapacityToBits(%q) = %d, want %d", tc.raw, got, tc.wantBits)
		}
	}

	// 4. 按字寻址但 wordSizeBits <= 0 时返回明确错误
	if _, err := ParseCapacityToBits("16字", 0); err == nil {
		t.Fatalf("期望 wordSizeBits<=0 且按字寻址时返回错误")
	}
	if _, err := ParseCapacityToBits("16words", -8); err == nil {
		t.Fatalf("期望 wordSizeBits<0 且按字寻址时返回错误")
	}
}

// TestRound40RouterPluginMetaAndErrorTagNormalization 验证 10 个插件元数据与中文错误标签规范化。
func TestRound40RouterPluginMetaAndErrorTagNormalization(t *testing.T) {
	plugins := ListPlugins()
	if len(plugins) != 10 {
		t.Fatalf("期望 10 个内置插件，实际 %d 个", len(plugins))
	}
	for _, p := range plugins {
		if p.PluginID == "" || p.Name == "" || p.Description == "" || p.Category == "" {
			t.Errorf("插件 %+v 基础元数据不完整", p)
		}
		if len(p.COQuestionTypes) == 0 {
			t.Errorf("插件 %s 缺少 COQuestionTypes", p.PluginID)
		}
		if len(p.DefaultRequiredFields) == 0 {
			t.Errorf("插件 %s 缺少 DefaultRequiredFields", p.PluginID)
		}
		if !p.SupportsCarryOver || !p.SupportsOCRUncertain {
			t.Errorf("插件 %s 应声明 SupportsCarryOver 与 SupportsOCRUncertain", p.PluginID)
		}
	}

	// 英文错误码规范化与中文保留
	tagCases := map[string]string{
		"sign_bit_error":        "符号位错误",
		"offset_error":          "块内偏移位宽错误",
		"mantissa_error":        "尾数编码错误",
		"exponent_error":        "移码阶码错误",
		"tag_error":             "主存标记位宽错误",
		"set_index_error":       "组索引位宽错误",
		"hit_miss_error":        "访存命中判定错误",
		"word_groups_error":     "字扩展组数错误",
		"bit_chips_error":       "每组位扩展片数错误",
		"addr_range_error":      "译码地址区间错误",
		"decoder_error":         "译码器输入位数错误",
		"cpi_error":             "流水线CPI错误",
		"speedup_error":         "流水线加速比错误",
		"throughput_error":      "流水线吞吐率错误",
		"total_cycles_error":    "流水线总周期数错误",
		"vpn_error":             "虚页号位宽错误",
		"pfn_error":             "实页号位宽错误",
		"pa_error":              "物理地址转换错误",
		"eat_error":             "有效访问时间EAT错误",
		"page_table_size_error": "页表总容量计算错误",
		"opcode_space_error":    "扩展操作码空间计算错误",
		"ea_error":              "有效地址EA计算错误",
		"pc_increment_error":    "相对寻址PC自增时机遗漏",
		"carry_over_error":      "连带偏差错误",
		"自定义中文标签":               "自定义中文标签",
	}
	for raw, want := range tagCases {
		if got := NormalizeErrorTag(raw); got != want {
			t.Errorf("NormalizeErrorTag(%q) = %q, want %q", raw, got, want)
		}
	}

	// 去重并保序
	deduped := NormalizeErrorTags([]string{"sign_bit_error", "sign_error", "符号位错误", "pc_increment_error", ""})
	if len(deduped) != 2 || deduped[0] != "符号位错误" || deduped[1] != "相对寻址PC自增时机遗漏" {
		t.Fatalf("NormalizeErrorTags 去重结果不符：%v", deduped)
	}
}

// TestRound40VirtualMemPagingVerifier 验证新增虚拟存储分页与 TLB 校验器。
func TestRound40VirtualMemPagingVerifier(t *testing.T) {
	hitRate := 0.9

	// 1. 正常单级页表 + 虚实地址转换 + 串行 TLB EAT
	// VA=32位, PA=24位, Page=4KB (offset=12, vpn=20, pfn=12)
	// 单级页表项 = 2^20 = 1048576，PTE=4B -> 4MB = 4194304B
	// VA=0x00012345, MappedPFN=0x2A -> PA=0x02A345
	// Serial EAT = 0.9*(10+100) + 0.1*(10+200) = 99 + 21 = 120ns
	res, err := Verify(VirtualMemPagingPluginID, map[string]any{
		"virtual_addr_bits":             32,
		"physical_addr_bits":            24,
		"page_size_bytes":               4096,
		"pte_bytes":                     4,
		"virtual_addr_hex":              "0x00012345",
		"mapped_pfn":                    "0x2A",
		"tlb_hit_rate":                  hitRate,
		"tlb_access_ns":                 10.0,
		"mem_access_ns":                 100.0,
		"tlb_mode":                      "serial",
		"max_score":                     14.0,
		"student_offset_bits":           12,
		"student_vpn_bits":              20,
		"student_pfn_bits":              12,
		"student_page_table_entries":    "2^20",
		"student_page_table_size_bytes": "4MB",
		"student_pa_hex":                "0x02A345",
		"student_eat_ns":                "120ns",
	})
	if err != nil {
		t.Fatalf("Verify virtual_mem_paging 失败：%v", err)
	}
	if res["passed"] != true || res["suggested_score"].(float64) != 14.0 {
		t.Fatalf("期望单级分页满分通过，实际 %+v", res)
	}

	// 2. 二级页表（满配）+ 并行 TLB + 缺页代价
	// VA=32位, Page=4KB (offset=12, vpn=20), 2级页表 (10+10), PTE=4B
	// 满配页表项 = 2^10 + 2^20 = 1024 + 1048576 = 1049600, 容量 = 4198400 B
	// Parallel EAT (L=2): 0.9*(10+100) + 0.1*(max(10,100) + 2*100 + 0.01*10000) = 99 + 0.1*(100+200+100) = 139ns
	rep2, err := VerifyVirtualMemPaging(VirtualMemPagingRequest{
		VirtualAddrBits:           32,
		PhysicalAddrBits:          32,
		PageSizeBytes:             4096,
		PTEBytes:                  4,
		PageTableLevels:           2,
		LevelBits:                 []int{10, 10},
		TLBHitRate:                &hitRate,
		TLBAccessNs:               10,
		MemAccessNs:               100,
		TLBMode:                   "parallel",
		PageFaultRate:             0.01,
		PageFaultPenaltyNs:        10000,
		MaxScore:                  12.0,
		AllowCarryOverTolerance:   true,
		StudentOffsetBits:         12,
		StudentVPNBits:            20,
		StudentPFNBits:            20,
		StudentPageTableEntries:   1049600,
		StudentPageTableSizeBytes: 4198400,
		StudentEATNs:              139,
	})
	if err != nil {
		t.Fatalf("VerifyVirtualMemPaging 二级页表失败：%v", err)
	}
	if !rep2.Passed || rep2.SuggestedScore != 12.0 {
		t.Fatalf("期望二级页表+并行TLB满分通过，实际 passed=%v score=%v checks=%+v", rep2.Passed, rep2.SuggestedScore, rep2.Checks)
	}

	// 3. 连带容错：学生把 offset_bits 错算为 10（标准 12），其余按 10 位连带推导
	carryRep, err := VerifyVirtualMemPaging(VirtualMemPagingRequest{
		VirtualAddrBits:           32,
		PhysicalAddrBits:          24,
		PageSizeBytes:             4096,
		PTEBytes:                  4,
		MaxScore:                  10.0,
		AllowCarryOverTolerance:   true,
		StudentOffsetBits:         10,
		StudentVPNBits:            22,
		StudentPFNBits:            14,
		StudentPageTableEntries:   "2^22",
		StudentPageTableSizeBytes: "16MB",
	})
	if err != nil {
		t.Fatalf("VerifyVirtualMemPaging 连带容错失败：%v", err)
	}
	if carryRep.TotalIndependentErrors != 1 || carryRep.TotalCarryOverExemptions != 4 {
		t.Fatalf("期望 1 处独立错误 + 4 处连带免扣，实际 err=%d carry=%d", carryRep.TotalIndependentErrors, carryRep.TotalCarryOverExemptions)
	}
	if carryRep.SuggestedScore != 8.0 {
		t.Fatalf("期望扣 1/5 权重得 8.0 分，实际 %v", carryRep.SuggestedScore)
	}
	if len(carryRep.ErrorTags) != 1 || carryRep.ErrorTags[0] != "页内偏移位宽错误" {
		t.Fatalf("期望中文错误标签 [页内偏移位宽错误]，实际 %v", carryRep.ErrorTags)
	}

	// 4. 权重膨胀防线：未指定 required_fields 时只答 1 项不得拿满分
	antiInflate, err := VerifyVirtualMemPaging(VirtualMemPagingRequest{
		VirtualAddrBits:   32,
		PhysicalAddrBits:  24,
		PageSizeBytes:     4096,
		PTEBytes:          4,
		MaxScore:          10.0,
		StudentOffsetBits: 12,
	})
	if err != nil {
		t.Fatalf("VerifyVirtualMemPaging 权重防线测试失败：%v", err)
	}
	if antiInflate.Passed || antiInflate.SuggestedScore >= 10.0 {
		t.Fatalf("禁止权重膨胀：仅答 1/5 项不应满分，实际 passed=%v score=%v", antiInflate.Passed, antiInflate.SuggestedScore)
	}
}

// TestRound40ISAAddressingVerifier 验证新增指令格式与寻址方式校验器。
func TestRound40ISAAddressingVerifier(t *testing.T) {
	// 1. 扩展操作码空间守恒 + 边界（16位指令，4位地址字段，15条三地址+15条二地址+15条一地址+16条零地址=65536，满编剩余0）
	opRep, err := VerifyISAAddressing(ISAAddressingRequest{
		InstructionBits:         16,
		AddrFieldBits:           4,
		ThreeAddrCount:          15,
		TwoAddrCount:            15,
		OneAddrCount:            15,
		ZeroAddrCount:           16,
		MaxScore:                12.0,
		StudentMaxOneAddrCount:  15, // (65536 - 15*256 - 16) / 16 = 240/16 = 15
		StudentMaxZeroAddrCount: 16, // 65536 - 15*256 - 15*16 = 16
		StudentRemainingOpcodes: 0,
	})
	if err != nil {
		t.Fatalf("VerifyISAAddressing 扩展操作码边界失败：%v", err)
	}
	if !opRep.Passed || opRep.SuggestedScore != 12.0 {
		t.Fatalf("期望扩展操作码边界满分通过，实际 passed=%v score=%v", opRep.Passed, opRep.SuggestedScore)
	}

	// 扩展操作码超限应返回错误（16条三地址已占满 16*4096=65536，再加 1 条一地址即超限）
	if _, err := VerifyISAAddressing(ISAAddressingRequest{
		InstructionBits: 16,
		AddrFieldBits:   4,
		ThreeAddrCount:  16,
		OneAddrCount:    1,
	}); err == nil {
		t.Fatalf("期望编码空间超限时返回错误")
	}

	// 2. 相对寻址 PC 自增遗漏精准诊断
	// PC=0x1000, PCIncrement=4, disp=-8 -> 标准 EA = 0x0FFC；学生漏加 PCIncrement 得 0x0FF8
	relTrapRes, err := Verify(ISAAddressingPluginID, map[string]any{
		"instruction_bits": 0,
		"addr_field_bits":  0,
		"addressing_mode":  "relative",
		"addr_bits":        16,
		"pc_value":         "0x1000",
		"pc_increment":     4,
		"formal_addr":      -8,
		"max_score":        10.0,
		"student_ea_hex":   "0x0FF8",
	})
	if err != nil {
		t.Fatalf("Verify isa_addressing 相对寻址失败：%v", err)
	}
	if relTrapRes["passed"] != false {
		t.Fatalf("漏加 PC 自增不应通过")
	}
	rawTags, _ := relTrapRes["error_tags"].([]any)
	foundPCIncTag := false
	for _, tg := range rawTags {
		if tg == "相对寻址PC自增时机遗漏" {
			foundPCIncTag = true
		}
	}
	if !foundPCIncTag {
		t.Fatalf("期望 error_tags 包含 '相对寻址PC自增时机遗漏'，实际 %v", rawTags)
	}

	// 3. 覆盖 direct / indirect / relative(正确) / base / indexed 5 种寻址方式
	eaCases := []struct {
		name string
		req  ISAAddressingRequest
	}{
		{
			name: "direct",
			req:  ISAAddressingRequest{AddressingMode: "direct", AddrBits: 16, FormalAddr: "0x0240", StudentEAHex: "0x0240"},
		},
		{
			name: "indirect",
			req: ISAAddressingRequest{
				AddressingMode: "indirect",
				AddrBits:       16,
				FormalAddr:     "0x0100",
				MemoryMap:      map[string]any{"0x0100": "0x2050"},
				StudentEAHex:   "0x2050",
			},
		},
		{
			name: "relative_exact",
			req:  ISAAddressingRequest{AddressingMode: "relative", AddrBits: 16, PCValue: "0x1000", PCIncrement: 4, FormalAddr: -8, StudentEAHex: "0x0FFC"},
		},
		{
			name: "base",
			req:  ISAAddressingRequest{AddressingMode: "base", AddrBits: 16, BaseRegValue: "0x3000", FormalAddr: "0x0024", StudentEAHex: "0x3024"},
		},
		{
			name: "indexed",
			req:  ISAAddressingRequest{AddressingMode: "indexed", AddrBits: 16, IndexRegValue: "0x0010", FormalAddr: "0x4000", StudentEAHex: "0x4010"},
		},
	}
	for _, tc := range eaCases {
		r, err := VerifyISAAddressing(tc.req)
		if err != nil {
			t.Fatalf("寻址方式 %s 失败：%v", tc.name, err)
		}
		if !r.Passed {
			t.Fatalf("寻址方式 %s 期望通过，实际 %+v", tc.name, r.Checks)
		}
	}
}

// TestRound40RegressionSignMagBoothRestoringCacheDirect 回归验证前 4 个早期校验器的 P0/P1 修复。
func TestRound40RegressionSignMagBoothRestoringCacheDirect(t *testing.T) {
	// 1. sign_mag_mul：单字符 FinalProduct="0" 不报错且可正常判定；中文 ErrorTags
	smRep, err := VerifySignMagMul(SignMagMulRequest{
		X:            "+0.1101",
		Y:            "+0.1011",
		GuardBits:    2,
		FinalSignBit: strPtr("1"),
		FinalProduct: strPtr("0"),
		Steps: []SignMagMulStepInput{
			{Step: 1, Operation: strPtr("+X"), ShiftedPartialProduct: strPtr("000110"), ShiftedMultiplierLow: strPtr("1101")},
			{Step: 2, Operation: strPtr("+X"), ShiftedPartialProduct: strPtr("001001"), ShiftedMultiplierLow: strPtr("1110")},
			{Step: 3, Operation: strPtr("+0"), ShiftedPartialProduct: strPtr("000100"), ShiftedMultiplierLow: strPtr("1111")},
			{Step: 4, Operation: strPtr("+X"), ShiftedPartialProduct: strPtr("001000"), ShiftedMultiplierLow: strPtr("1111")},
		},
		MaxScore: 30.0,
	})
	if err != nil {
		t.Fatalf("sign_mag_mul 单字符 FinalProduct='0' 不应报错：%v", err)
	}
	if len(smRep.ErrorTags) == 0 {
		t.Fatalf("期望输出中文 ErrorTags，实际为空")
	}

	// 2. booth_mul："+-0.1011" OCR 噪点判定为 StatusOCRUncertain，且支持 AssumeMissingIsOCRUncertain
	bmRep, err := VerifyBoothMul(BoothMulRequest{
		X:                           "-0.1101",
		Y:                           "+0.1011",
		MaxScore:                    30.0,
		AllowCarryOverTolerance:     true,
		AssumeMissingIsOCRUncertain: true,
		Steps: []BoothStepInput{
			{Step: 1, AfterStepP: "000110", AfterStepQ: strPtr("11010")},
		},
		FinalProduct: strPtr("+-0.1011"),
	})
	if err != nil {
		t.Fatalf("VerifyBoothMul 失败：%v", err)
	}
	if bmRep.ProductCheck.Status != StatusOCRUncertain {
		t.Fatalf("期望 '+-0.1011' 判定为 StatusOCRUncertain，实际 %s", bmRep.ProductCheck.Status)
	}
	if bmRep.TotalOCRUncertain < 2 {
		t.Fatalf("期望缺失步骤 + 噪点最终乘积均计入 OCR 存疑，实际 %d", bmRep.TotalOCRUncertain)
	}

	// 3. restoring_div：不等长小数对齐 + 加减交替法末步负余数恢复正余数兼容 + 最终商连带容错
	// X=-0.101 (len 3), Y=+0.1101 (len 4) -> scale=4: X=0.1010, Y=0.1101
	rdRep, err := VerifyRestoringDiv(RestoringDivRequest{
		X:                       "-0.101",
		Y:                       "+0.1101",
		Mode:                    "non_restoring",
		MaxScore:                20.0,
		AllowCarryOverTolerance: true,
	})
	if err != nil {
		t.Fatalf("不等长小数 restoring_div 失败：%v", err)
	}
	if rdRep.ExpectedQuotient == "" || len(rdRep.StepDiffs) != 5 {
		t.Fatalf("期望按 scale=max(3,4)=4 对齐生成 scale+1=5 步，实际 %d 步", len(rdRep.StepDiffs))
	}

	// 加减交替法末步负余数恢复为正余数应通过（X=+0.1011, Y=+0.1101 -> 末步余数为负）
	stdNR, err := VerifyRestoringDiv(RestoringDivRequest{X: "+0.1011", Y: "+0.1101", Mode: "non_restoring", MaxScore: 20.0})
	if err != nil {
		t.Fatalf("VerifyRestoringDiv 标准生成失败：%v", err)
	}
	lastStd := stdNR.StepDiffs[len(stdNR.StepDiffs)-1]
	if strings.HasPrefix(lastStd.ExpectedRemainder, "1") {
		steps := make([]DivStepInput, len(stdNR.StepDiffs))
		for i, sc := range stdNR.StepDiffs {
			rem := sc.ExpectedRemainder
			steps[i] = DivStepInput{
				Step:        sc.Step,
				QuotientBit: sc.ExpectedQBit,
				Remainder:   &rem,
			}
		}
		width := len(lastStd.ExpectedRemainder)
		remVal := 0
		for _, ch := range lastStd.ExpectedRemainder {
			remVal = (remVal << 1) | int(ch-'0')
		}
		absYVal := 0b1101
		restored := (remVal + absYVal) & ((1 << width) - 1)
		steps[len(steps)-1].Remainder = strPtr(formatBitsFixed(restored, width))
		nrPass, err := VerifyRestoringDiv(RestoringDivRequest{
			X:                       "+0.1011",
			Y:                       "+0.1101",
			Mode:                    "non_restoring",
			Steps:                   steps,
			FinalQuotient:           strPtr(stdNR.ExpectedQuotient),
			MaxScore:                20.0,
			AllowCarryOverTolerance: true,
		})
		if err != nil {
			t.Fatalf("加减交替法恢复余数校验失败：%v", err)
		}
		if !nrPass.Passed {
			t.Fatalf("加减交替法末步恢复正余数应判定通过，实际 %+v", nrPass.StepDiffs[len(nrPass.StepDiffs)-1])
		}
	}

	// 4. cache_direct_map：classifyBoxRole 正确区分行号；Offset 错误不重复扣分
	if role := classifyBoxRole("主存块在Cache中的行号"); role != "index" {
		t.Fatalf("classifyBoxRole('主存块在Cache中的行号') = %q, want 'index'", role)
	}
	// 学生把 Offset 错算为 3（标准 4），但三格框里也按 (19, 10, 3) 自洽标注 -> 不应重复扣分（仅扣 address_bit_widths）
	cdRep, err := VerifyCacheDirectMap(CacheDirectMapRequest{
		MainMemAddrBits:       32,
		WordSizeBits:          32,
		WordsPerBlock:         4,
		CacheDataWords:        4096,
		AddressingMode:        "byte",
		WriteBack:             true,
		DiagramAsScoringPoint: true,
		MaxScore:              25.0,
		StudentBoxes: []CacheBoxItem{
			{Label: "主存字块标记", Bits: 19},
			{Label: "主存块在Cache中的行号", Bits: 10},
			{Label: "块内地址", Bits: 3},
		},
		StudentTagEntryBits:  intPtr(21),
		StudentTotalCapacity: "149K位",
	})
	if err != nil {
		t.Fatalf("VerifyCacheDirectMap 失败：%v", err)
	}
	foundBoxCarry := false
	for _, ck := range cdRep.Checks {
		if ck.FieldName == "three_box_diagram" {
			if ck.Status == StatusCarryOverExempt && !ck.Deducted {
				foundBoxCarry = true
			} else {
				t.Fatalf("期望三格框触发连带免扣避免重复扣分，实际 %+v", ck)
			}
		}
	}
	if !foundBoxCarry {
		t.Fatalf("未找到 three_box_diagram 校验项")
	}
	if len(cdRep.ErrorTags) == 0 {
		t.Fatalf("期望 cache_direct_map 输出中文 ErrorTags")
	}
}

// TestRound40RegressionSetAssocMemExpIEEE754Pipeline 回归验证后 4 个校验器的全部 P0/P1 修复。
func TestRound40RegressionSetAssocMemExpIEEE754Pipeline(t *testing.T) {
	// 1. cache_set_assoc：旧参数别名 + 权重膨胀防线 + 混合十六进制序列 ["0010", "001A"] + tag_entry_bits 连带容错
	var csaReq CacheSetAssocRequest
	aliasJSON := `{
		"main_mem_addr_bits": 16,
		"block_bytes": 16,
		"cache_bytes": 256,
		"ways": 2,
		"write_back": true,
		"access_sequence": ["0010", "001A"],
		"max_score": 10.0,
		"student_tag_bits": 10,
		"student_set_index_bits": 3,
		"student_offset_bits": 4,
		"student_tag_entry_bits": 13,
		"student_total_capacity": "2256位",
		"student_hit_count": 1,
		"student_hit_rate": "50%"
	}`
	if err := json.Unmarshal([]byte(aliasJSON), &csaReq); err != nil {
		t.Fatalf("cache_set_assoc 旧别名反序列化失败：%v", err)
	}
	csaReq.AllowCarryOverTolerance = true
	csaRep, err := VerifyCacheSetAssoc(csaReq)
	if err != nil {
		t.Fatalf("VerifyCacheSetAssoc 失败：%v", err)
	}
	// ["0010", "001A"] 按十六进制解析均为块 0x001，第 2 次必命中 -> ExpectedHitCount == 1
	if csaRep.ExpectedHits != 1 {
		t.Fatalf("期望混合十六进制序列 ['0010','001A'] 命中 1 次，实际 %d", csaRep.ExpectedHits)
	}
	// tag_bits=10 错（标准 9），tag_entry_bits=13（10+1+1+1=13）应触发连带免扣
	if csaRep.TotalCarryOverExemptions < 1 {
		t.Fatalf("期望 tag_entry_bits 触发连带免扣，实际 carry=%d", csaRep.TotalCarryOverExemptions)
	}

	// 权重膨胀防线：未传 required_fields 时只答 1 个字段不能拿满分
	csaInflate, err := VerifyCacheSetAssoc(CacheSetAssocRequest{
		MainMemAddrBits:   16,
		BlockSizeBytes:    16,
		CacheLines:        16,
		Ways:              2,
		MaxScore:          10.0,
		StudentOffsetBits: intPtr(4),
	})
	if err != nil {
		t.Fatalf("cache_set_assoc 权重防线失败：%v", err)
	}
	if csaInflate.Passed || csaInflate.SuggestedScore >= 10.0 {
		t.Fatalf("禁止权重膨胀：只答 1 项不应满分，实际 score=%v", csaInflate.SuggestedScore)
	}

	// 2. memory_expansion：旧别名 + 非零基址 0x8000 地址线=16 + 反向区间判错 + group_ranges 按比例计分
	var meReq MemoryExpansionRequest
	meAliasJSON := `{
		"target_words": 32768,
		"target_bits": 16,
		"chip_words": 8192,
		"chip_bits": 8,
		"base_addr_hex": "0x8000",
		"max_score": 20.0
	}`
	if err := json.Unmarshal([]byte(meAliasJSON), &meReq); err != nil {
		t.Fatalf("memory_expansion 旧别名反序列化失败：%v", err)
	}
	// 0x8000 起始 + 32768 (0x8000) -> 最高地址 0xFFFF -> 需 16 根地址线
	wg, bc, tc, cal, tal, dec := 4, 2, 8, 13, 16, 2
	meReq.StudentWordGroups = &wg
	meReq.StudentBitChipsPerGroup = &bc
	meReq.StudentTotalChips = &tc
	meReq.StudentChipAddrLines = &cal
	meReq.StudentTotalAddrLines = &tal
	meReq.StudentDecoderInputs = &dec
	// 4 组中 2 组正确、1 组反向（应判错非 OCR 存疑）、1 组错
	meReq.StudentGroupRanges = []string{"0x8000-0x9FFF", "0xA000-0xBFFF", "FFFFH-E000H", "0x0000-0x1FFF"}
	meRep, err := VerifyMemoryExpansion(meReq)
	if err != nil {
		t.Fatalf("VerifyMemoryExpansion 失败：%v", err)
	}
	if meRep.ExpectedTotalAddrLines != 16 {
		t.Fatalf("非零基址 0x8000 期望总地址线=16，实际 %d", meRep.ExpectedTotalAddrLines)
	}
	if meRep.TotalOCRUncertain != 0 {
		t.Fatalf("反向地址区间不得误判为 OCR 存疑，实际 TotalOCRUncertain=%d", meRep.TotalOCRUncertain)
	}
	foundReversed := false
	for _, tg := range meRep.ErrorTags {
		if tg == "地址区间起止顺序颠倒" {
			foundReversed = true
		}
	}
	if !foundReversed {
		t.Fatalf("期望标记 '地址区间起止顺序颠倒'，实际 %v", meRep.ErrorTags)
	}
	// 检查 group_ranges 获得了部分比例分（2/4 > 0 且 < 满分权重）
	for _, ck := range meRep.Checks {
		if ck.FieldName == "group_ranges" {
			if ck.EarnedPoints <= 0 || ck.EarnedPoints >= ck.WeightPoints {
				t.Fatalf("期望 group_ranges 按比例计分（2/4），实际 earned=%v weight=%v", ck.EarnedPoints, ck.WeightPoints)
			}
		}
	}

	// 3. ieee754_float：纯 0/1 十进制移码 "100"/"1010" + 分数输入 "-27/32" + "+∞"/"-∞"/"2^-3"
	// 单精度 2^-27 的移码为十进制 100（"100" 由纯 0/1 组成，不得误判为二进制 4）
	expSingleRep, err := VerifyIEEE754Float(IEEE754FloatRequest{
		Precision:           "single",
		Direction:           "dec_to_ieee",
		InputValue:          "2^-27",
		MaxScore:            10.0,
		StudentSignBit:      strPtr("0"),
		StudentExponentBits: strPtr("100"),
		StudentMantissaBits: strPtr(strings.Repeat("0", 23)),
		StudentHex:          strPtr("0x32000000"),
	})
	if err != nil || !expSingleRep.Passed {
		t.Fatalf("单精度纯0/1十进制移码 '100' 应通过，实际 err=%v passed=%v checks=%+v", err, expSingleRep != nil && expSingleRep.Passed, expSingleRep)
	}
	// 双精度 2^-13 的移码为十进制 1010（"1010" 由纯 0/1 组成，不得误判为二进制 10）
	expDoubleRep, err := VerifyIEEE754Float(IEEE754FloatRequest{
		Precision:           "double",
		Direction:           "dec_to_ieee",
		InputValue:          "2^-13",
		MaxScore:            10.0,
		StudentSignBit:      strPtr("0"),
		StudentExponentBits: strPtr("1010"),
		StudentMantissaBits: strPtr(strings.Repeat("0", 52)),
		StudentHex:          strPtr("0x3F20000000000000"),
	})
	if err != nil || !expDoubleRep.Passed {
		t.Fatalf("双精度纯0/1十进制移码 '1010' 应通过，实际 err=%v passed=%v", err, expDoubleRep != nil && expDoubleRep.Passed)
	}
	fracRep, err := VerifyIEEE754Float(IEEE754FloatRequest{
		Precision:           "single",
		Direction:           "dec_to_ieee",
		InputValue:          "-27/32",
		MaxScore:            10.0,
		StudentSignBit:      strPtr("1"),
		StudentExponentBits: strPtr("01111110"),
		StudentMantissaBits: strPtr("10110000000000000000000"),
		StudentHex:          strPtr("0xBF580000"),
	})
	if err != nil {
		t.Fatalf("分数输入 '-27/32' 不应失败：%v", err)
	}
	if !fracRep.Passed {
		t.Fatalf("分数输入 '-27/32' 应满分通过，实际 %+v", fracRep.Checks)
	}
	if v, err := parseStudentDecimalValue("+∞"); err != nil || !math.IsInf(v, 1) {
		t.Fatalf("解析 '+∞' 失败：v=%v err=%v", v, err)
	}
	if v, err := parseStudentDecimalValue("-∞"); err != nil || !math.IsInf(v, -1) {
		t.Fatalf("解析 '-∞' 失败：v=%v err=%v", v, err)
	}
	if v, err := parseStudentDecimalValue("2^(-3)"); err != nil || math.Abs(v-0.125) > 1e-12 {
		t.Fatalf("解析 '2^(-3)' 失败：v=%v err=%v", v, err)
	}

	// 4. pipeline_perf：MIPS/条/μs 单位换算 + 小吞吐率相对误差 + CPI 连带容错
	// k=5, n=100, clk=2ns -> T=208ns, TP=100/208 ≈ 0.480769 条/ns = 480.769 MIPS
	ppRep, err := VerifyPipelinePerf(PipelinePerfRequest{
		Stages:             5,
		InstructionCount:   100,
		ClockCycleNs:       2.0,
		RequiredFields:     []string{"total_time_ns", "throughput"},
		MaxScore:           10.0,
		StudentTotalTimeNs: "104 周期",
		StudentThroughput:  "480.77 MIPS",
	})
	if err != nil {
		t.Fatalf("VerifyPipelinePerf MIPS 单位换算失败：%v", err)
	}
	if !ppRep.Passed {
		t.Fatalf("480.77 MIPS 与 104 周期应换算通过，实际 %+v", ppRep.Checks)
	}
	// 小吞吐率容差：0.0001 与 0.0005 误差 400% 必须判错（不再受 1e-3 绝对误差误放行）
	if withinPipelineTol(0.0001, 0.0005) {
		t.Fatalf("小吞吐率 0.0001 与 0.0005 误差 400%% 不应判定相等")
	}
	// CPI 连带容错：学生总时间错算为 220ns（标准 208ns），但按 220/(2*100)=1.1 算 CPI 应触发连带免扣
	cpiCarry, err := VerifyPipelinePerf(PipelinePerfRequest{
		Stages:                  5,
		InstructionCount:        100,
		ClockCycleNs:            2.0,
		RequiredFields:          []string{"total_time_ns", "cpi"},
		MaxScore:                10.0,
		AllowCarryOverTolerance: true,
		StudentTotalTimeNs:      "220ns",
		StudentCPI:              "1.1",
	})
	if err != nil {
		t.Fatalf("VerifyPipelinePerf CPI 连带容错失败：%v", err)
	}
	if cpiCarry.TotalIndependentErrors != 1 || cpiCarry.TotalCarryOverExemptions != 1 {
		t.Fatalf("期望 CPI 触发连带免扣（1 独立错 + 1 连带免扣），实际 err=%d carry=%d",
			cpiCarry.TotalIndependentErrors, cpiCarry.TotalCarryOverExemptions)
	}
}

func formatBitsFixed(val, width int) string {
	b := make([]byte, width)
	for i := width - 1; i >= 0; i-- {
		if (val & 1) == 1 {
			b[i] = '1'
		} else {
			b[i] = '0'
		}
		val >>= 1
	}
	return string(b)
}

func intPtr(v int) *int { return &v }
