package service

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"strings"

	"github.com/xuri/excelize/v2"

	"smartgrader/backend/internal/model"
)

// ParseRosterFile 解析上传的学生名单文件（.xlsx/.xlsm 走 excelize，.csv 走文本解析），
// 自动识别「学号 / 姓名」表头列；无表头时按第 1 列学号、第 2 列姓名定位。
// 返回去重后的名单草案（学号重复保留首条），由前端回填名单弹窗、教师确认后保存。
func ParseRosterFile(filename string, data []byte) ([]model.RosterEntry, error) {
	lower := strings.ToLower(strings.TrimSpace(filename))
	switch {
	case strings.HasSuffix(lower, ".csv"):
		return extractRosterRows(parseRosterCSVRows(data)), nil
	case strings.HasSuffix(lower, ".xlsx"), strings.HasSuffix(lower, ".xlsm"),
		strings.HasSuffix(lower, ".xltx"), strings.HasSuffix(lower, ".xltm"):
		rows, err := parseRosterExcelRows(data)
		if err != nil {
			return nil, err
		}
		return extractRosterRows(rows), nil
	case strings.HasSuffix(lower, ".xls"):
		return nil, fmt.Errorf("暂不支持旧版 .xls，请另存为 .xlsx 或 .csv 后重试")
	default:
		return nil, fmt.Errorf("不支持的文件类型：%s（支持 .xlsx / .csv）", filename)
	}
}

// parseRosterExcelRows 用 excelize 读取首个工作表为二维文本。
func parseRosterExcelRows(data []byte) ([][]string, error) {
	f, err := excelize.OpenReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("解析 Excel 失败：%w", err)
	}
	defer func() { _ = f.Close() }()
	sheets := f.GetSheetList()
	if len(sheets) == 0 {
		return nil, fmt.Errorf("Excel 中没有工作表")
	}
	rows, err := f.GetRows(sheets[0])
	if err != nil {
		return nil, fmt.Errorf("读取工作表 %q 失败：%w", sheets[0], err)
	}
	return rows, nil
}

// parseRosterCSVRows 解析 CSV 文本为二维数组（兼容逗号/中文逗号/Tab 分隔）。
func parseRosterCSVRows(data []byte) [][]string {
	text := strings.TrimPrefix(string(data), "\ufeff")
	r := csv.NewReader(strings.NewReader(text))
	r.Comma = ','
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	records, err := r.ReadAll()
	if err != nil {
		// 整体含中文逗号/Tab 时退化为逐行手工切分
		var out [][]string
		for _, line := range strings.Split(text, "\n") {
			line = strings.TrimRight(line, "\r")
			if strings.TrimSpace(line) == "" {
				continue
			}
			cells := strings.FieldsFunc(line, func(rn rune) bool {
				return rn == ',' || rn == '，' || rn == '\t'
			})
			out = append(out, cells)
		}
		return out
	}
	return records
}

// extractRosterRows 从二维文本提取学生名单：
// 前 5 行内探测含「学号」与「姓名」的表头行并定位列；无表头时按 0/1 列定位。
// 学号去重（保留首条）、空学号跳过、姓名缺省以学号兜底、Excel 数值尾 ".0" 清理。
func extractRosterRows(rows [][]string) []model.RosterEntry {
	noCol, nameCol := -1, -1
	headerRow := -1
	for i := 0; i < len(rows) && i < 5; i++ {
		for j, cell := range rows[i] {
			c := strings.TrimSpace(cell)
			if noCol < 0 && strings.Contains(c, "学号") {
				noCol = j
			}
			if nameCol < 0 && (strings.Contains(c, "姓名") || strings.Contains(c, "名字")) {
				nameCol = j
			}
		}
		if noCol >= 0 && nameCol >= 0 {
			headerRow = i
			break
		}
	}

	var out []model.RosterEntry
	seen := make(map[string]bool, len(rows))
	start := 0
	if headerRow >= 0 {
		start = headerRow + 1
	} else {
		noCol, nameCol = 0, 1
	}
	for i := start; i < len(rows); i++ {
		no := normalizeStudentNo(cellAt(rows[i], noCol))
		if no == "" || seen[no] {
			continue
		}
		name := strings.TrimSpace(cellAt(rows[i], nameCol))
		if name == "" {
			name = no
		}
		seen[no] = true
		out = append(out, model.RosterEntry{StudentNo: no, StudentName: name})
	}
	return out
}

func cellAt(row []string, idx int) string {
	if idx < 0 || idx >= len(row) {
		return ""
	}
	return strings.TrimSpace(row[idx])
}

// normalizeStudentNo 清理 Excel 数值单元格的尾 ".0"（如 "202601.0" → "202601"）。
func normalizeStudentNo(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimSuffix(s, ".0")
	return s
}