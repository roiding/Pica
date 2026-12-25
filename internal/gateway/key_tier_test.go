package gateway

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/access"
)

// A gateway key carries a service tier for its OpenAI-API requests: the
// key's tier overrides the client ask and the Codex setting, follow leaves
// it alone, and standard removes the tier. Another key and another agent
// keep the tier they asked for.
func TestGatewayKeyServiceTier(t *testing.T) {
	_, tried := tierPlugin(t, nil, nil)
	s := New()
	keys, secrets := newCaller(t, "Tiered", "Plain")
	send := func(key, agent, asked string) string {
		t.Helper()
		body := `{"model":"tiered/gpt-6-luna","stream":true,"input":"ping"`
		if asked != "" {
			body += `,"service_tier":"` + asked + `"`
		}
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/v1/responses", strings.NewReader(body+"}"))
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("User-Agent", "codex_cli_rs/0.170.0 (Mac OS 26.6.0; arm64)")
		s.Handler().ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatalf("key %s: %d %s", agent, rec.Code, rec.Body)
		}
		got := tried()
		if len(got) == 0 {
			t.Fatal("nothing was asked of the plugin upstream")
		}
		return got[len(got)-1]
	}
	for _, c := range []struct{ set, asked, want string }{
		{"", "priority", "tiered:priority"},
		{"", "", "tiered:"},
		{"fast", "", "tiered:priority"},
		{"fast", "ultrafast", "tiered:priority"},
		{"standard", "priority", "tiered:"},
		{"ultrafast", "", "tiered:ultrafast"},
	} {
		if _, err := access.Update("tier-key", access.Change{Key: keys[0].ID, ServiceTier: c.set}); err != nil {
			t.Fatal(err)
		}
		if got := send(secrets[0], "codex", c.asked); got != c.want {
			t.Errorf("key %q, asked %q: tried %s, want %s", c.set, c.asked, got, c.want)
		}
		if got := send(secrets[1], "codex", c.asked); got != map[string]string{"": "tiered:", "priority": "tiered:priority", "ultrafast": "tiered:ultrafast"}[c.asked] {
			t.Errorf("other key, asked %q: tried %s", c.asked, got)
		}
	}
}

// A Chat request carries the key's tier the same way: the body the route
// goes on with has it, replaced, added or taken away.
func TestKeyTieredChat(t *testing.T) {
	for _, c := range []struct{ set, body, want string }{
		{"", `{"model":"gpt-5","service_tier":"priority"}`, `{"model":"gpt-5","service_tier":"priority"}`},
		{"priority", `{"model":"gpt-5"}`, `{"service_tier":"priority","model":"gpt-5"}`},
		{"priority", `{"model":"gpt-5","service_tier":"flex"}`, `{"service_tier":"priority","model":"gpt-5"}`},
		{"default", `{"model":"gpt-5","service_tier":"priority"}`, `{"model":"gpt-5"}`},
		{"ultrafast", `{"model":"gpt-5"}`, `{"service_tier":"priority","model":"gpt-5"}`},
	} {
		r := httptest.NewRequest("POST", "/v1/chat/completions", nil)
		r = r.WithContext(access.WithIdentity(r.Context(), access.Identity{KeyID: "k", ServiceTier: c.set}))
		if got := string(keyTiered(r, []byte(c.body), "gpt-5")); got != c.want {
			t.Errorf("key %q on %s: %s, want %s", c.set, c.body, got, c.want)
		}
	}
}
