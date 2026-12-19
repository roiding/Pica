package autostart

import (
	"debug/pe"
	"errors"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// Turning Open at login off has to say so when it cannot reach the Run key.
// A Run key whose ACL refuses SET_VALUE is still readable, so nothing else
// changed: the magpie value stays where it was and Windows starts it at the
// next sign-in, which is the opposite of what was asked for. No Run key at
// all is nothing to turn off, and is not an error.
func TestDisableReportsAKeyItCannotReach(t *testing.T) {
	refuse := func() {
		openRunKey = func(registry.Key, string, uint32) (registry.Key, error) {
			return 0, windows.ERROR_ACCESS_DENIED
		}
	}
	absent := func() {
		openRunKey = func(registry.Key, string, uint32) (registry.Key, error) {
			return 0, registry.ErrNotExist
		}
	}
	restore := openRunKey
	t.Cleanup(func() { openRunKey = restore })

	refuse()
	if err := Set(false); err == nil {
		t.Fatal("a Run key that refuses SET_VALUE was reported as turned off")
	}
	absent()
	if err := Set(false); err != nil {
		t.Fatalf("no Run key is nothing to turn off, not an error: %v", err)
	}
}

// A Run key that cannot be read is not read as off: Windows may still be
// starting magpie, and the switch says so when it can't turn it off.
func TestEnabledUnreadableKeyIsNotOff(t *testing.T) {
	restore := openRunKey
	t.Cleanup(func() { openRunKey = restore })
	openRunKey = func(registry.Key, string, uint32) (registry.Key, error) {
		return 0, windows.ERROR_ACCESS_DENIED
	}
	if Enabled() == Off {
		t.Fatal("a Run key that cannot be read reads as off")
	}
	openRunKey = func(registry.Key, string, uint32) (registry.Key, error) {
		return 0, registry.ErrNotExist
	}
	if Enabled() != Off {
		t.Fatal("no Run key reads as on")
	}
}

// Turning Open at login on has to say so when it cannot clear Task Manager's
// Startup apps marker. The Run value is written either way, so the switch
// would read as on, but the marker says Windows is to leave magpie switched
// off: Set(true) answering success there is the same lie Set(false) used to
// tell. No marker at all is nothing to clear, and is not an error.
func TestClearApprovedMarkerReportsOneItCannotReach(t *testing.T) {
	refuse := func() {
		openApprovedKey = func(registry.Key, string, uint32) (registry.Key, error) {
			return 0, windows.ERROR_ACCESS_DENIED
		}
	}
	absent := func() {
		openApprovedKey = func(registry.Key, string, uint32) (registry.Key, error) {
			return 0, registry.ErrNotExist
		}
	}
	restore := openApprovedKey
	t.Cleanup(func() { openApprovedKey = restore })

	refuse()
	if err := clearApprovedMarker(); err == nil {
		t.Fatal("a Startup apps marker that cannot be cleared was reported as on")
	}
	absent()
	if err := clearApprovedMarker(); err != nil {
		t.Fatalf("no marker is nothing to clear, not an error: %v", err)
	}
}

// A marker that cannot be read is not read as switched off. No marker at all
// is not either: Startup apps writes this key the first time it lists an
// entry, so a machine whose user has never opened it has no key while every
// Run value it has is on, and only a marker that says so is switched off.
func TestSwitchedOffUnreadableOrAbsentMarkerIsNotOff(t *testing.T) {
	restore := openApprovedKey
	t.Cleanup(func() { openApprovedKey = restore })
	openApprovedKey = func(registry.Key, string, uint32) (registry.Key, error) {
		return 0, windows.ERROR_ACCESS_DENIED
	}
	if switchedOff() {
		t.Fatal("a Startup apps marker that cannot be read reads as switched off")
	}
	openApprovedKey = func(registry.Key, string, uint32) (registry.Key, error) {
		return 0, registry.ErrNotExist
	}
	if switchedOff() {
		t.Fatal("no marker reads as switched off")
	}
}

// The machine that has the Run value and no Startup apps marker at all is
// the ordinary one: Startup apps writes the marker key the first time it
// lists an entry, so a user who never opened it has no key, and Windows
// still starts every Run value it has. Reading that as switched off told
// Settings "login: off" for a magpie that does start.
func TestEnabledWithNoMarkerIsOn(t *testing.T) {
	restoreRun, restoreApproved := openRunKey, openApprovedKey
	restoreRead := readRunValue
	t.Cleanup(func() { openRunKey, openApprovedKey, readRunValue = restoreRun, restoreApproved, restoreRead })
	openRunKey = func(registry.Key, string, uint32) (registry.Key, error) {
		return 0, nil
	}
	readRunValue = func(registry.Key) (string, error) { return "C:\\pica.exe", nil }
	openApprovedKey = func(registry.Key, string, uint32) (registry.Key, error) {
		return 0, registry.ErrNotExist
	}
	if Enabled() == Off {
		t.Fatal("a Run value with no Startup apps marker reads as off")
	}
}

// Pica's Run value and Startup apps marker are its own: Magpie's value
// and marker are left untouched by turning Open at login on, refreshing
// it and turning it off.
func TestRunKeyLeavesMagpieAlone(t *testing.T) {
	sandboxRun(t)
	running(`C:\Program Files\Pica\pica.exe`)
	const magpieRun = `"C:\Program Files\Magpie\magpie.exe" tray`
	magpieMarker := []byte{3, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}
	seed := func() {
		t.Helper()
		k, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
		if err != nil {
			t.Fatal(err)
		}
		if err := k.SetStringValue("magpie", magpieRun); err != nil {
			k.Close()
			t.Fatal(err)
		}
		k.Close()
		a, _, err := registry.CreateKey(registry.CURRENT_USER, approvedKey, registry.SET_VALUE)
		if err != nil {
			t.Fatal(err)
		}
		if err := a.SetBinaryValue("magpie", magpieMarker); err != nil {
			a.Close()
			t.Fatal(err)
		}
		a.Close()
	}
	read := func(key, name string) (string, []byte) {
		t.Helper()
		k, err := registry.OpenKey(registry.CURRENT_USER, key, registry.QUERY_VALUE)
		if err != nil {
			t.Fatal(err)
		}
		defer k.Close()
		s, _, _ := k.GetStringValue(name)
		b, _, _ := k.GetBinaryValue(name)
		return s, b
	}
	seed()
	if err := Set(true); err != nil {
		t.Fatal(err)
	}
	if got := runValue(t); got != `"C:\Program Files\Pica\pica.exe" tray` {
		t.Fatalf("Pica's Run value = %q", got)
	}
	if err := Refresh(); err != nil {
		t.Fatal(err)
	}
	if err := Set(false); err != nil {
		t.Fatal(err)
	}
	if got := runValue(t); got != "" {
		t.Fatalf("Pica's Run value stayed: %q", got)
	}
	if got, _ := read(runKey, "magpie"); got != magpieRun {
		t.Fatalf("Magpie's Run value changed to %q", got)
	}
	if _, got := read(approvedKey, "magpie"); string(got) != string(magpieMarker) {
		t.Fatalf("Magpie's Startup apps marker changed to %v", got)
	}
}

// A no-GUI build names pica.exe beside it, never Magpie.exe, even if an
// installer record still points at Magpie.
func TestAppForIgnoresMagpieExe(t *testing.T) {
	sandboxRun(t)
	dir := filepath.Join(t.TempDir(), "Programs", "Pica")
	magpie := filepath.Join(dir, "magpie.exe")
	fakePE(t, magpie, pe.IMAGE_SUBSYSTEM_WINDOWS_GUI)
	cli := filepath.Join(dir, "pica-cli.exe")
	fakePE(t, cli, pe.IMAGE_SUBSYSTEM_WINDOWS_CUI)
	installedApp = func() string { return magpie }
	running(cli)
	guiBuild = false
	if got := appFor(cli); got != "" {
		t.Fatalf("appFor picked Magpie: %q", got)
	}
	if err := Set(true); !errors.Is(err, ErrNoApp) {
		t.Fatalf("on with only Magpie: %v, want ErrNoApp", err)
	}
	pica := filepath.Join(dir, "pica.exe")
	fakePE(t, pica, pe.IMAGE_SUBSYSTEM_WINDOWS_GUI)
	if got := appFor(cli); got != pica {
		t.Fatalf("appFor = %q, want %q", got, pica)
	}
}
