package tui

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yetone/magpie/internal/agent"
)

// The TUI's Agents rows are product clients: an adapter kept only for
// migration records has a folder here, but no row.
func TestPicaTUIUsesSupportedClientsOnly(t *testing.T) {
	h := home(t)
	cfg := filepath.Join(h, ".config", "crush")
	if err := os.MkdirAll(cfg, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg, "crush.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if a, err := agent.Find("crush"); err != nil || !a.Detected() {
		t.Fatalf("crush fixture not detected: %v", err)
	}
	m := newModel()
	for _, a := range m.agents {
		if a.ID == "crush" {
			t.Fatal("TUI listed an adapter kept only for migration records")
		}
	}
}
