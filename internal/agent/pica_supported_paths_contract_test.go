package agent

import (
	"path/filepath"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// Pica's product paths name the six built-in clients and enabled agent
// plugins only. Adapters kept in All for migration records must not block
// settings capture or be rewritten by provider changes.
func TestPicaDetectedKnownIgnoresLegacyAdapters(t *testing.T) {
	home := effortHome(t)
	t.Setenv("PATH", t.TempDir())
	writeFile(t, filepath.Join(home, ".config", "crush", "crush.json"), "{}")
	if a, err := Find("crush"); err != nil || !a.Detected() {
		t.Fatalf("crush fixture not detected: %v", err)
	}
	got, err := DetectedKnown()
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range got {
		if a.ID == "crush" {
			t.Fatal("DetectedKnown included an adapter kept only for migration records")
		}
	}
}

func TestPicaRenameAndReseatIgnoreLegacyAdapters(t *testing.T) {
	setup := func(t *testing.T, id, model string) (string, string) {
		t.Helper()
		home := effortHome(t)
		t.Setenv("PATH", t.TempDir())
		if err := provider.Save(provider.Provider{ID: id, Name: id, Key: "k",
			Chat: "http://127.0.0.1:1/v1", Models: []string{model}}); err != nil {
			t.Fatal(err)
		}
		data := filepath.Join(home, ".local", "share", "crush", "crush.json")
		writeFile(t, filepath.Join(home, ".config", "crush", "crush.json"), "{}")
		writeFile(t, data, `{"models":{"large":{"provider":"`+id+`","model":"`+model+`"}}}`)
		if a, err := Find("crush"); err != nil || !a.Detected() {
			t.Fatalf("crush fixture not detected: %v", err)
		}
		return home, data
	}

	t.Run("rename", func(t *testing.T) {
		_, data := setup(t, "from", "m")
		before := readFile(data)
		if _, err := RenameProvider("from", "to"); err != nil {
			t.Fatal(err)
		}
		if got := readFile(data); got != before {
			t.Fatalf("rename rewrote an adapter kept only for migration records: %s", got)
		}
	})

	t.Run("reseat", func(t *testing.T) {
		_, data := setup(t, "gone", "pro")
		before := readFile(data)
		if _, err := Reseat(func() error { return provider.SetOff("gone", true) }); err != nil {
			t.Fatal(err)
		}
		if got := readFile(data); got != before {
			t.Fatalf("reseat rewrote an adapter kept only for migration records: %s", got)
		}
	})
}
