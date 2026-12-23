package provider

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/settings"
)

// cardOf is the card cs has of provider and user, nil when none.
func cardOf(cs []SubscriptionQuota, provider, user string) *SubscriptionQuota {
	for i := range cs {
		if cs[i].Provider == provider && cs[i].User == user {
			return &cs[i]
		}
	}
	return nil
}

// #1313 (jorben): a magpie serving only other magpies has nobody on its
// Usage page, while its Codex accounts' usage is read all the time behind
// the requests (the account switching, CodexUsedUp). What another magpie
// is told of its cards (CachedCards) is that reading, not "nothing read";
// after a restart, before anything is read again, it is the reading kept
// on disk, dated. Telling it asks nobody.
func TestCachedCardsTellBackgroundReadings(t *testing.T) {
	const id = "cards-bg"
	cardFixture(t, id, "Cards Background", "me@example.com")
	var asked atomic.Int32
	t.Cleanup(func() { LoginUsageVia(nil) })
	LoginUsageVia(func(_ context.Context, agent string) map[string]SubscriptionQuota {
		if agent != "plugin:"+id {
			t.Errorf("the background read asked %q, want %q", agent, "plugin:"+id)
			return map[string]SubscriptionQuota{}
		}
		asked.Add(1)
		return map[string]SubscriptionQuota{"me@example.com": cardQuota(id, 37)}
	})
	forget := func() {
		loginUsageCache.Lock()
		loginUsageCache.m = nil
		loginUsageCache.Unlock()
		subscriptionUsageCache.Lock()
		subscriptionUsageCache.data, subscriptionUsageCache.at = nil, time.Time{}
		subscriptionUsageCache.Unlock()
		ForgetKeptCardsForTest()
	}
	forget()
	t.Cleanup(forget)

	if q := cardOf(CachedCards(time.Now()), id, "me@example.com"); q != nil {
		t.Fatalf("a card before anything was read: %+v", q)
	}
	LoginUsage(context.Background(), "plugin:"+id)
	used := func(q *SubscriptionQuota) float64 {
		if q == nil || len(q.Windows) == 0 {
			return -1
		}
		return q.Windows[0].Used
	}
	q := cardOf(CachedCards(time.Now()), id, "me@example.com")
	if used(q) != 37 || q.Name != "Cards Background" || q.Kind != "subscription" || q.AsOf != nil || q.Error != "" {
		t.Fatalf("after the background read: %+v", q)
	}
	// restarted: nothing read yet, the reading kept on disk, dated
	loginUsageCache.Lock()
	loginUsageCache.m = nil
	loginUsageCache.Unlock()
	ForgetKeptCardsForTest()
	q = cardOf(CachedCards(time.Now()), id, "me@example.com")
	if used(q) != 37 || q.AsOf == nil || q.Name != "Cards Background" {
		t.Fatalf("after a restart: %+v", q)
	}
	if n := asked.Load(); n != 1 {
		t.Fatalf("the plugin asked %d times, want 1 (the background read)", n)
	}
}

// The page's card stands when it was read after the background's reading.
func TestCachedCardsKeepALaterPageRead(t *testing.T) {
	const id = "cards-seq"
	cardFixture(t, id, "Cards Sequence", "me@example.com")
	t.Cleanup(func() {
		loginUsageCache.Lock()
		loginUsageCache.m = nil
		loginUsageCache.Unlock()
		subscriptionUsageCache.Lock()
		subscriptionUsageCache.data = nil
		subscriptionUsageCache.Unlock()
		ForgetKeptCardsForTest()
	})
	loginUsageCache.Lock()
	loginUsageCache.m = map[string]loginUsageEntry{"plugin:" + id + "/me@example.com": {at: time.Now(),
		read: SubscriptionQuota{Provider: id, User: "me@example.com", Windows: []QuotaWindow{{Name: "5h", Used: 10}}, readSeq: 5}}}
	loginUsageCache.Unlock()
	subscriptionUsageCache.Lock()
	subscriptionUsageCache.data = []SubscriptionQuota{{Provider: id, Name: "Cards Sequence", User: "me@example.com",
		Windows: []QuotaWindow{{Name: "5h", Used: 20}}, readSeq: 6}}
	subscriptionUsageCache.Unlock()
	if q := cardOf(CachedCards(time.Now()), id, "me@example.com"); q == nil || q.Windows[0].Used != 20 {
		t.Fatalf("the later page read: %+v", q)
	}
	subscriptionUsageCache.Lock()
	subscriptionUsageCache.data[0].readSeq = 4
	subscriptionUsageCache.Unlock()
	if q := cardOf(CachedCards(time.Now()), id, "me@example.com"); q == nil || q.Windows[0].Used != 10 || q.Name != "Cards Sequence" {
		t.Fatalf("the later background read: %+v", q)
	}
}

// cardFixture is a plugin-backed account whose cached card is told to
// another magpie through CachedCards.
func cardFixture(t *testing.T, id, name, user string) {
	t.Helper()
	isolate(t)
	forget := func() {
		loginUsageCache.Lock()
		loginUsageCache.m = nil
		loginUsageCache.Unlock()
		subscriptionUsageCache.Lock()
		subscriptionUsageCache.data, subscriptionUsageCache.at = nil, time.Time{}
		subscriptionUsageCache.Unlock()
		ForgetKeptCardsForTest()
	}
	forget()
	t.Cleanup(forget)
	agent := "plugin:" + id
	writePluginAuth(t, map[string]any{id: map[string]any{
		"type": "oauth", "refresh": "r-" + id, "access": "a-" + id, "expires": 9e15, "email": user,
	}})
	plugin.UseCached([]plugin.Provider{{
		ID: id, Name: name, Spec: "@magpie-community/opencode-" + id + "-auth@1.0.0",
		Usage: true, SignedIn: true,
		Accounts: []plugin.Account{{Key: id, Type: "oauth", AccountID: user}},
	}})
	writeFile(t, filepath.Join(settings.Dir(), "plugins.json"), map[string]any{
		"plugins": []map[string]any{{"spec": "@magpie-community/opencode-" + id + "-auth@1.0.0"}},
	})
	t.Cleanup(func() { plugin.UseCached(nil) })
	saveLogins(t, savedLogin{Agent: agent, User: user, Home: id, On: true})
}

func cardQuota(agent string, used float64) SubscriptionQuota {
	reset := time.Now().Add(time.Hour)
	return SubscriptionQuota{Provider: agent, User: "me@example.com", Windows: []QuotaWindow{
		{Name: "5 hours", Used: used, Span: 5 * time.Hour, ResetsAt: &reset},
		{Name: "Weekly", Used: used / 3, Span: 7 * 24 * time.Hour, ResetsAt: &reset},
	}}
}

// Two keys of one provider given the same name are two cards: each is
// read and kept by its key (keyTag), and another magpie is told both
// after a restart, as the Usage page shows two. cardKeys answered a map
// keyed by the name, so of one name it held the last key alone, and the
// first key's reading was told as nobody's.
func TestCachedCardsKeepBothKeysOfOneName(t *testing.T) {
	keyLimitsHome(t)
	p := Provider{ID: "relay", Name: "Relay", Chat: "https://relay.example/v1", Responses: "https://relay.example/v1",
		Key: "sk-one-key", KeyName: "main", Keys: []KeyAccount{{Key: "sk-two-key", Name: "main"}}}
	if err := Save(p); err != nil {
		t.Fatal(err)
	}
	// what the Usage page read of each key, kept for the restart (keepLast,
	// as KeyBalances keeps a card: by the key, under the name it showed)
	for i, key := range []string{"sk-one-key", "sk-two-key"} {
		keepLast(SubscriptionQuota{Provider: "relay", Name: "Relay", User: "main",
			Balance: fmt.Sprintf("$%d.00", i+1)}, keyTag("balance", key))
	}
	forget := func() {
		planQuotaCache.Lock()
		planQuotaCache.data = nil
		planQuotaCache.Unlock()
		keyBalanceCache.Lock()
		keyBalanceCache.data = nil
		keyBalanceCache.Unlock()
	}
	forget()
	t.Cleanup(func() {
		forget()
		lastQuotas.Lock()
		lastQuotas.m, lastQuotas.loaded = nil, false
		lastQuotas.Unlock()
	})
	var got []string
	for _, q := range CachedCards(time.Now()) {
		if q.Provider == "relay" && q.Kind == "balance" {
			got = append(got, q.User+" "+q.Balance)
		}
	}
	if len(got) != 2 || got[0] != "main $1.00" || got[1] != "main $2.00" {
		t.Fatalf("both keys' kept readings, got %v", got)
	}
}

// The sibling for keys: routing reads a sub2api key's windows behind the
// requests (KeyAllowance); another magpie is told them on the key's card,
// one made for it when the Usage page never read it.
func TestCachedCardsTellKeyReadings(t *testing.T) {
	keyLimitsHome(t)
	week := time.Now().Add(72 * time.Hour).Truncate(time.Second)
	srv, asked := sub2apiServer(t, func() ([]byte, int) { return weekUsed(t, "720", week), 200 })
	p := sub2apiKey(t, srv)
	if err := Save(p); err != nil {
		t.Fatal(err)
	}
	if q := cardOf(CachedCards(time.Now()), p.ID, ""); q != nil {
		t.Fatalf("a card before anything was read: %+v", q)
	}
	waitAllowance(t, p, func(Allowance) bool { return true })
	q := cardOf(CachedCards(time.Now()), p.ID, "")
	if q == nil || q.Kind != "balance" || len(q.Windows) != 2 || q.Windows[1].Name != "7 days" || q.Windows[1].Used != 90 || q.Name != "Sub2API" || q.ReadAt == nil {
		t.Fatalf("after routing's read: %+v", q)
	}
	if n := asked.Load(); n != 1 {
		t.Fatalf("sub2api asked %d times, want 1", n)
	}
}

// Routing's reading of each of two keys of one name goes on that key's
// own card, not both on the first card of the name.
func TestKeyReadingsReachBothCardsOfOneName(t *testing.T) {
	keyLimitsHome(t)
	p := Provider{ID: "sub2api", Name: "Sub2API", Chat: "https://relay.example/v1", Responses: "https://relay.example/v1",
		BalanceURL: "https://relay.example/v1/usage", Key: "sk-one-key", KeyName: "main", Keys: []KeyAccount{{Key: "sk-two-key", Name: "main"}}}
	now := time.Now()
	week := now.Add(72 * time.Hour)
	// what routing read of each key (readKeyAllowance)
	keyAllowances.Lock()
	if keyAllowances.m == nil {
		keyAllowances.m = map[string]*keyAllowance{}
	}
	for i, key := range []string{"sk-one-key", "sk-two-key"} {
		q := p
		q.Key = key
		keyAllowances.m[keyAllowanceID(q)] = &keyAllowance{read: keyReading{
			ws: []QuotaWindow{{Name: "7 days", Span: 7 * 24 * time.Hour, Used: float64(10 * (i + 1)), ResetsAt: &week}},
			at: now, seq: uint64(i + 1)}}
	}
	keyAllowances.Unlock()
	if !strings.HasPrefix(keyCardTag(p), "balance ") {
		t.Fatalf("not a balance card: %s", keyCardTag(p))
	}
	cards := []SubscriptionQuota{{Provider: "sub2api", User: "main"}, {Provider: "sub2api", User: "main"}}
	got := withKeyReadings(cards, []Provider{p}, "balance")
	if len(got) != 2 || len(got[0].Windows) != 1 || len(got[1].Windows) != 1 || got[0].Windows[0].Used != 10 || got[1].Windows[0].Used != 20 {
		t.Fatalf("each key's windows on its own card: %+v", got)
	}
}
