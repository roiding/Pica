package settings

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yetone/magpie/internal/appdir"
	"github.com/yetone/magpie/internal/testenv"
)

// A pica-data folder beside pica takes every file of its own (#508): the
// settings land in it, whatever HOME and XDG_CONFIG_HOME say, and neither
// magpie's data folder nor its profile folders are touched.
func TestPortableSettings(t *testing.T) {
	r, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	testenv.SetHome(t, filepath.Join(r, "home"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(r, "home", ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(r, "home", ".cache"))
	t.Setenv("APPIMAGE", "")
	t.Cleanup(func() { appdir.UseExecutable("") })

	exe := filepath.Join(r, "Magpie", "magpie.exe")
	data := filepath.Join(r, "Magpie", "pica-data")
	if err := os.MkdirAll(data, 0o755); err != nil {
		t.Fatal(err)
	}
	oldMagpieData := filepath.Join(r, "Magpie", "data")
	if err := os.MkdirAll(oldMagpieData, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(oldMagpieData, "providers.json"), []byte(`{"old":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(r, "home", ".config", "dial")
	if err := os.MkdirAll(old, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(old, "settings.json"), []byte(`{"theme":"dark"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	oldMagpie := filepath.Join(r, "home", ".config", "magpie")
	if err := os.MkdirAll(oldMagpie, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(oldMagpie, "settings.json"), []byte(`{"theme":"sepia"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	appdir.UseExecutable(exe)
	if got, want := Path(), filepath.Join(data, "settings.json"); got != want {
		t.Fatalf("Path() = %q, want %q", got, want)
	}
	if Dir() != data || Portable() != data {
		t.Fatalf("Dir() = %q, Portable() = %q, want %q", Dir(), Portable(), data)
	}
	Migrate()
	s := Load()
	s.Theme = "light"
	if err := Save(s); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(data, "settings.json")); err != nil {
		t.Fatalf("settings not saved in the data folder: %v", err)
	}
	if _, err := os.Stat(filepath.Join(r, "home", ".config", "pica")); !os.IsNotExist(err) {
		t.Fatalf("the profile's ~/.config/pica was touched: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(oldMagpie, "settings.json")); err != nil || string(b) != `{"theme":"sepia"}` {
		t.Fatalf("magpie's ~/.config/magpie changed: %q, %v", b, err)
	}
	if b, err := os.ReadFile(filepath.Join(oldMagpieData, "providers.json")); err != nil || string(b) != `{"old":true}` {
		t.Fatalf("magpie's data folder changed: %q, %v", b, err)
	}

	// without the data folder it's the profile again
	appdir.UseExecutable("")
	if got, want := Path(), filepath.Join(r, "home", ".config", "pica", "settings.json"); got != want {
		t.Fatalf("installed Path() = %q, want %q", got, want)
	}
}
