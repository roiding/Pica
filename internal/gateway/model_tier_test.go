package gateway

import (
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// The speed given to a model in its Model settings is sent on every agent's
// requests for it that have no fast pick of their own. A group's member is
// sent as the group says.
func TestModelTierSentToEveryAgent(t *testing.T) {
	_, tried := tierPlugin(t, nil, nil)
	s := New()
	send := func(agent string) string {
		t.Helper()
		postFrom(t, s, agent, "/v1/responses", `{"model":"tiered/gpt-6-luna","input":"ping"}`)
		return strings.Join(tried(), ",")
	}
	if got := send("omp"); got != "tiered:" {
		t.Fatalf("no tier set: tried %s", got)
	}
	if err := provider.SetModelTier("tiered/gpt-6-luna", "ultrafast"); err != nil {
		t.Fatal(err)
	}
	for _, agent := range []string{"omp", "opencode"} {
		if got := send(agent); got != "tiered:ultrafast" {
			t.Errorf("%s: ultrafast tried %s", agent, got)
		}
	}
	if err := provider.SetModelTier("tiered/gpt-6-luna", "fast"); err != nil {
		t.Fatal(err)
	}
	if got := send("omp"); got != "tiered:priority" {
		t.Errorf("fast tried %s", got)
	}
	if err := provider.SetModelTier("tiered/gpt-6-luna", "usual"); err != nil {
		t.Fatal(err)
	}
	if got := send("omp"); got != "tiered:" {
		t.Errorf("usual again tried %s", got)
	}
}

// A group's member is sent as the group says: Ultrafast where the provider
// offers it, whatever tier the model's own settings give it.
func TestGroupMemberUltrafast(t *testing.T) {
	_, tried := tierPlugin(t, nil, nil)
	s := New()
	if err := provider.SaveGroup(provider.Group{ID: "u", Name: "U", Members: []string{"tiered/gpt-6-luna"}, Fast: []string{"tiered/gpt-6-luna"}, Ultra: []string{"tiered/gpt-6-luna"}, Routing: provider.Ordered}); err != nil {
		t.Fatal(err)
	}
	send := func() string {
		t.Helper()
		postFrom(t, s, "omp", "/v1/responses", `{"model":"group/u","input":"ping"}`)
		return strings.Join(tried(), ",")
	}
	if got := send(); got != "tiered:ultrafast" {
		t.Errorf("ultra member tried %s", got)
	}
	if err := provider.SaveGroup(provider.Group{ID: "u", Name: "U", Members: []string{"tiered/gpt-6-luna"}, Fast: []string{"tiered/gpt-6-luna"}, Routing: provider.Ordered}); err != nil {
		t.Fatal(err)
	}
	if got := send(); got != "tiered:priority" {
		t.Errorf("fast member tried %s", got)
	}
}

// Ultrafast asked of a member listed by an id the user gave the model
// (SetModelID) goes to the provider by that id too.
func TestUltrafastFindsTheAccountByGivenID(t *testing.T) {
	_, tried := tierPlugin(t, nil, nil)
	s := New()
	if _, _, err := provider.SetModelID("tiered/gpt-6-luna", "luna"); err != nil {
		t.Fatal(err)
	}
	if err := provider.SaveGroup(provider.Group{ID: "u", Name: "U", Members: []string{"tiered/luna"}, Routing: provider.Ordered}); err != nil {
		t.Fatal(err)
	}
	for _, model := range []string{"group/u", "tiered/luna"} {
		postFrom(t, s, "omp", "/v1/responses", `{"model":"`+model+`","input":"ping","service_tier":"ultrafast"}`)
		if got := strings.Join(tried(), ","); got != "tiered:ultrafast" {
			t.Errorf("%s at ultrafast tried %s, want tiered:ultrafast", model, got)
		}
	}
}
