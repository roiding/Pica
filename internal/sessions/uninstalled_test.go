package sessions

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/proc"
)

// A CLI found in a user's tool folder still supports Resume even when it is
// off magpie's PATH; with no such command there is no resume line.
func TestCLIFoundOffPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("APPDATA", filepath.Join(home, "AppData", "Roaming"))
	t.Setenv("LOCALAPPDATA", filepath.Join(home, "AppData", "Local"))
	for _, v := range []string{"BUN_INSTALL", "NVM_DIR", "FNM_DIR", "MISE_DATA_DIR"} {
		t.Setenv(v, "")
	}
	t.Setenv("PATH", t.TempDir())
	proc.Forget()
	t.Cleanup(proc.Forget)
	old := cliGone
	cliGone = cliMissing
	t.Cleanup(func() { cliGone = old })

	if !cliMissing("pi") {
		t.Fatal("pi found with none installed")
	}
	if r := resumeFor("", "pi", "019a-pi", "/work/pi", ""); r != "" {
		t.Fatalf("resume offered with no pi: %q", r)
	}

	bin, name := filepath.Join(home, ".bun", "bin"), "pi"
	if runtime.GOOS == "windows" {
		name = "pi.cmd"
	}
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	proc.Forget()
	if cliMissing("pi") {
		t.Fatal("pi in ~/.bun/bin, off PATH, taken for uninstalled")
	}
	if r := resumeFor("", "pi", "019a-pi", "/work/pi", ""); r == "" {
		t.Fatal("no resume line with pi installed off PATH")
	}
}

// Hiding a gateway session is a ledger projection, not a native file
// operation: the ledger's totals and the request rows are untouched.
func TestGatewayHideMetadata(t *testing.T) {
	last := time.Now().Add(-time.Hour)
	if _, err := DeleteGateway("opencode", "", "", last); err == nil {
		t.Fatal("an empty session id was hidden")
	}
	if _, err := DeleteGateway("opencode", "g", "", time.Now()); err == nil {
		t.Fatal("an active session was hidden")
	}
	hidden := hiddenIn([]hiddenGateway{{Agent: "opencode", ID: "g", Last: last}})
	if !hidden("opencode", "g", last) || hidden("opencode", "g", last.Add(time.Second)) {
		t.Fatal("hidden stamp did not gate the gateway row")
	}
	if hidden("opencode", "other", last) || hidden("claude", "g", last) {
		t.Fatal("another session was hidden")
	}
}
