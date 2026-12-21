package agent

import (
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/agentplug"
	"github.com/yetone/magpie/internal/settings"
)

// supportedSix are the built-in clients Pica offers, in the order the
// Agents page has them.
var supportedSix = []string{"claude", "codex", "opencode", "gemini", "pi", "dsh"}

// Pica offers six clients: its detection, its Agents page and its CLI list
// those and no adapter it keeps for migration records, though this package
// still knows the rest (All).
func TestSupportedIsTheSixClients(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("PATH", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	// a distro's window shut: what is listed is this machine's
	was := wslOn
	wslOn = false
	t.Cleanup(func() { wslOn = was })

	var ids []string
	for _, a := range Supported() {
		if a.Plugin == "" {
			ids = append(ids, a.ID)
		}
	}
	sort.Strings(ids)
	want := slices.Clone(supportedSix)
	sort.Strings(want)
	if !slices.Equal(ids, want) {
		t.Fatalf("Supported() = %v, want the six %v", ids, want)
	}
	for _, id := range ids {
		if !SupportedIDs[id] {
			t.Errorf("Supported() lists %q, which SupportedIDs doesn't name", id)
		}
	}
	// the adapters the package still knows are not offered
	all := map[string]bool{}
	for _, a := range All() {
		all[a.ID] = true
	}
	for _, id := range []string{"crush", "hermes", "kilo", "cline", "goose", "amp"} {
		if !all[id] {
			t.Errorf("All() lost the %q adapter migration records read", id)
		}
		if slices.Contains(ids, id) {
			t.Errorf("Supported() offers %q, an adapter Pica no longer ships", id)
		}
	}
}

// Detected and Find still see every adapter, so a migration record or an
// adapter's own test can name one; Supported and Clients are what the
// Agents page, the CLI, the TUI and the Library offer.
func TestFindKeepsAdaptersAndSupportedNarrowsThem(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("PATH", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	was := wslOn
	wslOn = false
	t.Cleanup(func() { wslOn = was })
	// Crush's and Hermes' folders, which a retired adapter would list
	for _, d := range []string{".config/crush", ".hermes"} {
		if err := os.MkdirAll(filepath.Join(home, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if len(Detected()) == 0 {
		t.Fatal("Detected() found nothing; the fixture can't tell adapters apart")
	}
	for _, q := range []string{"crush", "hermes"} {
		if _, err := Find(q); err != nil {
			t.Errorf("Find(%q): %v", q, err)
		}
		if a, err := FindIn(Supported(), q); err == nil {
			t.Errorf("FindIn(Supported(), %q) = %q, an adapter Pica doesn't offer", q, a.ID)
		}
	}
	for _, q := range supportedSix {
		if _, err := Find(q); err != nil {
			t.Errorf("Find(%q): %v", q, err)
		}
	}
	for _, a := range Clients() {
		if a.WSL != "" || a.Plugin != "" || a.ID == "magpie" || a.Icon == "" && a.Name == "" {
			continue
		}
		// the others (curl, LobeHub, …) are named by their requests, not
		// set up as agents
		if slices.Contains([]string{"curl", "lobehub", "flowdown", "bob", "dimcode", "kettu", "raft", "amp", "catpaw", "proval", "hindsight", "magpie", "kimi-code-desktop"}, a.ID) {
			continue
		}
		if !SupportedIDs[strings.SplitN(a.ID, "#", 2)[0]] {
			t.Errorf("Clients() lists %q", a.ID)
		}
	}
}

// WSL's distros offer the same six: a distro's Crush, Hermes or Kimi is no
// agent Pica lists, while its Codex, Claude Code, OpenCode, Gemini CLI, Pi
// and DeepSeek Harness are.
func TestWSLSupportedKindsAreTheSix(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	agentplug.Reload()
	t.Cleanup(agentplug.Reload)
	var got []string
	for _, k := range wslSupportedKinds() {
		if k.in != nil && !SupportedIDs[k.id] {
			continue // a WSL plugin agent, asserted separately
		}
		got = append(got, k.id)
	}
	sort.Strings(got)
	want := slices.Clone(supportedSix)
	sort.Strings(want)
	if !slices.Equal(got, want) {
		t.Fatalf("wslSupportedKinds() = %v, want %v", got, want)
	}
	// the probe's script asks only for those: a stopped distro isn't
	// started for an adapter Pica no longer ships
	script := wslProbeScript()
	for _, k := range wslKinds {
		if SupportedIDs[k.id] {
			continue
		}
		if k.dir != "" && strings.Contains(script, `echo dir:`+k.dir+`;`) {
			t.Errorf("the WSL probe asks for %s's folder", k.id)
		}
	}
	// and the links Pica makes there leave the rest alone
	links := wslLinkPaths()
	for _, id := range []string{".hermes", ".config/crush", ".kimi-code"} {
		if slices.Contains(links, id) {
			t.Errorf("wslLinkPaths() links %q, an adapter Pica no longer ships", id)
		}
	}
	for _, id := range []string{".codex", ".claude", ".config/opencode", ".pi", ".dsh"} {
		if !slices.Contains(links, id) {
			t.Errorf("wslLinkPaths() lost %q", id)
		}
	}
	// An enabled agent plugin whose descriptor says WSL is a product row
	// too; one without it isn't. The plugin reload rebuilds the probe
	// script, so the new folder and command are asked for in this run.
	pluggedHome(t, `
export const agent = { id: "wslplug", name: "WSL Plug", bin: "wslplug", dir: "~/.wslplug", config: "~/.wslplug/config.yml", model: "model", wsl: true };
export function connect({ gateway, model }) { return { "openai-api-base": gateway.v1, "openai-api-key": gateway.key, model: model.id }; }
`, `
export const agent = { id: "localplug", name: "Local Plug", bin: "localplug", config: "~/.localplug/config.yml", model: "model" };
export function connect({ gateway, model }) { return { "openai-api-base": gateway.v1, "openai-api-key": gateway.key, model: model.id }; }
`)
	kinds := map[string]wslKind{}
	for _, k := range wslSupportedKinds() {
		kinds[k.id] = k
	}
	if k, ok := kinds["wslplug"]; !ok || k.name != "WSL Plug" || k.dir != ".wslplug" || k.bin != "wslplug" || k.in == nil {
		t.Fatalf("wsl plugin kind: %+v", k)
	}
	if _, ok := kinds["localplug"]; ok {
		t.Error("a plugin without wsl: true got a WSL kind")
	}
	if !strings.Contains(wslProbeScript(), `[ -d "$HOME/.wslplug" ] && echo dir:.wslplug; `) ||
		!strings.Contains(wslProbeScript(), `wslcmd wslplug`) {
		t.Error("the WSL probe doesn't ask after the plugin's folder and command")
	}
	if !slices.Contains(wslLinkPaths(), ".wslplug") {
		t.Error("wslLinkPaths() lost the plugin's folder")
	}
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "home", "me", ".wslplug"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(FakeWSL(map[string]string{"Ubuntu": "home:/home/me\ndir:.wslplug\nroute:default via 172.20.0.1 dev eth0\n"}, map[string]string{"Ubuntu": root}))
	var ids []string
	for _, a := range wslSupportedAgentsOf(wslDistros()) {
		ids = append(ids, a.ID)
		if a.ID == "wslplug@wsl:Ubuntu" && (a.Plugin == "" || a.Name != "WSL Plug · WSL Ubuntu" || a.WSL != "Ubuntu") {
			t.Errorf("plugin WSL row: %+v", a)
		}
	}
	if !slices.Contains(ids, "wslplug@wsl:Ubuntu") {
		t.Fatalf("no plugin WSL row: %v", ids)
	}
}

// Supported has WSL's six only when magpie looks in WSL: with no Windows
// or Settings' Detect agents in WSL off, it starts no wsl.exe. Clients
// leaves WSL out even when it is on, since Usage and Sessions build it.
func TestSupportedAsksWSLOnlyWhenItLooks(t *testing.T) {
	syncHome(t)
	t.Cleanup(FakeWSL(map[string]string{"Ubuntu": "home:/home/me\ndir:.codex\n"}, map[string]string{"Ubuntu": t.TempDir()}))
	run := wslRun
	var mu sync.Mutex
	var asked []string
	wslRun = func(d time.Duration, args ...string) ([]byte, error) {
		mu.Lock()
		asked = append(asked, strings.Join(args, " "))
		mu.Unlock()
		return run(d, args...)
	}
	t.Cleanup(func() { wslSettle(); wslRun = run })

	Clients()
	mu.Lock()
	askedNow := slices.Clone(asked)
	mu.Unlock()
	if len(askedNow) != 0 {
		t.Fatalf("Clients() asked wsl.exe %q", askedNow)
	}
	// as last listed: a background look may run, but nothing waits on wsl.exe
	SupportedKnown()
	wslSettle()
	mu.Lock()
	asked = nil
	mu.Unlock()
	// Detect agents in WSL off: even the full list starts no wsl.exe
	t.Cleanup(func() { settings.Save(settings.Settings{}) })
	if err := settings.Save(settings.Settings{NoWSLAgents: true}); err != nil {
		t.Fatal(err)
	}
	Supported()
	SupportedKnown()
	Starter("codex")
	wslSettle()
	mu.Lock()
	askedNow = slices.Clone(asked)
	mu.Unlock()
	if len(askedNow) != 0 {
		t.Fatalf("a list asked wsl.exe with Detect agents in WSL off: %q", askedNow)
	}
}

// A distro's named omp profiles are rows too: they wait on omp, which Pica
// no longer ships, so a probe that remembers one adds none to the product's
// list. The adapters' own list still has them, for the migration records.
func TestWSLPluginProfilesAreNotProductRows(t *testing.T) {
	syncHome(t)
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "home", "me", ".omp", "agent"), 0o755); err != nil {
		t.Fatal(err)
	}
	probe := "home:/home/me\ndir:.codex\ndir:.omp\nprofile:omp:work\n"
	t.Cleanup(FakeWSL(map[string]string{"Ubuntu": probe}, map[string]string{"Ubuntu": root}))
	for _, a := range wslSupportedAgentsOf(wslDistros()) {
		if strings.Contains(a.ID, "omp") {
			t.Errorf("wslSupportedAgentsOf lists %q, an adapter Pica no longer ships", a.ID)
		}
	}
	if !slices.ContainsFunc(wslAgentsOf(wslDistros()), func(a *Agent) bool { return a.ID == "omp#work@wsl:Ubuntu" }) {
		t.Error("wslAgents() lost omp's profile rows")
	}
}
