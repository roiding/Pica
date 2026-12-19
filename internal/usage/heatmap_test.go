package usage

import (
	"fmt"
	"math"
	"os"
	"reflect"
	"testing"
	"time"
)

// The heatmap (#1369) is the last 53 weeks from a Monday, a day each by the
// local calendar: the rows the chart's filter keeps, the day picked set
// aside, without the gateway's own rejections, the days before its first
// Monday or after today. The streaming page and the ledger's agree.
func TestHeatmapDays(t *testing.T) {
	pageHome(t)
	now := holdClock(t, time.Date(2026, 10, 9, 15, 0, 0, 0, time.Local)) // a Friday
	from := time.Date(2025, 10, 6, 0, 0, 0, 0, time.Local)               // the Monday 52 weeks before this week's
	if got := heatmapSince(now); !got.Equal(from) || got.Weekday() != time.Monday {
		t.Fatalf("heatmap starts %v, want %v", got, from)
	}
	today := time.Date(2026, 10, 9, 0, 0, 0, 0, time.Local)
	gateway := &rowChunk{}
	all := Ledgered{Agents: []string{"codex"}, Providers: []string{"a", "b"}}
	for i, r := range []Record{
		{Time: from.Add(-time.Nanosecond), Provider: "a", Input: 1000},             // the Sunday before: not shown
		{Time: from, Provider: "a", Input: 10, Output: 5, CacheRead: 100},          // the first day
		{Time: from.Add(23 * time.Hour).UTC(), Provider: "b", Input: 20},           // the same local day, stamped in UTC
		{Time: today.Add(-time.Nanosecond), Provider: "a", Input: 30, Status: 500}, // yesterday, failed: still a call
		{Time: today.Add(time.Hour), Provider: "a", Input: 40},
		{Time: today.Add(2 * time.Hour), Provider: "a", Input: 999, Rejected: true},
		{Time: today.Add(time.Hour), Provider: "a", Input: 7, Output: 1}, // no known price
	} {
		r.Agent, r.Model = "codex", "m"
		row := Row{Record: r, Cost: float64(r.Input) / 100, Priced: i != 6}
		gateway.add(row, "", int64(i), false)
		all.Rows = append(all.Rows, row)
		if !r.IsRejected() {
			all.Sum.addRow(row)
		}
	}
	for name, query := range map[string]func(Filter) RequestPage{
		"compact": func(f Filter) RequestPage { return buildRequestPage(heatmapPeriod, f, 0, 1, gateway, nil) },
		"ledger":  func(f Filter) RequestPage { return pageFromLedger(heatmapPeriod, f, 0, 1, all) },
	} {
		t.Run(name, func(t *testing.T) {
			h := query(Filter{}).Heat
			if h == nil {
				t.Fatal("no heatmap")
			}
			if h.From != "2025-10-06" || h.To != "2026-10-09" {
				t.Fatalf("span: %s to %s", h.From, h.To)
			}
			want := []Day{
				{Date: "2025-10-06", Calls: 2, Tokens: 135, Cost: 0.3},
				{Date: "2026-10-08", Calls: 1, Tokens: 30, Cost: 0.3},
				{Date: "2026-10-09", Calls: 2, Tokens: 48, Cost: 0.4, Unpriced: 1},
			}
			for i := range h.Days {
				h.Days[i].Cost = math.Round(h.Days[i].Cost*1e9) / 1e9
			}
			if !reflect.DeepEqual(h.Days, want) {
				t.Fatalf("days:\n got %+v\nwant %+v", h.Days, want)
			}
			// a provider picked: only its rows; a day picked: still every day
			if h := query(Filter{Provider: "b", Day: "2026-10-09"}).Heat; len(h.Days) != 1 || h.Days[0].Date != "2025-10-06" || h.Days[0].Tokens != 20 {
				t.Fatalf("provider b's days: %+v", h.Days)
			}
			if p := query(Filter{}); p.Heat == nil {
				t.Fatal("heatmap dropped")
			}
		})
	}
	if p := buildRequestPage(Month, Filter{}, 0, 1, gateway, nil); p.Heat != nil {
		t.Fatal("a page of another period has no heatmap")
	}
}

// HeatmapOf reads the log itself: a call appended today is today's, and the
// filter given narrows it.
func TestHeatmapOf(t *testing.T) {
	pageHome(t)
	now := holdClock(t, time.Date(2026, 10, 9, 15, 0, 0, 0, time.Local))
	for i, at := range []time.Time{now.AddDate(0, 0, -400), now.AddDate(0, -3, 0), now.Add(-time.Hour), now.Add(-time.Minute)} {
		Append(Record{Time: at, Agent: "claude", Provider: "openai", Model: "m", Input: 10 + i, Status: 200})
	}
	Append(Record{Time: now.Add(-time.Minute), Agent: "codex", Provider: "openai", Model: "m", Input: 100, Status: 200})
	h := HeatmapOf(Filter{Agent: "claude", Day: "2026-10-09"})
	want := []Day{{Date: now.AddDate(0, -3, 0).Format(time.DateOnly), Calls: 1, Tokens: 11}, {Date: "2026-10-09", Calls: 2, Tokens: 25}}
	for i := range h.Days {
		h.Days[i].Cost = 0
	}
	if h.From != "2025-10-06" || h.To != "2026-10-09" || !reflect.DeepEqual(h.Days, want) {
		t.Fatalf("heatmap: %+v", h)
	}
}

// A shared day synced here changes the request state, but the heatmap is
// kept for heatFresh while the gateway's log is unchanged. A call through
// magpie is still counted at once, and a shared change once heatFresh is up.
func TestHeatmapKeptWhileOnlySharedChanges(t *testing.T) {
	pageHome(t)
	now := holdClock(t, time.Date(2026, 9, 30, 12, 0, 0, 0, time.Local))
	builds := 0
	building = func() { builds++ }
	t.Cleanup(func() { building = nil })
	calls := func() int {
		n := 0
		for _, d := range HeatmapOf(Filter{}).Days {
			n += d.Calls
		}
		return n
	}
	day := now.Add(-time.Hour).Local().Format(time.DateOnly)
	keepSharedTestDay(t, "a1b2c3d1", day, sharedTestCall(now.Add(-time.Hour), 100))
	if n := calls(); n != 1 || builds != 1 {
		t.Fatalf("%d calls, %d builds", n, builds)
	}
	keepSharedTestDay(t, "a1b2c3d2", day, sharedTestCall(now.Add(-time.Hour), 100))
	if n := calls(); n != 1 || builds != 1 {
		t.Fatalf("a shared day synced worked the heatmap out again: %d calls, %d builds", n, builds)
	}
	if p := QueryPage(Today, Filter{}, 0, 100); p.Total != 2 {
		t.Fatalf("the Requests page kept too: %d rows", p.Total)
	}
	Append(Record{Time: now.Add(-time.Minute), Agent: "claude-code", Provider: "anthropic", Model: "x", Input: 5, Status: 200})
	if n := calls(); n != 3 {
		t.Fatalf("a call through magpie isn't counted at once: %d calls", n)
	}
	keepSharedTestDay(t, "a1b2c3d3", day, sharedTestCall(now.Add(-time.Hour), 100))
	old := heatFresh
	heatFresh = 0
	t.Cleanup(func() { heatFresh = old })
	if n := calls(); n != 4 {
		t.Fatalf("heatFresh up, %d calls", n)
	}
}

// A call through magpie changes the gateway's log, and the heatmap is
// worked out again at once: from the sums of the chunks it had, adding up
// again only those the call changed, not every row of the year (#2278).
// What it shows is what a cold build shows.
func TestHeatmapAfterACallAddsUpOnlyWhatChanged(t *testing.T) {
	pageHome(t)
	now := holdClock(t, time.Date(2026, 9, 30, 12, 0, 0, 0, time.Local))
	const sharedDays = 8
	for i := range sharedDays {
		at := now.AddDate(0, 0, -3*i).Add(-time.Hour)
		keepSharedTestDay(t, fmt.Sprintf("%08x", i+1), at.Local().Format(time.DateOnly), sharedTestCall(at, 100+i))
	}
	Append(Record{Time: now.AddDate(0, 0, -40), Agent: "claude-code", Provider: "anthropic", Model: "x", Input: 3, Status: 200})
	// the gateway is in use: its log has a call of the last days already
	Append(Record{Time: now.AddDate(0, 0, -1), Agent: "claude-code", Provider: "anthropic", Model: "x", Input: 4, Status: 200})
	read := 0
	heatReading = func(*rowChunk) { read++ }
	t.Cleanup(func() { heatReading = nil })
	calls := func(h Heatmap) int {
		n := 0
		for _, d := range h.Days {
			n += d.Calls
		}
		return n
	}
	if h := HeatmapOf(Filter{}); calls(h) != sharedDays+2 || read < sharedDays {
		t.Fatalf("cold: %d calls, %d chunks added up", calls(h), read)
	}
	read = 0
	Append(Record{Time: now.Add(-time.Minute), Agent: "claude-code", Provider: "anthropic", Model: "x", Input: 5, Status: 200})
	warm := HeatmapOf(Filter{})
	if calls(warm) != sharedDays+3 {
		t.Fatalf("a call through magpie isn't counted at once: %d calls", calls(warm))
	}
	if read > 1 {
		t.Fatalf("a call added up %d chunks again, want only the one it changed", read)
	}
	requestCache.Lock()
	requestCache.heatParts, requestCache.heatOld, requestCache.heats, requestCache.pages = nil, nil, nil, map[pageKey]RequestPage{}
	requestCache.Unlock()
	if cold := HeatmapOf(Filter{}); !reflect.DeepEqual(cold, warm) {
		t.Fatalf("kept sums %+v, cold %+v", warm, cold)
	}
}

// A call through magpie pairs again only the chunks of the last days: the
// days before are the last pairing's of every chunk (#2278). What it shows
// is what a cold build shows, with a recent shared day holding a call
// before cut, and the pairing kept no longer than heatOldFresh, or once a
// settled shared day changes.
func TestHeatmapAfterACallPairsOnlyTheLastDays(t *testing.T) {
	pairAtOnce(t)
	pageHome(t)
	now := holdClock(t, time.Date(2026, 9, 30, 12, 0, 0, 0, time.Local))
	cut := time.Date(2026, 9, 28, 0, 0, 0, 0, time.Local)
	shared := func(id string, at time.Time, input int) string {
		return keepSharedTestDay(t, id, at.Local().Format(time.DateOnly), sharedTestCall(at, input))
	}
	var settledDay string
	for i, days := range []int{30, 25, 20, 17, 14, 12, 10, 6} {
		path := shared(fmt.Sprintf("%08x", 100+i), now.AddDate(0, 0, -days).Add(-time.Hour), 100+i)
		if days == 20 {
			settledDay = path
		}
	}
	// a recent shared day whose rows are before cut, and one from today
	near := shared("00000201", cut.Add(-6*time.Hour), 9)
	shared("00000202", now.Add(-time.Hour), 10)
	gateway := func(at time.Time, input int) {
		Append(Record{Time: at, Agent: "claude-code", Provider: "anthropic", Model: "x", Input: input, Status: 200})
	}
	gateway(now.AddDate(0, 0, -40), 3)
	gateway(cut.Add(-time.Minute), 120)
	gateway(now.Add(-time.Hour), 50)
	paired := []int{}
	heatPairing = func(n int) { paired = append(paired, n) }
	t.Cleanup(func() { heatPairing = nil })
	cold := func() Heatmap {
		requestCache.Lock()
		requestCache.heatParts, requestCache.heatOld, requestCache.heats, requestCache.pages = nil, nil, nil, map[pageKey]RequestPage{}
		requestCache.Unlock()
		os.Remove(heatDiskPath())
		return HeatmapOf(Filter{})
	}
	first := HeatmapOf(Filter{})
	if len(paired) != 1 {
		t.Fatalf("paired %v", paired)
	}
	all := paired[0]
	call := 0
	next := func() Heatmap {
		call++
		gateway(now.Add(-time.Duration(call)*time.Second), 50+call)
		return HeatmapOf(Filter{})
	}
	for range 3 {
		warm := next()
		if n := paired[len(paired)-1]; n >= all/2 {
			t.Fatalf("a call paired %d of %d chunks again", n, all)
		}
		if c := cold(); !reflect.DeepEqual(warm, c) {
			t.Fatalf("after the last days' pairing %+v, cold %+v", warm, c)
		}
	}
	if reflect.DeepEqual(first, cold()) {
		t.Fatal("the calls weren't counted")
	}
	// a recent shared day rewritten with another call before cut: the days
	// before cut are counted again, and agree with a cold build
	cold()
	day, ok := readShared(near)
	if !ok {
		t.Fatal("near shared day could not be read")
	}
	day.Calls[0].Input = 19
	if err := KeepShared(day); err != nil {
		t.Fatal(err)
	}
	if warm := next(); !reflect.DeepEqual(warm, cold()) {
		t.Fatalf("a recent shared day of old calls: %+v, cold %+v", warm, cold())
	}
	// a settled shared day written again: every chunk is paired again
	next()
	day, ok = readShared(settledDay)
	if !ok {
		t.Fatal("settled shared day could not be read")
	}
	day.Calls[0].Input = 70
	if err := KeepShared(day); err != nil {
		t.Fatal(err)
	}
	before := len(paired)
	warm := next()
	if paired[before] < all {
		t.Fatalf("a settled shared day changed, paired %d of %d", paired[before], all)
	}
	if !reflect.DeepEqual(warm, cold()) {
		t.Fatalf("a settled shared day changed: %+v, cold %+v", warm, cold())
	}
	// past heatOldFresh the days are named again, and paired again only
	// when what they were counted of changed
	old := heatOldFresh
	heatOldFresh = 0
	t.Cleanup(func() { heatOldFresh = old })
	before = len(paired)
	next()
	if paired[before] >= all {
		t.Fatalf("past heatOldFresh with nothing changed, paired %d of %d", paired[before], all)
	}
	shared("00000203", now.AddDate(0, 0, -15).Add(-time.Hour), 8)
	before = len(paired)
	if warm := next(); paired[before] < all || !reflect.DeepEqual(warm, cold()) {
		t.Fatalf("past heatOldFresh with a settled shared day new, paired %d of %d", paired[before], all)
	}
}

// A started magpie takes the heatmap's settled days from the last run's
// pairing of every chunk, and pairs only the last days' chunks (#2278):
// the whole history's pairing was the cold start's peak. A settled shared
// day changed since, or another filter, pairs every chunk again.
func TestHeatmapSettledDaysFromDisk(t *testing.T) {
	_, settled, _, restart := pageHistory(t)
	heats := []int{}
	heatPairing = func(n int) { heats = append(heats, n) }
	t.Cleanup(func() { heatPairing = nil })
	restartHeat := func() {
		restart()
		requestCache.Lock()
		requestCache.heatParts, requestCache.heatOld, requestCache.heats = nil, nil, nil
		requestCache.Unlock()
	}
	first := HeatmapOf(Filter{})
	all := heats[0]
	if _, err := os.Stat(heatDiskPath()); err != nil {
		t.Fatal(err)
	}
	restartHeat()
	if again := HeatmapOf(Filter{}); heats[len(heats)-1] >= all || !reflect.DeepEqual(again, first) {
		t.Fatalf("started again, paired %d of %d: %+v, was %+v", heats[len(heats)-1], all, again, first)
	}
	restartHeat()
	if HeatmapOf(Filter{Model: "m"}); heats[len(heats)-1] < all {
		t.Fatalf("another filter paired %d of %d", heats[len(heats)-1], all)
	}
	day, ok := readShared(settled)
	if !ok {
		t.Fatal("settled shared day could not be read")
	}
	day.Calls[0].Input = 1001
	if err := KeepShared(day); err != nil {
		t.Fatal(err)
	}
	restartHeat()
	changed := HeatmapOf(Filter{})
	if heats[len(heats)-1] < all {
		t.Fatalf("a settled shared day changed, paired %d of %d", heats[len(heats)-1], all)
	}
	restartHeat()
	os.Remove(heatDiskPath())
	if cold := HeatmapOf(Filter{}); !reflect.DeepEqual(cold, changed) {
		t.Fatalf("after a settled shared day changed %+v, cold %+v", changed, cold)
	}
}

// The settled days' key names a filter's zone by its name: written with
// %#v it named the zone's pointer, another in each run, and every start
// paired the whole history again for the heatmap.
func TestHeatSettledKeyNamesTheZone(t *testing.T) {
	cut := time.Date(2026, 9, 28, 0, 0, 0, 0, time.UTC)
	d := heatDiskRef{root: "r", meta: "m"}
	key := func(f Filter) string {
		k, ok := heatSettledKey(d, cut, time.Time{}, f, [2][]*rowChunk{}, heatSum{})
		if !ok {
			t.Fatal("not named")
		}
		return k
	}
	a, b := key(Filter{Zone: time.FixedZone("Z", 3600)}), key(Filter{Zone: time.FixedZone("Z", 3600)})
	if a != b {
		t.Fatalf("one zone, two keys: %s, %s", a, b)
	}
	if key(Filter{}) == a || key(Filter{Zone: time.FixedZone("Y", 7200)}) == a {
		t.Fatal("another zone, the same key")
	}
}

// A probe's chunk (MCP and search calls) is made again for each query and
// has no serial. When it is among the settled days the count is still kept
// on disk, named by its rows, or every refresh counts the days again.
func TestHeatSettledKeyNamesAProbeChunk(t *testing.T) {
	cut := time.Date(2026, 9, 28, 0, 0, 0, 0, time.UTC)
	d := heatDiskRef{root: "r", meta: "m"}
	probe := func(input int) *rowChunk {
		c := &rowChunk{}
		for i := 1; i <= 3; i++ {
			c.add(Row{Record: Record{Time: cut.Add(-time.Duration(i) * time.Hour), Agent: "claude", Model: "m", Input: i * input}}, fmt.Sprint("msg", i), int64(i), false)
		}
		return c
	}
	key := func(c *rowChunk) string {
		if c.serial != 0 {
			t.Fatalf("serial %d, want a probe's 0", c.serial)
		}
		k, ok := heatSettledKey(d, cut, time.Time{}, Filter{}, [2][]*rowChunk{{c}}, heatSum{})
		if !ok {
			t.Fatal("a probe's chunk left the settled days unnamed")
		}
		return k
	}
	a, b := key(probe(10)), key(probe(10))
	if a != b {
		t.Fatalf("the same rows, two keys: %s, %s", a, b)
	}
	if key(probe(11)) == a {
		t.Fatal("other rows, the same key")
	}
}
