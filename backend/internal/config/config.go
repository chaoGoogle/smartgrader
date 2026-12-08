package config

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/joho/godotenv"
)

const (
	defaultDatabaseURL        = "sqlite:///./data/smartgrader.db"
	defaultStorageDir         = "./data/storage"
	defaultJWTExpireMinutes   = 1440
	defaultCORSAllowOrigins   = "http://localhost:5173,http://127.0.0.1:5173,http://localhost:8000,http://127.0.0.1:8000"
	defaultMaxUploadMB        = 25
	defaultMaxImagePixels     = 40_000_000
	defaultGradingConcurrency = 4

	// 默认直连本地 OpenAI 兼容多模态端点（LM Studio 等），地址以 /v1 结尾时
	// ocr_client 自动走 OPENAI_VISION 模式；自建 PaddleOCR-VL 请改回 http://localhost:8080。
	defaultPaddleOCRVLBaseURL        = "http://localhost:1234/v1"
	defaultPaddleOCRVLTimeoutSeconds = 120.0

	defaultLLMAPIBaseURL     = "http://localhost:1234/v1"
	defaultLLMModelName      = "mmpro"
	defaultLLMTimeoutSeconds = 60.0
)

// Config holds all runtime settings for the SmartGrader backend.
type Config struct {
	DatabaseURL        string
	StorageDir         string
	JWTSecretKey       string
	JWTExpireMinutes   int
	CookieSecure       bool
	CORSAllowOrigins   string
	MaxUploadMB        int
	MaxImagePixels     int
	GradingConcurrency int

	PaddleOCRVLBaseURL        string
	PaddleOCRVLToken          string
	PaddleOCRVLMockMode       bool
	PaddleOCRVLUseOrientation bool
	PaddleOCRVLUseUnwarping   bool
	PaddleOCRVLTimeoutSeconds float64

	LLMAPIBaseURL     string
	LLMAPIKey         string
	LLMModelName      string
	LLMMockMode       bool
	LLMTimeoutSeconds float64

	ImageArchiveMaxEdge int
	ImageOCRMaxEdge     int
	ImagePreviewMaxEdge int
	ImageThumbMaxEdge   int
	ImageWebPQuality    int

	// MandatoryHumanReviewLocked is always true; human review cannot be bypassed.
	MandatoryHumanReviewLocked bool
}

// Load reads .env (if present) and environment variables into a Config with safe defaults.
func Load() *Config {
	_ = godotenv.Load()

	secret := strings.TrimSpace(os.Getenv("JWT_SECRET_KEY"))
	if secret == "" {
		secret = generateRandomHex(32)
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

	return &Config{
		DatabaseURL:        getEnvString("SMARTGRADER_DATABASE_URL", defaultDatabaseURL),
		StorageDir:         getEnvString("SMARTGRADER_STORAGE_DIR", defaultStorageDir),
		JWTSecretKey:       secret,
		JWTExpireMinutes:   expireMin,
		CookieSecure:       getEnvBool("COOKIE_SECURE", false),
		CORSAllowOrigins:   getEnvString("CORS_ALLOW_ORIGINS", defaultCORSAllowOrigins),
		MaxUploadMB:        maxUploadMB,
		MaxImagePixels:     getEnvInt("MAX_IMAGE_PIXELS", defaultMaxImagePixels),
		GradingConcurrency: concurrency,

		PaddleOCRVLBaseURL:        getEnvString("PADDLEOCR_VL_BASE_URL", defaultPaddleOCRVLBaseURL),
		PaddleOCRVLToken:          getEnvString("PADDLEOCR_VL_TOKEN", ""),
		PaddleOCRVLMockMode:       getEnvBool("PADDLEOCR_VL_MOCK_MODE", false),
		PaddleOCRVLUseOrientation: getEnvBool("PADDLEOCR_VL_USE_ORIENTATION", true),
		PaddleOCRVLUseUnwarping:   getEnvBool("PADDLEOCR_VL_USE_UNWARPING", true),
		PaddleOCRVLTimeoutSeconds: getEnvFloat("PADDLEOCR_VL_TIMEOUT_SECONDS", defaultPaddleOCRVLTimeoutSeconds),

		LLMAPIBaseURL:     getEnvString("LLM_API_BASE_URL", defaultLLMAPIBaseURL),
		LLMAPIKey:         getEnvString("LLM_API_KEY", ""),
		LLMModelName:      getEnvString("LLM_MODEL_NAME", defaultLLMModelName),
		LLMMockMode:       getEnvBool("LLM_MOCK_MODE", false),
		LLMTimeoutSeconds: getEnvFloat("LLM_TIMEOUT_SECONDS", defaultLLMTimeoutSeconds),

		ImageArchiveMaxEdge: getEnvInt("IMAGE_ARCHIVE_MAX_EDGE", 2560),
		ImageOCRMaxEdge:     getEnvInt("IMAGE_OCR_MAX_EDGE", 2048),
		ImagePreviewMaxEdge: getEnvInt("IMAGE_PREVIEW_MAX_EDGE", 1280),
		ImageThumbMaxEdge:   getEnvInt("IMAGE_THUMB_MAX_EDGE", 320),
		ImageWebPQuality:    getEnvInt("IMAGE_WEBP_QUALITY", 92),

		MandatoryHumanReviewLocked: true,
	}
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

func generateRandomHex(numBytes int) string {
	b := make([]byte, numBytes)
	if _, err := rand.Read(b); err != nil {
		panic("failed to generate random secret: " + err.Error())
	}
	return hex.EncodeToString(b)
}

func getEnvString(key, def string) string {
	if v, ok := os.LookupEnv(key); ok {
		return strings.TrimSpace(v)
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
	if err != nil {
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
