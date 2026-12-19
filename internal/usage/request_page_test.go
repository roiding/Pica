package usage

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/sessions"
)

func pageHome(t *testing.T) {
	sessionHome(t)
	sessions.Reset()
	catalog.Reset()
	// a page's last read can start a write of its chunks into the HOME's
	// .cache/magpie; it ends before TempDir's cleanup removes the folder
	// (registered after it, so run before it), or the removal finds the
	// folder not empty (#4390)
	t.Cleanup(func() { sessions.Reset(); catalog.Reset() })
	os.MkdirAll(filepath.Dir(catalog.CachePath()), 0700)
	os.WriteFile(catalog.CachePath(), []byte(`{"openai":{"id":"openai","models":{"m":{"id":"m","cost":{"input":2,"output":8,"cache_read":0.5,"cache_write":2.5}}}}}`), 0600)
}
func equalPage(t *testing.T, got, want RequestPage) {
	t.Helper()
	// Summation order changes without a global sort; tolerate float round-off.
	var normalize func(reflect.Value)
	normalize = func(v reflect.Value) {
		switch v.Kind() {
		case reflect.Pointer:
			if !v.IsNil() {
				normalize(v.Elem())
			}
		case reflect.Struct:
			for i := 0; i < v.NumField(); i++ {
				if v.Field(i).CanSet() {
					normalize(v.Field(i))
				}
			}
		case reflect.Slice:
			for i := 0; i < v.Len(); i++ {
				normalize(v.Index(i))
			}
		case reflect.Map:
			for _, k := range v.MapKeys() {
				x := reflect.New(v.Type().Elem()).Elem()
				x.Set(v.MapIndex(k))
				normalize(x)
				v.SetMapIndex(k, x)
			}
		case reflect.Float64:
			v.SetFloat(math.Round(v.Float()*1e9) / 1e9)
		}
	}
	normalize(reflect.ValueOf(&got).Elem())
	normalize(reflect.ValueOf(&want).Elem())
	a, _ := json.Marshal(got)
	b, _ := json.Marshal(want)
	if string(a) != string(b) {
		t.Fatalf("page differs\ngot %s\nwant %s", a, b)
	}
}

func TestCompactPageMatchesLedger(t *testing.T) {
	pageHome(t)
	now := holdClock(t, time.Date(2026, 9, 30, 12, 0, 0, 0, time.Local))
	var recs []Record
	for i := 0; i < 180; i++ {
		at := Today.Since(now).AddDate(0, 0, -i%80).Add(time.Duration(i%24) * time.Hour)
		r := Record{Time: at, Agent: []string{"claude", "codex", "opencode"}[i%3], Provider: []string{"a", "b"}[i%2], Model: "m", Input: 10 + i, Output: 2, CacheRead: 3, Status: 200, FirstText: 7, TTFT: 5, Millis: 100, Session: fmt.Sprint(i), RequestID: fmt.Sprintf("r%d", i), NativeSession: fmt.Sprint(i)}
		if i%9 == 0 {
			r.Status = 429
			r.Error = "limited"
		}
		if i%19 == 0 {
			r.Rejected = true
		}
		recs = append(recs, r)
	}
	price := Pricer()
	pack := func(r Record, source string) Row {
		x := Row{Record: r, Source: source, Swapped: r.Served != "" && Swapped(r.Model, r.Served)}
		if p := price(r); p != nil && r.Input+r.Output > 0 {
			x.Cost = p.Cost(r.Input, r.Output, r.CacheRead, r.CacheWrite)
			x.Priced = true
		}
		x.Agent = AgentOf(r.Agent)
		return x
	}
	gateway := &rowChunk{}
	for i, r := range recs {
		gateway.add(pack(r, ""), "", int64(i), false)
	}
	for _, period := range []Period{Today, Week, Month, All} {
		since := period.Since(now)
		gs := since
		if !gs.IsZero() {
			gs = gs.Add(-24 * time.Hour)
		}
		rs := slices.DeleteFunc(slices.Clone(recs), func(r Record) bool { return r.Time.Before(gs) })
		rows, sum, agents, providers := ledgerWith(since, Filter{}, rs)
		all := Ledgered{rows, sum, agents, providers}
		day := now.AddDate(0, 0, -1).Format(time.DateOnly)
		for _, f := range []Filter{{}, {Agent: "claude"}, {Provider: "a"}, {Failed: true}, {Agent: "codex", Provider: UnknownProvider}, {Query: "no match"}, {Day: day}, {Day: day, Provider: "a"}, {Day: day, Model: "m", Failed: true}, {Day: "1900-01-01"}, {Through: SourceGateway}} {
			for _, offset := range []int{0, 7, 500, int(^uint(0) >> 1)} {
				t.Run(fmt.Sprintf("%s/%+v/%d", period, f, offset), func(t *testing.T) {
					equalPage(t, buildRequestPage(period, f, offset, 7, gateway, nil), pageFromLedger(period, f, offset, 7, all))
				})
			}
		}
	}
}

func TestRequestPageModelRankingKeepsAlternatives(t *testing.T) {
	pageHome(t)
	now := holdClock(t, time.Date(2026, 9, 30, 12, 0, 0, 0, time.Local))
	records := []Record{
		{Time: now, Provider: "a", Agent: "codex", Model: "gpt-5", Input: 10},
		{Time: now, Provider: "a", Agent: "codex", Model: "gpt-5-mini", Input: 20},
		{Time: now, Provider: "b", Agent: "codex", Model: "other-provider", Input: 30},
		{Time: now, Provider: "a", Agent: "claude", Model: "other-agent", Input: 40},
		{Time: now, Provider: "a", Agent: "codex", Model: "rejected-model", Rejected: true},
	}
	gateway := &rowChunk{}
	all := Ledgered{}
	for i, r := range records {
		row := Row{Record: r}
		gateway.add(row, "", int64(i), false)
		all.Rows = append(all.Rows, row)
	}
	f := Filter{Provider: "a", Agent: "codex", Model: "gpt-5"}
	for name, page := range map[string]RequestPage{
		"compact": buildRequestPage(Today, f, 0, 100, gateway, nil),
		"ledger":  pageFromLedger(Today, f, 0, 100, all),
	} {
		t.Run(name, func(t *testing.T) {
			models := map[string]int{}
			for _, share := range page.By["model"] {
				models[share.ID] = share.Calls
			}
			if want := map[string]int{"gpt-5": 1, "gpt-5-mini": 1}; !reflect.DeepEqual(models, want) {
				t.Fatalf("model ranking = %v, want %v", models, want)
			}
			if page.Total != 1 || len(page.Rows) != 1 || page.Rows[0].Model != "gpt-5" || page.Sum.Calls != 1 || page.Sum.Input != 10 {
				t.Fatalf("selected model no longer filters rows and totals: %+v", page)
			}
			var calls, tokens int
			for _, point := range page.Series {
				calls += point.Calls
				tokens += point.Input
			}
			if calls != 1 || tokens != 10 {
				t.Fatalf("selected model no longer filters the chart: calls=%d input=%d", calls, tokens)
			}
			for _, dimension := range []string{"provider", "agent"} {
				if shares := page.By[dimension]; len(shares) != 1 || shares[0].Calls != 1 {
					t.Fatalf("%s ranking ignored the model filter: %+v", dimension, shares)
				}
			}
		})
	}
}

// One model at two providers is ranked once at each, with each one's own
// first token and decode, and a provider picked still ranks the other
// (inaction on Discord).
func TestRequestPageRanksModelAtEachProvider(t *testing.T) {
	pageHome(t)
	now := holdClock(t, time.Date(2026, 9, 30, 12, 0, 0, 0, time.Local))
	records := []Record{
		{Time: now, Provider: "zhipu", Agent: "claude", Model: "glm-5.3", Output: 1000, Millis: 2200, TTFT: 200},
		{Time: now, Provider: "zhipu", Agent: "claude", Model: "glm-5.3", Output: 1000, Millis: 2200, TTFT: 200},
		{Time: now, Provider: "zcode", Agent: "claude", Model: "glm-5.3", Output: 1000, Millis: 10800, TTFT: 800},
		{Time: now, Provider: "zcode", Agent: "claude", Model: "kimi-k3", Output: 10, Millis: 100, TTFT: 50},
	}
	gateway := &rowChunk{}
	all := Ledgered{}
	for i, r := range records {
		row := Row{Record: r}
		gateway.add(row, "", int64(i), false)
		all.Rows = append(all.Rows, row)
	}
	f := Filter{Provider: "zhipu", Model: "glm-5.3"}
	for name, page := range map[string]RequestPage{
		"compact": buildRequestPage(Today, f, 0, 100, gateway, nil),
		"ledger":  pageFromLedger(Today, f, 0, 100, all),
	} {
		t.Run(name, func(t *testing.T) {
			got := map[string]Share{}
			for _, s := range page.By["modelAt"] {
				got[s.ID] = s
			}
			fast, slow := got[ModelAtKey("zhipu", "glm-5.3")], got[ModelAtKey("zcode", "glm-5.3")]
			if len(got) != 3 || fast.Calls != 2 || slow.Calls != 1 || got[ModelAtKey("zcode", "kimi-k3")].Calls != 1 {
				t.Fatalf("model at each provider = %+v, want glm-5.3 at zhipu (2) and at zcode (1), kimi-k3 at zcode (1)", page.By["modelAt"])
			}
			if fast.Timed != 2 || fast.TTFT != 400 || slow.Timed != 1 || slow.TTFT != 800 {
				t.Fatalf("first tokens mixed between providers: %+v %+v", fast, slow)
			}
			if fast.DecodeMs == 0 || slow.DecodeMs == 0 || fast.DecodeOut*1000/int(fast.DecodeMs) <= slow.DecodeOut*1000/int(slow.DecodeMs) {
				t.Fatalf("decode speeds mixed between providers: %+v %+v", fast, slow)
			}
			if page.Total != 2 {
				t.Fatalf("the provider and model picked no longer filter the requests: %d", page.Total)
			}
		})
	}
}

// A page reuses newest-row refs from request chunks and opens another chunk
// only when the selected page needs more rows.
func TestNewestKeptOnPart(t *testing.T) {
	at := time.Date(2026, 10, 30, 12, 0, 0, 0, time.Local)
	a, b := &rowChunk{}, &rowChunk{}
	for i := range 3 {
		a.add(Row{Record: Record{Time: at.Add(time.Duration(i) * time.Minute), Model: fmt.Sprintf("a%d", i)}}, "", int64(i), false)
		b.add(Row{Record: Record{Time: at.Add(time.Hour + time.Duration(i)*time.Minute), Model: fmt.Sprintf("b%d", i)}}, "", int64(i), false)
	}
	a, b = a.pack(), b.pack()
	ps := &pairedRows{all: []*rowChunk{a, b}}
	parts := []*chunkPart{{kept: 3}, {kept: 3}}
	opened := 0
	newestOpening = func(*rowChunk) { opened++ }
	t.Cleanup(func() { newestOpening = nil })
	refs := func(h newestHeap, read map[rowRef]Row) []rowRef {
		if len(read) != len(h) {
			t.Fatalf("%d rows read for %d refs", len(read), len(h))
		}
		for _, r := range h {
			want := fmt.Sprintf("b%d", r.Index)
			if r.Chunk == a {
				want = fmt.Sprintf("a%d", r.Index)
			}
			if got := read[r.rowRef]; got.Model != want || !got.Time.Equal(r.at) {
				t.Fatalf("%v read as %q at %v, want %q at %v", r.rowRef, got.Model, got.Time, want, r.at)
			}
		}
		h = slices.Clone(h)
		slices.SortFunc(h, func(x, y timedRef) int { return x.at.Compare(y.at) })
		var out []rowRef
		for _, r := range h {
			out = append(out, r.rowRef)
		}
		return out
	}
	for i, c := range []struct {
		take, open int
		want       []rowRef
	}{
		{2, 1, []rowRef{{b, 1}, {b, 2}}},
		{2, 0, []rowRef{{b, 1}, {b, 2}}},
		{1, 0, []rowRef{{b, 2}}},
		{4, 2, []rowRef{{a, 2}, {b, 0}, {b, 1}, {b, 2}}},
		{4, 0, []rowRef{{a, 2}, {b, 0}, {b, 1}, {b, 2}}},
		{6, 0, []rowRef{{a, 0}, {a, 1}, {a, 2}, {b, 0}, {b, 1}, {b, 2}}},
	} {
		opened = 0
		sel, read := ps.newest(Filter{}, parts, c.take)
		open := opened
		// the rows read are their own: decoding the chunks again, over
		// the block they were lent from, leaves them as they were
		ps.newest(Filter{}, []*chunkPart{{kept: 3}, {kept: 3}}, 6)
		opened = open
		got := refs(sel, read)
		if !slices.Equal(got, c.want) || opened != c.open {
			t.Fatalf("page %d (take %d): %v, decoded %d; want %v, %d", i, c.take, got, opened, c.want, c.open)
		}
	}
	// a new part, as after a clear or a rename, reads the chunks again
	opened = 0
	parts = []*chunkPart{{kept: 3}, {kept: 3}}
	if got := refs(ps.newest(Filter{}, parts, 2)); !slices.Equal(got, []rowRef{{b, 1}, {b, 2}}) || opened != 1 {
		t.Fatalf("new parts: %v, decoded %d", got, opened)
	}
}
