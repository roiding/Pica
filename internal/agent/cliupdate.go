package agent

// An agent's command-line program, as the Agents page shows it: where it
// is and which version it says it is. Pica neither installs nor updates
// one; the user's package manager or the vendor's own updater does.

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yetone/magpie/internal/desktopdir"
	"github.com/yetone/magpie/internal/lazyre"
	"github.com/yetone/magpie/internal/proc"
)

// CLI is what magpie knows of an agent's command-line program: where it
// is and which version it says it is.
type CLI struct {
	Version string `json:"version,omitempty"`
	// App is the version of the agent's desktop app installed beside it
	// (the Codex app, AppVersion); shown even with no CLI on PATH
	App string `json:"app,omitempty"`
	// Path is where the CLI was found: the file magpie runs, as PATH
	// reached it
	Path string `json:"path,omitempty"`
	// OffPath says the CLI was found in a folder magpie adds to its own
	// PATH that a terminal opened now doesn't have, so `which` there
	// doesn't find it. False when the terminal's PATH can't be told.
	OffPath bool `json:"offPath,omitempty"`
	// InDesktop: no Claude Code of its own is found here, and Claude
	// Desktop is, which includes one for its Code tab that reads the
	// same ~/.claude. DesktopVersion is that copy's newest version.
	InDesktop      bool   `json:"inDesktop,omitempty"`
	DesktopVersion string `json:"desktopVersion,omitempty"`
}

// cliSpec is where an agent's CLI is published.
type cliSpec struct {
	npm  []string // its packages on npm: where a binary under one was installed
	brew []string // its Homebrew formulae and casks
	// at is where its vendor's installer puts the CLI under the home folder
	// (.exe added on Windows), for an agent with no Bin: its command's name
	// is other tools' too, so PATH can't say it is this one
	at string
}

var cliSpecs = map[string]cliSpec{
	"claude": {npm: []string{"@anthropic-ai/claude-code"}, brew: []string{"claude-code", "claude-code@latest"}},
	"codex":  {npm: []string{"@openai/codex"}, brew: []string{"codex"}},
	"gemini": {npm: []string{"@google/gemini-cli"}, brew: []string{"gemini-cli"}},
	"agy":    {},
	"deveco": {npm: []string{"@deveco/deveco-code"}},
	// OpenCode 2 is @opencode/cli on npm (opencode-ai has OpenCode 1
	// only, its latest 1.19.5 while @opencode/cli's is 2.2.5, 2026-11-05;
	// math_milian on Discord), its installer opencode.ai/v2/install, which
	// puts it in ~/.opencode/bin as OpenCode 1's did, and Homebrew's
	// opencode formula (2.2.0) or anomalyco/tap's opencode-v2.
	"opencode": {npm: []string{"@opencode/cli", "opencode-ai"}, brew: []string{"opencode", "opencode-v2"}},
	// Grok Build's installer puts grok in ~/.grok/bin; grok is also
	// Homebrew's regular-expression tool, hence at; its own cask is
	// grok-build (see cliBin).
	"grok":      {at: ".grok/bin/grok", brew: []string{"grok-build"}},
	"pi":        {npm: []string{"@earendil-works/pi-coding-agent", "@mariozechner/pi-coding-agent"}, brew: []string{"pi-coding-agent"}},
	"omp":       {npm: []string{"@oh-my-pi/pi-coding-agent"}},
	"copilot":   {npm: []string{"@github/copilot"}, brew: []string{"copilot-cli"}},
	"crush":     {npm: []string{"@charmland/crush"}, brew: []string{"crush"}},
	"cline":     {npm: []string{"cline"}, brew: []string{"cline"}},
	"dsh":       {npm: []string{"@deepseek-ai/dsh"}},
	"codebuddy": {npm: []string{"@tencent-ai/codebuddy-code"}},
	"goose":     {brew: []string{"block-goose-cli"}},
	// Cursor CLI is on neither npm nor Homebrew: its version is read from
	// the binary itself (@G_Z_Y on X saw none).
	"cursor":           {},
	"atomcode":         {npm: []string{"@atomgit.com/atomcode"}, brew: []string{"atomcode"}},
	"open-code-review": {npm: []string{"@alibaba-group/open-code-review"}},
	"snow":             {npm: []string{"snow-ai"}},
	"mothx":            {npm: []string{"mothx-installer"}},
	"penguin":          {npm: []string{"@prismshadow/penguin-cli"}},
	"omo":              {npm: []string{"omo-ai"}},
	"mu":               {npm: []string{"mu-agent"}},
	"feynman":          {npm: []string{"@companion-ai/feynman"}},
}

var brewPath = lazyre.New(`/(Cellar|Caskroom)/([^/]+)/`)

// brewBin is the CLI of an agent with no Bin (spec.at's name) where PATH
// has it, when Homebrew's formula or cask of the agent's put it there: a
// command of that name that isn't one of the agent's is another tool's
// (Homebrew's grok formula). "" otherwise.
func brewBin(spec cliSpec) string {
	if spec.at == "" || len(spec.brew) == 0 {
		return ""
	}
	bin := binAt(path.Base(spec.at))
	if bin == "" {
		return ""
	}
	real, err := proc.RealPath(bin)
	if err != nil {
		return ""
	}
	if m := brewPath.FindStringSubmatch(filepath.ToSlash(real)); m == nil || !contains(spec.brew, m[2]) {
		return ""
	}
	if abs, err := filepath.Abs(bin); err == nil {
		bin = abs
	}
	return bin
}

func exe(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}

func isFile(p string) bool { dir, ok := statKind(p); return ok && !dir }
func isDir(p string) bool  { dir, ok := statKind(p); return ok && dir }

// ---- versions --------------------------------------------------------------

// versionRe's pre-release takes hyphens, as semver's does: OpenCode 2's
// dev build is 0.0.0-dev-1431 (OpenCodeChannelBuild), which was read as
// 0.0.0-dev.
var versionRe = lazyre.New(`(?:^|[^\w.])v?(\d+\.\d+(?:\.\d+)*(?:-[0-9A-Za-z][0-9A-Za-z.-]*)?)`)

// parseVersion is the first version in what a CLI printed.
func parseVersion(out string) string {
	if m := versionRe.FindStringSubmatch(ansiRe.ReplaceAllString(out, " ")); m != nil {
		return strings.TrimRight(m[1], ".-")
	}
	return ""
}

// Newer says whether version a is after b: by their numbers, then a release
// after its pre-releases (1.0.87 after 1.0.87-0).
func Newer(a, b string) bool {
	a, b = strings.TrimPrefix(a, "v"), strings.TrimPrefix(b, "v")
	an, apre, _ := strings.Cut(a, "-")
	bn, bpre, _ := strings.Cut(b, "-")
	x, y := strings.Split(an, "."), strings.Split(bn, ".")
	for i := 0; i < len(x) || i < len(y); i++ {
		var p, q int
		if i < len(x) {
			p, _ = strconv.Atoi(x[i])
		}
		if i < len(y) {
			q, _ = strconv.Atoi(y[i])
		}
		if p != q {
			return p > q
		}
	}
	switch {
	case apre == bpre:
		return false
	case apre == "":
		return true
	case bpre == "":
		return false
	}
	return preNewer(apre, bpre)
}

// preNewer orders pre-release tags part by part, numbers as numbers.
func preNewer(a, b string) bool {
	x, y := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(x) && i < len(y); i++ {
		p, e1 := strconv.Atoi(x[i])
		q, e2 := strconv.Atoi(y[i])
		switch {
		case e1 == nil && e2 == nil:
			if p != q {
				return p > q
			}
		case x[i] != y[i]:
			return x[i] > y[i]
		}
	}
	return len(x) > len(y)
}

// memo keeps an answer that took a process or a request to get, with one
// asking at a time.
type memo struct {
	mu sync.Mutex
	m  map[string]*memoEntry
}

type memoEntry struct {
	v     string
	stamp string
	until time.Time
	ready chan struct{}
}

// get is the answer for key, asked again once stamp changes or it's out of
// date: good for ok, a failure for fail (the answer before kept meanwhile).
func (m *memo) get(key, stamp string, ok, fail time.Duration, ask func() (string, error)) string {
	m.mu.Lock()
	if m.m == nil {
		m.m = map[string]*memoEntry{}
	}
	e := m.m[key]
	if e != nil && e.stamp == stamp && (e.ready != nil || time.Now().Before(e.until)) {
		ready := e.ready
		m.mu.Unlock()
		if ready != nil {
			<-ready
			m.mu.Lock()
			v := e.v
			m.mu.Unlock()
			return v
		}
		return e.v
	}
	old := ""
	if e != nil && e.stamp == stamp {
		old = e.v
	}
	e = &memoEntry{v: old, stamp: stamp, ready: make(chan struct{})}
	m.m[key] = e
	m.mu.Unlock()
	v, err := ask()
	m.mu.Lock()
	if err == nil {
		e.v, e.until = v, time.Now().Add(ok)
	} else {
		e.until = time.Now().Add(fail)
	}
	close(e.ready)
	e.ready = nil
	v = e.v
	m.mu.Unlock()
	return v
}

func (m *memo) forget(key string) {
	m.mu.Lock()
	if e := m.m[key]; e != nil && e.ready == nil {
		delete(m.m, key)
	}
	m.mu.Unlock()
}

// expireAll has every kept answer whose ask isn't running asked again on
// its next read: the Agents page's re-detect. The answer stays as the one
// before, which a failed ask keeps, as get does for an answer out of date.
func (m *memo) expireAll() {
	m.mu.Lock()
	for _, e := range m.m {
		if e.ready == nil {
			e.until = time.Time{}
		}
	}
	m.mu.Unlock()
}

var versions memo

// installedVersion is what the CLI at bin says its version is, asked again
// only once the binary changes: the file its links and junctions lead to,
// its size or its time (an update's release folder is a new path even where
// the archive gave every version's binary the same time).
func installedVersion(bin string) string {
	real, err := proc.RealPath(bin)
	if err != nil {
		real = bin
	}
	st, err := os.Stat(real)
	if err != nil {
		return ""
	}
	stamp := fmt.Sprint(real, st.Size(), st.ModTime().UnixNano())
	return versions.get(bin, stamp, 24*time.Hour, 10*time.Minute, func() (string, error) {
		v := parseVersion(runVersion(bin))
		if v == "" {
			return "", errors.New("no version")
		}
		return v, nil
	})
}

// runVersion is what bin says its version is (proc.Version: read from its
// npm package, else bin --version, not run again after it failed); a var so
// tests can fake it.
var runVersion = proc.Version

var loginPath = proc.LoginPath

// offPath reports whether bin's folder is none of dirs, a terminal's PATH;
// false when dirs is nil, a PATH that can't be told.
func offPath(bin string, dirs []string) bool {
	if dirs == nil {
		return false
	}
	at := filepath.Clean(filepath.Dir(bin))
	for _, d := range dirs {
		if d == "" {
			continue
		}
		if abs, err := filepath.Abs(d); err == nil {
			d = abs
		}
		if strings.EqualFold(filepath.Clean(d), at) && (runtime.GOOS == "windows" || filepath.Clean(d) == at) {
			return false
		}
	}
	return true
}

// cliBin is where the agent's CLI is, "" when it has none magpie knows or
// none is installed. One not on magpie's PATH is looked for where a user's
// tools are installed (proc.FindTool), on every system as on Windows: a
// `magpie serve` or a service started with a PATH that lacks ~/.bun/bin, an
// npm prefix or an nvm Node other than the default never found omp there,
// so its version stayed unknown and its models offered xhigh in place of
// max (whqtian on Discord: fixed on Windows and in WSL, still xhigh on
// Ubuntu).
func (a *Agent) cliBin() (string, cliSpec) {
	spec, ok := cliSpecs[a.ID]
	if !ok || a.WSL != "" {
		return "", spec
	}
	if a.Bin == "" {
		// Homebrew's, where PATH has it: what a terminal runs, before a
		// vendor install a brew one replaced
		if bin := brewBin(spec); bin != "" {
			return bin, spec
		}
		home, err := os.UserHomeDir()
		if spec.at == "" || err != nil {
			return "", spec
		}
		if bin := filepath.Join(home, filepath.FromSlash(exe(spec.at))); isFile(bin) {
			return bin, spec
		}
		return "", spec
	}
	// a launcher of another program's is not the CLI: the next one on
	// PATH, or where else a user's tools are installed (VS Code's copilot
	// shim, #3269)
	bin := a.ownBin()
	if bin == "" {
		return "", spec
	}
	if abs, err := filepath.Abs(bin); err == nil {
		bin = abs
	}
	return bin, spec
}

// BinPath is where the agent's own program is, as Detected finds its Bin,
// else where cliBin looks for one with no Bin (Grok Build's); "" for an
// agent in a WSL distro and one with no program here (a desktop app).
func (a *Agent) BinPath() string {
	if a.WSL != "" {
		return ""
	}
	if a.Bin == "" {
		bin, _ := a.cliBin()
		return bin
	}
	return a.ownBin()
}

// CLI is the agent's CLI: its version and where it is, with its desktop
// app's version. ok is false for an agent with neither a CLI magpie knows
// nor its app.
func (a *Agent) CLI() (c CLI, ok bool) {
	if a.WSL != "" {
		return a.wslCLIInfo()
	}
	c.App = a.AppVersion()
	bin, _ := a.cliBin()
	if bin == "" {
		if a.ID == "claude" && a.WSL == "" {
			c.InDesktop, c.DesktopVersion = claudeInDesktop()
		}
		return c, c.App != "" || c.InDesktop
	}
	real, _ := throughShim(bin)
	c.Version = installedVersion(real)
	c.Path = bin
	c.OffPath = a.Bin != "" && offPath(bin, loginPath())
	return c, true
}

// claudeInDesktop says whether Claude Desktop is here, with the newest
// Claude Code it keeps for its Code tab (desktopdir.ClaudeCode): its
// bundle on a Mac, its folders or its install elsewhere (its detect).
func claudeInDesktop() (here bool, version string) {
	home, err := os.UserHomeDir()
	if err != nil {
		return false, ""
	}
	for _, v := range desktopdir.ClaudeCode(desktopdir.OS, home, os.Getenv) {
		if version == "" || Newer(v, version) {
			version = v
		}
	}
	if version != "" {
		return true, version
	}
	if desktopdir.OS == "darwin" {
		return appHere("Claude.app"), ""
	}
	return claudeDesktop(home).Detected(), ""
}

// InstalledVersion is what the agent's detected CLI says its version is: ""
// for an agent without a CLI magpie knows or one that didn't say. Asked once
// per binary, like CLI's; nothing is fetched. An
// agent in a WSL distro's is what the distro's own CLI said at its probe,
// for the kinds that ask (wslKind.version), never this machine's.
func (a *Agent) InstalledVersion() string {
	if a.WSL != "" {
		return a.wslVersion
	}
	bin, _ := a.cliBin()
	if bin == "" {
		return ""
	}
	real, _ := throughShim(bin)
	return installedVersion(real)
}

// lastCLI is each agent's CLI as it was last read in full (id → CLI).
var lastCLI sync.Map

// CLIs is every detected agent's CLI, as far as it is known within wait;
// pending says some are still being asked, and will be ready next time.
// One still being asked is the one read before, when there is one: the row
// keeps its version rather than going blank while the CLI is asked.
func CLIs(wait time.Duration) (out map[string]CLI, pending bool) {
	var mu sync.Mutex
	var wg sync.WaitGroup
	var asked []string
	out = map[string]CLI{}
	for _, a := range DetectedIn(Supported()) {
		kind := a.ID
		if a.WSL != "" {
			kind, _, _ = strings.Cut(kind, "@")
			kind, _, _ = strings.Cut(kind, "#")
		}
		if _, ok := cliSpecs[kind]; !ok {
			continue
		}
		asked = append(asked, a.ID)
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, ok := a.CLI()
			if !ok {
				lastCLI.Delete(a.ID)
				return
			}
			lastCLI.Store(a.ID, c)
			mu.Lock()
			out[a.ID] = c
			mu.Unlock()
		}()
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(wait):
		pending = true
	}
	mu.Lock()
	defer mu.Unlock()
	snap := make(map[string]CLI, len(out))
	for k, v := range out {
		snap[k] = v
	}
	if pending {
		for _, id := range asked {
			if _, ok := snap[id]; ok {
				continue
			}
			if c, ok := lastCLI.Load(id); ok {
				snap[id] = c.(CLI)
			}
		}
	}
	return snap, pending
}

// AdminError is an install or update that needs an administrator and
// didn't get one: the prompt declined (Canceled), or none to be had (Err).
// The command never ran. Agent is what it installs (an agent, or RTK);
// Prefix the folder only an administrator can change, "" when not known;
// Via the tool, whose fix is said.
type AdminError struct {
	Agent, Prefix, Command, Via string
	Canceled                    bool
	Err                         error
}

func (e *AdminError) Error() string {
	why := "Windows' administrator prompt was declined"
	if !e.Canceled {
		why = "magpie couldn't ask Windows for one (" + e.Err.Error() + ")"
	}
	where := fmt.Sprintf("%s is installed in %s, which only an administrator can change", e.Agent, e.Prefix)
	if e.Prefix == "" {
		where = e.Agent + " needs an administrator here"
	}
	return fmt.Sprintf("%s, and %s. Try again and allow it, or run %s in a terminal opened as administrator.", where, why, e.Command)
}

func (e *AdminError) Unwrap() error { return e.Err }

var ansiRe = lazyre.New(`\x1b\[[0-9;?]*[ -/]*[@-~]`)

// lastLines is the last n lines of out with something on them, without
// their colours.
func lastLines(out string, n int) string {
	var keep []string
	lines := strings.Split(ansiRe.ReplaceAllString(out, ""), "\n")
	for i := len(lines) - 1; i >= 0 && len(keep) < n; i-- {
		if l := strings.TrimSpace(lines[i]); l != "" {
			keep = append([]string{l}, keep...)
		}
	}
	return strings.Join(keep, " · ")
}
