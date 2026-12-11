package applog

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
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

// Buffer is a thread-safe O(1) circular ring buffer of recent runtime logs.
type Buffer struct {
	mu      sync.RWMutex
	entries []Entry
	maxSize int
	head    int // index of oldest entry
	count   int // number of valid entries in ring
	nextID  int64
}

var (
	defaultMaxSize = loadBufferSize()
	globalBuf      = NewBuffer(defaultMaxSize)

	fileMu      sync.Mutex
	logFilePath string
	logFileMax  int64 = 5 * 1024 * 1024 // 5MB rolling rotation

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

// NewBuffer constructs a bounded O(1) ring log buffer.
func NewBuffer(maxSize int) *Buffer {
	if maxSize <= 0 {
		maxSize = 500
	}
	return &Buffer{
		entries: make([]Entry, maxSize),
		maxSize: maxSize,
	}
}

// Default returns the process-wide runtime log buffer.
func Default() *Buffer {
	return globalBuf
}

// InitFileLogger enables optional rolling local file logging (e.g. data/logs/smartgrader.log).
func InitFileLogger(path string) error {
	p := strings.TrimSpace(path)
	if p == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	fileMu.Lock()
	logFilePath = p
	fileMu.Unlock()
	return nil
}

func appendLogFile(line string) {
	fileMu.Lock()
	p := logFilePath
	fileMu.Unlock()
	if p == "" {
		return
	}
	fileMu.Lock()
	defer fileMu.Unlock()
	if st, err := os.Stat(p); err == nil && st.Size() >= logFileMax {
		_ = os.Rename(p, p+".1")
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	_, _ = f.WriteString(line + "\n")
	_ = f.Close()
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

// Append adds a log entry in O(1) time to the circular ring buffer and returns it.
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
	if b.count < b.maxSize {
		idx := (b.head + b.count) % b.maxSize
		b.entries[idx] = e
		b.count++
	} else {
		b.entries[b.head] = e
		b.head = (b.head + 1) % b.maxSize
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

	out := make([]Entry, 0, b.count)
	for i := 0; i < b.count; i++ {
		e := b.entries[(b.head+i)%b.maxSize]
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
	b.head = 0
	b.count = 0
	b.mu.Unlock()
}

func emit(level Level, source, message, detail string) Entry {
	e := globalBuf.Append(level, source, message, detail)
	var line string
	if detail != "" {
		line = fmt.Sprintf("[%s][%s] %s | %s", e.Level, e.Source, e.Message, e.Detail)
	} else {
		line = fmt.Sprintf("[%s][%s] %s", e.Level, e.Source, e.Message)
	}
	log.Print(line)
	appendLogFile(e.Timestamp + " " + line)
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
