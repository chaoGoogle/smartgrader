package service

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/xuri/excelize/v2"
	"golang.org/x/text/encoding/simplifiedchinese"

	"smartgrader/backend/internal/model"
)

// ParseRosterFile 解析上传的学生名单文件（.xlsx/.xlsm 走 excelize，.csv 走文本解析），
// 支持 UTF-8（含 BOM）与 GB18030/GBK 编码，自动识别「学号 / 姓名」表头列；
// 无表头时按第 1 列学号、第 2 列姓名定位。返回去重后的名单草案（学号重复保留首条）。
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

const maxRosterExcelRows = 10_000

func parseRosterExcelRows(data []byte) ([][]string, error) {
	// 限制解压体积与单 XML 体积，防范恶意 .xlsx 解压炸弹导致内存耗尽
	f, err := excelize.OpenReader(bytes.NewReader(data), excelize.Options{
		UnzipSizeLimit:    32 << 20,
		UnzipXMLSizeLimit: 8 << 20,
	})
	if err != nil {
		return nil, fmt.Errorf("解析 Excel 失败：%w", err)
	}
	defer func() { _ = f.Close() }()
	sheets := f.GetSheetList()
	if len(sheets) == 0 {
		return nil, fmt.Errorf("Excel 中没有工作表")
	}
	iter, err := f.Rows(sheets[0])
	if err != nil {
		return nil, fmt.Errorf("读取工作表 %q 失败：%w", sheets[0], err)
	}
	defer func() { _ = iter.Close() }()
	var rows [][]string
	for iter.Next() {
		if len(rows) >= maxRosterExcelRows {
			break
		}
		cols, rowErr := iter.Columns()
		if rowErr != nil {
			return nil, fmt.Errorf("读取工作表 %q 行数据失败：%w", sheets[0], rowErr)
		}
		rows = append(rows, cols)
	}
	return rows, nil
}

// decodeRosterCSVBytes 自动处理 UTF-8 BOM、UTF-16 LE/BE BOM（Excel Unicode 文本导出）
// 及中文 Windows/教务系统导出的 GBK/GB18030 编码。
func decodeRosterCSVBytes(data []byte) string {
	// 剥离 UTF-8 BOM
	if bytes.HasPrefix(data, []byte{0xEF, 0xBB, 0xBF}) {
		return string(data[3:])
	}
	// 兼容 UTF-16 LE / BE BOM
	if len(data) >= 2 && ((data[0] == 0xFF && data[1] == 0xFE) || (data[0] == 0xFE && data[1] == 0xFF)) {
		little := data[0] == 0xFF
		body := data[2:]
		u16 := make([]uint16, 0, len(body)/2)
		for i := 0; i+1 < len(body); i += 2 {
			if little {
				u16 = append(u16, uint16(body[i])|uint16(body[i+1])<<8)
			} else {
				u16 = append(u16, uint16(body[i])<<8|uint16(body[i+1]))
			}
		}
		return strings.TrimPrefix(string(utf16.Decode(u16)), "\ufeff")
	}
	if utf8.Valid(data) {
		return string(data)
	}
	if decoded, err := simplifiedchinese.GB18030.NewDecoder().Bytes(data); err == nil {
		return strings.TrimPrefix(string(decoded), "\ufeff")
	}
	return string(data)
}

// sniffCSVDelimiter 根据前若干非空行嗅探主分隔符，避免分号/制表符分隔的 CSV 遇字段内逗号时整行错位。
func sniffCSVDelimiter(text string) rune {
	counts := map[rune]int{',': 0, ';': 0, '\t': 0, '，': 0}
	sampled := 0
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(strings.TrimRight(line, "\r"))
		if line == "" {
			continue
		}
		inQuote := false
		for _, rn := range line {
			if rn == '"' {
				inQuote = !inQuote
				continue
			}
			if !inQuote {
				if _, ok := counts[rn]; ok {
					counts[rn]++
				}
			}
		}
		sampled++
		if sampled >= 10 {
			break
		}
	}
	best := ','
	bestCount := counts[',']
	for _, cand := range []rune{'\t', ';', '，'} {
		if counts[cand] > bestCount {
			best = cand
			bestCount = counts[cand]
		}
	}
	return best
}

// parseRosterCSVRows 解析 CSV 文本为二维数组（兼容逗号 / 分号 / 中文逗号 / Tab 分隔）。
func parseRosterCSVRows(data []byte) [][]string {
	text := strings.TrimPrefix(decodeRosterCSVBytes(data), "\ufeff")
	delim := sniffCSVDelimiter(text)
	if delim == '，' {
		return fallbackSplitCSVLines(text)
	}
	r := csv.NewReader(strings.NewReader(text))
	r.Comma = delim
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	records, err := r.ReadAll()
	if err != nil {
		return fallbackSplitCSVLines(text)
	}
	out := make([][]string, 0, len(records))
	for _, row := range records {
		if len(row) == 1 && (strings.ContainsRune(row[0], '\t') || strings.ContainsRune(row[0], '，') || strings.ContainsRune(row[0], ';')) {
			out = append(out, splitRosterLinePreserveEmpty(row[0]))
		} else {
			out = append(out, row)
		}
	}
	return out
}

// splitRosterLinePreserveEmpty 按逗号、中文逗号或制表符逐个切分单行，保留连续分隔符之间的空列，防止年级/班级错位。
func splitRosterLinePreserveEmpty(line string) []string {
	var cells []string
	start := 0
	for i, rn := range line {
		if rn == '\t' || rn == '，' || rn == ',' || rn == ';' {
			cells = append(cells, line[start:i])
			start = i + utf8.RuneLen(rn)
		}
	}
	cells = append(cells, line[start:])
	return cells
}

func fallbackSplitCSVLines(text string) [][]string {
	var out [][]string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		out = append(out, splitRosterLinePreserveEmpty(line))
	}
	return out
}

// extractRosterRows 从二维文本提取学生名单：
// 前 5 行内逐行独立探测，仅当单行同时包含「学号」与「姓名/名字」表头时才锁定列索引（防止大标题行跨行污染）；
// 同时自动识别可选的「年级 / 届」与「班级 / 行政班」列，无表头时兼容 2~4 列（学号,姓名[,年级[,班级]]）。
func extractRosterRows(rows [][]string) []model.RosterEntry {
	noCol, nameCol, gradeCol, classCol := -1, -1, -1, -1
	headerRow := -1
	for i := 0; i < len(rows) && i < 5; i++ {
		rowNoCol, rowNameCol, rowGradeCol, rowClassCol := -1, -1, -1, -1
		for j, cell := range rows[i] {
			c := strings.TrimSpace(cell)
			cl := strings.ToLower(c)
			if rowNoCol < 0 && (strings.Contains(c, "学号") || cl == "student_no") {
				rowNoCol = j
			} else if rowNameCol < 0 && (strings.Contains(c, "姓名") || strings.Contains(c, "名字") || cl == "student_name") {
				rowNameCol = j
			} else if rowGradeCol < 0 && (strings.Contains(c, "年级") || c == "届" || cl == "grade") {
				rowGradeCol = j
			} else if rowClassCol < 0 && (strings.Contains(c, "班级") || strings.Contains(c, "行政班") || strings.Contains(c, "自然班") || c == "班别" || cl == "class" || cl == "class_name") {
				rowClassCol = j
			}
		}
		if rowNoCol >= 0 && rowNameCol >= 0 {
			noCol, nameCol, gradeCol, classCol = rowNoCol, rowNameCol, rowGradeCol, rowClassCol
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
		row := rows[i]
		no := normalizeStudentNo(cellAt(row, noCol))
		normKey := strings.ToLower(no)
		if no == "" || seen[normKey] {
			continue
		}
		name := strings.TrimSpace(cellAt(row, nameCol))
		if name == "" {
			name = no
		}
		grade := ""
		className := ""
		if headerRow >= 0 {
			grade = cellAt(row, gradeCol)
			className = cellAt(row, classCol)
		} else if len(row) >= 4 {
			grade = cellAt(row, 2)
			className = cellAt(row, 3)
		} else if len(row) == 3 {
			c2 := cellAt(row, 2)
			if (strings.HasSuffix(c2, "级") || strings.Contains(c2, "年级")) && !strings.Contains(c2, "班") {
				grade = c2
			} else {
				className = c2
			}
		}
		seen[normKey] = true
		out = append(out, model.RosterEntry{
			StudentNo:   no,
			StudentName: name,
			Grade:       grade,
			ClassName:   className,
		})
	}
	return out
}

func cellAt(row []string, idx int) string {
	if idx < 0 || idx >= len(row) {
		return ""
	}
	return strings.TrimSpace(row[idx])
}

func normalizeStudentNo(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimSuffix(s, ".0")
	return s
}
