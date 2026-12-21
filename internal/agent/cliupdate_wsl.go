package agent

// The version of an agent's CLI inside a WSL distro (cliupdate.go's, asked
// in the distro): where its binary is comes from the distro's own probe,
// and what it says its version is. A distro that isn't running is never
// started to be asked: its agents show nothing. Pica updates no CLI, here
// or on this machine.

import (
	"errors"
	"fmt"
	"path"
	"strings"
	"time"
)

// wslProbes keeps what a distro said of a CLI (wslCLIScript's output); a
// rescan asks again.
var wslProbes memo

// wslCLIScript says, for the first of the paths $@ that is a program: where
// it is, where its links lead, what it said to --version and its exit code.
const wslCLIScript = `for c in "$@"; do case "$c" in /*) ;; *) c=$(command -v "$c" 2>/dev/null);; esac
  if [ -n "$c" ] && [ -x "$c" ] && [ ! -d "$c" ]; then b="$c"; break; fi; done
[ -n "$b" ] || exit 0
echo "bin:$b"
r=$(readlink -f "$b" 2>/dev/null || echo "$b")
echo "real:$r"
# wsl.exe -e has no login PATH: a node CLI finds its node beside it, in its
# npm prefix, or where a user's tools are
PATH="$(dirname "$b"):${r%%/lib/node_modules/*}/bin:$HOME/.local/bin:$HOME/.bun/bin:$PATH"
o=$("$b" --version 2>&1 </dev/null); c=$?
echo "code:$c"
echo "ver:$(printf %s "$o" | head -n 3 | tr '\n' ' ')"`

// wslCLI is what a distro said of a CLI.
type wslCLI struct {
	bin, real, out string
	code           int
}

func (w wslCLI) version() string { return parseVersion(w.out) }

// wslCLIOf is the agent's distro, when it is running, and the kind of
// program it is (codex for codex@wsl:Ubuntu, omp for omp#work@wsl:Ubuntu).
func (a *Agent) wslCLIOf() (d distro, kind string, ok bool) {
	kind, _, _ = strings.Cut(a.ID, "@")
	kind, _, _ = strings.Cut(kind, "#")
	if _, has := cliSpecs[kind]; !has || a.WSL == "" {
		return d, "", false
	}
	for _, x := range wslDistros() {
		if x.Name == a.WSL {
			return x, kind, x.live()
		}
	}
	return d, "", false
}

// wslCLIPaths are where the distro's CLI of kind may be: where the probe
// found its command, else the home folder's place of a vendor's installer.
func wslCLIPaths(d distro, kind string, spec cliSpec) []string {
	var out []string
	for _, k := range wslKinds {
		if k.id == kind && k.bin != "" {
			if p := d.Paths[k.bin]; p != "" {
				out = append(out, p)
			}
			out = append(out, k.bin) // asked the distro's PATH, before a probe has said where
		}
	}
	if spec.at != "" && d.Home != "" {
		out = append(out, path.Join(d.Home, spec.at))
	}
	return out
}

// askWSLCLI is the distro's CLI of kind, asked again after a few minutes;
// ok is false when it has none (or couldn't be asked).
func askWSLCLI(d distro, kind string, spec cliSpec) (wslCLI, bool) {
	paths := wslCLIPaths(d, kind, spec)
	if len(paths) == 0 {
		return wslCLI{}, false
	}
	raw := wslProbes.get(d.Name+"\x00"+kind, "", 10*time.Minute, time.Minute, func() (string, error) {
		args := append([]string{"-d", d.Name, "-e", "sh", "-c", wslCLIScript, "sh"}, paths...)
		out, err := wslRun(30*time.Second, args...)
		if err != nil || !strings.Contains(string(out), "bin:") {
			return "", errors.New("not found")
		}
		return string(out), nil
	})
	var w wslCLI
	for _, l := range strings.Split(raw, "\n") {
		k, v, _ := strings.Cut(strings.TrimRight(l, "\r"), ":")
		switch k {
		case "bin":
			w.bin = v
		case "real":
			w.real = v
		case "code":
			fmt.Sscan(v, &w.code)
		case "ver":
			w.out = v
		}
	}
	return w, w.bin != ""
}

// wslCLIInfo is the CLI of an agent in a running distro: its version and
// where it is, as cliupdate.go's CLI says of a host one.
func (a *Agent) wslCLIInfo() (c CLI, ok bool) {
	d, kind, ok := a.wslCLIOf()
	if !ok {
		return c, false
	}
	spec := cliSpecs[kind]
	w, ok := askWSLCLI(d, kind, spec)
	if !ok {
		return c, false
	}
	c.Version, c.Path = w.version(), w.bin
	return c, true
}
