package usage

import (
	"os"
	"reflect"
	"testing"
	"time"
)

// pairAtOnce has a first build pair every chunk at once, for the tests
// of what a pairing of all of them is told apart from.
func pairAtOnce(t *testing.T) {
	span := coldSpan
	coldSpan = 0
	t.Cleanup(func() { coldSpan = span })
}

// A first start pairs the history a few weeks at a time, not at once
// (#2278), and builds the page and the heatmap a pairing of every chunk
// does: a span pairs only the chunks it reaches.
func TestFirstBuildPairsSpans(t *testing.T) {
	advanceHistory(t)
	restart := func() {
		requestCache.Lock()
		requestCache.parts, requestCache.pageOld, requestCache.heatParts, requestCache.heatOld, requestCache.heats, requestCache.pairs, requestCache.pages = nil, nil, nil, nil, nil, nil, map[pageKey]RequestPage{}
		requestCache.Unlock()
		for _, path := range []string{pageDiskPath(), heatDiskPath()} {
			os.Remove(path)
		}
	}
	restart()
	t.Cleanup(restart)
	type built struct {
		page    RequestPage
		heat    Heatmap
		written bool
	}
	build := func() built {
		var b built
		b.page = QueryPage(All, Filter{}, 0, 50)
		b.heat = HeatmapOf(Filter{})
		_, page := os.Stat(pageDiskPath())
		_, heat := os.Stat(heatDiskPath())
		b.written = page == nil && heat == nil
		return b
	}
	paired := []int{}
	pageSplitting = func(n int) { paired = append(paired, n) }
	whole := build()
	pageSplitting = nil
	if !whole.written || len(paired) == 0 {
		t.Fatal("a pairing of every chunk wrote no sums")
	}
	all := paired[0]
	for _, days := range []int{1, 4, 14} {
		coldSpan = days
		restart()
		spans := []int{}
		coldSpanning = func(n int) { spans = append(spans, n) }
		got := build()
		coldSpanning = nil
		if !got.written {
			t.Fatalf("%d days a span: no sums written", days)
		}
		if len(spans) < 2 {
			t.Fatalf("%d days a span: %d spans", days, len(spans))
		}
		pairedBelow(t, "a span", spans, 0, all)
		if !reflect.DeepEqual(got.page, whole.page) {
			t.Fatalf("%d days a span: page %+v, paired at once %+v", days, got.page, whole.page)
		}
		if !reflect.DeepEqual(got.heat, whole.heat) {
			t.Fatalf("%d days a span: heatmap %+v, paired at once %+v", days, got.heat, whole.heat)
		}
	}
	if whole.page.Total != 7 {
		t.Fatalf("page: %d rows", whole.page.Total)
	}
}

// A first start's spans begin on the oldest row's day in the reader's
// zone, the zone the cut is in. A call stamped in UTC early on a day that
// is still the day before west of UTC (a reported or shared call's "t")
// began before the first span and was counted in no
// total of All nor in the heatmap's first day, while the page still
// listed it (#8000).
func TestColdSpansBeginOnTheOldestRowsLocalDay(t *testing.T) {
	zone := time.FixedZone("west", -8*3600)
	pageHome(t)
	now := holdClock(t, time.Date(2026, 11, 27, 12, 0, 0, 0, zone))
	// 00:24 UTC on 10-17, 16:24 on 10-16 here
	Append(Record{Time: time.Date(2026, 10, 17, 0, 24, 29, 0, time.UTC), Agent: "claude-code", Provider: "openai", Model: "m", Input: 1000, Output: 100, Status: 200})
	for i := range 3 {
		Append(Record{Time: now.Add(-time.Duration(i+1) * time.Hour).UTC(), Agent: "claude-code", Provider: "openai", Model: "m", Input: 10, Output: 1, Status: 200})
	}
	restart := func() {
		requestCache.Lock()
		requestCache.parts, requestCache.pageOld, requestCache.heatParts, requestCache.heatOld, requestCache.heats, requestCache.pairs, requestCache.pages = nil, nil, nil, nil, nil, nil, map[pageKey]RequestPage{}
		requestCache.Unlock()
		for _, path := range []string{pageDiskPath(), heatDiskPath()} {
			os.Remove(path)
		}
	}
	restart()
	t.Cleanup(restart)
	// a page of one row: its newest are since the cut, and its totals
	// are the kept cells' of the rows before
	build := func() (RequestPage, Heatmap) {
		f := Filter{Zone: zone}
		return QueryPage(All, f, 0, 1), HeatmapOf(f)
	}
	spans := 0
	coldSpanning = func(int) { spans++ }
	t.Cleanup(func() { coldSpanning = nil })
	page, heat := build()
	if spans == 0 {
		t.Fatal("no span paired")
	}
	if page.Total != 4 || page.Sum.Input != 1030 {
		t.Fatalf("page: %d rows, %d in, want 4 rows, 1030 in", page.Total, page.Sum.Input)
	}
	if len(heat.Days) == 0 || heat.Days[0].Date != "2026-10-16" || heat.Days[0].Calls != 1 {
		t.Fatalf("heatmap: %+v, want 2026-10-16 first, 1 call", heat.Days)
	}
	restart()
	span := coldSpan
	coldSpan = 0
	t.Cleanup(func() { coldSpan = span })
	whole, wholeHeat := build()
	if page.Total != whole.Total || !reflect.DeepEqual(page.Sum, whole.Sum) || !reflect.DeepEqual(heat, wholeHeat) {
		t.Fatalf("spans: %d rows %+v, %+v; paired at once: %d rows %+v, %+v", page.Total, page.Sum, heat, whole.Total, whole.Sum, wholeHeat)
	}
}
