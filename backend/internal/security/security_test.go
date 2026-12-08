package security

import (
	"path/filepath"
	"testing"
)

func TestValidateOutboundURL(t *testing.T) {
	allowed := []string{
		"http://localhost:8080",
		"http://127.0.0.1:1234/v1",
		"http://192.168.1.50:8080/layout-parsing",
		"http://10.0.0.15:8000",
		"https://api.deepseek.com/v1",
		"  http://localhost:8080/api  ",
	}
	for _, u := range allowed {
		got, err := ValidateOutboundURL(u, "test_url")
		if err != nil {
			t.Errorf("ValidateOutboundURL(%q) unexpected error: %v", u, err)
		}
		if got == "" {
			t.Errorf("ValidateOutboundURL(%q) returned empty URL", u)
		}
	}

	blocked := []string{
		"",
		"ftp://example.com/file",
		"file:///etc/passwd",
		"http://user:pass@localhost:8080",
		"http://admin@127.0.0.1:8080",
		"http://169.254.169.254/latest/meta-data/",
		"http://169.254.1.1/",
		"http://[::ffff:169.254.169.254]/latest/meta-data/",
		"http://metadata.google.internal/computeMetadata/v1/",
		"http://sub.metadata.google.internal./",
		"http://100.100.100.200/latest/meta-data/",
		"http://[fd00:ec2::254]/latest/meta-data/",
		"http://0251.0376.0251.0376/",
		"http://0xa9fea9fe/",
		"http://2852039166/",
		"http://169.254.43518/",
		"http://0.0.0.0:8080",
		"http:///no-host",
	}
	for _, u := range blocked {
		if _, err := ValidateOutboundURL(u, "test_url"); err == nil {
			t.Errorf("ValidateOutboundURL(%q) expected error, got nil", u)
		}
	}
}

func TestMaskSecretAndPlaceholder(t *testing.T) {
	if got := MaskSecret(""); got != "" {
		t.Fatalf("MaskSecret(\"\") = %q, want \"\"", got)
	}
	if got := MaskSecret("short123"); got != "****" {
		t.Fatalf("MaskSecret(len=8) = %q, want \"****\"", got)
	}
	if got := MaskSecret("sk-1234567890abcd"); got != "sk-1****abcd" {
		t.Fatalf("MaskSecret(long) = %q, want \"sk-1****abcd\"", got)
	}

	if !IsMaskedPlaceholder("") {
		t.Error("expected empty string to be masked placeholder")
	}
	if !IsMaskedPlaceholder("sk-1****abcd") {
		t.Error("expected masked string to be recognized")
	}
	if !IsMaskedPlaceholder("****") {
		t.Error("expected **** to be recognized")
	}
	if IsMaskedPlaceholder("sk-real-secret-token-9999") {
		t.Error("real secret should not be treated as masked placeholder")
	}
}

func TestAssertSafeStoragePath(t *testing.T) {
	root := t.TempDir()
	inside := filepath.Join(root, "assets", "a.webp")
	if _, err := AssertSafeStoragePath(inside, root); err != nil {
		t.Fatalf("expected inside path to pass, got %v", err)
	}
	outside := filepath.Join(root, "..", "outside.txt")
	if _, err := AssertSafeStoragePath(outside, root); err == nil {
		t.Fatal("expected traversal path to be rejected")
	}
}

func TestSanitizeExcelCell(t *testing.T) {
	cases := map[string]string{
		"normal":        "normal",
		"=SUM(A1:A2)":   "'=SUM(A1:A2)",
		"  +1+1":        "'  +1+1",
		"\t=CMD()":      "'\t=CMD()",
		"@IMPORT":       "'@IMPORT",
		"-2+3":          "'-2+3",
	}
	for in, want := range cases {
		if got := SanitizeExcelCell(in); got != want {
			t.Errorf("SanitizeExcelCell(%q) = %q, want %q", in, got, want)
		}
	}
}
