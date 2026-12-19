package settings

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func savedFixture() []NamedProxy {
	return []NamedProxy{
		{ID: "pxone", Name: "Office", URL: "127.0.0.1:7890", User: "me@corp", Pass: "p@ss:w/rd"},
		{ID: "pxtwo", Name: "Home", URL: "socks5://127.0.0.1:1080"},
	}
}

// A choice that names a saved proxy resolves to its address with the login
// in it; an inline address is as typed; a reference to a proxy that isn't
// there is not resolved, so a request fails and never goes direct.
func TestResolveProxy(t *testing.T) {
	if err := Save(Settings{Proxies: savedFixture()}); err != nil {
		t.Fatal(err)
	}
	got, ok := ResolveProxy("@pxone")
	if !ok || got != "http://me%40corp:p%40ss%3Aw%2Frd@127.0.0.1:7890" {
		t.Fatalf("resolved %q, %v", got, ok)
	}
	if got, ok := ResolveProxy("@pxtwo"); !ok || got != "socks5://127.0.0.1:1080" {
		t.Fatalf("resolved %q, %v", got, ok)
	}
	if got, ok := ResolveProxy("http://10.0.0.1:3128"); !ok || got != "http://10.0.0.1:3128" {
		t.Fatalf("inline: %q, %v", got, ok)
	}
	if got, ok := ResolveProxy("direct"); !ok || got != "direct" {
		t.Fatalf("direct: %q, %v", got, ok)
	}
	if _, ok := ResolveProxy("@gone"); ok {
		t.Fatal("a reference to a proxy that isn't saved resolved")
	}
}

func TestLegacyMagpieProxyGroupLoadsAsFirstProxy(t *testing.T) {
	if err := os.MkdirAll(Dir(), 0o700); err != nil {
		t.Fatal(err)
	}
	const legacy = `{"proxy":"@group","proxies":[{"id":"first","name":"First","url":"http://first.example:8080","user":"relay","pass":"secret"},{"id":"second","name":"Second","url":"http://second.example:8080"},{"id":"group","name":"Relay group","url":"http://first.example:8080","user":"relay","pass":"secret","members":["first","second"],"mode":"latency"}]}`
	if err := os.WriteFile(Path(), []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	s := Load()
	if s.Proxy != "@group" || len(s.Proxies) != 3 {
		t.Fatalf("legacy settings: %+v", s)
	}
	addr, ok := ResolveProxy(s.Proxy)
	if !ok || addr != "http://relay:secret@first.example:8080" {
		t.Fatalf("legacy group resolved to %q, %v", addr, ok)
	}
	if err := Save(s); err != nil {
		t.Fatal(err)
	}
	encoded, err := os.ReadFile(Path())
	if err != nil {
		t.Fatal(err)
	}
	var stored struct {
		Proxies []map[string]json.RawMessage `json:"proxies"`
	}
	if err := json.Unmarshal(encoded, &stored); err != nil {
		t.Fatal(err)
	}
	if len(stored.Proxies) != 3 {
		t.Fatalf("saved proxies: %s", encoded)
	}
	if _, ok := stored.Proxies[2]["members"]; ok {
		t.Fatalf("legacy members were retained: %s", encoded)
	}
	if _, ok := stored.Proxies[2]["mode"]; ok {
		t.Fatalf("legacy mode was retained: %s", encoded)
	}
	if got, ok := ResolveProxy(Load().Proxy); !ok || got != addr {
		t.Fatalf("saved legacy group resolved to %q, %v", got, ok)
	}
}

func TestSavedProxiesAreChecked(t *testing.T) {
	bad := map[string][]NamedProxy{
		"no name":        {{ID: "a", URL: "127.0.0.1:1"}},
		"same id":        {{ID: "a", Name: "x", URL: "127.0.0.1:1"}, {ID: "a", Name: "y", URL: "127.0.0.1:2"}},
		"same name":      {{ID: "a", Name: "x", URL: "127.0.0.1:1"}, {ID: "b", Name: "X", URL: "127.0.0.1:2"}},
		"login in url":   {{ID: "a", Name: "x", URL: "http://u:p@127.0.0.1:1"}},
		"not an address": {{ID: "a", Name: "x", URL: "ftp://127.0.0.1:1"}},
		"direct":         {{ID: "a", Name: "x", URL: "direct"}},
		"a reference":    {{ID: "a", Name: "x", URL: "@b"}},
		"an id with a @": {{ID: "@a", Name: "x", URL: "127.0.0.1:1"}},
	}
	for name, ps := range bad {
		if err := Save(Settings{Proxies: ps}); err == nil {
			t.Errorf("%s: saved", name)
		}
	}
	if err := Save(Settings{Proxies: savedFixture()}); err != nil {
		t.Fatal(err)
	}
}

// Settings' own two choices may name a saved proxy, and only one that exists.
func TestSettingsProxyNamesASavedOne(t *testing.T) {
	if err := Save(Settings{Proxy: "@pxone", Proxies: savedFixture()}); err != nil {
		t.Fatal(err)
	}
	if s := Load(); s.Proxy != "@pxone" || s.ProxyCustom != "" {
		t.Fatalf("saved %+v", s)
	}
	if err := Save(Settings{Proxy: "@nope", Proxies: savedFixture()}); err == nil {
		t.Fatal("a reference to a proxy that isn't saved was saved")
	}
	err := Save(Settings{PluginProxy: "@nope", Proxies: savedFixture()})
	if err == nil || !strings.Contains(err.Error(), "plugin downloads") {
		t.Fatalf("plugin downloads' reference to nothing: %v", err)
	}
	if err := Save(Settings{Proxy: "http://1.2.3.4:5"}); err != nil {
		t.Fatalf("an inline address as it always was: %v", err)
	}
}

// The list is this computer's own: a restore or a sync leaves it as it is.
func TestSavedProxiesAreKept(t *testing.T) {
	if err := Save(Settings{Proxies: savedFixture()}); err != nil {
		t.Fatal(err)
	}
	cur := Load()
	var s Settings
	s.KeepOwn(cur)
	if len(s.Proxies) != 2 || s.Proxies[0].Pass != "p@ss:w/rd" {
		t.Fatalf("KeepOwn left %+v", s.Proxies)
	}
}
