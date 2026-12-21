package agent

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// An agent installed inside a WSL distro has its version read in the distro
// (@mewcoder on X: "可以支持wsl里的agent版本检测和更新吗"), the way the
// host's is. A distro that isn't running is never asked, and Pica updates
// nothing there either.
func TestWSLAgentCLIVersion(t *testing.T) {
	t.Cleanup(func() {
		versions, wslProbes = memo{}, memo{}
	})
	versions, wslProbes = memo{}, memo{}

	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "home", "me", ".codex"), 0o755)
	const prefix = "/home/me/.nvm/versions/node/v22"
	const bin = prefix + "/bin/codex"
	const real = prefix + "/lib/node_modules/@openai/codex/bin/codex.js"
	fakeWSL(t, "Ubuntu\r\nStopped\r\n", "Ubuntu\r\n", map[string]string{
		"Ubuntu": "home:/home/me\ndir:.codex\nbin:codex " + bin + "\nroute:default via 172.20.0.1 dev eth0\n",
	}, map[string]string{"Ubuntu": root})

	var mu sync.Mutex
	version, asked := "0.1.0", map[string]int{}
	probe := wslRun
	wslRun = func(d time.Duration, args ...string) ([]byte, error) {
		mu.Lock()
		defer mu.Unlock()
		if len(args) > 4 && args[0] == "-d" && args[2] == "-e" {
			asked[args[1]]++
			switch args[3] {
			case "test":
				return nil, nil // writable, and npm is there
			case "sh":
				if args[4] == "-c" && strings.Contains(args[5], "readlink") {
					return []byte("bin:" + bin + "\nreal:" + real + "\ncode:0\nver:codex-cli " + version + " \n"), nil
				}
			}
		}
		return probe(d, args...)
	}
	t.Cleanup(func() { wslRun = probe })

	ds := wslDistros()
	var d distro
	for _, x := range ds {
		if x.Name == "Ubuntu" {
			d = x
		}
	}
	a := wslAgent(wslKindOf("codex"), d)
	c, ok := a.CLI()
	if !ok || c.Version != "0.1.0" || c.Path != bin {
		t.Fatalf("CLI = %+v, %v", c, ok)
	}
	if got, _ := CLIs(5 * time.Second); got[a.ID].Version != "0.1.0" {
		t.Fatalf("CLIs has no %s: %+v", a.ID, got)
	}

	// a distro that isn't running is never asked
	stopped := wslAgent(wslKindOf("codex"), distro{Name: "Stopped", Home: "/home/s", Has: map[string]bool{"dir:.codex": true}})
	before := asked["Stopped"]
	if _, ok := stopped.CLI(); ok {
		t.Fatal("a stopped distro's CLI was read")
	}
	if asked["Stopped"] != before {
		t.Fatalf("a stopped distro was asked %d times", asked["Stopped"]-before)
	}
}
