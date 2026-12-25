package gateway

import (
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
)

// The Codex service-tier setting applies to Codex's /v1/responses requests,
// whatever the client asked: unset follows the request, standard removes
// the tier, priority overrides it, and Ultrafast is sent as priority for a
// model that does not offer it. Another agent keeps its own ask. The
// setting is validated, so a value Magpie does not know is refused.
func TestAgentServiceTierSet(t *testing.T) {
	_, tried := tierPlugin(t, nil, nil)
	s := New()
	last := func() string {
		t.Helper()
		got := tried()
		if len(got) == 0 {
			t.Fatal("the plugin upstream was asked nothing")
		}
		return got[len(got)-1]
	}
	body := func(model, tier string) string {
		b := `{"model":"` + model + `","stream":true,"input":"ping"`
		if tier != "" {
			b += `,"service_tier":"` + tier + `"`
		}
		return b + "}"
	}
	send := func(agent, tier string) string {
		t.Helper()
		postFrom(t, s, agent, "/v1/responses", body("tiered/gpt-6-luna", tier))
		return last()
	}
	for _, c := range []struct {
		set, asked, want string
	}{
		{"", "priority", "tiered:priority"},
		{"", "", "tiered:"},
		{settings.CodexTierStandard, "priority", "tiered:"},
		{settings.CodexTierStandard, "ultrafast", "tiered:"},
		{"priority", "", "tiered:priority"},
		{"priority", "ultrafast", "tiered:priority"},
		{"ultrafast", "", "tiered:ultrafast"},
		{"ultrafast", "priority", "tiered:ultrafast"},
	} {
		if err := provider.SetCodexServiceTier(c.set); err != nil {
			t.Fatal(err)
		}
		if got := send("codex", c.asked); got != c.want {
			t.Errorf("set %q, Codex asked %q: tried %s, want %s", c.set, c.asked, got, c.want)
		}
	}
	// the rule is Codex's alone
	if err := provider.SetCodexServiceTier(settings.CodexTierStandard); err != nil {
		t.Fatal(err)
	}
	if got := send("opencode", "priority"); got != "tiered:priority" {
		t.Errorf("OpenCode's priority tried %s", got)
	}
	// a value magpie doesn't know is refused
	if err := provider.SetCodexServiceTier("flex"); err == nil {
		t.Error("flex was taken")
	}
}

// withServiceTier sets, replaces or takes out the top-level tier alone,
// every other byte as it came; a nested service_tier is not the request's.
func TestWithServiceTier(t *testing.T) {
	for _, c := range []struct{ in, tier, want string }{
		{`{"model":"m"}`, "priority", `{"service_tier":"priority","model":"m"}`},
		{`{}`, "priority", `{"service_tier":"priority"}`},
		{` { } `, "priority", ` {"service_tier":"priority" } `},
		{`{"model":"m","service_tier":"ultrafast"}`, "priority", `{"service_tier":"priority","model":"m"}`},
		{`{"model":"m","service_tier":"priority"}`, "priority", `{"model":"m","service_tier":"priority"}`},
		{`{"model":"m","service_tier":"priority"}`, "", `{"model":"m"}`},
		{`{"model":"m","service_tier":""}`, "", `{"model":"m"}`},
		{`{"model":"m"}`, "", `{"model":"m"}`},
		{`{"model":"m","metadata":{"service_tier":"flex"}}`, "", `{"model":"m","metadata":{"service_tier":"flex"}}`},
		{`not json`, "priority", `not json`},
	} {
		if got := string(withServiceTier([]byte(c.in), c.tier)); got != c.want {
			t.Errorf("withServiceTier(%s, %q) = %s, want %s", c.in, c.tier, got, c.want)
		}
	}
}
