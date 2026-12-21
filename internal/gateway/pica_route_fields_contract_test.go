package gateway

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/yetone/magpie/internal/middleware"
	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/routes"
	"github.com/yetone/magpie/internal/settings"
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
			"":        {"account": "wide", "source": "account"},
			"fake-1":  {"source": "accountID", "accountID": "one"},
			"api-one": {"source": "accountAPI", "accountAPI": map[string]any{"tier": 3}},
		},
	}
	p := provider.PluginForTest("fields", "fields")
	p.Account.RouteFields = account.RouteFields
	p.Account.plugin = &pp
	c := candidate{p: p, model: "fake-1"}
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

// picaRouteModule loads one gateway module as plugins/middleware does and
// serves its strategies through the same observer the plugin registers.
func picaRouteModule(t *testing.T, module string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "pica-routes.middleware.js")
	if err := os.WriteFile(path, []byte(module), 0o644); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(plugin.List{Plugins: []plugin.Entry{{Spec: path}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(settings.Dir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(settings.Dir(), "plugins.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	middleware.Reload()
	t.Cleanup(middleware.Reload)
	stop := middleware.Points().Serve()
	t.Cleanup(stop)
}

func TestPicaRouteFieldsStrategySeesOnlyRequested(t *testing.T) {
	fresh(t)
	routes.ClearFields()
	t.Cleanup(routes.ClearFields)
	picaRouteModule(t, `
export const scope = { routingFields: ["shape"] };
export const strategies = {
  asked: (pool, seats) => {
    const extra = seats[0].extra;
    if (extra.shape.tier !== 3 || "secret" in extra) throw new Error("wrong fields " + JSON.stringify(extra));
    return [0];
  },
};`)
	routing := "pica-routes/asked"
	st, ok := routes.Find(routing)
	if !ok || !slices.Equal(st.Fields, []string{"shape"}) {
		t.Fatalf("strategy fields = %+v, %v", st, ok)
	}
	if f, ok := routes.FieldsFor(routing); !ok || !slices.Equal(f.Names, []string{"shape"}) {
		t.Fatalf("registered fields = %+v, %v", f, ok)
	}
	p := provider.PluginForTest("fields", "fields")
	p.Routing = routing
	p.Account.RouteFields = map[string]map[string]any{
		"": {"shape": map[string]any{"tier": float64(3)}, "secret": "not for onAttempt"},
	}
	got := route(p, []candidate{{rest: "fields#a", p: p, model: "fake-1"}}, "fake-1", provider.Chat)
	if len(got) != 1 || !reflect.DeepEqual(got[0].extra, map[string]any{"shape": map[string]any{"tier": float64(3)}}) {
		t.Fatalf("onAttempt extra = %#v", got)
	}
}

func TestPicaRouteFieldsOldSeatJSONUnchanged(t *testing.T) {
	fresh(t)
	routes.ClearFields()
	t.Cleanup(routes.ClearFields)
	seat := routes.Seat{Key: "r#a", Account: true, Known: true, Learns: true, Used: 12.5, Pace: 2, Weight: 3, Resting: true, Tokens: 4}
	gotJSON := string(seatJSONs(nil, []routes.Seat{seat}))
	wantJSON := `[{"key":"r#a","account":true,"known":true,"learns":true,"used":12.5,"soon":null,"pace":2,"weight":3,"resting":true,"tokens":4}]`
	if gotJSON != wantJSON {
		t.Fatalf("old seat JSON = %s, want %s", gotJSON, wantJSON)
	}
	picaRouteModule(t, `
export const strategies = {
  plain: (pool, seats) => {
    if ("extra" in seats[0]) throw new Error("old strategy got extra");
    return [0];
  },
};`)
	routing := "pica-routes/plain"
	st, ok := routes.Find(routing)
	if !ok || len(st.Fields) != 0 {
		t.Fatalf("old strategy fields = %+v, %v", st, ok)
	}
	if f, ok := routes.FieldsFor(routing); ok || len(f.Names) != 0 {
		t.Fatalf("old strategy registered fields = %+v, %v", f, ok)
	}
	if got := routes.Apply(st, "pica", []routes.Seat{{Key: "r#a", Weight: 1}}); !slices.Equal(got, []int{0}) {
		t.Fatalf("old strategy order = %v", got)
	}
}
