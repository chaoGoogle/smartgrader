package applog

import (
	"fmt"
	"log"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Level represents the severity of a runtime log entry.
type Level string

const (
	LevelInfo  Level = "INFO"
	LevelWarn  Level = "WARN"
	LevelError Level = "ERROR"
)

// Entry is a single structured runtime log item exposed to the UI log viewer.
type Entry struct {
	ID        int64  `json:"id"`
	Timestamp string `json:"timestamp"`
	Level     Level  `json:"level"`
	Source    string `json:"source"`
	Message   string `json:"message"`
	Detail    string `json:"detail,omitempty"`
}

// Buffer is a thread-safe ring buffer of recent runtime logs.
type Buffer struct {
	mu      sync.RWMutex
	entries []Entry
	maxSize int
	nextID  int64
}

var (
	defaultMaxSize = loadBufferSize()
	globalBuf      = NewBuffer(defaultMaxSize)

	bearerSecretRe = regexp.MustCompile(`(?i)(Bearer\s+)([^\s"',;]+)`)
	skSecretRe     = regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{8,}\b`)
)

func loadBufferSize() int {
	raw := strings.TrimSpace(os.Getenv("LOG_BUFFER_SIZE"))
	if raw == "" {
		return 500
	}
	if n, err := strconv.Atoi(raw); err == nil && n >= 50 && n <= 5000 {
		return n
	}
	return 500
}

// NewBuffer constructs a bounded log buffer.
func NewBuffer(maxSize int) *Buffer {
	if maxSize <= 0 {
		maxSize = 500
	}
	return &Buffer{
		entries: make([]Entry, 0, maxSize),
		maxSize: maxSize,
	}
}

// Default returns the process-wide runtime log buffer.
func Default() *Buffer {
	return globalBuf
}

// Sanitize redacts API keys and bearer tokens before logging.
func Sanitize(s string) string {
	if s == "" {
		return ""
	}
	s = bearerSecretRe.ReplaceAllString(s, "${1}****")
	s = skSecretRe.ReplaceAllString(s, "sk-****")
	return s
}

// Append adds a log entry to the buffer and returns it.
func (b *Buffer) Append(level Level, source, message, detail string) Entry {
	if b == nil {
		return Entry{}
	}
	if level == "" {
		level = LevelInfo
	}
	if strings.TrimSpace(source) == "" {
		source = "server"
	}
	cleanMsg := Sanitize(strings.TrimSpace(message))
	cleanDetail := Sanitize(strings.TrimSpace(detail))

	b.mu.Lock()
	b.nextID++
	e := Entry{
		ID:        b.nextID,
		Timestamp: time.Now().Format("2006-01-02 15:04:05.000"),
		Level:     level,
		Source:    strings.TrimSpace(source),
		Message:   cleanMsg,
		Detail:    cleanDetail,
	}
	if len(b.entries) >= b.maxSize {
		copy(b.entries, b.entries[1:])
		b.entries[len(b.entries)-1] = e
	} else {
		b.entries = append(b.entries, e)
	}
	b.mu.Unlock()
	return e
}

// List returns log entries with ID > sinceID, optionally filtered by level and limited to the last `limit` items.
func (b *Buffer) List(sinceID int64, level string, limit int) ([]Entry, int64) {
	if b == nil {
		return []Entry{}, 0
	}
	levelFilter := strings.ToUpper(strings.TrimSpace(level))

	b.mu.RLock()
	defer b.mu.RUnlock()

	out := make([]Entry, 0, len(b.entries))
	for _, e := range b.entries {
		if e.ID <= sinceID {
			continue
		}
		if levelFilter != "" && levelFilter != "ALL" && string(e.Level) != levelFilter {
			continue
		}
		out = append(out, e)
	}
	if limit > 0 && len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out, b.nextID
}

// Clear empties the buffered entries while preserving the monotonic ID counter.
func (b *Buffer) Clear() {
	if b == nil {
		return
	}
	b.mu.Lock()
	b.entries = b.entries[:0]
	b.mu.Unlock()
}

func emit(level Level, source, message, detail string) Entry {
	e := globalBuf.Append(level, source, message, detail)
	if detail != "" {
		log.Printf("[%s][%s] %s | %s", e.Level, e.Source, e.Message, e.Detail)
	} else {
		log.Printf("[%s][%s] %s", e.Level, e.Source, e.Message)
	}
	return e
}

// Info records an informational runtime log entry.
func Info(source, message string, detail ...string) Entry {
	return emit(LevelInfo, source, message, strings.Join(detail, " "))
}

// Warn records a warning runtime log entry.
func Warn(source, message string, detail ...string) Entry {
	return emit(LevelWarn, source, message, strings.Join(detail, " "))
}

// Error records an error runtime log entry.
func Error(source, message string, detail ...string) Entry {
	return emit(LevelError, source, message, strings.Join(detail, " "))
}

// Infof formats and records an informational runtime log entry.
func Infof(source, format string, args ...any) Entry {
	return emit(LevelInfo, source, fmt.Sprintf(format, args...), "")
}

// Warnf formats and records a warning runtime log entry.
func Warnf(source, format string, args ...any) Entry {
	return emit(LevelWarn, source, fmt.Sprintf(format, args...), "")
}

// Errorf formats and records an error runtime log entry.
func Errorf(source, format string, args ...any) Entry {
	return emit(LevelError, source, fmt.Sprintf(format, args...), "")
}
