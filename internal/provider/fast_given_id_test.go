package provider

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/settings"
)

func fastFixturePlugin(id string) plugin.Provider {
	return plugin.Provider{
		ID: id, Name: "Fast Co", Spec: "@magpie-community/opencode-" + id + "-auth",
		Usage: true, SignedIn: true,
		Accounts: []plugin.Account{{Key: id, Type: "oauth", AccountID: "me@example.com"}},
		Models:   []plugin.Model{{ID: "gpt-5.5", Name: "GPT-5.5", ServiceTiers: []string{"priority", "ultrafast"}}},
	}
}

// A model listed by an id the user gave it (SetModelID) has the fast modes
// its vendor offers under its own id: a plugin account's gpt-5.5 listed as
// "five" can be a routing group's Fast and Ultrafast member, and a fast
// pick's or the model's own speed. Before, CanFast asked "five" whether it
// starts with gpt-, and SaveGroup refused it.
func TestFastModesByTheVendorsID(t *testing.T) {
	const id = "fastco"
	accountFixture(t, id, "Fast Co", "me@example.com")
	const spec = "@magpie-community/opencode-" + id + "-auth"
	writeFile(t, filepath.Join(settings.Dir(), "plugins.json"), map[string]any{
		"plugins": []map[string]any{{"spec": spec}},
	})
	plugin.UseCached([]plugin.Provider{fastFixturePlugin(id)})
	t.Cleanup(func() { plugin.UseCached(nil) })
	writePluginAuth(t, map[string]any{id: map[string]any{
		"type": "oauth", "refresh": "r-" + id, "access": "a-" + id, "expires": 9e15, "email": "me@example.com",
	}})
	ForgetAccounts()
	t.Cleanup(func() { LoginUsageVia(nil) })
	LoginUsageVia(usedAt(id, map[string]float64{"me@example.com": 0}))
	for _, p := range []Provider{
		{ID: "oa", Name: "OpenAI", Key: "k", Responses: "https://api.openai.com/v1", Models: []string{"gpt-6.1-sol"}},
		{ID: "an", Name: "Anthropic", Key: "k", Anthropic: "https://api.anthropic.com", Models: []string{"claude-opus-5-5"}},
		{ID: "rl", Name: "Relay", Key: "k", Responses: "https://relay.example/v1", Models: []string{"gpt-6.1-sol", "odd"}},
	} {
		if err := Save(p); err != nil {
			t.Fatal(err)
		}
	}
	account, _, ok := Resolve(id + "/gpt-5.5")
	if !ok || account.Account == nil || account.Account.Agent != "plugin" || !account.IsPlugin() {
		t.Fatalf("%s/gpt-5.5 resolves to %+v", id, account)
	}
	if !CanUltra(account, "gpt-5.5") {
		t.Fatal("the account's list offers Ultrafast on gpt-5.5, CanUltra says no")
	}
	// the user's own word that the relay's odd serves Fast (#8107) is kept
	// by the id it is listed by, and goes with it
	if err := SetModelFastOffered("rl/odd", true); err != nil {
		t.Fatal(err)
	}
	for ref, id := range map[string]string{
		"fastco/gpt-5.5":     "five",
		"oa/gpt-6.1-sol":     "sol",
		"an/claude-opus-5-5": "opus",
		"rl/gpt-6.1-sol":     "relay-sol",
		"rl/odd":             "mine",
	} {
		setID(t, ref, id)
	}
	for _, c := range []struct {
		ref         string
		fast, ultra bool
	}{
		{"fastco/five", true, true},
		{"oa/sol", true, true},       // OpenAI's API serves GPT-6.1 Sol at ultrafast
		{"an/opus", true, false},     // Claude's fast mode
		{"rl/relay-sol", true, true}, // OwnFast, by the vendor's slug
		{"rl/mine", true, false},     // FastOffered, by the given id
	} {
		p, model, ok := Resolve(c.ref)
		if !ok {
			t.Fatalf("%s doesn't resolve", c.ref)
		}
		if got := CanFast(p, model); got != c.fast {
			t.Errorf("CanFast(%s) = %v, want %v", c.ref, got, c.fast)
		}
		if got := CanUltra(p, model); got != c.ultra {
			t.Errorf("CanUltra(%s) = %v, want %v", c.ref, got, c.ultra)
		}
	}
	if !FastOffered(findProvider(t, "rl"), "mine") {
		t.Error("the Fast offered on rl/odd didn't follow it to its given id")
	}

	if err := SaveGroup(Group{ID: "g", Name: "G", Members: []string{"fastco/five", "oa/sol"},
		Fast: []string{"fastco/five", "oa/sol"}, Ultra: []string{"fastco/five"}}); err != nil {
		t.Fatalf("an account model listed by the id the user gave it can't be saved Fast: %v", err)
	}
	g, _, ok := FindGroup("group/g")
	if !ok || !g.IsUltra("fastco/five") || !g.IsFast("oa/sol") {
		t.Fatalf("saved %+v", g)
	}
	if err := SetModelTier("fastco/five", "ultrafast"); err != nil {
		t.Errorf("the model's own speed: %v", err)
	}
	if err := SetFastTier(id, "fastco/five", "ultrafast"); err != nil {
		t.Errorf("a fast pick: %v", err)
	}
}
