package main

import (
	"os"
	"path/filepath"
	"testing"
)

// #3737: pica.com hands the app what was typed after `pica` as it
// was typed, runs the program its trailer names, and leaves a command that
// opens the window to run on its own.
func TestArgsOf(t *testing.T) {
	for line, want := range map[string]string{
		`pica`:                                  ``,
		`pica plugin login`:                     `plugin login`,
		`pica   version`:                        `version`,
		`"C:\Program Files\m\pica.com" "a b" c`: `"a b" c`,
		`"C:\m\pica" x`:                         `x`,
		`C:\m\pica.com	-v`:                      `-v`,
		`"unclosed`:                             ``,
	} {
		if got := argsOf(line); got != want {
			t.Errorf("argsOf(%q) = %q, want %q", line, got, want)
		}
	}
}

func TestOpensWindow(t *testing.T) {
	for _, a := range [][]string{nil, {"app"}, {"gui"}, {"tray"}, {"panel"}, {"-Embedding"}, {"pica://open"}, {"PICA://open"}, {"magpie://import?x"}, {"MAGPIE://open"}} {
		if !opensWindow(a) {
			t.Errorf("%q waited for as a terminal command", a)
		}
	}
	for _, a := range [][]string{{"version"}, {"plugin", "login"}, {"serve"}, {"backup", "app"}, {"picaish://open"}, {"magpieish://open"}} {
		if opensWindow(a) {
			t.Errorf("%q not waited for", a)
		}
	}
}

func TestTargetName(t *testing.T) {
	dir := t.TempDir()
	com := filepath.Join(dir, "pica.com")
	body := make([]byte, 4096)
	write := func(b []byte) {
		t.Helper()
		if err := os.WriteFile(com, b, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write(append(append(append(body, 0), "pica-windows-amd64 (1).exe"...), magic...))
	if got := targetName(com); got != "pica-windows-amd64 (1).exe" {
		t.Fatalf("trailer's name: %q", got)
	}
	// no trailer, or one naming a path: its own name with .exe
	write(body)
	if got := targetName(com); got != "pica.exe" {
		t.Fatalf("no trailer: %q", got)
	}
	write(append(append(append(body, 0), "../evil.exe"...), magic...))
	if got := targetName(com); got != "pica.exe" {
		t.Fatalf("a path in the trailer: %q", got)
	}
}
