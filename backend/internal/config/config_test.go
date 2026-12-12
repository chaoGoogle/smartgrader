package config

import "testing"

func TestLoadClampsInvalidTimeoutAndIPv6Addrs(t *testing.T) {
	t.Setenv("LLM_TIMEOUT_SECONDS", "NaN")
	t.Setenv("MAX_IMAGE_PIXELS", "100")
	t.Setenv("HOST", "::1")
	t.Setenv("PORT", "8080")
	t.Setenv("SMARTGRADER_STORAGE_DIR", t.TempDir())

	cfg := Load()
	if cfg.LLMTimeoutSeconds != DefaultLLMTimeoutSeconds {
		t.Fatalf("expected default timeout on NaN, got %v", cfg.LLMTimeoutSeconds)
	}
	if cfg.MaxImagePixels != 1_000_000 {
		t.Fatalf("expected clamped MaxImagePixels=1000000, got %d", cfg.MaxImagePixels)
	}
	if got := cfg.ListenAddr(); got != "[::1]:8080" {
		t.Fatalf("expected [::1]:8080, got %q", got)
	}
	if got := cfg.LocalAccessURL(); got != "http://[::1]:8080" {
		t.Fatalf("expected http://[::1]:8080, got %q", got)
	}
}
