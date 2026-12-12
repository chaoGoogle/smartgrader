package config

import "testing"

func TestGetEnvString_BlankFallsBackToDefault(t *testing.T) {
	t.Setenv("SMARTGRADER_TEST_BLANK_ENV", "   \t  ")
	if got := getEnvString("SMARTGRADER_TEST_BLANK_ENV", "sqlite:///default.db"); got != "sqlite:///default.db" {
		t.Fatalf("expected blank env to fall back to default, got %q", got)
	}

	t.Setenv("SMARTGRADER_TEST_EMPTY_ENV", "")
	if got := getEnvString("SMARTGRADER_TEST_EMPTY_ENV", "./storage"); got != "./storage" {
		t.Fatalf("expected empty env to fall back to default, got %q", got)
	}

	t.Setenv("SMARTGRADER_TEST_VALID_ENV", "  /custom/path  ")
	if got := getEnvString("SMARTGRADER_TEST_VALID_ENV", "./storage"); got != "/custom/path" {
		t.Fatalf("expected trimmed non-empty env value, got %q", got)
	}
}
