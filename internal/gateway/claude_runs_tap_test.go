package gateway

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/yetone/magpie/internal/claudecode"
	"github.com/yetone/magpie/internal/proc"
	"github.com/yetone/magpie/internal/testenv"
)

// claudeFindShipped is claudeFind as Pica ships it, before TestMain
// stands in for it.
var claudeFindShipped = claudeFind

// The bridge runs the user's installed Claude Code, never a legacy copy
// under Pica's cache.
func TestClaudeRunsUseTheUsersInstalledClaudeCode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell scripts stand in for Claude Code")
	}
	home := t.TempDir()
	testenv.SetHome(t, home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))

	mine := filepath.Join(home, ".local", "share", "claude", "versions", "2.1.347")
	write := func(p, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write(mine, "#!/bin/sh\necho 2.1.347 '(Claude Code)'\n")
	bin := t.TempDir()
	if err := os.Symlink(mine, filepath.Join(bin, "claude")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+"/usr/bin"+string(os.PathListSeparator)+"/bin")
	proc.Forget()
	t.Cleanup(proc.Forget)
	legacy := filepath.Join(claudecode.Root(), "2.1.337", "claude")
	write(legacy, "#!/bin/sh\necho 2.1.337 '(Claude Code)'\n")
	t.Cleanup(func() { _ = os.RemoveAll(claudecode.Root()) })

	was := claudeFind
	claudeFind = claudeFindShipped
	t.Cleanup(func() { claudeFind = was })
	cli, err := claudeBinary()
	if err != nil {
		t.Fatal(err)
	}
	if cli.path != mine {
		t.Errorf("the runs start %q; want the user's installed Claude Code %q (legacy cache is %q)", cli.path, mine, legacy)
	}
}
