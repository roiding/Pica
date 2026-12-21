package agent

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/testenv"
)

// fixture is a file of testdata/mise-windows: bytes mise 2026.10.7 and
// npm 10 wrote on Windows 11 (an npm -g snow-ai under mise's node@22).
func fixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "mise-windows", filepath.FromSlash(name)))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func resetShims(t *testing.T) {
	shimTargets, versions = memo{}, memo{}
	t.Cleanup(func() { shimTargets, versions = memo{}, memo{} })
}

// miseNode lays out mise's node@22 as `mise use -g node@22` and
// `npm install -g snow-ai` left it on a Mac: installs/node/22 a link to
// 22.23.3, whose bin/snow leads into lib/node_modules.
func miseNode(t *testing.T, data string) (prefix string) {
	prefix = filepath.Join(data, "installs/node/22.23.3")
	file(t, filepath.Join(prefix, "lib/node_modules/snow-ai/bundle/cli.mjs"), "#!/bin/sh\necho 0.9.2\n")
	file(t, filepath.Join(prefix, "lib/node_modules/snow-ai/package.json"), `{"name":"snow-ai","version":"0.9.2"}`)
	file(t, filepath.Join(prefix, "bin/npm"), "#!/usr/bin/env bash\n# This script wraps npm so to run `mise reshim` after global installs and uninstalls\n")
	link(t, "../lib/node_modules/snow-ai/bundle/cli.mjs", filepath.Join(prefix, "bin/snow"))
	link(t, "./22.23.3", filepath.Join(data, "installs/node/22"))
	return prefix
}

// An agent installed with npm -g under mise's Node is found on PATH as
// mise's shim, ~/.local/share/mise/shims/snow, a link to the mise binary,
// which says nothing of npm (flp on Discord). The program it runs is asked
// of mise (mise which snow, as it answered: …/installs/node/22/bin/snow),
// and its version read from there.
func TestMiseShimIsNodesNpm(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("mise's shims are links to mise here; Windows' are TestMiseShimWindows")
	}
	resetShims(t)
	tmp, _ := filepath.EvalSymlinks(t.TempDir())
	home := filepath.Join(tmp, "home")
	t.Setenv("HOME", home)
	data := filepath.Join(home, ".local/share/mise")
	prefix := miseNode(t, data)
	asked := filepath.Join(tmp, "asked")
	// mise's which: run from the home folder, with the shim's command
	mise := file(t, filepath.Join(tmp, "mise-dl/mise"), "#!/bin/sh\necho \"$PWD $*\" >> '"+asked+"'\n"+
		"[ \"$1 $2\" = 'which snow' ] || { echo \"mise ERROR $2 is not a mise bin. Perhaps you need to install it first.\" >&2; exit 1; }\n"+
		"echo '"+filepath.Join(data, "installs/node/22/bin/snow")+"'\n")
	shims := filepath.Join(data, "shims")
	snow := link(t, mise, filepath.Join(shims, "snow"))
	link(t, mise, filepath.Join(shims, "npm"))
	t.Setenv("PATH", shims)

	real, s := throughShim(snow)
	if real != filepath.Join(data, "installs/node/22/bin/snow") {
		t.Errorf("program: %q", real)
	}
	if s == nil || s.kind != "mise" || s.name != "snow" {
		t.Fatalf("shim: %+v", s)
	}
	if b, _ := os.ReadFile(asked); string(b) != home+" which snow\n" {
		t.Errorf("mise was asked %q", b)
	}
	// asked once, not on every look at the Agents page
	throughShim(snow)
	if b, _ := os.ReadFile(asked); strings.Count(string(b), "\n") != 1 {
		t.Errorf("mise asked again: %q", b)
	}
	// its version from its package, not by running the shim
	if v := installedVersion(real); v != "0.9.2" {
		t.Errorf("version %q", v)
	}

	// a command mise has no program for: the shim itself, and nothing said
	other := link(t, mise, filepath.Join(shims, "gemini"))
	if real, s := throughShim(other); real != other || s != nil {
		t.Errorf("mise which failing: %q %+v", real, s)
	}
	// a program that isn't a shim is read as it is: mise not asked
	os.Remove(asked)
	direct := filepath.Join(prefix, "bin/snow")
	if real, s := throughShim(direct); real != direct || s != nil {
		t.Errorf("mise activate's PATH: %q %+v", real, s)
	}
	if _, err := os.Stat(asked); err == nil {
		t.Error("mise asked about a program that is no shim")
	}
}

// asdf's shim is a script of its own, as asdf 0.20.2's reshim wrote it; the
// program is asked of asdf which.
func TestAsdfShimIsNodesNpm(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("asdf has no Windows build")
	}
	resetShims(t)
	tmp, _ := filepath.EvalSymlinks(t.TempDir())
	home := filepath.Join(tmp, "home")
	t.Setenv("HOME", home)
	prefix := filepath.Join(home, ".asdf/installs/nodejs/22.0.0")
	file(t, filepath.Join(prefix, "lib/node_modules/snow-ai/bundle/cli.mjs"), "#!/bin/sh\n")
	link(t, "../lib/node_modules/snow-ai/bundle/cli.mjs", filepath.Join(prefix, "bin/snow"))
	shims := filepath.Join(home, ".asdf/shims")
	snow := filepath.Join(shims, "snow")
	testenv.Program(t, snow, "#!/usr/bin/env bash\n# asdf-plugin: nodejs 22.0.0\nexec asdf exec \"snow\" \"$@\"")
	fake := filepath.Join(tmp, "asdf-dl")
	t.Setenv("PATH", shims+string(os.PathListSeparator)+fake)
	if real, s := throughShim(snow); real != snow || s != nil {
		t.Errorf("no asdf to ask, yet: %q %+v", real, s)
	}
	resetShims(t)
	file(t, filepath.Join(fake, "asdf"), "#!/bin/sh\n[ \"$1 $2\" = 'which snow' ] && echo '"+filepath.Join(prefix, "bin/snow")+"'\n")
	real, s := throughShim(snow)
	if real != filepath.Join(prefix, "bin/snow") || s == nil || s.kind != "asdf" {
		t.Fatalf("asdf's shim: %q %+v", real, s)
	}
}

// mise's shims on Windows, each mode as mise 2026.10.7 made them in
// %LOCALAPPDATA%\mise\shims: snow.exe, a copy of mise-shim.exe (exe, the
// default; its 277 KB aren't kept here, only .mode), snow.cmd and an
// extensionless bash script (file), or a hard link to mise.exe (hardlink).
// mise which snow names npm's extensionless sh script in the Node folder,
// beside snow.cmd.
func TestMiseShimWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows' npm layout")
	}
	resetShims(t)
	tmp := t.TempDir()
	data := filepath.Join(tmp, `AppData\Local\mise`)
	prefix := filepath.Join(data, `installs\node\22.23.3`)
	file(t, filepath.Join(prefix, `node_modules\snow-ai\bundle\cli.mjs`), "")
	file(t, filepath.Join(prefix, "snow"), fixture(t, "node/snow"))
	file(t, filepath.Join(prefix, "snow.cmd"), fixture(t, "node/snow.cmd"))
	mise := file(t, filepath.Join(tmp, `mise\bin\mise.exe`), "MZ")
	t.Setenv("PATH", filepath.Dir(mise))
	var asked []string
	was := shimWhich
	shimWhich = func(s *shim) (string, error) {
		asked = append(asked, s.mgr+" which "+s.name)
		return filepath.Join(prefix, "snow") + "\r\n", nil
	}
	t.Cleanup(func() { shimWhich = was })

	shims := filepath.Join(data, "shims")
	for _, c := range []struct {
		mode string
		bins map[string]string
		bin  string
	}{
		{"exe", map[string]string{".mode": fixture(t, "shims-exe/.mode"), "snow.exe": "MZ"}, "snow.exe"},
		{"file", map[string]string{".mode": fixture(t, "shims-file/.mode"), "snow.cmd": fixture(t, "shims-file/snow.cmd"), "snow": fixture(t, "shims-file/snow")}, "snow.cmd"},
		{"hardlink", map[string]string{".mode": "hardlink"}, "snow.exe"},
	} {
		os.RemoveAll(shims)
		for n, b := range c.bins {
			file(t, filepath.Join(shims, n), b)
		}
		if c.mode == "hardlink" {
			if err := os.Link(mise, filepath.Join(shims, "snow.exe")); err != nil {
				t.Fatal(err)
			}
		}
		resetShims(t)
		asked = nil
		real, s := throughShim(filepath.Join(shims, c.bin))
		if real != filepath.Join(prefix, "snow.cmd") {
			t.Errorf("%s: program %q", c.mode, real)
		}
		if s == nil || s.kind != "mise" {
			t.Errorf("%s: shim %+v", c.mode, s)
			continue
		}
		if want := []string{mise + " which snow"}; !reflect.DeepEqual(asked, want) {
			t.Errorf("%s: asked %q", c.mode, asked)
		}
	}

	// a folder named shims that isn't mise's is nobody's shim
	other := file(t, filepath.Join(tmp, `tools\shims\snow.cmd`), "@echo off\r\n")
	if s := shimAt(other); s != nil {
		t.Errorf("another shims folder: %+v", s)
	}
}

// TestMiseShimWindowsFiveAgents is flp's own layout: node 24.20.0 under
// mise, `where claude` finding installs\node\24.20.0\claude (npm's sh
// script), claude.cmd beside it and shims\claude.exe, and `mise which
// claude` naming the extensionless script. magpie, started without mise's
// activation, finds shims\<cmd>.exe and reads each agent's version through
// the npm script mise names.
func TestMiseShimWindowsFiveAgents(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows' npm layout")
	}
	resetShims(t)
	tmp := t.TempDir()
	data := filepath.Join(tmp, `Users\flp\AppData\Local\mise`)
	prefix := filepath.Join(data, `installs\node\24.20.0`)
	mise := file(t, filepath.Join(tmp, `mise\bin\mise.exe`), "MZ")
	t.Setenv("PATH", filepath.Dir(mise))
	shims := filepath.Join(data, "shims")
	file(t, filepath.Join(shims, ".mode"), fixture(t, "shims-exe/.mode"))
	var asked []string
	was := shimWhich
	shimWhich = func(s *shim) (string, error) {
		asked = append(asked, s.name)
		return filepath.Join(prefix, s.name) + "\r\n", nil
	}
	t.Cleanup(func() { shimWhich = was })
	// npm's own scripts for snow-ai, naming each package's bin script
	sh, cmdShim := fixture(t, "node/snow"), fixture(t, "node/snow.cmd")
	for _, c := range []struct{ id, cmd, pkg, script string }{
		{"claude", "claude", "@anthropic-ai/claude-code", `@anthropic-ai\claude-code\cli.js`},
		{"pi", "pi", "@earendil-works/pi-coding-agent", `@earendil-works\pi-coding-agent\dist\cli.js`},
		{"codex", "codex", "@openai/codex", `@openai\codex\bin\codex.js`},
		{"opencode", "opencode", "opencode-ai", `opencode-ai\bin\opencode`},
		{"codebuddy", "codebuddy", "@tencent-ai/codebuddy-code", `@tencent-ai\codebuddy-code\bin\codebuddy`},
	} {
		file(t, filepath.Join(prefix, "node_modules", c.script), "")
		file(t, filepath.Join(prefix, "node_modules", filepath.FromSlash(c.pkg), "package.json"), `{"name":"`+c.pkg+`","version":"1.2.3"}`)
		file(t, filepath.Join(prefix, c.cmd), strings.ReplaceAll(sh, "snow-ai/bundle/cli.mjs", filepath.ToSlash(c.script)))
		cmd := file(t, filepath.Join(prefix, c.cmd+".cmd"), strings.ReplaceAll(cmdShim, `snow-ai\bundle\cli.mjs`, c.script))
		shim := file(t, filepath.Join(shims, c.cmd+".exe"), "MZ")
		asked = nil
		real, s := throughShim(shim)
		if !reflect.DeepEqual(asked, []string{c.cmd}) {
			t.Errorf("%s: asked mise of %q", c.id, asked)
		}
		if real != cmd || s == nil || s.kind != "mise" {
			t.Errorf("%s: program %q, shim %+v", c.id, real, s)
		}
	}
}
