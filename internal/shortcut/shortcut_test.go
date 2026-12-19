package shortcut

import (
	"strings"
	"testing"
)

func TestTarget(t *testing.T) {
	for in, want := range map[string]string{
		`C:\Tools\pica-windows-amd64.exe`:          `C:\Tools\pica-windows-amd64.exe`,
		`C:\Tools\pica.exe.old`:                    `C:\Tools\pica.exe`,
		`C:\Tools\pica.exe.old-3`:                  `C:\Tools\pica.exe`,
		`C:\Tools\pica.exe.new`:                    `C:\Tools\pica.exe`,
		`C:\Tools\PICA.EXE.OLD`:                    `C:\Tools\PICA.EXE`,
		`C:\old\pica.exe`:                          `C:\old\pica.exe`,
		`C:\Tools\pica.exe.older`:                  `C:\Tools\pica.exe.older`,
		`/usr/local/bin/pica`:                      `/usr/local/bin/pica`,
		`C:\Users\me\Downloads\pica (1).exe.old-2`: `C:\Users\me\Downloads\pica (1).exe`,
	} {
		if got := Target(in); got != want {
			t.Errorf("Target(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestStale(t *testing.T) {
	exe := "/tools/pica.exe"
	for _, c := range []struct {
		target, dir string
		stale       bool
	}{
		{"", "", true},                          // no shortcut yet
		{"/tools/pica.exe", "/tools", false},    // already this one
		{"/TOOLS/Pica.EXE", "/Tools/", false},   // the same, in another case
		{"/downloads/pica.exe", "/tools", true}, // the exe was moved
		{"/tools/pica.exe", "/downloads", true}, // starts in another folder
		{"/tools/pica.exe", "", true},           // in no folder
	} {
		if got := Stale(c.target, c.dir, exe); got != c.stale {
			t.Errorf("Stale(%q, %q) = %v, want %v", c.target, c.dir, got, c.stale)
		}
	}
}

// Installed apps runs the exe it names, quoted, with the arguments the
// CLI opens the window on (the path has spaces under a user's name).
func TestUninstallCommand(t *testing.T) {
	got := UninstallCommand(`C:\Users\Ann Lee\AppData\Local\Programs\pica\pica.exe`)
	want := `"C:\Users\Ann Lee\AppData\Local\Programs\pica\pica.exe" uninstall --window`
	if got != want {
		t.Fatalf("UninstallCommand = %s, want %s", got, want)
	}
}

// An entry is Pica's when its UninstallString is the one Pica writes,
// whatever the path; another app's under the same name is not: Tauri's
// NSIS installer (newdee.Magpie) runs its uninstall.exe.
func TestOwnUninstall(t *testing.T) {
	for cmd, want := range map[string]bool{
		UninstallCommand(`C:\Users\Ann Lee\AppData\Local\Programs\pica\pica.exe`): true,
		UninstallCommand(`D:\Tools\pica-windows-amd64.exe`):                       true,
		`"C:\Users\ann\AppData\Local\magpie\uninstall.exe"`:                       false,
		`"C:\Users\ann\AppData\Local\magpie\uninstall.exe" /S`:                    false,
		`C:\Tools\pica.exe uninstall --window`:                                    false,
		`"C:\a" "C:\b.exe" uninstall --window`:                                    false,
		`" uninstall --window`:                                                    false,
		"":                                                                        false,
	} {
		if got := OwnUninstall(cmd); got != want {
			t.Errorf("OwnUninstall(%s) = %v, want %v", cmd, got, want)
		}
	}
}

// Pica's Installed apps entry uses its own product code and publisher,
// not names that belong to Magpie packages.
func TestInstalledAppsEntryIsNoOtherPackages(t *testing.T) {
	if ProductCode != "com.roiding.pica" || Publisher != "roiding" {
		t.Fatalf("identity = %q %q", ProductCode, Publisher)
	}
	for _, code := range []string{"magpie", "ai.usemagpie.magpie"} {
		if strings.EqualFold(ProductCode, code) {
			t.Errorf("ProductCode %q is another package's in winget", ProductCode)
		}
	}
	for _, pub := range []string{"blinue", "dfine", "yetone"} {
		if strings.EqualFold(Publisher, pub) {
			t.Errorf("Publisher %q is another package's in winget", Publisher)
		}
	}
}
