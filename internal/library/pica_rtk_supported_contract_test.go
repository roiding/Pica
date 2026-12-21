package library

import (
	"testing"

	"github.com/yetone/magpie/internal/agent"
)

// RTK's Library rows are product clients: an agent plugin's row can be
// offered, but an adapter kept only for migration records cannot.
func TestPicaRTKUsesSupportedClientsOnly(t *testing.T) {
	sandbox(t)
	// The sandbox has Cursor, Copilot and Crush installed with their configs
	// beside the supported clients, so this exercises the production
	// detection rather than a test-injected list.
	for _, id := range []string{"cursor", "copilot", "crush"} {
		if a, err := agent.Find(id); err != nil || !a.Detected() {
			t.Fatalf("%s fixture not detected: %v", id, err)
		}
	}
	seen := map[string]bool{}
	for _, row := range ReadRTK().Agents {
		seen[row.ID] = true
		for _, legacy := range []string{"cursor", "copilot", "crush"} {
			if row.ID == legacy {
				t.Fatalf("RTK listed %s, an adapter kept only for migration records", legacy)
			}
		}
	}
	if !seen["claude"] {
		t.Fatal("RTK lost the supported Claude Code row")
	}
	if _, err := SetRTK("cursor", true); err == nil {
		t.Fatal("RTK switched on an adapter kept only for migration records")
	}
	if _, err := RTKTakes("cursor"); err == nil {
		t.Fatal("RTK resolved an adapter kept only for migration records")
	}
}
