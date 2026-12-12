package db

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOpenHandlesFileURIPrefixAndQueryWithoutCreatingBogusDir(t *testing.T) {
	tmp := t.TempDir()
	dbFile := filepath.Join(tmp, "nested", "smartgrader.db")
	uri := "file:" + filepath.ToSlash(dbFile) + "?cache=shared"

	conn, err := Open(uri)
	if err != nil {
		t.Fatalf("Open(%q) failed: %v", uri, err)
	}
	defer conn.Close()

	if _, err := os.Stat(dbFile); err != nil {
		t.Fatalf("expected db file at %q: %v", dbFile, err)
	}
	if _, err := os.Stat(filepath.Join(tmp, "file:")); err == nil {
		t.Fatalf("unexpected bogus 'file:' directory created")
	}
}
