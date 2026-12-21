package profile

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/agent"
	"github.com/yetone/magpie/internal/provider"
)

// Pica's profile paths are product paths: a saved Crush field is displayed
// by id, but is never written into Crush's config or included in a snapshot.
// The adapter stays in All for migration records.
func TestPicaProfileUsesSupportedClientsOnly(t *testing.T) {
	h := sandbox(t)
	cfg := filepath.Join(h, ".config", "crush")
	path := filepath.Join(cfg, "crush.json")
	data := filepath.Join(h, ".local", "share", "crush", "crush.json")
	for _, p := range []string{path, data} {
		write(t, p, "{}")
	}
	crush, err := agent.Find("crush")
	if err != nil || !crush.Detected() {
		t.Fatalf("crush fixture not detected: %v", err)
	}

	if err := provider.Save(provider.Provider{ID: "relay", Name: "Relay", Chat: "https://relay.example.com/v1",
		Key: "synthetic-key", Models: []string{"pro"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyFields(map[string]string{"crush.model": "relay/pro"}); err != nil {
		t.Fatal(err)
	}
	if got := read(t, data); strings.Contains(got, "magpie") || strings.Contains(got, "relay/pro") {
		t.Fatalf("profile wrote an unsupported adapter: %s", got)
	}
	if got := Fields()["crush.model"]; got != "" {
		t.Fatalf("profile captured an unsupported adapter: %q", got)
	}
	if _, ok := ModelLists()["crush"]; ok {
		t.Fatal("profile captured an unsupported adapter's model list")
	}
	if got := Details(Profile{Fields: map[string]string{"crush.model": "relay/pro"}}); len(got) != 1 || got[0].ID != "crush" {
		t.Fatalf("a saved unsupported adapter must be shown by id only: %+v", got)
	}
	if got := read(t, path); got != "{}" {
		t.Fatalf("crush config changed: %q", got)
	}
	if got := read(t, data); got != "{}" {
		t.Fatalf("crush data changed: %q", got)
	}
}
