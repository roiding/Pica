package backup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/agent"
	"github.com/yetone/magpie/internal/provider"
)

// Restoring a backup never writes a product pick into an adapter kept only
// for migration records: Crush is visible in All, not in Supported.
func TestPicaBackupRestoreUsesSupportedClientsOnly(t *testing.T) {
	home(t)
	h := os.Getenv("HOME")
	t.Setenv("XDG_DATA_HOME", filepath.Join(h, ".local", "share"))
	data := filepath.Join(h, ".local", "share", "crush", "crush.json")
	path := filepath.Join(h, ".config", "crush", "crush.json")
	for _, p := range []string{path, data} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	crush, err := agent.Find("crush")
	if err != nil || !crush.Detected() {
		t.Fatalf("crush fixture not detected: %v", err)
	}
	if err := provider.Save(provider.Provider{ID: "relay", Name: "Relay", Chat: "https://relay.example.com/v1",
		Key: "synthetic-key", Models: []string{"pro"}}); err != nil {
		t.Fatal(err)
	}

	b := Bundle{Agents: map[string]string{"crush.model": "relay/pro"}}
	r, err := Restore(b, Parts{Agents: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Skipped) != 1 || r.Agents != 0 {
		t.Fatalf("unsupported agent was restored: %+v", r)
	}
	if got, err := os.ReadFile(data); err != nil || string(got) != "{}" || strings.Contains(string(got), "relay/pro") {
		t.Fatalf("crush config changed: %q %v", got, err)
	}
}
