package gui

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/agent"
	"github.com/yetone/magpie/internal/appdir"
	"github.com/yetone/magpie/internal/lazyre"
	"github.com/yetone/magpie/internal/proc"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/sessions"
	"github.com/yetone/magpie/internal/settings"
	"github.com/yetone/magpie/internal/usage"
)

// sessionJSON is a session with what the UI needs to draw its agent.
type sessionJSON struct {
	sessions.Session
	Name string `json:"name"`
	Icon string `json:"icon"`
	// Via: the models the gateway sent its calls to, at the reasoning
	// each was asked for, when it went through magpie
	Via []usage.Via `json:"via,omitempty"`
}

type sessionsJSON struct {
	Sessions []sessionJSON `json:"sessions"`
	// Terminal is set where magpie can open Terminal on the session: the
	// Mac app, not a browser tab that may be on another computer.
	Terminal bool     `json:"terminal"`
	Dirs     []string `json:"dirs"` // where they were read from
}

// gatewayExternal is a gateway session without its days: a list and a
// detail never read them, and copying every session's days for each poll
// of an open Sessions page was ~1.8 GB in 4 minutes over ~720k calls
// (#2776). The stats add them (gatewayDays).
func gatewayExternal(g usage.GatewaySession) sessions.ExternalSession { return g.External() }

// gatewayDays is a gateway session's usage by day, as the stats count it.
func gatewayDays(g usage.GatewaySession) []sessions.ExternalDayUsage {
	out := make([]sessions.ExternalDayUsage, 0, len(g.Daily))
	for _, d := range g.Daily {
		out = append(out, sessions.ExternalDayUsage{Date: d.Date, Agent: d.Agent, Model: d.Model, Tokens: d.Tokens, Cost: d.Cost, Priced: d.Priced})
	}
	return out
}

// gatewayListed is a gateway session as a list shows it, by the id its
// requests reported.
func gatewayListed(g usage.GatewaySession) sessions.ExternalSession {
	return gatewayExternal(g)
}

// listedExternal are the gateway's sessions a list of n rows can show,
// newest first and no more than n.
func listedExternal(n int) []sessions.ExternalSession {
	return usage.ListedGateway(nil, n)
}

func gatewaySession(g usage.GatewaySession) sessions.Session {
	return gatewayRow(gatewayListed(g))
}

// gatewayRow is an external gateway session as a read-only row with no
// file, resume, transcript, or client-history capability.
func gatewayRow(e sessions.ExternalSession) sessions.Session {
	s := sessions.Session{
		ReadOnly: true,
		Gateway:  true,
		Agent:    e.Agent,
		ID:       e.ID,
		Title:    cmp.Or(e.Title, e.ID),
		Start:    e.Start,
		Last:     e.Last,
		Models:   make([]sessions.Model, 0, len(e.Models)),
		Cost:     e.Cost,
		Unpriced: e.Unpriced,
	}
	for _, m := range e.Models {
		s.Models = append(s.Models, sessions.Model{Model: m.Model, Tokens: m.Tokens, Cost: m.Cost, Priced: m.Priced})
		s.Input += m.Input
		s.Output += m.Output
		s.CacheRead += m.CacheRead
		s.CacheWrite += m.CacheWrite
		s.CacheWrite1h += m.CacheWrite1h
	}
	return s
}

func sessionRoutes(mux *http.ServeMux, w Windows) {
	steadyGC()
	mux.HandleFunc("GET /api/sessions", func(rw http.ResponseWriter, r *http.Request) {
		n, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		if n <= 0 {
			n = sessions.All
		}
		agents := map[string]agent.Look{}
		for _, a := range looksAll() {
			agents[a.ID] = a
		}
		out := sessionsJSON{Sessions: []sessionJSON{}, Terminal: false, Dirs: []string{}}
		ext := listedExternal(n)
		since := time.Now()
		codex := false
		for _, e := range ext {
			s := gatewayRow(e)
			codex = codex || s.Agent == "codex"
			if !s.Start.IsZero() && s.Start.Before(since) {
				since = s.Start
			}
			out.Sessions = append(out.Sessions, sessionJSON{Session: s})
		}
		if codex {
			modelEffort := usage.CodexModelEffort(usage.All)
			for i := range out.Sessions {
				addCodexModelEffort(&out.Sessions[i].Session, modelEffort)
			}
		}
		vias := usage.Vias(since.Add(-time.Minute))
		for i := range out.Sessions {
			j := &out.Sessions[i]
			s := j.Session
			j.Name, j.Icon, j.Via = s.Agent, "generic", viaOf(vias, s)
			if a, ok := agents[cmp.Or(s.App, s.Agent)]; ok {
				j.Name, j.Icon = a.Shared, a.Icon
			}
			j.Name = wslName(j.Name, s)
			j.Path = tilde(j.Path)
		}
		writeJSONRows(rw, r, "sessions", out.Sessions, struct {
			Terminal bool     `json:"terminal"`
			Dirs     []string `json:"dirs"`
		}{out.Terminal, out.Dirs})
	})
	// stats is every session's usage by day over the last ?days=N days
	// (every day when 0 or none), cut by agent, folder and model for the
	// page to filter; names are the agents' as the page shows them.
	mux.HandleFunc("GET /api/sessions/stats", func(rw http.ResponseWriter, r *http.Request) {
		n, _ := strconv.Atoi(r.URL.Query().Get("days"))
		st, gen := statsForGen(n)
		names := map[string]string{}
		for _, a := range looksAll() {
			names[a.ID] = a.Shared
		}
		agents := map[string]string{}
		for _, d := range st.Days {
			for _, u := range d.Usage {
				agents[u.Agent] = cmp.Or(names[u.Agent], u.Agent)
			}
			for _, a := range d.Active {
				agents[a.Agent] = cmp.Or(names[a.Agent], a.Agent)
			}
		}
		// the page has this very answer: told so without encoding and
		// hashing a long history's ~6 MB of it again on every poll (#2278)
		statsTags.Lock()
		t, ok := statsTags.m[n]
		statsTags.Unlock()
		if ok && t.gen == gen && maps.Equal(t.agents, agents) && r.Header.Get("X-Magpie-Had") == t.tag {
			rw.Header().Set("X-Magpie-Tag", t.tag)
			rw.Header().Set("X-Magpie-Same", "1")
			rw.WriteHeader(http.StatusOK)
			return
		}
		tag := writeSame(rw, r, func(w io.Writer) error { return statsAnswer(w, st, agents) })
		if tag != "" {
			statsTags.Lock()
			if statsTags.m == nil || len(statsTags.m) >= statsMemoMost {
				statsTags.m = map[int]statsTag{}
			}
			statsTags.m[n] = statsTag{gen, agents, tag}
			statsTags.Unlock()
		}
	})
	// overview sums up the range's sessions under the page's filters:
	// how many, what the middle one spent, how many each day, and the ones
	// that spent the most.
	mux.HandleFunc("GET /api/sessions/overview", func(rw http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		n, _ := strconv.Atoi(q.Get("days"))
		writeOverview(rw, max(0, n), q.Get("agent"), q.Get("model"), q.Get("cwd"))
	})
	// one is a gateway-only session by its stats key.
	mux.HandleFunc("GET /api/sessions/one", func(rw http.ResponseWriter, r *http.Request) {
		key := r.URL.Query().Get("key")
		var s sessions.Session
		ok := false
		if a, id, found := strings.Cut(key, ":"); found {
			if g, gok := usage.GatewaySessionByID(a, id, nil); gok {
				s = gatewaySession(g)
				ok = true
			}
		}
		if !ok {
			rw.Header().Set("Content-Type", "application/json")
			rw.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(rw).Encode(map[string]string{"error": "no such session"})
			return
		}
		if s.Agent == "codex" {
			addCodexModelEffort(&s, usage.CodexModelEffort(usage.All))
		}
		j := sessionJSON{Session: s, Name: s.Agent, Icon: "generic"}
		for _, a := range looksAll() {
			if a.ID == cmp.Or(s.App, s.Agent) {
				j.Name, j.Icon = a.Shared, a.Icon
			}
		}
		j.Name = wslName(j.Name, s)
		since := s.Start
		if since.IsZero() {
			since = s.Last
		}
		j.Via = viaOf(usage.Vias(since.Add(-time.Minute)), s)
		j.Path = tilde(j.Path)
		writeJSON(rw, j)
	})
	// agents/open opens Terminal on an agent of the Agents list: the command
	// is made here from the agent as detected (agentCommand), and the page
	// sends only its id.
	mux.HandleFunc("POST /api/agents/open", func(rw http.ResponseWriter, r *http.Request) {
		var in struct {
			Agent string
			// Terminal asks for the terminal even where Codex otherwise
			// opens the app (the row menu's Open in terminal)
			Terminal bool
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		if in.Agent == "codex" && !in.Terminal && codexOpensApp() {
			if isWeb(w) {
				fail(rw, errors.New("opening an app is only for the desktop app"))
				return
			}
			if err := codexAppOpener(r.Context()); err != nil {
				fail(rw, err)
				return
			}
			rw.WriteHeader(http.StatusNoContent)
			return
		}
		if !terminalHere() || isWeb(w) {
			fail(rw, errors.New("opening a terminal is only for the desktop app"))
			return
		}
		run, name := "", ""
		for _, a := range agent.DetectedIn(agent.Supported()) {
			if a.ID == in.Agent {
				run, name = agentCommand(a), a.Name
			}
		}
		if run == "" {
			fail(rw, errors.New("no command starts this agent"))
			return
		}
		if err := agentTerminal(run, name, settings.Shared().SessionTerminal); err != nil {
			fail(rw, err)
			return
		}
		rw.WriteHeader(http.StatusNoContent)
	})
	// agents/reveal shows an agent's settings file, the one magpie writes,
	// in the file manager, from its row's menu (InkCoalW on X: its whole
	// file at hand, as CC Switch has it). The page sends only the agent's
	// id; the path is the agent's as detected, never one the page names.
	mux.HandleFunc("POST /api/agents/reveal", func(rw http.ResponseWriter, r *http.Request) {
		var in struct{ Agent string }
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		if isWeb(w) {
			fail(rw, errors.New("showing a file is only for the desktop app"))
			return
		}
		path := ""
		for _, a := range agent.DetectedIn(agent.Supported()) {
			if a.ID == in.Agent {
				path = a.Path
			}
		}
		if path == "" {
			fail(rw, errors.New("no settings file for this agent"))
			return
		}
		var err error
		if _, e := os.Stat(path); e == nil {
			err = revealIn(w, path)
		} else {
			err = w.OpenFolder(filepath.Dir(path))
		}
		if err != nil {
			fail(rw, err)
			return
		}
		rw.WriteHeader(http.StatusNoContent)
	})

}

func wslName(name string, s sessions.Session) string {
	if s.WSL == "" {
		return name
	}
	return name + " · WSL " + s.WSL
}

// statsFor is the gateway ledger's stats for a range, kept: the page asks
// for the stats and the overview one after the other, and for the same
// range again each time it is shown. What was read is answered at once;
// when it is more than a few seconds old it is recomputed from the gateway
// ledger.
var statsMemo struct {
	sync.Mutex
	m    map[int]*statsKept
	asks uint64
}

// forgetStats drops the remembered session stats after a session changes,
// a price changes, or the gateway mode turns.
func forgetStats() {
	statsMemo.Lock()
	statsMemo.m = nil
	statsMemo.Unlock()
}

type statsKept struct {
	at   time.Time
	st   sessions.Stats
	gen  uint64 // st's, new only when a read found st changed
	// used is the memo's ask count when this range was last asked: a count,
	// not a clock, since Windows' clock can give two asks the same time.
	used uint64
	// base is the usage log version st was made at
	base *statsBase
}

// statsBase is the usage log's version a range's gateway-only stats were
// made at. A call written to the log since is merged again at the next ask
// (gatewayNow), not by a read behind later.
type statsBase struct {
	log      uint64
	logKnown bool
}

// statsMade is a range's stats and what they were made from.
type statsMade struct {
	st   sessions.Stats
	base *statsBase
}

// statsMemoMost is how many distinct ?days values the memo keeps: each one is
// a whole sessions.Stats, and ?days takes any number a caller sends, so the
// least recently asked one is let go when a new value comes past it.
const statsMemoMost = 8

// statsGen numbers each Stats the memo keeps, across memos: an answer's
// tag is known by it (statsTags).
var statsGen atomic.Uint64

// statsTags is the tag of the stats answer last sent for each ?days, the
// Stats it was made from known by its gen.
var statsTags struct {
	sync.Mutex
	m map[int]statsTag
}

type statsTag struct {
	gen    uint64
	agents map[string]string
	tag    string
}

// sameStats is whether a and b would be sent the same: a recompute from the
// gateway ledger finds the same stats most times, and keeping a's gen
// spares the page's next ask the encoding.
func sameStats(a, b sessions.Stats) bool {
	return a.From == b.From && a.To == b.To && slices.Equal(a.Keys, b.Keys) && reflect.DeepEqual(a.Days, b.Days)
}

// overviewKey is what an overview's answer is made from: the stats it
// was summed from (statsForGen's gen, which moves only when they do) and
// the page's filters. The Codex rows' model and effort are added after.
type overviewKey struct {
	days              int
	gen               uint64
	agent, model, cwd string
}

// overviews are the last few overviews sent, encoded. The Sessions page
// asks for one on every 15s poll, and summing a long history's 34k
// sessions by tool and skill again, to the same answer, was ~36 ms of CPU
// an ask.
var overviews struct {
	sync.Mutex
	m map[overviewKey]*overviewKept
}

type overviewKept struct {
	out   sessions.Overview // before the Codex rows' model and effort
	codex bool              // a top row is Codex's
	// the CodexModelEffort map body was made with, held so that a new one
	// is never told from it by an address the old one gave back
	effort map[string][]sessions.ModelEffort
	body   []byte
}

// overviewsMade counts the overviews summed, for tests.
var overviewsMade atomic.Int64

const overviewsKept = 8

func writeOverview(rw http.ResponseWriter, days int, agentID, model, cwd string) {
	if model != "" {
		if alias := provider.UsageAlias(); alias != nil {
			model = alias(model)
		}
	}
	st, gen := statsForGen(days)
	key := overviewKey{days, gen, agentID, model, cwd}
	overviews.Lock()
	k := overviews.m[key]
	overviews.Unlock()
	if k == nil {
		overviewsMade.Add(1)
		// Keep both token rankings in one response: the cache switch
		// changes the top eight without requesting another overview.
		k = &overviewKept{out: st.Overview(agentID, model, cwd, 8)}
		for _, top := range k.out.Top {
			for i := range top {
				k.codex = k.codex || top[i].Agent == "codex"
			}
		}
	}
	var effort map[string][]sessions.ModelEffort
	if k.codex {
		period := usage.All
		if days > 0 {
			if p, ok := usage.RangeOf(st.From, st.To); ok {
				period = p
			}
		}
		effort = usage.CodexModelEffort(period)
	}
	body := k.body
	if body == nil || reflect.ValueOf(effort).UnsafePointer() != reflect.ValueOf(k.effort).UnsafePointer() {
		out := k.out
		out.Top = make(map[string][]sessions.Summary, len(k.out.Top))
		for by, top := range k.out.Top {
			top = slices.Clone(top)
			if k.codex {
				for i := range top {
					addCodexSummaryModelEffort(&top[i], effort)
				}
			}
			out.Top[by] = top
		}
		b, err := json.Marshal(out)
		if err != nil {
			fail(rw, err)
			return
		}
		body = append(b, '\n')
		overviews.Lock()
		if overviews.m == nil || len(overviews.m) >= overviewsKept && overviews.m[key] == nil {
			overviews.m = map[overviewKey]*overviewKept{} // the page asks a few at a time; the rest were left behind
		}
		overviews.m[key] = &overviewKept{out: k.out, codex: k.codex, effort: effort, body: body}
		overviews.Unlock()
	}
	rw.Header().Set("Content-Type", "application/json")
	_, _ = rw.Write(body)
}

func statsFor(days int) sessions.Stats {
	st, _ := statsForGen(days)
	return st
}

func statsForGen(days int) (sessions.Stats, uint64) {
	days = max(0, days)
	keepStatsWhileAsked()
	statsMemo.Lock()
	if k := statsMemo.m[days]; k != nil {
		statsMemo.asks++
		k.used = statsMemo.asks
		stale := time.Since(k.at) > 10*time.Second
		if !stale {
			statsMemo.Unlock()
			return gatewayNow(days, k)
		}
		statsMemo.Unlock()
		made := combinedSessionStatsMade([]int{days})[0]
		statsMemo.Lock()
		if statsMemo.m[days] == k {
			if !sameStats(k.st, made.st) {
				k.st, k.gen = made.st, statsGen.Add(1)
			}
			k.base, k.at = made.base, time.Now()
		}
		st, gen := k.st, k.gen
		statsMemo.Unlock()
		return st, gen
	}
	statsMemo.Unlock()
	return keepStats(days, combinedSessionStatsMade([]int{days})[0])
}

// gatewayNow is k's stats with the gateway ledger read again when a call
// was written to the usage log since they were made.
func gatewayNow(days int, k *statsKept) (sessions.Stats, uint64) {
	statsMemo.Lock()
	st, gen, base := k.st, k.gen, k.base
	statsMemo.Unlock()
	if base == nil || !base.logKnown {
		return st, gen
	}
	log, known := usage.LogVersion()
	if !known || log == base.log {
		return st, gen
	}
	next := gatewayStatsMade(days, log, known).st
	statsMemo.Lock()
	defer statsMemo.Unlock()
	if k.base != base {
		return k.st, k.gen
	}
	if !sameStats(k.st, next) {
		k.st, k.gen = next, statsGen.Add(1)
	}
	k.base = &statsBase{log: log, logKnown: true}
	return k.st, k.gen
}

// keepStats keeps made as days' stats unless another ask kept them first,
// and gives what is kept.
func keepStats(days int, made statsMade) (sessions.Stats, uint64) {
	st := made.st
	gen := statsGen.Add(1)
	statsMemo.Lock()
	defer statsMemo.Unlock()
	if statsMemo.m == nil {
		statsMemo.m = map[int]*statsKept{}
	}
	if statsMemo.m[days] == nil {
		if len(statsMemo.m) >= statsMemoMost {
			oldest := -1
			for d, k := range statsMemo.m {
				if oldest == -1 || k.used < statsMemo.m[oldest].used {
					oldest = d
				}
			}
			delete(statsMemo.m, oldest)
		}
		statsMemo.asks++
		statsMemo.m[days] = &statsKept{at: time.Now(), st: st, gen: gen, used: statsMemo.asks, base: made.base}
	}
	return st, gen
}

// statsIdle is how long the Sessions page's stats are kept after the last
// ask. The page polls every 15 s while it is open; once it has been shut
// for this long, every range's Stats, the overviews, the answers' tags and
// the gateway sessions' projection (usage.ForgetGatewaySessions) go. The
// next ask projects them from the gateway ledger again.
const statsIdle = 2 * time.Minute

var statsIdleTimer struct {
	sync.Mutex
	t *time.Timer
	// off: tests, which ask for stats over minutes, have it armed only
	// when they ask for it
	off bool
}

func init() { statsIdleTimer.off = testing.Testing() }

// keepStatsWhileAsked puts off forgetIdleStats for statsIdle.
func keepStatsWhileAsked() {
	statsIdleTimer.Lock()
	defer statsIdleTimer.Unlock()
	if statsIdleTimer.off {
		return
	}
	if statsIdleTimer.t != nil {
		statsIdleTimer.t.Reset(statsIdle)
		return
	}
	statsIdleTimer.t = time.AfterFunc(statsIdle, forgetIdleStats)
}

// forgetIdleStats lets go of what statsForGen and writeOverview kept, and
// hands the pages back to the system at once.
func forgetIdleStats() {
	letGoStats()
	debug.FreeOSMemory()
}

// letGoStats is forgetIdleStats' letting go.
func letGoStats() bool {
	statsMemo.Lock()
	statsMemo.m = nil
	statsMemo.Unlock()
	overviews.Lock()
	overviews.m = nil
	overviews.Unlock()
	statsTags.Lock()
	statsTags.m = nil
	statsTags.Unlock()
	// what every range's gateway sessions are read out of, built for them
	usage.ForgetGatewaySessions()
	return true
}

// combinedSessionStatsMade projects the gateway ledger for each range.
func combinedSessionStatsMade(days []int) []statsMade {
	log, known := usage.LogVersion()
	made := make([]statsMade, len(days))
	for i, d := range days {
		made[i] = gatewayStatsMade(d, log, known)
	}
	return made
}

// gatewayStatsMade projects the gateway ledger into a sessions.Stats range.
func gatewayStatsMade(days int, log uint64, logKnown bool) statsMade {
	now := time.Now()
	var since time.Time
	from := ""
	if days > 0 {
		since = now.AddDate(0, 0, 1-days)
		from = since.Format(time.DateOnly)
	}
	st := sessions.Stats{From: from, To: now.Format(time.DateOnly), Days: []sessions.Day{}, Sessions: []sessions.Summary{}, Keys: []string{}}
	gs, gd := usage.GatewaySessionWindow(since)
	ext := make([]sessions.ExternalSession, 0, len(gs))
	for _, g := range gs {
		e := gatewayListed(g)
		e.Daily = gatewayDays(g)
		ext = append(ext, e)
	}
	daily := make([]sessions.ExternalDayUsage, 0, len(gd))
	for _, d := range gd {
		daily = append(daily, sessions.ExternalDayUsage{Date: d.Date, Agent: d.Agent, Model: d.Model, Tokens: d.Tokens, Cost: d.Cost, Priced: d.Priced})
	}
	return statsMade{st: sessions.MergeExternalStats(st, daily, ext), base: &statsBase{log: log, logKnown: logKnown}}
}

var steadyOnce sync.Once

// steadyGC is steadyGCStart, once a process and never in a test.
func steadyGC() {
	if testing.Testing() {
		return
	}
	steadyOnce.Do(steadyGCStart)
}

// tightGC is what the reads under a tight GC hold: the first to begin sets
// it, and the last to end puts back what was set before it. Each read
// putting back what it found let two at once leave GOGC tight for good,
// when the first to begin ended before the second.
var tightGC struct {
	sync.Mutex
	n      int  // reads under it
	was    int  // GOGC before the first
	hooked bool // a retightenGC is waiting for the next collection
	steady bool // steadyGCStart has run: retightenGC sets steadyPercent between reads
	procs  bool // the first read narrowed GOMAXPROCS (narrowProcs); the last widens it
}

// tightenGC begins a read under a tight GC; undo ends it.
func tightenGC() (undo func()) {
	tightGC.Lock()
	defer tightGC.Unlock()
	if tightGC.n == 0 {
		was := debug.SetGCPercent(tightGCPercent)
		if was < tightGCPercent {
			debug.SetGCPercent(was)
		}
		tightGC.was = was
		tightGC.procs = narrowProcs()
		if tightGCRoom > 0 && !tightGC.hooked {
			tightGC.hooked = true
			afterNextGC(retightenGC)
		}
	}
	tightGC.n++
	return sync.OnceFunc(func() {
		tightGC.Lock()
		defer tightGC.Unlock()
		if tightGC.n--; tightGC.n == 0 {
			debug.SetGCPercent(tightGC.was)
			if tightGC.procs {
				tightGC.procs = false
				runtime.SetDefaultGOMAXPROCS()
			}
		}
	})
}

// tightProcs is the GOMAXPROCS a read under a tight GC runs with. A
// collection every few MB wakes a thread on each idle P to mark (Go's idle
// mark workers) and, with the reads' own workers, keeps them spinning
// between: on an 18-core Mac a rebuild of the request index (a new catalog
// price) spent ~2 s in pthread_cond_signal, ~1 s in usleep and ~0.5 s in
// pthread_kill of its ~16 s. The reads use four workers each
// (prefetchEach) or up to eight (decodeCache), and gain nothing from more.
const tightProcs = 4

// narrowProcs sets GOMAXPROCS to tightProcs, when it is more and the user
// set none (GOMAXPROCS in the environment is theirs), and reports whether
// it did: the last read under a tight GC then puts back Go's default.
func narrowProcs() bool {
	if os.Getenv("GOMAXPROCS") != "" || runtime.GOMAXPROCS(0) <= tightProcs {
		return false
	}
	runtime.GOMAXPROCS(tightProcs)
	return true
}

// tightGCPercent is a tenth. Under a quarter, a first start's footprint
// peaked at 390–397 MB, and a start with its caches at 304–321 MB, on a
// live heap of ~280 MB and ~250 MB: each read, and the window's polls
// beside it, let the heap grow by ~70 MB first. Under a tenth, 350–352
// MB and 271–275 MB, for ~20% more CPU in the first start's minute and
// ~2 s a minute of polls asking ten answers every 5 s (#2278).
const tightGCPercent = 10

// tightGCRoom is the least a tight GC lets the heap grow by before a
// collection. A tenth of a small heap is a few MB: a first start's reads
// began on a ~50 MB heap and allocate ~400 MB a second, so it collected
// ~28 times a second, 2,205 times in its first 78 s, and the collections
// were 69–72 s of its ~4:10 of CPU (#2278). With this room a heap of
// over 320 MB is held to a tenth still; one below grows by 32 MB. 0 in
// tests, whose GOGC is read as tightGCPercent while a read is under it.
var tightGCRoom = func() int64 {
	if testing.Testing() {
		return 0
	}
	return 32 << 20
}()

// tightPercent is the GOGC a tight GC sets on a live heap of live bytes:
// tightGCPercent, or enough for tightGCRoom, never above was, what was
// set before (off stays off).
func tightPercent(live int64, was int) int {
	p := tightGCPercent
	if live > 0 && tightGCRoom > 0 {
		p = max(p, int(min(tightGCRoom*100/live, math.MaxInt32)))
	}
	if was < p {
		return was
	}
	return p
}

// retightenGC sets the GOGC for the heap the collection just left, while
// a read is under a tight GC, and waits for the next one.
func retightenGC() {
	tightGC.Lock()
	defer tightGC.Unlock()
	if tightGC.n == 0 && !tightGC.steady {
		tightGC.hooked = false
		return
	}
	s := []metrics.Sample{{Name: "/gc/heap/live:bytes"}}
	metrics.Read(s)
	if s[0].Value.Kind() == metrics.KindUint64 {
		live := int64(s[0].Value.Uint64())
		if tightGC.n > 0 {
			debug.SetGCPercent(tightPercent(live, tightGC.was))
		} else {
			debug.SetGCPercent(steadyPercent(live))
		}
	}
	afterNextGC(retightenGC)
}

// steadyGCStart has the heap grow by a quarter of what it holds before a
// collection, or by steadyGCRoom when that is more, not Go's default of
// all of it, for the life of the process; a GOGC the user set is kept.
// A window resting on ~60 MB live polls /api/state, /api/drift and
// /api/providers, ~10 MB thrown away a round, so at the default its
// footprint peaked at 138 MB and under half at 107-108 MB. On a real
// account's history (~100 MB live) a quarter took the resting footprint
// from 171 to 146 MB and its peak from 200 to 166 MB, with 60 busy poll
// rounds at 5.14s of CPU against 5.12s. Reads under a tight GC still set
// their tenth while they run.
func steadyGCStart() {
	if os.Getenv("GOGC") != "" {
		return
	}
	tightGC.Lock()
	defer tightGC.Unlock()
	tightGC.steady = true
	if tightGC.n == 0 {
		debug.SetGCPercent(steadyPercent(0))
	}
	if !tightGC.hooked {
		tightGC.hooked = true
		afterNextGC(retightenGC)
	}
}

// steadyGCPercent is the quarter steadyGCStart lets the heap grow by.
const steadyGCPercent = 25

// steadyGCRoom is the least it grows by: a quarter of a small heap is a
// few MB, and a heap under 64 MB grows by 16 MB, never by more than Go's
// default.
const steadyGCRoom = 16 << 20

// steadyPercent is the GOGC steadyGCStart sets on a live heap of live
// bytes (0 before the first collection: steadyGCPercent).
func steadyPercent(live int64) int {
	p := steadyGCPercent
	if live > 0 {
		p = max(p, int(min(steadyGCRoom*100/live, 100)))
	}
	return p
}

// afterNextGC runs fn on the finalizer goroutine once the next collection
// has finished.
func afterNextGC(fn func()) {
	type tick struct{ _ *byte } // a pointer keeps it off the tiny allocator
	runtime.SetFinalizer(&tick{}, func(*tick) { go fn() })
}

// agentCommand is the shell line that starts a: its Launch where it has
// one (agy, Claude Science, Cursor Private Inference), else its own
// program, quoted; on Windows a PowerShell line, one in a WSL distro
// through wsl.exe; "" for one in a WSL distro elsewhere or with no
// program here (a desktop app). Nothing of the page's goes into it.
func agentCommand(a *agent.Agent) string {
	launch := ""
	if a.Launch != nil {
		launch = a.Launch()
	}
	return agentLine(a, launch, runtime.GOOS)
}

// codexOpensApp says whether Codex opens in the desktop app:
// the app where one is installed, unless the setting codexOpen asks for the
// terminal (Yink88564391 on X).
func codexOpensApp() bool {
	return settings.Shared().CodexOpen != "terminal" && codexAppInstalled()
}

// codexAppInstalled and codexAppOpener are the agent package's, vars so a
// test doesn't open a real app.
var (
	codexAppInstalled = agent.CodexAppInstalled
	codexAppOpener    = agent.OpenCodexApp
)

// agentLine is agentCommand with a's Launch already asked, for goos.
func agentLine(a *agent.Agent, launch, goos string) string {
	if a.WSL != "" {
		if goos != "windows" || !plainBin.MatchString(a.Bin) {
			return ""
		}
		if launch == "" {
			launch = a.Bin
		}
		ps := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
		return "wsl.exe -d " + ps(a.WSL) + " -e sh -lc " + ps(`exec "${SHELL:-sh}" -lic `+shellQuote(launch))
	}
	if launch != "" {
		return launch
	}
	if dir, bin := a.ClaudeFolder(); dir != "" {
		home, _ := os.UserHomeDir()
		return claudeFolderLine(dir, bin, home, goos)
	}
	if bin := a.BinPath(); bin != "" {
		if goos == "windows" {
			return "& '" + strings.ReplaceAll(bin, "'", "''") + "'"
		}
		return shellQuote(bin)
	}
	return ""
}

// claudeFolderLine starts claude, bin, on the Claude Code config folder
// dir, as the user would type it in goos's terminal
// (sessions.ClaudeFolderLine, which resuming a session of such a folder
// shares).
func claudeFolderLine(dir, bin, home, goos string) string {
	return sessions.ClaudeFolderLine(dir, bin, home, goos)
}

// plainBin is a program name a distro's shell takes as it is.
var plainBin = lazyre.New(`^[A-Za-z0-9][A-Za-z0-9._+-]*$`)

// agentTerminal is openTerminal, a var so a test opens no terminal.
var agentTerminal = openTerminal

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// openTerminal runs a command in the chosen terminal, the shell left open
// when the agent quits: on Windows and Linux as terminal_open.go says.
func openTerminal(command, label, choice string) error {
	switch runtime.GOOS {
	case "windows":
		return openWinTerminal(command, choice)
	case "linux":
		return openLinuxTerminal(command, choice)
	}
	return openMacTerminal(command, label, choice)
}

// openMacTerminal runs a command in the chosen Mac terminal through a
// .command file, as it would open from Finder: no Automation consent; in
// Rex, through its CLI, in a tab labelled label (terminal_rex.go).
func openMacTerminal(command, label, choice string) error {
	var found terminalDiscovery
	if choice != terminalBundleID {
		var err error
		// the system default falls back to Terminal when nothing is found
		if found, err = discoverTerminals(); err != nil && choice != "" && choice != "system" {
			return err
		}
	}
	if choice == rexBundleID {
		for _, app := range found.Apps {
			if app.ID == rexBundleID {
				return openInRex(app.Path, command, label)
			}
		}
	}
	args, err := terminalOpenArgs(choice, found)
	if err != nil {
		return err
	}
	f, err := appdir.CreateTemp("magpie-resume-*.command")
	if err != nil {
		return err
	}
	script := "#!/bin/sh\n" + command + "\nexec \"${SHELL:-/bin/zsh}\" -l\n"
	_, err = f.WriteString(script)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(f.Name(), 0o700)
	}
	if err != nil {
		os.Remove(f.Name())
		return err
	}
	args = append(args, f.Name())
	if err := proc.Command("open", args...).Run(); err != nil {
		os.Remove(f.Name())
		return err
	}
	// Terminal has read it long before
	time.AfterFunc(time.Minute, func() { os.Remove(f.Name()) })
	return nil
}

// viaOf is what the gateway sent a session's calls to, under any key its
// gateway record can carry (sessions.GatewayKeys: Raft's Pi says it is Pi).
func viaOf(x usage.ViaIndex, s sessions.Session) []usage.Via {
	return x.OfSession(s)
}

// statsAnswer writes the stats answer to w as an Encoder of
// struct{ sessions.Stats; Agents } does, a part at a time: encoded whole,
// the Encoder's own buffer grew to the ~6 MB answer from nothing after
// each collection, ~200 MB of 90 s of polls while an agent worked, and a
// buffer kept for the next held it between polls (#2278).
func statsAnswer(w io.Writer, st sessions.Stats, agents map[string]string) error {
	var part bytes.Buffer
	enc := json.NewEncoder(&part)
	// v as Marshal writes it: Encode ends it with a newline
	put := func(v any) error {
		part.Reset()
		if err := enc.Encode(v); err != nil {
			return err
		}
		_, err := w.Write(part.Bytes()[:part.Len()-1])
		return err
	}
	text := func(s string) error {
		_, err := io.WriteString(w, s)
		return err
	}
	if err := text(`{"from":`); err != nil {
		return err
	}
	if err := put(st.From); err != nil {
		return err
	}
	if err := text(`,"to":`); err != nil {
		return err
	}
	if err := put(st.To); err != nil {
		return err
	}
	if err := text(`,"days":`); err != nil {
		return err
	}
	if st.Days == nil {
		if err := text("null"); err != nil {
			return err
		}
	} else {
		if err := text("["); err != nil {
			return err
		}
		for i := range st.Days {
			if i > 0 {
				if err := text(","); err != nil {
					return err
				}
			}
			if err := put(&st.Days[i]); err != nil {
				return err
			}
		}
		if err := text("]"); err != nil {
			return err
		}
	}
	if err := text(`,"keys":`); err != nil {
		return err
	}
	if err := put(st.Keys); err != nil {
		return err
	}
	if err := text(`,"agents":`); err != nil {
		return err
	}
	if err := put(agents); err != nil {
		return err
	}
	return text("}\n")
}
