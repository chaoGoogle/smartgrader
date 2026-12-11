package applog

import (
	"strings"
	"testing"
)

func TestBufferRingAndFiltering(t *testing.T) {
	buf := NewBuffer(3)
	e1 := buf.Append(LevelInfo, "server", "started", "http://127.0.0.1:8000")
	e2 := buf.Append(LevelWarn, "llm", "slow response", "")
	e3 := buf.Append(LevelError, "ocr", "auth failed", "Authorization: Bearer sk-secret1234567890")
	e4 := buf.Append(LevelInfo, "grading", "done", "")

	// Ring buffer capacity=3 drops e1.
	all, lastID := buf.List(0, "", 100)
	if lastID != e4.ID {
		t.Fatalf("lastID=%d, want %d", lastID, e4.ID)
	}
	if len(all) != 3 || all[0].ID != e2.ID || all[2].ID != e4.ID {
		t.Fatalf("unexpected ring contents: %+v", all)
	}

	// Secret redaction
	if strings.Contains(e3.Detail, "sk-secret1234567890") {
		t.Fatalf("secret was not redacted: %q", e3.Detail)
	}
	if !strings.Contains(e3.Detail, "Bearer ****") {
		t.Fatalf("expected Bearer redaction, got: %q", e3.Detail)
	}

	// Incremental since_id
	inc, _ := buf.List(e3.ID, "", 100)
	if len(inc) != 1 || inc[0].ID != e4.ID {
		t.Fatalf("incremental list=%+v, want only e4", inc)
	}

	// Level filter
	errs, _ := buf.List(0, "error", 100)
	if len(errs) != 1 || errs[0].ID != e3.ID {
		t.Fatalf("error filter=%+v, want only e3", errs)
	}

	// Clear preserves monotonic ID
	buf.Clear()
	empty, afterClearLast := buf.List(0, "", 100)
	if len(empty) != 0 || afterClearLast != e4.ID {
		t.Fatalf("after clear: len=%d lastID=%d", len(empty), afterClearLast)
	}
	e5 := buf.Append(LevelInfo, "server", "after clear", "")
	if e5.ID <= e1.ID || e5.ID <= e4.ID {
		t.Fatalf("expected monotonic ID > %d, got %d", e4.ID, e5.ID)
	}
}
