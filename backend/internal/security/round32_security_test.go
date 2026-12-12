package security

import (
	"net/netip"
	"os"
	"path/filepath"
	"testing"
)

func TestRound32AssertSafeStoragePathBlocksSymlinkEscapeAndRootSelf(t *testing.T) {
	tmp := t.TempDir()
	storageRoot := filepath.Join(tmp, "storage")
	if err := os.MkdirAll(storageRoot, 0o755); err != nil {
		t.Fatalf("mkdir storage: %v", err)
	}
	outsideFile := filepath.Join(tmp, "secret.txt")
	if err := os.WriteFile(outsideFile, []byte("top-secret"), 0o600); err != nil {
		t.Fatalf("write outside file: %v", err)
	}

	// Reject storageRoot itself
	if _, err := AssertSafeStoragePath(storageRoot, storageRoot); err == nil {
		t.Fatal("expected AssertSafeStoragePath to reject storageRoot itself")
	}

	// Reject symlink pointing outside storageRoot
	escapeLink := filepath.Join(storageRoot, "escape.png")
	if err := os.Symlink(outsideFile, escapeLink); err == nil {
		if _, err := AssertSafeStoragePath(escapeLink, storageRoot); err == nil {
			t.Fatal("expected AssertSafeStoragePath to reject symlink escaping storageRoot")
		}
	}

	// Allow valid regular file inside storageRoot
	okFile := filepath.Join(storageRoot, "assets", "ok.jpg")
	if _, err := AssertSafeStoragePath(okFile, storageRoot); err != nil {
		t.Fatalf("expected valid path inside storageRoot to succeed, got: %v", err)
	}
}

func TestRound32CheckIPSafetyBlocksMetadataAndLinkLocal(t *testing.T) {
	for _, blocked := range []string{"169.254.169.254", "100.100.100.200", "fd00:ec2::254", "0.0.0.0"} {
		addr := netip.MustParseAddr(blocked)
		if err := CheckIPSafety(addr, "测试地址"); err == nil {
			t.Fatalf("expected CheckIPSafety to block %s", blocked)
		}
	}
	if err := CheckIPSafety(netip.MustParseAddr("127.0.0.1"), "测试地址"); err != nil {
		t.Fatalf("expected loopback 127.0.0.1 to be allowed for local model servers, got: %v", err)
	}
}
