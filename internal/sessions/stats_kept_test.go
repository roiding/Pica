package sessions

import (
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"
)

// TestTitleAnswersSettled: the ids a title was asked for and none given are
// held once each, at their length, and asked again.
func TestTitleAnswersSettled(t *testing.T) {
	var a titleAnswers
	for _, id := range []string{"c", "a", "b", "a", "c", "c"} {
		a.note(id, "")
	}
	a.note("n", "Named")
	a.settle()
	if !slices.Equal(a.none, []string{"a", "b", "c"}) || cap(a.none) != len(a.none) {
		t.Fatalf("none %v, cap %d", a.none, cap(a.none))
	}
	if !a.still(func(id string) string { return map[string]string{"n": "Named"}[id] }) {
		t.Fatal("unchanged answers read as changed")
	}
	if a.still(func(id string) string { return map[string]string{"n": "Named", "b": "B"}[id] }) {
		t.Fatal("an id named since read as unchanged")
	}
	if a.still(func(string) string { return "" }) {
		t.Fatal("a name taken away read as unchanged")
	}
}

// TestMergeExternalStatsWritesNoInput: the gateway's sessions are merged
// into a copy, as the Stats merged into are kept for the next poll.
func TestMergeExternalStatsWritesNoInput(t *testing.T) {
	usage := make([]Usage, 1, 4)
	usage[0] = Usage{Agent: "claude", Model: "m", Tokens: Tokens{Output: 1}}
	sums := make([]Summary, 1, 4)
	sums[0] = Summary{Key: "claude:a", Agent: "claude", ID: "a", Last: time.Unix(10, 0)}
	st := Stats{From: "2026-10-01", To: "2026-10-02", Days: []Day{{Date: "2026-10-02", Usage: usage}}, Sessions: sums}
	keep := Stats{From: st.From, To: st.To, Days: []Day{{Date: "2026-10-02", Usage: slices1(usage)}}, Sessions: slices1(sums)}
	merged := MergeExternalStats(st, []ExternalDayUsage{{Date: "2026-10-02", Agent: "claude", Model: "m", Tokens: Tokens{Output: 5}}, {Date: "2026-10-02", Agent: "opencode", Model: "x"}},
		[]ExternalSession{{Agent: "opencode", ID: "g", Last: time.Unix(20, 0)}})
	if all := merged.AllSessions(); len(all) != 2 || all[0].ID != "g" || merged.Days[0].Usage[0].Tokens.Output != 6 || len(merged.Days[0].Usage) != 2 {
		t.Fatalf("merged %+v", merged)
	}
	if !reflect.DeepEqual(st.Days[0].Usage, keep.Days[0].Usage) || !reflect.DeepEqual(st.Sessions, keep.Sessions) ||
		!reflect.DeepEqual(usage[:2], []Usage{keep.Days[0].Usage[0], {}}) || !reflect.DeepEqual(sums[:2], []Summary{keep.Sessions[0], {}}) {
		t.Fatalf("the merge wrote what it was given: %+v %+v", usage[:2], sums[:2])
	}
}

func slices1[T any](s []T) []T { return append([]T(nil), s...) }

// TestMergeExternalStatsSizesTheGatewayOnce: the gateway's sessions go in
// a list made to size, not grown a session at a time (each growth a copy
// of every Summary so far), and never into the spare room of the one it
// was given.
func TestMergeExternalStatsSizesTheGatewayOnce(t *testing.T) {
	ext := make([]ExternalSession, 1000)
	for i := range ext {
		ext[i] = ExternalSession{Agent: "opencode", ID: fmt.Sprint("g", i), Last: time.Unix(int64(i), 0)}
	}
	given := make([]Summary, 1, 1100) // room for all of them
	given[0] = Summary{Key: "claude:a", Agent: "claude", ID: "a", Gateway: true}
	merged := MergeExternalStats(Stats{gateway: given}, nil, ext)
	// made once, cap is 1001 and its size class's few past it; grown, 1365
	if n, c := len(merged.gateway), cap(merged.gateway); n != 1001 || c > n+n/64 {
		t.Fatalf("gateway list len %d cap %d, want 1001 made once", n, c)
	}
	if given[:2][1].ID != "" {
		t.Fatalf("the merge wrote into the list it was given: %+v", given[:2])
	}
}
