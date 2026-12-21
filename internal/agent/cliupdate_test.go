package agent

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/testenv"
)

func TestNewerVersions(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"2.1.3", "2.1.2", true},
		{"2.1.2", "2.1.3", false},
		{"2.1.3", "2.1.3", false},
		{"0.10.0", "0.9.9", true},
		{"1.0", "1.0.0", false},
		{"1.0.1", "1.0", true},
		{"v1.2.0", "1.1.9", true},
		{"1.0.89", "1.0.87-0", true},
		{"1.0.87", "1.0.87-0", true},
		{"1.0.87-0", "1.0.87", false},
		{"1.0.87-beta.10", "1.0.87-beta.9", true},
		{"1.0.87-beta.2", "1.0.87-alpha.9", true},
		{"0.74.0", "0.3.0", true},
	} {
		if got := Newer(c.a, c.b); got != c.want {
			t.Errorf("Newer(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

// InstalledVersion asks the CLI on PATH itself (the library tells Pi 0.99's
// own MCP by it), again once the binary changes, and "" when there is none.
func TestInstalledVersion(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a shell script for pi")
	}
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	a := &Agent{ID: "pi", Bin: "pi"}
	if v := a.InstalledVersion(); v != "" {
		t.Errorf("none on PATH: %q", v)
	}
	p := filepath.Join(bin, "pi")
	for _, c := range []struct{ out, want string }{{"0.98.2", "0.98.2"}, {"pi 0.99.0\n", "0.99.0"}} {
		testenv.Program(t, p, "#!/bin/sh\necho '"+c.out+"'\n")
		if v := a.InstalledVersion(); v != c.want {
			t.Errorf("%q: %q", c.out, v)
		}
	}
	if v := (&Agent{ID: "unknown-cli", Bin: "pi"}).InstalledVersion(); v != "" {
		t.Errorf("a CLI magpie doesn't know: %q", v)
	}
}

func TestClaudeCLIOnlyUsesUserInstallation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses shell fixture CLIs")
	}
	home, cache, path := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", cache)
	t.Setenv("PATH", path)
	a := &Agent{ID: "claude", Name: "Claude Code", Bin: "claude"}
	for _, v := range []string{"2.1.99", "2.1.330"} {
		p := filepath.Join(cache, "pica", "claude-code", v, "claude")
		testenv.Program(t, p, "#!/bin/sh\necho '"+v+" (Claude Code)'\n")
	}
	if c, ok := a.CLI(); ok || c.Path != "" || c.Version != "" {
		t.Fatalf("legacy cached Claude CLI = %+v, %v; want none", c, ok)
	}
	if v := a.InstalledVersion(); v != "" {
		t.Errorf("cached InstalledVersion() = %q; want none", v)
	}
	if rows, _ := CLIs(5 * time.Second); rows["claude"].Version != "" {
		t.Errorf("Agents version listing includes legacy cached Claude: %+v", rows["claude"])
	}
	normal := filepath.Join(path, "claude")
	testenv.Program(t, normal, "#!/bin/sh\necho '2.1.319 (Claude Code)'\n")
	if c, ok := a.CLI(); !ok || c.Version != "2.1.319" || c.Path != normal {
		t.Errorf("ordinary Claude CLI = %+v, %v; want the user's installation", c, ok)
	}
	if v := a.InstalledVersion(); v != "2.1.319" {
		t.Errorf("InstalledVersion() = %q; want 2.1.319", v)
	}
	if rows, _ := CLIs(5 * time.Second); rows["claude"].Version != "2.1.319" {
		t.Errorf("Agents version listing misses the user's Claude: %+v", rows["claude"])
	}
}

// The agy adapter still reads a CLI's version for compatibility, but it is
// not one of Pica's product clients and must not enter the Agents listing.
func TestAgyCLIVersion(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell fixture CLI")
	}
	home, path := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", path)
	bin := filepath.Join(home, ".local", "bin", "agy")
	testenv.Program(t, bin, "#!/bin/sh\necho 1.5.15\n")
	a := &Agent{ID: "agy", Name: "Antigravity CLI", Bin: "agy"}
	if c, ok := a.CLI(); !ok || c.Version != "1.5.15" || c.Path != bin {
		t.Errorf("agy CLI = %+v, %v; want its version and where it is", c, ok)
	}
	if v := a.InstalledVersion(); v != "1.5.15" {
		t.Errorf("agy InstalledVersion() = %q; want 1.5.15", v)
	}
	rows, _ := CLIs(5 * time.Second)
	if _, ok := rows["agy"]; ok {
		t.Errorf("Agents version listing includes agy, an adapter kept only for migration records: %+v", rows["agy"])
	}
}

func TestParseCLIVersion(t *testing.T) {
	for out, want := range map[string]string{
		"2.1.284 (Claude Code)\n": "2.1.284",
		"codex-cli 0.155.1":       "0.155.1",
		"0.61.0":                  "0.61.0",
		"GitHub Copilot CLI 1.0.87-0.\nRun 'copilot update' to check for updates.": "1.0.87-0",
		"crush version v0.3.0":  "0.3.0",
		"omp/16.3.5":            "16.3.5",
		"\x1b[1m1.18.32\x1b[0m": "1.18.32",
		"command not found":     "",
		"":                      "",
	} {
		if got := parseVersion(out); got != want {
			t.Errorf("parseVersion(%q) = %q, want %q", out, got, want)
		}
	}
}

// file makes a file (and its folders) in a temp tree, executable.
func file(t *testing.T, path, body string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if strings.HasPrefix(body, "#!") {
		testenv.Program(t, path, body)
	} else if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// link makes a symlink at path to target, as npm, bun, Homebrew and the
// vendors' installers do.
func link(t *testing.T, target, path string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	return path
}
