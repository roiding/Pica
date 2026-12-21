package provider

import (
	"reflect"
	"testing"

	"github.com/yetone/magpie/internal/plugin"
)

func TestPicaRouteFieldsCandidateMerge(t *testing.T) {
	entry := plugin.Model{
		ID: "catalog-id", APIID: "api-id", Former: []string{"old-id"}, Also: []string{"other-sdk"},
		RouteFields: map[string]map[string]any{
			"":       {"source": "model", "tier": 1},
			"old-id": {"former": true},
			"api-id": {"tier": 2},
		},
	}
	configured := PluginForTest("fields", "fields")
	configured.Account.plugin.Models = []plugin.Model{entry}
	configured.Account.plugin.RouteFields = map[string]map[string]any{
		"":           {"source": "provider", "secret": "not requested"},
		"catalog-id": {"source": "provider model", "region": "cn"},
		"other-sdk":  {"sdk": "not a model id"},
	}
	configured.Account.RouteFields = map[string]map[string]any{
		"":           {"tier": 3},
		"catalog-id": {"tier": 4, "limits": map[string]any{"left": 7}},
	}
	want := map[string]any{"region": "cn", "source": "model", "former": true, "tier": 4, "limits": map[string]any{"left": 7}}
	for _, id := range []string{"catalog-id", "api-id", "old-id"} {
		got := configured.RoutingFields(id, []string{"region", "source", "former", "tier", "limits", "sdk"})
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s route fields = %#v, want %#v", id, got, want)
		}
	}
	if got := configured.RoutingFields(entry.ID, nil); got != nil {
		t.Fatalf("undeclared fields = %#v", got)
	}
}
