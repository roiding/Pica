package usage

// What the feed reads again when something changed (#8752, saltbo: 2.1M
// calls in usage.jsonl and 2.8M ids in the feed). Each poll that came
// after a change read the whole ledger: every call of every session file,
// every gateway record, priced, matched and sorted, then an id and a
// version made of each. The heap stood at 5 to 14 GB and a core spiked
// each minute, for one new call.
//
// A row of the ledger is made of its own record and of what lies close
// to it in time: a gateway record and the session file's call it served
// end within seconds of each other, and a request lasts less than a day
// (ledgerOfAt reads the gateway a day before its period for that). So
// the rows from some moment on are read from what was written from a
// little before it on, as a period's ledger is. What the read is of
// (feedBase) is kept, and a read after a change finds the earliest time
// a change touches:
//
//   - the gateway's log: the blocks that aren't the last read's, record
//     by record from where they part (a continued snapshot keeps the
//     old blocks; only its last is made again);
//   - another computer's day: two days before it, as sharedSources reads;
//   - the request state's names, prices and clears: Pica doesn't read
//     client session files, so only those can mend an old row.
//
// Rows from there on, less feedSkew, are read and journaled: the new,
// the mended, and those from then on that are no more. Anything else
// the ledger is read under (the names, prices, settings, clears: the
// request state's meta) changes rows of any time, and is read whole, as
// is the first read after a start.

import (
	"math"
	"reflect"
	"time"
)

const (
	// feedSkew: the rows read again begin this much before the earliest
	// change, for a call whose file and record disagree on the time
	feedSkew = 5 * time.Minute
	// feedMargin: what those rows are read from begins this much before
	// them, so a row at the edge is matched as the whole ledger matches it
	feedMargin = 10 * time.Minute
)

// feedAll and feedNone are times no row is before and after: rows of the
// whole ledger, and no rows.
const (
	feedAll  = math.MinInt64
	feedNone = math.MaxInt64
)

// feedBase is what the feed's last read was of.
type feedBase struct {
	root, meta string
	snapshot   *logSnapshot
	days       map[string]sharedSource
	// actors are the earliest row of each Codex thread, unix nanoseconds
	actors map[string]int64
}

// feedBaseOf is the base of a read of the whole ledger from st and rows.
func feedBaseOf(st requestState, rows []Row) *feedBase {
	b := &feedBase{root: st.root, meta: st.meta, snapshot: st.snapshot, days: map[string]sharedSource{}, actors: map[string]int64{}}
	for _, d := range st.days {
		b.days[d.path] = d
	}
	b.noteActors(rows, feedAll)
	return b
}

// noteActors keeps the earliest row of each Codex thread among rows from
// from on.
func (b *feedBase) noteActors(rows []Row, from int64) {
	for i := range rows {
		r := &rows[i]
		if r.codexActor == "" {
			continue
		}
		t := r.Time.UnixNano()
		if t < from {
			continue
		}
		if old, ok := b.actors[r.codexActor]; !ok || t < old {
			b.actors[r.codexActor] = t
		}
	}
}

// feedChange is what changed since base: the earliest time a change
// touches (feedNone for none). whole says it can't be told, and the
// ledger is read whole.
type feedChange struct {
	since int64
	whole bool
}

// feedChanged finds what changed from base to st.
func feedChanged(base *feedBase, st requestState) feedChange {
	ch := feedChange{since: feedNone}
	if base == nil || base.root != st.root || base.meta != st.meta || base.snapshot == nil || st.snapshot == nil ||
		base.snapshot.path != st.snapshot.path {
		ch.whole = true
		return ch
	}
	note := func(t int64) { ch.since = min(ch.since, t) }
	// the gateway's log
	if base.snapshot != st.snapshot {
		old, now := base.snapshot.blocks, st.snapshot.blocks
		k := 0
		for k < len(old) && k < len(now) && old[k] == now[k] {
			k++
		}
		if k == 0 && len(old) > 0 {
			ch.whole = true // written again from its start
			return ch
		}
		var was, is []Record
		visitBlocks(old[k:], time.Time{}, func(r Record) { was = append(was, r) })
		visitBlocks(now[k:], time.Time{}, func(r Record) { is = append(is, r) })
		i := 0
		for i < len(was) && i < len(is) && reflect.DeepEqual(was[i], is[i]) {
			i++
		}
		for _, r := range was[i:] {
			note(r.Time.UnixNano())
		}
		for _, r := range is[i:] {
			note(r.Time.UnixNano())
		}
	}
	// other computers' days
	day := func(d sharedSource) bool {
		at, err := time.Parse(time.DateOnly, d.day)
		if err != nil {
			return false
		}
		note(at.AddDate(0, 0, -2).UnixNano())
		return true
	}
	seen := make(map[string]bool, len(st.days))
	for _, d := range st.days {
		seen[d.path] = true
		if old, ok := base.days[d.path]; ok && old.size == d.size && old.mod.Equal(d.mod) {
			continue
		}
		if !day(d) {
			ch.whole = true
			return ch
		}
	}
	for path, d := range base.days {
		if !seen[path] && !day(d) {
			ch.whole = true
			return ch
		}
	}
	return ch
}

// moveTo makes base the base of st.
func (b *feedBase) moveTo(st requestState, ch feedChange) {
	b.snapshot = st.snapshot
	b.days = make(map[string]sharedSource, len(st.days))
	for _, d := range st.days {
		b.days[d.path] = d
	}
}
