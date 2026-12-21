package gateway

import (
	"reflect"
	"testing"

	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/routes"
)

func TestPicaRouteFieldsStrategySeesOnlyRequested(t *testing.T) {
	fresh(t)
	const routing = "pica-contract/asked"
	var seen []routes.Seat
	t.Cleanup(routes.Register(routing, routes.Strategy{
		Fields: []string{"shape"},
		Order: func(_ string, seats []routes.Seat) []int {
			seen = seats
			return []int{1, 0}
		},
	}))
	pool := provider.Provider{ID: "fields", Routing: routing}
	makeCandidate := func(id string, tier int) candidate {
		configured := provider.PluginAccountForTest(id, "fields", id)
		configured.Account.RouteFields = map[string]map[string]any{
			"": {"shape": map[string]any{"tier": tier}, "secret": "not requested"},
		}
		return candidate{rest: id, p: configured, model: "fake-1"}
	}
	first, second := makeCandidate("fields#a", 3), makeCandidate("fields#b", 5)
	wantFirst := map[string]any{"shape": map[string]any{"tier": 3}}
	wantSecond := map[string]any{"shape": map[string]any{"tier": 5}}
	got := route(pool, []candidate{first, second}, first.model, provider.Chat)
	if len(seen) != 2 || !reflect.DeepEqual(seen[0].Extra, wantFirst) || !reflect.DeepEqual(seen[1].Extra, wantSecond) {
		t.Fatalf("strategy seats = %+v", seen)
	}
	if len(got) != 2 || got[0].rest != second.rest || !reflect.DeepEqual(got[0].extra, wantSecond) || !reflect.DeepEqual(got[1].extra, wantFirst) {
		t.Fatalf("reordered candidates = %+v", got)
	}
	single := route(pool, []candidate{first}, first.model, provider.Chat)
	if len(single) != 1 || !reflect.DeepEqual(single[0].extra, wantFirst) {
		t.Fatalf("single candidate = %+v", single)
	}
}
