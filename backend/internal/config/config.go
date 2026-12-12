package config

import (
	"crypto/rand"
	"encoding/hex"
	"math"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/joho/godotenv"
)

const (
	defaultDatabaseURL        = "sqlite:///./data/smartgrader.db"
	defaultStorageDir         = "./data/storage"
	defaultHost               = ""
	defaultPort               = "8000"
	defaultJWTExpireMinutes   = 1440
	defaultMaxUploadMB        = 25
	defaultMaxImagePixels     = 40_000_000
	defaultGradingConcurrency = 4

	// DefaultLLMAPIBaseURL is the single source of truth for local OpenAI-compatible endpoints (e.g. LM Studio).
	// Uses 127.0.0.1 instead of localhost to avoid Windows IPv6 ::1 vs IPv4 127.0.0.1 mismatch.
	DefaultLLMAPIBaseURL     = "http://127.0.0.1:1234/v1"
	DefaultLLMModelName      = ""
	DefaultLLMTimeoutSeconds = 120.0
	DefaultLLMMaxTokens      = 2048
)

// Config holds all runtime settings for the SmartGrader backend.
type Config struct {
	Host               string
	Port               string
	DatabaseURL        string
	StorageDir         string
	JWTSecretKey       string
	JWTExpireMinutes   int
	CookieSecure       bool
	CORSAllowOrigins   string
	MaxUploadMB        int
	MaxImagePixels     int
	GradingConcurrency int

	LLMAPIBaseURL     string
	LLMAPIKey         string
	LLMModelName      string
	LLMTimeoutSeconds float64
	LLMMaxTokens      int

	ImageArchiveMaxEdge int
	ImageOCRMaxEdge     int
	ImagePreviewMaxEdge int
	ImageThumbMaxEdge   int

	// AllowMockOCR enables offline canned OCR fallback ONLY when explicitly set for E2E/unit tests.
	AllowMockOCR bool

	// MandatoryHumanReviewLocked is always true; human review cannot be bypassed.
	MandatoryHumanReviewLocked bool
}

// Load reads .env (if present) and environment variables into a Config with safe defaults.
func Load() *Config {
	_ = godotenv.Load()

	storageDir := getEnvString("SMARTGRADER_STORAGE_DIR", defaultStorageDir)
	secret := strings.TrimSpace(os.Getenv("JWT_SECRET_KEY"))
	if secret == "" {
		secret = loadOrPersistLocalJWTSecret(storageDir)
	}

	expireMin := getEnvInt("JWT_EXPIRE_MINUTES", defaultJWTExpireMinutes)
	if expireMin < 5 {
		expireMin = 5
	} else if expireMin > 10080 {
		expireMin = 10080
	}

	maxUploadMB := getEnvInt("MAX_UPLOAD_MB", defaultMaxUploadMB)
	if maxUploadMB < 1 {
		maxUploadMB = 1
	} else if maxUploadMB > 100 {
		maxUploadMB = 100
	}

	concurrency := getEnvInt("GRADING_CONCURRENCY", defaultGradingConcurrency)
	if concurrency < 1 {
		concurrency = 1
	} else if concurrency > 16 {
		concurrency = 16
	}

	host := getEnvString("HOST", defaultHost)
	port := getEnvString("PORT", defaultPort)
	if port == "" {
		port = defaultPort
	}
	defaultCORS := "http://localhost:5173,http://127.0.0.1:5173,http://localhost:" + port + ",http://127.0.0.1:" + port

	maxTokens := getEnvInt("LLM_MAX_TOKENS", DefaultLLMMaxTokens)
	if maxTokens < 256 {
		maxTokens = 256
	} else if maxTokens > 32768 {
		maxTokens = 32768
	}

	llmTimeout := getEnvFloat("LLM_TIMEOUT_SECONDS", DefaultLLMTimeoutSeconds)
	if llmTimeout < 10 {
		llmTimeout = 10
	} else if llmTimeout > 600 {
		llmTimeout = 600
	}

	maxImagePixels := getEnvInt("MAX_IMAGE_PIXELS", defaultMaxImagePixels)
	if maxImagePixels < 1_000_000 {
		maxImagePixels = 1_000_000
	} else if maxImagePixels > 200_000_000 {
		maxImagePixels = 200_000_000
	}

	return &Config{
		Host:               host,
		Port:               port,
		DatabaseURL:        getEnvString("SMARTGRADER_DATABASE_URL", defaultDatabaseURL),
		StorageDir:         storageDir,
		JWTSecretKey:       secret,
		JWTExpireMinutes:   expireMin,
		CookieSecure:       getEnvBool("COOKIE_SECURE", false),
		CORSAllowOrigins:   getEnvString("CORS_ALLOW_ORIGINS", defaultCORS),
		MaxUploadMB:        maxUploadMB,
		MaxImagePixels:     maxImagePixels,
		GradingConcurrency: concurrency,

		LLMAPIBaseURL:     getEnvString("LLM_API_BASE_URL", DefaultLLMAPIBaseURL),
		LLMAPIKey:         getEnvString("LLM_API_KEY", ""),
		LLMModelName:      getEnvString("LLM_MODEL_NAME", DefaultLLMModelName),
		LLMTimeoutSeconds: llmTimeout,
		LLMMaxTokens:      maxTokens,

		ImageArchiveMaxEdge: getEnvInt("IMAGE_ARCHIVE_MAX_EDGE", 2560),
		ImageOCRMaxEdge:     getEnvInt("IMAGE_OCR_MAX_EDGE", 2048),
		ImagePreviewMaxEdge: getEnvInt("IMAGE_PREVIEW_MAX_EDGE", 1280),
		ImageThumbMaxEdge:   getEnvInt("IMAGE_THUMB_MAX_EDGE", 320),
		AllowMockOCR:        getEnvBool("SMARTGRADER_ALLOW_MOCK_OCR", false),

		MandatoryHumanReviewLocked: true,
	}
}

// ListenAddr returns the TCP listen address (e.g. ":8000" or "127.0.0.1:8000").
func (c *Config) ListenAddr() string {
	port := strings.TrimSpace(c.Port)
	if port == "" {
		port = defaultPort
	}
	host := strings.TrimSpace(c.Host)
	if host == "" {
		return ":" + port
	}
	return net.JoinHostPort(strings.Trim(host, "[]"), port)
}

// LocalAccessURL returns the browser-accessible loopback URL (always http://127.0.0.1:<port> when bound to wildcard).
func (c *Config) LocalAccessURL() string {
	port := strings.TrimSpace(c.Port)
	if port == "" {
		port = defaultPort
	}
	host := strings.TrimSpace(c.Host)
	if host == "" || host == "0.0.0.0" || host == "::" || host == "[::]" {
		return "http://127.0.0.1:" + port
	}
	return "http://" + net.JoinHostPort(strings.Trim(host, "[]"), port)
}

// MaxUploadBytes returns the maximum allowed upload size in bytes.
func (c *Config) MaxUploadBytes() int64 {
	return int64(c.MaxUploadMB) * 1024 * 1024
}

// CORSOriginsList splits CORSAllowOrigins into trimmed non-empty origins.
func (c *Config) CORSOriginsList() []string {
	parts := strings.Split(c.CORSAllowOrigins, ",")
	origins := make([]string, 0, len(parts))
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			origins = append(origins, trimmed)
		}
	}
	return origins
}

// EnsureDirectories ensures the storage directory exists and returns its absolute path.
func (c *Config) EnsureDirectories() (string, error) {
	absStorage, err := filepath.Abs(c.StorageDir)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(absStorage, 0o755); err != nil {
		return "", err
	}
	return absStorage, nil
}

func loadOrPersistLocalJWTSecret(storageDir string) string {
	// 将本地自动生成的密钥持久化到 data/.jwt_secret（权限 0600），重启服务保持登录态不失效
	absStorage, err := filepath.Abs(storageDir)
	if err == nil {
		secretPath := filepath.Join(filepath.Dir(absStorage), ".jwt_secret")
		if raw, err := os.ReadFile(secretPath); err == nil {
			if existing := strings.TrimSpace(string(raw)); len(existing) >= 32 {
				return existing
			}
		}
		generated := generateRandomHex(32)
		if os.MkdirAll(filepath.Dir(secretPath), 0o755) == nil {
			_ = os.WriteFile(secretPath, []byte(generated), 0o600)
		}
		return generated
	}
	return generateRandomHex(32)
}

func generateRandomHex(numBytes int) string {
	b := make([]byte, numBytes)
	if _, err := rand.Read(b); err != nil {
		panic("failed to generate random secret: " + err.Error())
	}
	return hex.EncodeToString(b)
}

func getEnvString(key, def string) string {
	if v, ok := os.LookupEnv(key); ok {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return def
}

func getEnvInt(key string, def int) int {
	v, ok := os.LookupEnv(key)
	if !ok || strings.TrimSpace(v) == "" {
		return def
	}
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil {
		return def
	}
	return n
}

func getEnvFloat(key string, def float64) float64 {
	v, ok := os.LookupEnv(key)
	if !ok || strings.TrimSpace(v) == "" {
		return def
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return def
	}
	return f
}

func getEnvBool(key string, def bool) bool {
	v, ok := os.LookupEnv(key)
	if !ok || strings.TrimSpace(v) == "" {
		return def
	}
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		return def
	}
}
