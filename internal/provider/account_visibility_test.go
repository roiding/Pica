package provider

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/settings"
)

// A plugin account is a provider through the account path, so the user's
// removal, reminder and picker settings survive a save just as a relay's
// do. The stand-in keeps the fixture off the plugin host and network.
func TestProviderAccountVisibilitySettings(t *testing.T) {
	isolate(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	const spec = "@magpie-community/opencode-visibility-auth"
	writeFile(t, filepath.Join(settings.Dir(), "plugins.json"), map[string]any{
		"plugins": []map[string]any{{"spec": spec}},
	})
	plugin.UseCached([]plugin.Provider{{
		ID: "visibilityco", Name: "VisibilityCo", Spec: spec,
		Accounts: []plugin.Account{{Key: "visibilityco", Type: "oauth", AccountID: "a@visibility"}},
		Models:   []plugin.Model{{ID: "gpt-5.5", Name: "GPT-5.5"}},
	}})
	t.Cleanup(func() { plugin.UseCached(nil) })
	writePluginAuth(t, map[string]any{"visibilityco": map[string]any{
		"type": "oauth", "refresh": "r-visibility", "access": "a-visibility", "expires": 9e15,
		"email": "a@visibility",
	}})
	saveLogins(t, savedLogin{Agent: "plugin:visibilityco", User: "a@visibility", Home: "visibilityco", On: true})

	const id = "visibilityco"
	found := func() *Provider {
		t.Helper()
		p, err := Find(id)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	excluded := func() Exclusion {
		t.Helper()
		x := Excluded()
		if len(x) != 1 || x[0].Provider != id || x[0].Agent != "plugin" {
			t.Fatalf("excluded: %+v", x)
		}
		return x[0]
	}
	if p := found(); p.Account == nil || p.Account.User != "a@visibility" || !p.Ready() {
		t.Fatalf("plugin account: %+v", p)
	}
	if p, model, ok := Resolve(id + "/gpt-5.5"); !ok || p.ID != id || model != "gpt-5.5" || p.Account == nil {
		t.Fatalf("resolve: %+v %q %v", p, model, ok)
	}
	var ids []string
	for _, e := range Catalog() {
		ids = append(ids, e.ID)
	}
	if !slices.Contains(ids, id+"/gpt-5.5") {
		t.Fatalf("catalog: %v", ids)
	}

	// removing an account hides it from Pica; adding it back keeps its picks
	if err := Delete(id); err != nil {
		t.Fatal(err)
	}
	if _, err := Find(id); err == nil {
		t.Fatal("account still listed after remove")
	}
	if _, _, ok := Resolve(id + "/gpt-5.5"); ok {
		t.Fatal("removed account still resolves")
	}
	if x := excluded(); x.Quiet || x.Tucked {
		t.Fatalf("removed again: %+v", x)
	}
	// saving its picks again (anything that saves it) keeps it removed
	if err := Save(Provider{ID: id, Models: []string{"gpt-5.5"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := Find(id); err == nil {
		t.Fatal("a save brought a removed account back")
	}
	excluded()

	// not being reminded of it keeps it removed, through a save (#116)
	if err := QuietAccount(id); err != nil {
		t.Fatal(err)
	}
	if err := Save(Provider{ID: id, Models: []string{"gpt-5.5"}}); err != nil {
		t.Fatal(err)
	}
	if x := excluded(); !x.Quiet {
		t.Fatalf("quiet: %+v", x)
	}
	// hidden from the Add sheet too: kept through a save, listed there
	// again by untuck, still removed and quiet
	if err := TuckAccount(id, true); err != nil {
		t.Fatal(err)
	}
	if err := Save(Provider{ID: id, Models: []string{"gpt-5.5"}}); err != nil {
		t.Fatal(err)
	}
	if x := excluded(); !x.Quiet || !x.Tucked {
		t.Fatalf("tucked: %+v", x)
	}
	if err := TuckAccount(id, false); err != nil {
		t.Fatal(err)
	}
	if x := excluded(); !x.Quiet || x.Tucked {
		t.Fatalf("untucked: %+v", x)
	}
	if err := TuckAccount(id, true); err != nil {
		t.Fatal(err)
	}
	if err := ShowAccount(id); err != nil {
		t.Fatal(err)
	}
	if p := found(); len(p.Models) != 1 || p.Account == nil || len(Excluded()) != 0 {
		t.Fatalf("after add back: %+v", p)
	}

	// removed again, it is reminded of again
	if err := Delete(id); err != nil {
		t.Fatal(err)
	}
	if x := excluded(); x.Quiet {
		t.Fatalf("removed again: %+v", x)
	}
	if err := ShowAccount(id); err != nil {
		t.Fatal(err)
	}
	p := found()

	// only through routing groups holds for an account too
	p.Unlisted = true
	if err := Save(*p); err != nil {
		t.Fatal(err)
	}
	if p = found(); !p.Unlisted {
		t.Fatal("unlisted lost on an account")
	}
	for _, e := range Catalog() {
		if e.Provider.ID == id {
			t.Fatalf("unlisted account in the catalog: %s", e.ID)
		}
	}
	p.Unlisted = false
	if err := Save(*p); err != nil {
		t.Fatal(err)
	}

	// image models unticked in its editor are kept too
	p.HiddenDrawers = []string{"gpt-image-2"}
	if err := Save(*p); err != nil {
		t.Fatal(err)
	}
	if p = found(); !slices.Equal(p.HiddenDrawers, []string{"gpt-image-2"}) || !p.DrawerHidden("gpt-image-2") {
		t.Fatalf("hidden image models lost on an account: %v", p.HiddenDrawers)
	}
}
