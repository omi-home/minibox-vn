package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGetEnvThenSecret(t *testing.T) {
	dir := t.TempDir()
	secretsDir = dir
	t.Cleanup(func() { secretsDir = "/run/secrets" })
	if err := os.WriteFile(filepath.Join(dir, "CFG_B"), []byte("tu-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CFG_A", "tu-env")
	t.Setenv("CFG_B", "")
	if got := Get("CFG_A"); got != "tu-env" {
		t.Fatalf("CFG_A = %q", got)
	}
	if got := Get("CFG_B"); got != "tu-file" {
		t.Fatalf("CFG_B = %q", got)
	}
	if got := Get("../x"); got != "" {
		t.Fatalf("tên có dấu / phải rỗng, được %q", got)
	}
}

func TestRequireListsAllMissing(t *testing.T) {
	secretsDir = t.TempDir()
	t.Cleanup(func() { secretsDir = "/run/secrets" })
	t.Setenv("CFG_OK", "1")
	err := Require("CFG_OK", "CFG_X", "CFG_Y")
	if err == nil || !strings.Contains(err.Error(), "CFG_X") || !strings.Contains(err.Error(), "CFG_Y") || strings.Contains(err.Error(), "CFG_OK") {
		t.Fatalf("err = %v", err)
	}
	if err := Require("CFG_OK"); err != nil {
		t.Fatal(err)
	}
}
