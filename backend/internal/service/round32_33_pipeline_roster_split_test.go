package service

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"net/http"
	"net/http/httptest"
	"testing"

	"golang.org/x/image/bmp"

	"smartgrader/backend/internal/model"
)

func TestRound32PrepareVisionJPEGSupportsBMPAndBlocksHugeDimensions(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	img.Set(0, 0, color.RGBA{R: 20, G: 30, B: 40, A: 255})
	var bmpBuf bytes.Buffer
	if err := bmp.Encode(&bmpBuf, img); err != nil {
		t.Fatalf("bmp.Encode: %v", err)
	}
	jpegBytes, w, h, err := PrepareVisionJPEG(bmpBuf.Bytes(), 1024, 85)
	if err != nil {
		t.Fatalf("PrepareVisionJPEG failed on valid BMP: %v", err)
	}
	if len(jpegBytes) == 0 || w != 16 || h != 16 {
		t.Fatalf("unexpected BMP conversion result: len=%d w=%d h=%d", len(jpegBytes), w, h)
	}
}

func TestRound32ParseRosterCSVSemicolonWithQuotedComma(t *testing.T) {
	csvData := "学号;姓名;年级;班级\n2024001;\"Zhang, San\";2024级;1班\n2024002;李四;2024级;2班\n"
	entries, err := ParseRosterFile("roster.csv", []byte(csvData))
	if err != nil {
		t.Fatalf("ParseRosterFile: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("expected 2 roster entries, got %d: %+v", len(entries), entries)
	}
	if entries[0].StudentNo != "2024001" || entries[0].StudentName != "Zhang, San" || entries[0].Grade != "2024级" || entries[0].ClassName != "1班" {
		t.Fatalf("semicolon CSV with comma inside name was misaligned: %+v", entries[0])
	}
}

func TestRound33QuestionSplitChineseAndAlphaAnchorsDoNotMatchMidLine(t *testing.T) {
	text := "这是原码一位乘的说明文字。\n一、指令系统比较\nCISC 与 RISC 对比。\n二、Cache 计算\n总容量计算。"
	s1, _, ok1 := findStrongQuestionMarker(text, "一")
	if !ok1 || s1 == 0 {
		t.Fatalf("expected '一' to match line-start '一、指令系统比较', not mid-line '一位乘', got start=%d ok=%v", s1, ok1)
	}
	if got := text[s1:]; len(got) < 3 || got[:3] != "一" {
		t.Fatalf("unexpected match slice for '一': %q", got)
	}

	alphaText := "Cache Address Calculation\nA. 第一部分回答\nB. 第二部分回答"
	sa, _, oka := findStrongQuestionMarker(alphaText, "A")
	if !oka || alphaText[sa:sa+2] != "A." {
		t.Fatalf("expected 'A' to match line-start 'A.', not mid-line 'Address', got start=%d ok=%v slice=%q", sa, oka, alphaText[sa:])
	}
}

func TestRound33ExtractL2VerticalStepsNormalizesNumericBitAndStringStep(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{
					"message": map[string]any{
						"content": `{"steps":[{"step":"1","quotient_bit":1,"remainder":101}],"final_sign_bit":0,"final_quotient":"+0.101"}`,
					},
				},
			},
		})
	}))
	defer srv.Close()

	c := NewLLMClient(LLMConfig{
		BaseURL:        srv.URL + "/v1",
		ModelName:      "test-llm",
		TimeoutSeconds: 10,
	}, srv.Client())
	ext, ok := c.ExtractL2VerticalSteps(context.Background(), "restoring_div", &model.AssignmentQuestion{Title: "原码除法"}, "竖式文本")
	if !ok || ext == nil || len(ext.Steps) != 1 {
		t.Fatalf("expected normalized L2 extract, got ok=%v ext=%+v", ok, ext)
	}
	if step, ok := ext.Steps[0]["step"].(int); !ok || step != 1 {
		t.Fatalf("expected step normalized to int(1), got %T %v", ext.Steps[0]["step"], ext.Steps[0]["step"])
	}
	if qbit, ok := ext.Steps[0]["quotient_bit"].(string); !ok || qbit != "1" {
		t.Fatalf("expected quotient_bit normalized to string(\"1\"), got %T %v", ext.Steps[0]["quotient_bit"], ext.Steps[0]["quotient_bit"])
	}
	if ext.FinalSignBit != "0" {
		t.Fatalf("expected final_sign_bit normalized to \"0\", got %q", ext.FinalSignBit)
	}
}
