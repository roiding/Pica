package usage

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"testing"
	"time"
)

// feedWindowTest is a feed over the gateway's log at a held clock.
func feedWindowTest(t *testing.T) time.Time {
	t.Helper()
	pageHome(t)
	settleLogClock(t)
	now := holdClock(t, time.Date(2026, 9, 30, 12, 0, 0, 0, time.Local))
	ResetFeedForTest()
	t.Cleanup(ResetFeedForTest)
	return now
}

// feedDrain reads every page from cursor on.
func feedDrain(t *testing.T, cursor string, limit int) ([]FeedItem, string) {
	t.Helper()
	var items []FeedItem
	for {
		p := feedRead(t, cursor, limit)
		items = append(items, p.Items...)
		cursor = p.Next
		if !p.More {
			return items, cursor
		}
	}
}

// feedAgrees checks that the feed's rows are the whole ledger's: the same
// ids, at the same versions, and its index by time of exactly them.
func feedAgrees(t *testing.T, step string) {
	t.Helper()
	rows := LedgerOfAt(All, Filter{}, Clock()).Rows
	want := map[string]uint64{}
	seen := map[string]int{}
	for i := range rows {
		r := &rows[i]
		k := feedKey(r)
		want[feedID(k, seen[k])] = feedVersion(r)
		seen[k]++
	}
	feed.Lock()
	defer feed.Unlock()
	got := map[string]uint64{}
	for id, e := range feed.entries {
		if !e.gone {
			got[id] = e.ver
		}
	}
	if !maps.Equal(got, want) {
		var only, stale []string
		for id, v := range got {
			if w, ok := want[id]; !ok {
				only = append(only, id)
			} else if w != v {
				stale = append(stale, id)
			}
		}
		var missing []string
		for id := range want {
			if _, ok := got[id]; !ok {
				missing = append(missing, id)
			}
		}
		t.Fatalf("%s: the feed holds %d rows, the ledger %d: %d not in the ledger, %d missing, %d at another version", step, len(got), len(want), len(only), len(missing), len(stale))
	}
	var timed []string
	for i, x := range feed.byTime {
		if i > 0 && feed.byTime[i-1].t > x.t {
			t.Fatalf("%s: byTime out of order at %d", step, i)
		}
		timed = append(timed, x.id)
	}
	slices.Sort(timed)
	if ids := slices.Sorted(maps.Keys(want)); !slices.Equal(timed, ids) {
		t.Fatalf("%s: byTime holds %d ids, the ledger %d rows", step, len(timed), len(ids))
	}
}

// saltbo (#8752): a change read the whole ledger again, every call of the
// history, for one new call. A read after a change reads what changed:
// its allocations don't grow with the history.
func TestFeedAfterAChangeReadsWhatChanged(t *testing.T) {
	var allocs [2]float64
	for i, n := range []int{10, 4000} {
		feedWindowTest(t)
		historyLog(t, n)
		_, cursor := feedDrain(t, FeedStart, 500)
		k := 0
		allocs[i] = testing.AllocsPerRun(5, func() {
			k++
			Append(Record{Time: Clock().Add(-time.Duration(k) * time.Millisecond), Agent: "codex", Provider: "relay", Model: "m", Session: "s", Input: 7, Status: 200})
			p := feedRead(t, cursor, 100)
			if len(p.Items) != 1 || p.Items[0].Row.Input != 7 {
				t.Fatalf("%d rows: a call made since: %+v", n, p.Items)
			}
			cursor = p.Next
		})
		feedAgrees(t, fmt.Sprintf("%d rows", n))
	}
	t.Logf("a new call and its read: %.0f allocations over 10 rows, %.0f over 4000", allocs[0], allocs[1])
	if grown := allocs[1] - allocs[0]; grown > 4000 {
		t.Fatalf("a read after one new call over 4000 rows made %.0f allocations more than over 10: it read the whole ledger again", grown)
	}
}

// Gateway and plugin-reported calls share one incremental feed. A reader
// far behind pages as a read of the whole ledger would.
func TestFeedWindowAgreesWithTheWholeLedger(t *testing.T) {
	now := feedWindowTest(t)
	historyLog(t, 1500)
	Append(Record{Time: now.Add(-time.Hour), Agent: "plugin-agent", Provider: "relay", Model: "reported-model", Input: 21, Output: 3,
		Status: 200, RequestID: "reported-0", Source: SourceReported})
	_, cursor := feedDrain(t, FeedStart, 300)
	feedAgrees(t, "the first read")
	head, _ := feedDrain(t, FeedStart, 300) // nothing changed: the same, and nothing told again
	if n := len(head); n != 1500+1 {
		t.Fatalf("the ledger has %d rows", n)
	}
	behind := feedRead(t, FeedStart, 3).Next

	step := func(name string, live, gone int) {
		t.Helper()
		items, next := feedDrain(t, cursor, 100)
		l, g := 0, 0
		for _, it := range items {
			if it.Gone {
				g++
			} else {
				l++
			}
		}
		if live >= 0 && l != live || gone >= 0 && g != gone {
			t.Fatalf("%s: %d live, %d gone: %+v", name, l, g, items)
		}
		feed.Lock()
		from := int64(feedAll)
		if feed.memo != nil {
			from = feed.memo.from
		}
		feed.Unlock()
		if from == feedAll {
			t.Fatalf("%s: the whole ledger was read", name)
		}
		feedAgrees(t, name)
		cursor = next
	}
	Append(Record{Time: now.Add(-30 * time.Second), Agent: "codex", Provider: "relay", Model: "m", Session: "s", Input: 7, Status: 200})
	step("the gateway's new call", 1, 0)
	Append(Record{Time: now.Add(-10 * time.Second), Agent: "plugin-agent", Provider: "relay", Model: "reported-model", Input: 23, Output: 4,
		Status: 200, RequestID: "reported-1", Source: SourceReported})
	step("the plugin's reported call", 1, 0)

	// a reader far behind pages as a read of the whole ledger pages it
	window, _ := feedDrain(t, behind, 60)
	feed.Lock()
	seq := feed.seq
	feed.base, feed.scanned = nil, ""
	feed.Unlock()
	whole, _ := feedDrain(t, behind, 60)
	feed.Lock()
	told := feed.seq - seq
	feed.Unlock()
	if told != 0 {
		t.Fatalf("a read of the whole ledger told %d changes the reads of what changed hadn't", told)
	}
	if !reflect.DeepEqual(window, whole) {
		t.Fatalf("a reader behind: %d items from reads of what changed, %d from the whole ledger", len(window), len(whole))
	}
	feedAgrees(t, "the end")
}
