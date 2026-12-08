package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"smartgrader/backend/internal/model"
)

func TestAnalyzeChecklistNormalizesItems(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"checklist_items\": [{\"label\": \"采分点A\", \"desc\": \"d1\", \"points\": 3, \"mode\": \"l1_semantic\"}, {\"label\": \"采分点B\", \"desc\": \"\", \"points\": 1, \"mode\": \"bogus\"}], \"note\": \"按标准答案拆分\"}"}}]}`))
	}))
	defer srv.Close()
	client := NewLLMClient(LLMConfig{Mode: LLMModeLocal, BaseURL: srv.URL + "/v1", ModelName: "mmpro"}, srv.Client())

	items, note, degraded := client.AnalyzeChecklist(context.Background(), RubricAnalysisInput{
		QuestionNo: "第1题", Title: "CISC 与 RISC 对比", CapabilityTier: model.TierL1Text, MaxScore: 20,
	})
	if degraded {
		t.Fatalf("expected non-degraded analysis")
	}
	if note != "按标准答案拆分" {
		t.Fatalf("unexpected note: %q", note)
	}
	if len(items) != 2 {
		t.Fatalf("expected 2 items, got %+v", items)
	}
	// 合计 4 分 → 按比例归一到满分 20：15 / 5
	if items[0].Points != 15 || items[1].Points != 5 {
		t.Fatalf("expected points scaled to 15/5, got %v / %v", items[0].Points, items[1].Points)
	}
	if items[0].ID != "a1" || items[1].ID != "a2" {
		t.Fatalf("expected stable ids a1/a2, got %v / %v", items[0].ID, items[1].ID)
	}
	// 非法 mode → 题型缺省 l1_semantic
	if items[1].Mode != "l1_semantic" {
		t.Fatalf("expected mode fallback l1_semantic, got %q", items[1].Mode)
	}
}

func TestAnalyzeChecklistDegradedPreset(t *testing.T) {
	client := NewLLMClient(LLMConfig{Mode: LLMModeLocal, BaseURL: "http://127.0.0.1:59999/v1", ModelName: "mmpro"}, nil)
	items, note, degraded := client.AnalyzeChecklist(context.Background(), RubricAnalysisInput{
		Title: "图 3.13 存储器扩展", CapabilityTier: model.TierL3CircuitDrawing, MaxScore: 25,
	})
	if !degraded {
		t.Fatalf("expected degraded on unreachable endpoint")
	}
	// L3 预置清单 5 项兜底
	if len(items) != 5 {
		t.Fatalf("expected 5 preset items, got %+v", items)
	}
	if note == "" {
		t.Fatalf("expected fallback note")
	}
}