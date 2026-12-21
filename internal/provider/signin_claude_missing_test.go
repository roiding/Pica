package provider

import (
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/claudecode"
)

// With no Claude Code on the computer, the Claude sign-in says to install
// Anthropic's CLI; Pica never downloads or installs it.
func TestClaudeSignInWithoutClaudeCodeDoesNotInstall(t *testing.T) {
	claudeHome(t)
	noAnthropic(t)
	old := claudeExecutable
	claudeExecutable = func() string { return "" }
	t.Cleanup(func() { claudeExecutable = old })

	_, err := StartSignIn("claude")
	if err == nil {
		t.Fatal("signed in with no Claude Code installed")
	}
	if !strings.Contains(err.Error(), "install Claude Code first") ||
		!strings.Contains(err.Error(), "install it with `"+claudecode.InstallCommand()+"`") ||
		strings.Contains(err.Error(), "magpie claude-code install") {
		t.Fatalf("error = %q", err)
	}
}
