package gateway

import (
	"reflect"
	"testing"

	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/routes"
)
func TestPicaRouteFieldsCandidateMerge(t *testing.T) {
	pp := plugin.Provider{
		ID: "fields",
		RouteFields: map[string]map[string]any{
			"":        {"provider": "wide", "source": "provider"},
			"fake-1":  {"providerModel": "one"},
			"api-one": {"providerAPI": "one"},
			"old-one": {"providerFormer": "one"},
		},
		Models: []plugin.Model{{
			ID:     "fake-1",
			APIID:  "api-one",
			Former: []string{"old-one"},
			RouteFields: map[string]map[string]any{
				"":        {"model": "one", "source": "model"},
				"fake-1":  {"modelID": "one"},
				"api-one": {"source": "modelAPI", "modelAPI": "one"},
				"old-one": {"source": "modelFormer", "modelFormer": "one"},
			},
		}},
	}
	account := &provider.Account{
		Agent: "plugin:fields",
		RouteFields: map[string]map[string]any{
			"":       {"account": "wide", "source": "account"},
			"fake-1": {"source": "accountID", "accountID": "one"},
			"api-one": {"source": "accountAPI", "accountAPI": map[string]any{"tier": 3}},
		},
		plugin: &pp,
	}
	c := candidate{p: provider.Provider{ID: "fields", Account: account}, model: "fake-1"}
	want := map[string]any{
		"provider": "wide", "providerModel": "one", "providerAPI": "one", "providerFormer": "one",
		"model": "one", "modelID": "one", "modelAPI": "one", "modelFormer": "one",
		"account": "wide", "accountID": "one", "accountAPI": map[string]any{"tier": 3},
		"source": "accountAPI",
	}
	if got := c.routeFields(); !reflect.DeepEqual(got, want) {
		t.Fatalf("route fields = %#v, want %#v", got, want)
	}
}

func TestPicaRouteFieldsStrategySeesOnlyRequested(t *testing.T) {
	routes.ClearFields()
	t.Cleanup(routes.ClearFields)
	wasAllowances, wasKeyAllowance := allowances, keyAllowance
	t.Cleanup(func() { allowances, keyAllowance = wasAllowances, wasKeyAllowance })
	allowances = func(string) map[string]provider.Allowance { return nil }
	keyAllowance = func(provider.Provider) (provider.Allowance, bool) { return nil, false }
	seen := make(chan map[string]any, 1)
	removeFields := routes.RegisterFields("pica-fields", routes.Fields{Names: []string{"shape"}})
	defer removeFields()
	remove := routes.Register("pica-fields", routes.Strategy{
		Fields: []string{"shape"},
		Order: func(_ string, seats []routes.Seat) []int {
			seen <- seats[0].Extra
			return []int{0}
		},
	})
	defer remove()
	seat := routes.Seat{Key: "r#a", Weight: 1, Extra: map[string]any{
		"shape":  map[string]any{"tier": 3},
		"secret": "not for this strategy",
	}}
	st, ok := routes.Find("pica-fields")
	if !ok || !reflect.DeepEqual(st.Fields, []string{"shape"}) {
		t.Fatalf("strategy fields = %+v, %v", st, ok)
	}
	if got := routes.Apply(st, "pica", []routes.Seat{seat}); !reflect.DeepEqual(got, []int{0}) {
		t.Fatalf("order = %v", got)
	}
	got := <-seen
	if !reflect.DeepEqual(got, map[string]any{"shape": map[string]any{"tier": 3}}) {
		t.Fatalf("strategy extra = %#v", got)
	}
	if f, ok := routes.FieldsFor("pica-fields"); !ok || !reflect.DeepEqual(f.Names, []string{"shape"}) {
		t.Fatalf("registered fields = %+v, %v", f, ok)
	}

	account := &provider.Account{
		Agent: "plugin:fields",
		RouteFields: map[string]map[string]any{
			"": {"shape": map[string]any{"tier": 3}, "secret": "not for onAttempt"},
		},
	}
	p := provider.Provider{ID: "fields", Routing: "pica-fields", Account: account}
	got := route(p, []candidate{{rest: "fields#a", p: p, model: "fake-1"}}, "fake-1", provider.Chat)
	if len(got) != 1 || !reflect.DeepEqual(got[0].extra, map[string]any{"shape": map[string]any{"tier": 3}}) {
		t.Fatalf("onAttempt extra = %#v", got)
	}
}

func TestPicaRouteFieldsOldSeatJSONUnchanged(t *testing.T) {
	seat := routes.Seat{Key: "r#a", Account: true, Known: true, Learns: true, Used: 12.5, Pace: 2, Weight: 3, Resting: true, Tokens: 4}
	got := string(seatJSONs(nil, []routes.Seat{seat}))
	want := `[{"key":"r#a","account":true,"known":true,"learns":true,"used":12.5,"soon":null,"pace":2,"weight":3,"resting":true,"tokens":4}]`
	if got != want {
		t.Fatalf("old seat JSON = %s, want %s", got, want)
	}
}
