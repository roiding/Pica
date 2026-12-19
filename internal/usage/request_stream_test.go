package usage

import (
	"fmt"
	"reflect"
	"testing"
	"time"
	"unsafe"
)

// Packed gateway request chunks produce the same Requests page as their rows.
func TestRequestPageSameFromPackedGatewayChunks(t *testing.T) {
	pageHome(t)
	now := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)
	build := func(pack bool) (RequestPage, []*rowChunk) {
		var gateways []*rowChunk
		for k := range 3 {
			chunk := &rowChunk{}
			for i := range 80 {
				at := now.Add(-time.Duration(k*100+i) * time.Minute)
				row := Row{Record: Record{
					Time: at, Agent: "codex", Provider: "relay", Model: fmt.Sprintf("model-%d", i%5),
					Input: 80 + i, Output: 8, Status: 200, Session: fmt.Sprintf("session-%d-%d", k, i),
					ResponseID: fmt.Sprintf("response-%d-%d", k, i), RequestID: fmt.Sprintf("request-%d-%d", k, i),
				}}
				chunk.add(row, "", int64(k*1000+i), false)
			}
			if pack {
				chunk = chunk.pack()
			}
			gateways = append(gateways, chunk)
		}
		return buildRequestBlocksWithCodex(All, Filter{}, 0, 100, now, gateways, nil, nil), gateways
	}
	want, _ := build(false)
	got, packed := build(true)
	for _, c := range packed {
		if len(c.Archive) == 0 {
			t.Fatalf("a gateway chunk of %d rows was not packed", len(c.Rows))
		}
	}
	if len(want.Rows) == 0 || want.Sum.Calls == 0 {
		t.Fatalf("the unpacked page is empty: %+v", want)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("packed page differs:\n got %+v\nwant %+v", got, want)
	}
}

// A page's strings are its own: a row or a name the page keeps from a packed
// chunk would otherwise hold the whole block of strings that chunk was read
// into, in the request cache, for as long as the page is kept.
func TestRequestPageOwnsItsStrings(t *testing.T) {
	pageHome(t)
	page := RequestPage{
		Rows:   []Row{{Record: Record{Agent: "codex", Model: "m", Session: "s"}}},
		Agents: []string{"codex"},
		By:     map[string][]Share{"agent": {{ID: "codex"}}},
		Names:  map[string]string{"pc": "laptop"},
		Heat:   &Heatmap{From: "2026-09-01"},
		Series: []SeriesPoint{{Point: Point{Label: "12:00"}, By: map[string]map[string]Part{"model": {"m": {Calls: 1}}}}},
	}
	before := map[*byte]bool{}
	var walk func(v reflect.Value, see func(string))
	walk = func(v reflect.Value, see func(string)) {
		switch v.Kind() {
		case reflect.String:
			see(v.String())
		case reflect.Pointer:
			if !v.IsNil() {
				walk(v.Elem(), see)
			}
		case reflect.Struct:
			for i := range v.NumField() {
				if v.Type().Field(i).IsExported() {
					walk(v.Field(i), see)
				}
			}
		case reflect.Slice, reflect.Array:
			for i := range v.Len() {
				walk(v.Index(i), see)
			}
		case reflect.Map:
			for it := v.MapRange(); it.Next(); {
				walk(it.Key(), see)
				walk(it.Value(), see)
			}
		}
	}
	n := 0
	walk(reflect.ValueOf(page), func(s string) {
		if s != "" {
			before[unsafe.StringData(s)] = true
			n++
		}
	})
	ownStrings(reflect.ValueOf(&page).Elem())
	kept := 0
	walk(reflect.ValueOf(page), func(s string) {
		if s != "" && before[unsafe.StringData(s)] {
			t.Errorf("%q still shares its bytes", s)
		}
		if s != "" {
			kept++
		}
	})
	if n != 12 || kept != n || page.Heat.From != "2026-09-01" || page.Names["pc"] != "laptop" || page.By["agent"][0].ID != "codex" || page.Series[0].By["model"]["m"].Calls != 1 {
		t.Fatalf("strings %d before, %d after: %+v", n, kept, page)
	}
}
