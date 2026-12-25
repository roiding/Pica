package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/testenv"
)

// twoFakeCoAccounts signs in two fakeco accounts, work@example.com first
// and me@example.com second, served by one fake usage vendor.
func twoFakeCoAccounts(t *testing.T, serve http.HandlerFunc) {
	t.Helper()
	bun := testenv.Bun(t)
	claudeHome(t)
	t.Setenv("MAGPIE_BUN", bun)
	t.Cleanup(plugin.Settle)
	srv := httptest.NewServer(serve)
	t.Cleanup(srv.Close)
	t.Setenv("FAKE_USAGE", srv.URL)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	abs, _ := filepath.Abs("../plugin/testdata/fake/index.js")
	if _, err := plugin.Add(ctx, abs); err != nil {
		t.Fatal(err)
	}
	var rows []savedLogin
	for _, user := range []string{"work@example.com", "me@example.com"} {
		key, err := plugin.Import(ctx, "fakeco", map[string]any{
			"type": "oauth", "refresh": "r-" + user, "access": "a", "expires": 9e15, "accountId": user,
		})
		if err != nil {
			t.Fatal(err)
		}
		rows = append(rows, savedLogin{Agent: "plugin:fakeco", User: user, Home: key, On: true})
	}
	saveLogins(t, rows...)
	if _, err := plugin.Providers(ctx); err != nil {
		t.Fatal(err)
	}
	loginUsageCache.Lock()
	loginUsageCache.m, loginUsageCache.pending = nil, nil
	loginUsageCache.Unlock()
	ForgetKeptCardsForTest()
	plugin.ForgetLoads()
	t.Cleanup(func() {
		loginUsageCache.Lock()
		loginUsageCache.m, loginUsageCache.pending = nil, nil
		loginUsageCache.Unlock()
		ForgetKeptCardsForTest()
		plugin.ForgetLoads()
	})
}

func TestLoginUsageEachAccount(t *testing.T) {
	home := signIn(t)
	rememberLogins(true)
	codexSignIn(t, home, "work@example.com", "r-work")
	rememberLogins(true)
	loginUsageCache.Lock()
	loginUsageCache.m = nil
	loginUsageCache.Unlock()
	used := map[string]float64{"acct-1": 12, "acct-work@example.com": 97}
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/backend-api/wham/usage" {
			w.WriteHeader(404)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"plan_type": "pro", "rate_limit": map[string]any{
			"primary_window": map[string]any{"used_percent": used[r.Header.Get("chatgpt-account-id")], "limit_window_seconds": 18000}}})
	}))
	defer fake.Close()
	old := CodexBase
	CodexBase = fake.URL + "/backend-api/codex"
	t.Cleanup(func() { CodexBase = old })

	u := LoginUsage(context.Background(), "codex")
	if len(u) != 2 || u["me@example.com"].Windows[0].Used != 12 || u["work@example.com"].Windows[0].Used != 97 || u["work@example.com"].Windows[0].Name != "5 hours" {
		t.Fatalf("usage %+v", u)
	}
	if len(LoginUsage(context.Background(), "opencode")) != 0 {
		t.Fatal("usage for an agent without accounts")
	}
}

// An uncached account is fetched in a goroutine while the next account
// comes from the cache. Both results must be added to the same map safely.
func TestLoginUsageMixedCache(t *testing.T) {
	home := signIn(t)
	rememberLogins(true)
	codexSignIn(t, home, "work@example.com", "r-work")
	rememberLogins(true)
	ls := Logins("codex")
	if len(ls) != 2 {
		t.Fatalf("logins: %+v", ls)
	}
	// Cache the last account in the order LoginUsage reads them: its map
	// write must follow the go statement for the uncached account.
	fetched, cached := ls[0].User, ls[len(ls)-1].User
	accountIDs := map[string]string{"me@example.com": "acct-1", "work@example.com": "acct-work@example.com"}

	loginUsageCache.Lock()
	oldCache := loginUsageCache.m
	loginUsageCache.m = map[string]loginUsageEntry{
		"codex/" + strings.ToLower(cached): {at: time.Now(), q: SubscriptionQuota{Provider: "codex",
			Windows: []QuotaWindow{{Name: "5 hours", Used: 97}}}},
	}
	loginUsageCache.Unlock()
	t.Cleanup(func() {
		loginUsageCache.Lock()
		loginUsageCache.m = oldCache
		loginUsageCache.Unlock()
	})

	var hits atomic.Int32
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.Path != "/backend-api/wham/usage" || r.Header.Get("chatgpt-account-id") != accountIDs[fetched] {
			t.Errorf("unexpected usage request: %s, account %q", r.URL.Path, r.Header.Get("chatgpt-account-id"))
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"plan_type": "pro", "rate_limit": map[string]any{
			"primary_window": map[string]any{"used_percent": 12, "limit_window_seconds": 18000}}})
	}))
	defer fake.Close()
	old := CodexBase
	CodexBase = fake.URL + "/backend-api/codex"
	t.Cleanup(func() { CodexBase = old })

	for i := range 2 { // the fetched account is cached on the second read
		u := LoginUsage(context.Background(), "codex")
		if len(u) != 2 {
			t.Fatalf("read %d: usage for %d accounts, want 2", i, len(u))
		}
		for user, want := range map[string]float64{fetched: 12, cached: 97} {
			q := u[user]
			if q.Error != "" || len(q.Windows) != 1 || q.Windows[0].Used != want {
				t.Fatalf("read %d: %s usage %+v, want %v%%", i, user, q, want)
			}
		}
		if got := hits.Load(); got != 1 {
			t.Fatalf("read %d: %d requests, want only the uncached account fetched once", i, got)
		}
	}
}

// With several accounts, the usage page has a card for each, the one the
// agent is signed in to first.
func TestSubscriptionUsageEachAccount(t *testing.T) {
	used := map[string]float64{"me@example.com": 12, "work@example.com": 97}
	twoFakeCoAccounts(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"plan":"Fake Pro","windows":[{"name":"5 hours","used":%v,"span":18000}]}`, used[r.Header.Get("X-Fake-Account")])
	})

	if err := SwitchLogin("fakeco", "work@example.com"); err != nil {
		t.Fatal(err)
	}
	var cards []SubscriptionQuota
	for _, q := range fetchSubscriptionUsage(t.Context()) {
		if q.Provider == "fakeco" {
			cards = append(cards, q)
		}
	}
	if len(cards) != 2 || cards[0].User != "work@example.com" || cards[1].User != "me@example.com" {
		t.Fatalf("cards in active account order: %+v", cards)
	}
	for _, q := range cards {
		if q.Name != "FakeCo" || len(q.Windows) != 1 || q.Windows[0].Used != used[q.User] {
			t.Fatalf("card for %s: %+v", q.User, q)
		}
	}
}

// fakeCoCards are the Usage page's FakeCo cards, by account.
func fakeCoCards() map[string]SubscriptionQuota {
	out := map[string]SubscriptionQuota{}
	for _, q := range fetchSubscriptionUsage(context.Background()) {
		if q.Provider == "fakeco" {
			out[q.User] = q
		}
	}
	return out
}

// An account's row and its card on the Usage page show one reading:
// whichever is read first, the other is told it within the minute, and
// the vendor is asked once — not twice, a moment apart, two numbers.
func TestLoginUsageSharedWithUsagePage(t *testing.T) {
	var mu sync.Mutex
	asked := map[string]int{}
	var n atomic.Int32
	twoFakeCoAccounts(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		asked[r.Header.Get("X-Fake-Account")]++
		mu.Unlock()
		// each reading its own, so two are told apart
		fmt.Fprintf(w, `{"plan":"Fake Pro","windows":[{"name":"5 hours","used":%d,"span":18000}]}`, n.Add(1))
	})

	for _, pageFirst := range []bool{false, true} {
		loginUsageCache.Lock()
		loginUsageCache.m = nil
		loginUsageCache.Unlock()
		mu.Lock()
		clear(asked)
		mu.Unlock()
		var rows, cards map[string]SubscriptionQuota
		if pageFirst {
			cards = fakeCoCards()
			rows = LoginUsage(context.Background(), "fakeco")
		} else {
			rows = LoginUsage(context.Background(), "fakeco")
			cards = fakeCoCards()
		}
		if len(rows) != 2 || len(cards) != 2 {
			t.Fatalf("page first %v: rows %+v, cards %+v", pageFirst, rows, cards)
		}
		for user, c := range cards {
			r := rows[user]
			if c.Error != "" || r.Error != "" || len(c.Windows) != 1 || len(r.Windows) != 1 || c.Windows[0].Used != r.Windows[0].Used ||
				c.ReadAt == nil || r.ReadAt == nil || !c.ReadAt.Equal(*r.ReadAt) {
				t.Fatalf("page first %v: %s's card %+v, its row %+v", pageFirst, user, c, r)
			}
		}
		mu.Lock()
		if len(asked) != 2 || asked["me@example.com"] != 1 || asked["work@example.com"] != 1 {
			t.Errorf("page first %v: asked %v, want each account once", pageFirst, asked)
		}
		mu.Unlock()
	}
}

// An account being read is waited for, not asked for again: LoginUsage and
// the Usage page asking meanwhile have the one request's answer, which the
// caller that started it giving up doesn't cut short.
func TestLoginUsageReadOnceAtATime(t *testing.T) {
	var hits atomic.Int32
	hold := make(chan struct{})
	twoFakeCoAccounts(t, func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		select {
		case <-hold:
		case <-r.Context().Done():
		}
		fmt.Fprintf(w, `{"plan":"Fake Pro","windows":[{"name":"5 hours","used":%d,"span":18000}]}`, n)
	})
	var released atomic.Bool
	release := sync.OnceFunc(func() { released.Store(true); close(hold) })
	t.Cleanup(release)

	// the first to ask starts both accounts' readings, then gives up
	ctx, cancel := context.WithCancel(context.Background())
	gaveUp := make(chan map[string]SubscriptionQuota, 1)
	go func() { gaveUp <- LoginUsage(ctx, "fakeco") }()
	for deadline := time.Now().Add(5 * time.Second); hits.Load() < 2; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%d readings started, want 2", hits.Load())
		}
	}
	// the rest ask while those are out
	var wg sync.WaitGroup
	var early atomic.Int32
	rows := make([]map[string]SubscriptionQuota, 3)
	cards := make([]map[string]SubscriptionQuota, 3)
	for i := range 3 {
		wg.Add(2)
		go func() {
			defer wg.Done()
			rows[i] = LoginUsage(context.Background(), "fakeco")
			if !released.Load() {
				early.Add(1)
			}
		}()
		go func() {
			defer wg.Done()
			cards[i] = fakeCoCards()
			if !released.Load() {
				early.Add(1)
			}
		}()
	}
	cancel()
	select {
	case u := <-gaveUp:
		if len(u) != 2 || u["me@example.com"].Error == "" {
			t.Fatalf("given up on: %+v", u)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a caller that gave up still waited for the reading")
	}
	time.Sleep(100 * time.Millisecond) // the rest waiting for the readings
	release()
	wg.Wait()

	if got := hits.Load(); got != 2 {
		t.Fatalf("%d requests, want one an account", got)
	}
	if early.Load() != 0 {
		t.Fatalf("%d callers didn't wait for the reading", early.Load())
	}
	want := rows[0]
	if len(want) != 2 {
		t.Fatalf("usage %+v", want)
	}
	for user, q := range want {
		if q.Error != "" || len(q.Windows) != 1 || q.ReadAt == nil {
			t.Fatalf("%s: %+v (cut short with the caller that started it?)", user, q)
		}
		for i := range 3 {
			r, c := rows[i][user], cards[i][user]
			if len(r.Windows) != 1 || len(c.Windows) != 1 || r.Windows[0].Used != q.Windows[0].Used || c.Windows[0].Used != q.Windows[0].Used ||
				r.ReadAt == nil || c.ReadAt == nil || !r.ReadAt.Equal(*q.ReadAt) || !c.ReadAt.Equal(*q.ReadAt) {
				t.Fatalf("%s: row %+v, card %+v, want the one reading %+v", user, r, c, q)
			}
		}
	}
}
