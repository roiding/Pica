package gateway

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/claudecode"
)

// A legacy Claude Code copy under Pica's cache is not run: the bridge uses
// only the user's installed Claude Code.
func TestClaudeSubscriptionIgnoresLegacyDownloadedClaudeCode(t *testing.T) {
	exe := filepath.Join(claudecode.Root(), "2.1.296", "claude")
	if err := os.MkdirAll(filepath.Dir(exe), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(claudecode.Root()) })
	oldFind := claudeFind
	claudeFind = func() string { return "" }
	t.Cleanup(func() { claudeFind = oldFind })

	if got, err := claudeBinary(); err == nil || got.path == exe {
		t.Fatalf("claudeBinary() = %+v, %v; want the legacy cache ignored", got, err)
	}
}

// With neither a user install nor WSL, the error says how to install
// Claude Code and never offers a Pica download.
func TestClaudeSubscriptionWithoutClaudeCodeSaysHowToGetIt(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("WSL may have one")
	}
	oldFind := claudeFind
	claudeFind = func() string { return "" }
	t.Cleanup(func() { claudeFind = oldFind })

	_, err := claudeBinary()
	if err == nil || !strings.Contains(err.Error(), "install it with `"+claudecode.InstallCommand()+"`") || strings.Contains(err.Error(), "magpie claude-code install") {
		t.Fatalf("claudeBinary() error = %v", err)
	}
}
