package sessions

import (
	"math"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/catalog"
)

// A session's cost is its models' costs summed in one order, so it reads
// the same each time: summed in a map's order, a session of several models
// came out 15225.3933882 one read and 15225.393388199998 the next, and the
// Sessions tab was sent its row again on every poll for it.
func TestSessionCostSummedInOneOrder(t *testing.T) {
	f := file{agent: "claude", key: "claude:s", path: "/s.jsonl", main: true, mod: modOf(time.Unix(1790000000, 0))}
	var s state
	for i, name := range []string{"a", "b", "c", "d", "e", "f", "g"} {
		*s.Models.at(name) = Tokens{Input: 100000 + 33333*i}
	}
	cache = map[string]*state{f.path: &s}
	t.Cleanup(func() { cache = nil })
	price := func(string) *catalog.Price { return &catalog.Price{Input: 0.1} }
	costs := map[uint64]bool{}
	for range 200 {
		got, ok := assembleListed([]file{f}, price, func(string) string { return "" })
		if !ok {
			t.Fatal("the session isn't listed")
		}
		costs[math.Float64bits(got.Cost)] = true
	}
	if len(costs) != 1 {
		t.Errorf("one session's cost read as %d different numbers", len(costs))
	}
}
