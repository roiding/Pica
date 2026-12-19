package shortcut

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows/registry"
)

// A shortcut is made, left be while it opens this exe, and pointed at the
// exe again once that was moved.
func TestWrite(t *testing.T) {
	dir := t.TempDir()
	lnk := filepath.Join(dir, Name+".lnk")
	exe := filepath.Join(dir, "a", "pica.exe")
	moved := filepath.Join(dir, "b", "pica.exe")
	for _, f := range []string{exe, moved} {
		os.MkdirAll(filepath.Dir(f), 0o755)
		os.WriteFile(f, []byte("MZ"), 0o755)
	}
	for i, c := range []struct {
		exe     string
		written bool
	}{{exe, true}, {exe, false}, {moved, true}, {moved, false}} {
		written, err := write(lnk, c.exe)
		if err != nil {
			t.Fatal(i, err)
		}
		if written != c.written {
			t.Fatalf("%d: written = %v, want %v", i, written, c.written)
		}
	}
	if _, err := os.Stat(lnk); err != nil {
		t.Fatal("no shortcut:", err)
	}
}

// Pica is in Installed apps (Jevik_AI on X deleted it by hand, which
// runs no code, and Codex kept pointing at a gateway that was gone): the
// entry opens this exe's Uninstall, follows an exe that moved, goes with
// Remove, and one another Pica's exe still holds stays.
func TestInstalledAppsEntry(t *testing.T) {
	read := testKeys(t)
	dir := t.TempDir()
	exe := filepath.Join(dir, "a", "pica.exe")
	other := filepath.Join(dir, "b", "pica.exe")
	for _, f := range []string{exe, other} {
		os.MkdirAll(filepath.Dir(f), 0o755)
		os.WriteFile(f, []byte("MZ"), 0o755)
	}
	// written where every installed start writes App Paths
	registerAppPath(exe)
	if got := read("UninstallString"); got != UninstallCommand(exe) {
		t.Fatalf("UninstallString = %q", got)
	}
	if read("DisplayName") != Name || read("InstallLocation") != filepath.Dir(exe) || read("DisplayIcon") != exe+",0" || read("Publisher") != Publisher {
		t.Fatalf("entry: %q %q %q %q", read("DisplayName"), read("InstallLocation"), read("DisplayIcon"), read("Publisher"))
	}
	// another Pica, still there, keeps its entry
	if err := unregisterAppPath(other); err != nil {
		t.Fatal(err)
	}
	if read("UninstallString") == "" {
		t.Fatal("removed another Pica's entry")
	}
	if err := unregisterAppPath(exe); err != nil {
		t.Fatal(err)
	}
	if read("UninstallString") != "" {
		t.Fatal("the entry stayed after Remove")
	}
	// one whose exe is gone goes with any Pica's uninstall
	registerUninstall(other)
	os.Remove(other)
	if err := unregisterUninstall(exe); err != nil {
		t.Fatal(err)
	}
	if read("UninstallString") != "" {
		t.Fatal("an entry for an exe that is gone stayed")
	}
}

// testKeys points Pica's entry and App Paths at keys of the test's own,
// and gives a reader of a value of the entry.
func testKeys(t *testing.T) (read func(name string) string) {
	t.Helper()
	root := `Software\magpie-test\` + t.Name()
	was, wasApp := uninstallKey, appPath
	uninstallKey = root + `\Uninstall\` + ProductCode
	appPath = root + `\App Paths\pica.exe`
	t.Cleanup(func() {
		for _, k := range []string{uninstallKey, appPath, root + `\Uninstall`, root + `\App Paths`, root} {
			registry.DeleteKey(registry.CURRENT_USER, k)
		}
		uninstallKey, appPath = was, wasApp
	})
	return func(name string) string { return value(uninstallKey, name) }
}

func value(key, name string) string {
	k, err := registry.OpenKey(registry.CURRENT_USER, key, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	v, _, _ := k.GetStringValue(name)
	return v
}

func setValues(t *testing.T, key string, values map[string]string) {
	t.Helper()
	k, _, err := registry.CreateKey(registry.CURRENT_USER, key, registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	defer k.Close()
	for n, v := range values {
		if err := k.SetStringValue(n, v); err != nil {
			t.Fatal(err)
		}
	}
}

func keyExists(key string) bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, key, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	k.Close()
	return true
}

// Pica's registration and removal never touch Magpie's Installed apps
// entry or App Paths entry beside them.
func TestInstalledAppsEntryLeavesMagpieAlone(t *testing.T) {
	read := testKeys(t)
	dir := t.TempDir()
	exe := filepath.Join(dir, "a", "pica.exe")
	magpie := filepath.Join(dir, "b", "magpie.exe")
	for _, f := range []string{exe, magpie} {
		os.MkdirAll(filepath.Dir(f), 0o755)
		os.WriteFile(f, []byte("MZ"), 0o755)
	}
	root := `Software\magpie-test\` + t.Name()
	magpieUninstall := root + `\Uninstall\magpie`
	magpieAppPath := root + `\App Paths\magpie.exe`
	t.Cleanup(func() {
		registry.DeleteKey(registry.CURRENT_USER, magpieUninstall)
		registry.DeleteKey(registry.CURRENT_USER, magpieAppPath)
	})
	magpieEntry := map[string]string{
		"DisplayName":     "Magpie",
		"DisplayIcon":     magpie + ",0",
		"Publisher":       "yetone",
		"InstallLocation": filepath.Dir(magpie),
		"UninstallString": `"` + magpie + `" uninstall --window`,
		"URLInfoAbout":    "https://usemagpie.ai",
	}
	setValues(t, magpieUninstall, magpieEntry)
	setValues(t, magpieAppPath, map[string]string{"": magpie, "Path": filepath.Dir(magpie)})

	registerAppPath(exe)
	if read("UninstallString") != UninstallCommand(exe) {
		t.Fatalf("Pica entry: %q", read("UninstallString"))
	}
	if err := unregisterAppPath(exe); err != nil {
		t.Fatal(err)
	}
	for name, want := range magpieEntry {
		if got := value(magpieUninstall, name); got != want {
			t.Errorf("Magpie Uninstall %s = %q, want %q", name, got, want)
		}
	}
	if value(magpieAppPath, "") != magpie {
		t.Errorf("Magpie App Paths changed to %q", value(magpieAppPath, ""))
	}
	if keyExists(uninstallKey) {
		t.Fatal("Pica entry stayed after its uninstall")
	}
}
