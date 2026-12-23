package cli

import (
	"testing"
	"time"

	"github.com/yetone/magpie/internal/agent"
	"github.com/yetone/magpie/internal/provider"
)

// pica provider pool (plugins#349) sets a subscription's caps, Stop at
// the caps and Check usage near the cap from one command, and shows them;
// a bad value or an account the subscription hasn't changes nothing.
func TestPoolCmd(t *testing.T) {
	id := pluginAccountsNamed(t, "me@example.com", "spare@example.com").ID
	// --accounts saves the pool's order and syncs the agents' files behind
	// it (agent.SyncCatalogSoon), which run settles and a test calling
	// providerCmd has to: that sync wrote stash.json into the config folder
	// as it was being removed (#5243)
	t.Cleanup(agent.SyncCatalogSettled)

	if err := providerCmd([]string{"provider", "pool", id}); err != nil {
		t.Fatal(err)
	}
	if p, err := provider.Find(id); err != nil {
		t.Fatal(err)
	} else if p.CapStop || p.CapCareful {
		t.Fatalf("on by default: stop %v careful %v", p.CapStop, p.CapCareful)
	}
	if err := providerCmd([]string{"provider", "pool", id, "--cap", "85%", "--stop=on", "--careful", "on"}); err != nil {
		t.Fatal(err)
	}
	p, err := provider.Find(id)
	if err != nil {
		t.Fatal(err)
	}
	if c := provider.AccountCapOf(id, "me@example.com"); c != 85 || !p.CapStop || !p.CapCareful {
		t.Fatalf("cap %v stop %v careful %v", c, p.CapStop, p.CapCareful)
	}
	for _, bad := range [][]string{
		{"provider", "pool", id, "--stop", "maybe"},
		{"provider", "pool", id, "--cap", "150"},
		{"provider", "pool", id, "--accounts", "nobody@example.com", "--careful", "off"},
		{"provider", "pool", id, "--careful"},
		{"provider", "pool", id, "--fast", "on"},
		{"provider", "pool", id, "--for", "7d"},
		{"provider", "pool", id, "--accounts", "me@example.com", "--for", "soon"},
		{"provider", "pool"},
	} {
		if err := providerCmd(bad); err == nil {
			t.Fatalf("%v taken", bad)
		}
	}
	if p, err = provider.Find(id); err != nil {
		t.Fatal(err)
	}
	if c := provider.AccountCapOf(id, "me@example.com"); c != 85 || !p.CapStop || !p.CapCareful {
		t.Fatalf("a refused command changed it: cap %v stop %v careful %v", c, p.CapStop, p.CapCareful)
	}
	if err := providerCmd([]string{"provider", "pool", id, "--accounts", "Me@Example.com", "--cap", "off", "--stop", "off"}); err != nil {
		t.Fatal(err)
	}
	if p, err = provider.Find(id); err != nil {
		t.Fatal(err)
	}
	if c := provider.AccountCapOf(id, "me@example.com"); c != 0 || p.CapStop || !p.CapCareful {
		t.Fatalf("cap %v stop %v careful %v", c, p.CapStop, p.CapCareful)
	}
}

// --for stops the accounts --accounts leaves out for a while (infiniter
// on Discord), and the pool says until when.
func TestPoolCmdOffFor(t *testing.T) {
	id := pluginAccountsNamed(t, "me@example.com", "spent@example.com").ID
	t.Cleanup(agent.SyncCatalogSettled)

	before := time.Now()
	if err := providerCmd([]string{"provider", "pool", id, "--accounts", "me@example.com", "--for", "7d"}); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, l := range provider.Logins(id) {
		if l.User != "spent@example.com" {
			continue
		}
		found = true
		want := before.Add(7 * 24 * time.Hour).Truncate(time.Second)
		if l.On || l.OffUntil == nil || l.OffUntil.Before(want) || l.OffUntil.After(time.Now().Add(7*24*time.Hour)) {
			t.Fatalf("spent@: %+v until %v", l, l.OffUntil)
		}
	}
	if !found {
		t.Fatalf("no spent@ in %+v", provider.Logins(id))
	}
}

func TestParseOffFor(t *testing.T) {
	for in, want := range map[string]time.Duration{"1h": time.Hour, "1d": 24 * time.Hour, "7D": 7 * 24 * time.Hour, " 30d ": 30 * 24 * time.Hour, "90m": 90 * time.Minute} {
		if got, err := parseOffFor(in, poolUsage); err != nil || got != want {
			t.Errorf("%q: %v %v, want %v", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "0d", "-1h", "d", "soon", "1.5d"} {
		if _, err := parseOffFor(bad, poolUsage); err == nil {
			t.Errorf("%q taken", bad)
		}
	}
}
