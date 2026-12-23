package provider

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/settings"
)

const lastAllowanceAgent = "lastco"
const lastAllowanceLogin = "plugin:lastco"
const lastAllowanceID = "lastco"

// lastAllowanceFixture is an active plugin account whose usage can be
// read, as the accounts routing asks for are now served. The stand-in
// keeps the test off the plugin host and the network.
func lastAllowanceFixture(t *testing.T) {
	t.Helper()
	isolate(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	const spec = "@magpie-community/opencode-lastco-auth@1.2.3"
	writeFile(t, filepath.Join(settings.Dir(), "plugins.json"), map[string]any{
		"plugins": []map[string]any{{"spec": spec}},
	})
	plugin.UseCached([]plugin.Provider{{
		ID: lastAllowanceID, Name: "LastCo", Spec: spec,
		Usage: true, SignedIn: true,
		Accounts: []plugin.Account{{Key: "lastco", Type: "oauth", AccountID: "a@last"}},
	}})
	t.Cleanup(func() { plugin.UseCached(nil) })
	writePluginAuth(t, map[string]any{"lastco": map[string]any{
		"type": "oauth", "refresh": "r-last", "access": "a-last", "expires": 9e15,
	}})
	saveLogins(t, savedLogin{Agent: lastAllowanceLogin, User: "a@last", Home: "lastco", On: true})
}

func clearLastAllowanceCaches(t *testing.T) {
	t.Helper()
	usedCache.Lock()
	usedCache.m, usedCache.at, usedCache.loading = map[string]map[string]Allowance{}, map[string]time.Time{}, map[string]chan struct{}{}
	usedCache.stale, usedCache.renewed, usedCache.seen = nil, nil, nil
	usedCache.Unlock()
	lastQuotas.Lock()
	lastQuotas.m, lastQuotas.loaded = nil, false
	lastQuotas.Unlock()
	t.Cleanup(func() {
		usedCache.Lock()
		usedCache.m, usedCache.at, usedCache.loading = map[string]map[string]Allowance{}, map[string]time.Time{}, map[string]chan struct{}{}
		usedCache.stale, usedCache.renewed, usedCache.seen = nil, nil, nil
		usedCache.Unlock()
		lastQuotas.Lock()
		lastQuotas.m, lastQuotas.loaded = nil, false
		lastQuotas.Unlock()
	})
}

func lastAllowanceQuota(used float64) map[string]SubscriptionQuota {
	resets := time.Now().Add(3 * time.Hour)
	return map[string]SubscriptionQuota{
		"a@last": {Provider: lastAllowanceAgent, Windows: []QuotaWindow{
			{Name: "5 hours", Used: used, Span: 5 * time.Hour, ResetsAt: &resets},
		}},
	}
}

// While the first reading of the accounts' allowances since Pica started
// is still out, routing goes by what each said last, kept on disk — not by
// none, which counts every account unused and put the first in order
// first, until the reading came back and put the other first again
// (vincentzhang on Discord: a restart moved a session to the first
// account, the next back to the second, and its prompt cache was lost).
func TestAllowancesBeforeFirstReading(t *testing.T) {
	lastAllowanceFixture(t)
	clearLastAllowanceCaches(t)
	var mu sync.Mutex
	reading := lastAllowanceQuota(12)
	LoginUsageVia(func(context.Context, string) map[string]SubscriptionQuota {
		mu.Lock()
		defer mu.Unlock()
		return reading
	})
	t.Cleanup(func() { LoginUsageVia(nil) })
	oldWait := firstWait
	firstWait = 50 * time.Millisecond
	t.Cleanup(func() { firstWait = oldWait })
	var done chan struct{}
	t.Cleanup(func() {
		if done != nil {
			<-done
		}
	})

	// read once, as before the restart: kept on disk
	if u := LoginUsage(context.Background(), lastAllowanceAgent); len(u) != 1 {
		t.Fatalf("usage %+v", u)
	}
	keepLast(SubscriptionQuota{Provider: lastAllowanceAgent, Windows: lastAllowanceQuota(12)["a@last"].Windows}, "a@last")
	// a restart, and the vendor slow to say this time
	clear := func() {
		usedCache.Lock()
		usedCache.m, usedCache.at, usedCache.loading = map[string]map[string]Allowance{}, map[string]time.Time{}, map[string]chan struct{}{}
		usedCache.stale, usedCache.renewed, usedCache.seen = nil, nil, nil
		usedCache.Unlock()
	}
	clear()
	hold, entered := make(chan struct{}), make(chan struct{})
	LoginUsageVia(func(context.Context, string) map[string]SubscriptionQuota {
		close(entered)
		<-hold
		return map[string]SubscriptionQuota{}
	})
	t.Cleanup(func() { close(hold) })
	a := Allowances(lastAllowanceAgent)
	usedCache.Lock()
	done = usedCache.loading["lastco"]
	usedCache.Unlock()
	<-entered
	if got, _ := a["a@last"].For("fake-1", time.Now()); got != 12 {
		t.Fatalf("a@last before the first reading: used %v, want the last 12 (%+v)", got, a)
	}
}

// Under Unwaited, the first ask answers from what was last known without
// waiting firstWait for the vendor: each agent's model list asks whether a
// model sees images, and each first ask held Pica's start for firstWait.
func TestUnwaitedAllowancesDontWait(t *testing.T) {
	lastAllowanceFixture(t)
	clearLastAllowanceCaches(t)
	reading := lastAllowanceQuota(12)
	LoginUsageVia(func(context.Context, string) map[string]SubscriptionQuota {
		return reading
	})
	t.Cleanup(func() { LoginUsageVia(nil) })
	oldWait := firstWait
	firstWait = time.Minute
	t.Cleanup(func() { firstWait = oldWait })
	var done chan struct{}
	t.Cleanup(func() {
		if done != nil {
			<-done
		}
	})

	if u := LoginUsage(context.Background(), lastAllowanceAgent); len(u) != 1 {
		t.Fatalf("usage %+v", u)
	}
	keepLast(SubscriptionQuota{Provider: lastAllowanceAgent, Windows: reading["a@last"].Windows}, "a@last")
	usedCache.Lock()
	usedCache.m, usedCache.at, usedCache.loading = map[string]map[string]Allowance{}, map[string]time.Time{}, map[string]chan struct{}{}
	usedCache.stale, usedCache.renewed, usedCache.seen = nil, nil, nil
	usedCache.Unlock()
	hold, entered := make(chan struct{}), make(chan struct{})
	LoginUsageVia(func(context.Context, string) map[string]SubscriptionQuota {
		close(entered)
		<-hold
		return map[string]SubscriptionQuota{}
	})
	t.Cleanup(func() { close(hold) })
	release := Unwaited()
	began := time.Now()
	a := Allowances(lastAllowanceAgent)
	took := time.Since(began)
	release()
	release() // a second release changes nothing
	usedCache.Lock()
	done = usedCache.loading["lastco"]
	usedCache.Unlock()
	<-entered
	if took > 10*time.Second {
		t.Fatalf("Allowances under Unwaited took %v", took)
	}
	if got, _ := a["a@last"].For("fake-1", time.Now()); got != 12 {
		t.Fatalf("under Unwaited: used %v, want the last 12 (%+v)", got, a)
	}
	if n := unwaited.Load(); n != 0 {
		t.Fatalf("unwaited left at %d after release", n)
	}
}
