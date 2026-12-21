package claudecode

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/yetone/magpie/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

func TestFindOnlyRunsTheUsersOwnClaudeCode(t *testing.T) {
	dir := filepath.Join(Root(), "2.1.287")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(Root()) })
	name := "claude"
	if runtime.GOOS == "windows" {
		name = "claude.exe"
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())
	if p := Find(); p != "" {
		t.Errorf("Find() = %q, want no cached download", p)
	}
	own := t.TempDir()
	testenv.Program(t, filepath.Join(own, name), "#!/bin/sh\n")
	t.Setenv("PATH", own)
	if p := Find(); p == "" {
		t.Error("Find() didn't find the user's own Claude Code")
	}
}

func TestHintNamesAnthropicsInstaller(t *testing.T) {
	if got := Hint(); got != "install it with `"+InstallCommand()+"`" {
		t.Fatalf("Hint() = %q", got)
	}
}
