// 一次性夹具生成器：e2e/fixtures/roster.xlsx（Excel 名单导入 E2E 用）。
package main

import (
	"bytes"
	"os"

	"github.com/xuri/excelize/v2"
)

func main() {
	f := excelize.NewFile()
	rows := [][]string{
		{"学号", "姓名"},
		{"202616", "赵六"},
		{"202617", "钱七"},
	}
	for i, row := range rows {
		for j, cell := range row {
			ref, _ := excelize.CoordinatesToCellName(j+1, i+1)
			if err := f.SetCellValue("Sheet1", ref, cell); err != nil {
				panic(err)
			}
		}
	}
	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		panic(err)
	}
	if err := os.WriteFile("../frontend/e2e/fixtures/roster.xlsx", buf.Bytes(), 0o644); err != nil {
		panic(err)
	}
}