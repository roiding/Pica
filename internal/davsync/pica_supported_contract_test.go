package davsync

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/agent"
)

// The sync's own-field names and agent-change clock are product views:
// they name the six built-ins and enabled agent plugins, not adapters kept
// for migration records.
func TestPicaSyncUsesSupportedClientsOnly(t *testing.T) {
	h := t.TempDir()
	t.Setenv("HOME", h)
	t.Setenv("USERPROFILE", h)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(h, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(h, ".local", "share"))
	t.Setenv("PATH", "")
	crushPath := filepath.Join(h, ".config", "crush", "crush.json")
	if err := os.MkdirAll(filepath.Dir(crushPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(crushPath, []byte(`{"models":{"large":{"provider":"magpie"}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	crush, err := agent.Find("crush")
	if err != nil || !crush.Detected() {
		t.Fatalf("crush fixture not detected: %v", err)
	}
	st := state{Own: map[string]bool{"crush.model": true}}
	fields := ownFields(st)
	if len(fields) != 1 || fields[0].Agent != "crush" {
		t.Fatalf("a saved adapter field must be shown by id: %+v", fields)
	}

	adapter := filepath.Join(h, ".config", "codex", "config.toml")
	if err := os.MkdirAll(filepath.Dir(adapter), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(adapter, []byte("model = \"adapter\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Codex needs a CLI to be a product agent here, as in the other sync
	// fixtures; the old adapter's folder is left in place on purpose.
	bin := filepath.Join(h, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	exe := "codex"
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	if err := os.WriteFile(filepath.Join(bin, exe), []byte("MZ"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	t.Setenv("CODEX_HOME", "")
	other := filepath.Join(h, ".codex", "config.toml")
	if err := os.MkdirAll(filepath.Dir(other), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(other, []byte("model = \"gpt\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(agent.DetectedIn(agent.Supported()), func(a *agent.Agent) bool { return a.ID == "codex" }) {
		t.Fatal("codex fixture not detected as a product agent")
	}
	old := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(crushPath, old, old); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(adapter, old, old); err != nil {
		t.Fatal(err)
	}
	want := time.Now().Add(-time.Hour)
	if err := os.Chtimes(other, want, want); err != nil {
		t.Fatal(err)
	}
	if got := changed("agents", false); got.Before(want.Add(-time.Second)) || got.After(want.Add(time.Second)) {
		t.Fatalf("agent change time %v, want the supported agent's %v, not the adapter's", got, want)
	}
}
