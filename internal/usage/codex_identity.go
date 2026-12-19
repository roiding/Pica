package usage

import (
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/sessions"
)

func codexIdentityRow(row Row) Row {
	if !isCodexRow(row) {
		return row
	}
	row.SessionRole = "unknown"
	if row.codexActor == "" {
		if row.Subagent != "" {
			row.codexActor = row.Subagent
		} else if row.Session != "" {
			row.codexActor = row.Session
		} else if row.NativeSession != "" {
			row.codexActor = row.NativeSession
		}
	}
	return row
}

func isCodexRow(row Row) bool {
	if row.Client != "" {
		return row.Client == "codex"
	}
	return row.Agent == "codex"
}

// codexEffort keeps CodexModelEffort's last answer for each period: the
// Sessions page asks for all history every 15s, and the ledger under it is
// read again only when a call, a price or an identity changed.
//
// A gateway in use writes a call every few seconds, so the answer is often
// out of date when it is asked for. Only one ledger is built at a time, and
// while one is built for a period that has an answer already, that answer is
// what is said: each request used to build its own ledger of all history
// (#2278, with 68k session files and 75k calls a week), and the Sessions
// page's requests arriving together grew the app to 85 GB.
var codexEffort = struct {
	sync.Mutex
	periods map[Period]*effortEntry
	built   int64 // a clock for which period was asked for last
}{periods: map[Period]*effortEntry{}}

// codexEffortBuilding holds one ledger build at a time.
var codexEffortBuilding sync.Mutex

// effortPeriodsKept is how many periods' answers are kept: a picked range is
// a period of its own, so they are not kept without end.
const effortPeriodsKept = 8

type effortEntry struct {
	key      string
	root     string // the logs it was read from: another home's is no answer
	value    map[string][]sessions.ModelEffort
	have     bool
	building chan struct{} // closed when the build under way ends
	used     int64
	at       time.Time // when the kept answer's build began
}

// effortFresh is how long an answer stands before a change is built into
// it. Codex and Claude Code write to their session files all the time, so
// nearly every 15 s Sessions poll found the history changed and built the
// ledger of all of it again: over a real history that was ~2.5 GB
// allocated and ~1 s of CPU every 3.5 minutes for this answer alone. A
// thread's consumption a minute behind is still the thread's; the page's
// own rows and totals are read as they change.
var effortFresh = time.Minute

// effortBehind: once an answer is past effortFresh and the history
// changed, the ask that finds it is told it while the next is built behind
// it. The build is the ledger of all history, and made inside the
// Sessions page's request it held that poll 0.8 to 1.3 s every minute a
// Codex or Claude Code was working; the next poll has the change. Only a
// period's first answer, or one from another home, is waited for.
var effortBehind = true

// effortBuilt, in tests, is told each time CodexModelEffort reads the ledger.
var effortBuilt func()

// CodexModelEffort reports each Codex thread's own priced ledger consumption.
// The answer is the kept one, shared by every ask until the next build
// replaces it: callers read it and copy a thread's slice before keeping it,
// never write it. A copy of every thread's for each ask was ~230 MB every
// 80 s of a Sessions page open over a large history (#2278).
func CodexModelEffort(p Period) map[string][]sessions.ModelEffort {
	return namedModelEffort(keptCodexModelEffort(p), provider.UsageAlias())
}

// namedModelEffort maps only the returned view. The ledger and its kept sums
// retain their original model ids and prices, as session parses do.
func namedModelEffort(in map[string][]sessions.ModelEffort, alias func(string) string) map[string][]sessions.ModelEffort {
	if alias == nil {
		return in
	}
	var out map[string][]sessions.ModelEffort
	for actor, rows := range in {
		if !slices.ContainsFunc(rows, func(r sessions.ModelEffort) bool { return alias(r.Model) != r.Model }) {
			continue
		}
		if out == nil {
			out = maps.Clone(in)
		}
		sums := effortSums{}
		for _, row := range rows {
			row.Model = alias(row.Model)
			sums.addValue(actor, row)
		}
		out[actor] = sums.values()[actor]
	}
	if out != nil {
		return out
	}
	return in
}

func keptCodexModelEffort(p Period) map[string][]sessions.ModelEffort {
	derivedUsed() // the kept answers go with the chunks' caches when idle
	codexEffort.Lock()
	if e := codexEffort.periods[p]; e != nil && e.have && e.root == requestRoot() && time.Since(e.at) < effortFresh {
		codexEffort.built++
		e.used = codexEffort.built
		value := e.value
		codexEffort.Unlock()
		return value // read before the state is: that is most of an unchanged ask's cost
	}
	codexEffort.Unlock()
	now := localNow()
	st := readRequestState(now)
	codexEffort.Lock()
	e := codexEffort.periods[p]
	if e == nil {
		e = &effortEntry{}
		codexEffort.periods[p] = e
		forgetEffortPeriods(p)
	}
	codexEffort.built++
	e.used = codexEffort.built
	if e.have && (e.key == st.key || e.building != nil && e.root == st.root) {
		value := e.value // current, or the last one while the next is built
		codexEffort.Unlock()
		return value
	}
	if wait := e.building; wait != nil { // the first answer is on its way
		codexEffort.Unlock()
		<-wait
		codexEffort.Lock()
		value := e.value
		codexEffort.Unlock()
		return value
	}
	done := make(chan struct{})
	e.building = done
	if effortBehind && e.have && e.root == st.root {
		value := e.value
		codexEffort.Unlock()
		go buildEffort(e, st, p, now, done)
		return value
	}
	codexEffort.Unlock()
	return buildEffort(e, st, p, now, done)
}

// buildEffort builds p's answer under st into e, and closes done when it
// is kept.
func buildEffort(e *effortEntry, st requestState, p Period, now time.Time, done chan struct{}) (value map[string][]sessions.ModelEffort) {
	began := time.Now()
	defer func() {
		codexEffort.Lock()
		e.building = nil
		if value != nil {
			// kept under the state read before the build: a call written
			// while it ran changes the state, and the next ask builds again
			e.key, e.root, e.value, e.have, e.at = st.key, st.root, value, true, began
		}
		codexEffort.Unlock()
		close(done)
	}()
	codexEffortBuilding.Lock()
	defer codexEffortBuilding.Unlock()
	if effortBuilt != nil {
		effortBuilt()
	}
	return codexEffortOfIndex(st, p, now)
}

// forgetEffortPeriods drops the answers asked for longest ago, keeping p's
// entry; codexEffort is held.
func forgetEffortPeriods(p Period) {
	for len(codexEffort.periods) > effortPeriodsKept {
		var oldest Period
		var at int64 = -1
		for q, e := range codexEffort.periods {
			if q != p && e.building == nil && (at < 0 || e.used < at) {
				oldest, at = q, e.used
			}
		}
		if at < 0 {
			return
		}
		delete(codexEffort.periods, oldest)
	}
}

func codexModelEffort(rows []Row) map[string][]sessions.ModelEffort {
	sums := effortSums{}
	for i := range rows {
		sums.add(&rows[i])
	}
	return sums.values()
}

type modelEffortKey struct{ model, effort string }

type effortTotal struct {
	value  sessions.ModelEffort
	priced bool
}

// effortSums adds rows up by Codex thread, model and effort as they are
// visited, so that no build holds the rows themselves.
type effortSums map[string]map[modelEffortKey]*effortTotal

func (groups effortSums) add(row *Row) {
	if row.codexActor == "" || row.IsRejected() ||
		row.Input+row.Output+row.CacheRead+row.CacheWrite == 0 {
		return
	}
	byModel := groups[row.codexActor]
	if byModel == nil {
		byModel = map[modelEffortKey]*effortTotal{}
		groups[row.codexActor] = byModel
	}
	key := modelEffortKey{row.Model, row.Effort}
	entry := byModel[key]
	if entry == nil {
		// the row's strings can be lent (visitActors): what is kept is a copy
		key = modelEffortKey{strings.Clone(row.Model), strings.Clone(row.Effort)}
		entry = &effortTotal{value: sessions.ModelEffort{Model: key.model, Effort: key.effort}, priced: true}
		byModel[key] = entry
	}
	entry.priced = entry.priced && row.Priced
	entry.value.Input += row.Input
	entry.value.Output += row.Output
	entry.value.CacheRead += row.CacheRead
	entry.value.CacheWrite += row.CacheWrite
	entry.value.CacheWrite1h += row.CacheWrite1h
	entry.value.Reasoning += row.Reasoning
	entry.value.Cost += row.Cost
}

// addValue adds a thread's kept total for one model and effort (effortSplit).
func (groups effortSums) addValue(actor string, v sessions.ModelEffort) {
	byModel := groups[actor]
	if byModel == nil {
		byModel = map[modelEffortKey]*effortTotal{}
		groups[actor] = byModel
	}
	key := modelEffortKey{v.Model, v.Effort}
	entry := byModel[key]
	if entry == nil {
		entry = &effortTotal{value: sessions.ModelEffort{Model: v.Model, Effort: v.Effort}, priced: true}
		byModel[key] = entry
	}
	entry.priced = entry.priced && v.Priced
	entry.value.Input += v.Input
	entry.value.Output += v.Output
	entry.value.CacheRead += v.CacheRead
	entry.value.CacheWrite += v.CacheWrite
	entry.value.CacheWrite1h += v.CacheWrite1h
	entry.value.Reasoning += v.Reasoning
	entry.value.Cost += v.Cost
}

func (groups effortSums) values() map[string][]sessions.ModelEffort {
	out := make(map[string][]sessions.ModelEffort, len(groups))
	for actor, byModel := range groups {
		values := make([]sessions.ModelEffort, 0, len(byModel))
		for _, entry := range byModel {
			entry.value.Priced = entry.priced
			values = append(values, entry.value)
		}
		slices.SortFunc(values, func(a, b sessions.ModelEffort) int {
			if a.Model != b.Model {
				return strings.Compare(a.Model, b.Model)
			}
			return strings.Compare(a.Effort, b.Effort)
		})
		out[actor] = values
	}
	return out
}
