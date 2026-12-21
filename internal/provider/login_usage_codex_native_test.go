package provider

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/settings"
)

// Codex's native usage card reads the account Codex is signed in to, not
// only plugin accounts: LoginUsage lists that saved sign-in, and
// Allowances sees its reading. Accounts and All still serve plugin-backed
// providers; usageLogins is the one discovery path that adds Codex's native
// sign-in. Account discovery off is a privacy boundary: this native read
// also stops.
func TestLoginUsageIncludesCodexNativeSignIn(t *testing.T) {
	signIn(t) // ~/.codex is signed in to me@example.com
	rememberLogins(true)
	resetLoginUsage(t)
	plugin.UseCached(nil)
	t.Cleanup(func() { plugin.UseCached(nil) })
	clearLastAllowanceCaches(t)
	var asked []string
	var mu sync.Mutex
	t.Cleanup(func() { LoginUsageVia(nil) })
	LoginUsageVia(func(_ context.Context, agent string) map[string]SubscriptionQuota {
		mu.Lock()
		asked = append(asked, agent)
		mu.Unlock()
		if agent != "codex" {
			return nil
		}
		reset := time.Now().Add(time.Hour)
		return map[string]SubscriptionQuota{"me@example.com": {
			Provider: "codex", User: "me@example.com",
			Windows: []QuotaWindow{{Name: "5 hours", Used: 37, Span: 5 * time.Hour, ResetsAt: &reset}},
		}}
	})

	logins, ok := usageLogins("codex")
	if !ok || len(logins) != 1 || logins[0].User != "me@example.com" || logins[0].Agent != "codex" {
		t.Fatalf("usageLogins(codex) = %+v, %v", logins, ok)
	}
	if q := LoginUsage(context.Background(), "codex")["me@example.com"]; len(q.Windows) != 1 || q.Windows[0].Used != 37 {
		t.Fatalf("Codex's native reading = %+v", q)
	}
	if a, ok := Allowances("codex")["me@example.com"]; !ok || len(a) == 0 || a[0].Used != 37 {
		t.Fatalf("Codex's native allowance = %+v, %v", a, ok)
	}
	mu.Lock()
	askedCodex := slices.Contains(asked, "codex")
	mu.Unlock()
	if !askedCodex {
		t.Fatalf("usage did not ask codex")
	}
}

func TestLoginUsageCodexNativeOffWithDiscovery(t *testing.T) {
	signIn(t)
	rememberLogins(true)
	resetLoginUsage(t)
	plugin.UseCached(nil)
	t.Cleanup(func() { plugin.UseCached(nil) })
	clearLastAllowanceCaches(t)
	t.Cleanup(func() { LoginUsageVia(nil) })
	LoginUsageVia(func(_ context.Context, agent string) map[string]SubscriptionQuota {
		if agent == "codex" {
			t.Fatal("Codex was asked with account discovery off")
		}
		return nil
	})
	if err := settings.Save(settings.Settings{NoAccountDiscovery: true}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := settings.Save(settings.Settings{}); err != nil {
			t.Error(err)
		}
	})

	if logins, ok := usageLogins("codex"); ok || len(logins) != 0 {
		t.Fatalf("usageLogins(codex) with discovery off = %+v, %v", logins, ok)
	}
	if q := LoginUsage(context.Background(), "codex"); len(q) != 0 {
		t.Fatalf("LoginUsage(codex) with discovery off = %+v", q)
	}
	if a := Allowances("codex"); len(a) != 0 {
		t.Fatalf("Allowances(codex) with discovery off = %+v", a)
	}
}
