package library

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/claudecode"
)

// Claude Code here by its folder alone, with no claude command, is listed
// as unable to take context-mode: Pica never downloads Claude Code to run
// its plugin command.
func TestCtxModeClaudeWithoutCLIIsListedAndRefused(t *testing.T) {
	var h string
	var do func(string, []string) (string, error)
	h, ran := ctxHome(t, "24.16.0", func(name string, args []string) (string, error) { return do(name, args) })
	do = ctxAgentsDo(t, h)
	for _, n := range []string{"claude", "claude.exe"} {
		_ = os.Remove(filepath.Join(h, "bin", n))
	}
	t.Setenv("PATH", filepath.Join(h, "bin")+string(os.PathListSeparator))
	if err := os.MkdirAll(filepath.Join(h, ".vscode", "extensions", "anthropic.claude-code-2.1.0"), 0o700); err != nil {
		t.Fatal(err)
	}
	if p := claudecode.Find(); p != "" {
		t.Fatalf("the sandbox has a Claude Code: %s", p)
	}

	a, ok := ctxAgentOf(ReadCtxMode(), "claude")
	if !ok || !a.NoCLI || a.On || a.WSL != "" {
		t.Fatalf("Claude Code with no claude command: listed %v, %+v; want NoCLI", ok, a)
	}
	if _, err := SetCtxMode("claude", true); err == nil || !strings.Contains(err.Error(), "command line first") {
		t.Fatalf("SetCtxMode without a CLI: %v", err)
	}
	if len(*ran) != 0 {
		t.Fatalf("ran %q", *ran)
	}
}
