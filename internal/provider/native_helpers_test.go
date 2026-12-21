package provider

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const (
	week              = 7 * 24 * time.Hour
	fiveHours         = 5 * time.Hour
	nativeExpiredBody = `{"error":{"message":"Provided authentication token is expired. Please try refreshing it.","type":null,"code":"token_expired","param":null},"status":401}`
)

func win(name string, span time.Duration, used float64, resets time.Time) QuotaWindow {
	w := QuotaWindow{Name: name, Used: used, Span: span}
	if !resets.IsZero() {
		w.ResetsAt = &resets
	}
	return w
}

func accessOnlyLogin(t *testing.T, user string) Login {
	t.Helper()
	for _, login := range Logins("codex") {
		if login.User == user {
			return login
		}
	}
	t.Fatalf("no saved account %s", user)
	return Login{}
}

func setSavedAccess(t *testing.T, user, token string) {
	t.Helper()
	err := editSideLogin("codex", user, func(logins []savedLogin, index int) ([]savedLogin, error) {
		var auth map[string]any
		if err := json.Unmarshal(logins[index].Auth, &auth); err != nil {
			return nil, err
		}
		auth["tokens"].(map[string]any)["access_token"] = token
		logins[index].Auth, _ = json.Marshal(auth)
		return logins, nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// nativeCodexProvider is the narrow native Codex account contract: it has
// the provider id and account fields the pricing/request paths need, but
// no built-in subscription provider row in providers.json.
func nativeCodexProvider(t *testing.T, user, plan string) Provider {
	t.Helper()
	acct := &Account{Agent: "codex", User: user, Plan: plan, Stream: true}
	acct.sign = codexSign(func(context.Context) (string, string, error) { return "tok", "acct-1", nil })
	return Provider{
		ID: "codex", Name: "ChatGPT", Icon: "codex-color", Responses: CodexBase,
		Website: "https://chatgpt.com/codex", Account: acct,
	}
}

// nativeCodexFixture saves a Codex sign-in in a test home and builds the
// provider from it. It keeps the plan/name/usage contracts covered without
// putting a built-in subscription account into All().
func nativeCodexFixture(t *testing.T) (string, Provider) {
	t.Helper()
	home := signIn(t)
	p, ok := codexAccount(home)
	if !ok {
		t.Fatal("the Codex sign-in isn't read")
	}
	return home, p
}

// claudeSpares is the retained Claude Code bridge fixture: one account is
// signed in and spent, two saved accounts are on, and /usage answers each
// directory. It protects the narrow native header/allowance behavior that
// still runs for Claude Code, not a built-in subscription provider.
func claudeSpares(t *testing.T, used map[string]string) (spares []string, ran func(dir string) int) {
	t.Helper()
	claudeThree(t)
	var text atomic.Value
	text.Store("Current session: 100% used")
	fakeClaudeUsage(t, &text, nil)
	forget := func() {
		lastQuotas.Lock()
		lastQuotas.m, lastQuotas.loaded = nil, false
		lastQuotas.Unlock()
		loginUsageCache.Lock()
		loginUsageCache.m = nil
		loginUsageCache.Unlock()
	}
	forget()
	t.Cleanup(forget)
	if err := SetSwitchOnly("claude", true); err != nil {
		t.Fatal(err)
	}
	for _, l := range Logins("claude") {
		if !l.Active {
			if err := SetLoginOn("claude", l.User, true); err != nil {
				t.Fatal(err)
			}
			spares = append(spares, l.User)
		}
	}
	if len(spares) != 2 {
		t.Fatalf("spares: %v", spares)
	}
	var mu sync.Mutex
	runs := map[string]int{}
	UsageClaudeVia(func(_ context.Context, dir string) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		runs[dir]++
		u, ok := used[dir]
		if !ok {
			return "", errors.New("Claude Code: network is unreachable")
		}
		if strings.HasPrefix(u, "Claude Code:") {
			return "", errors.New(u)
		}
		return "Current session: " + u + "% used · resets " + sessionReset(), nil
	})
	return spares, func(dir string) int { mu.Lock(); defer mu.Unlock(); return runs[dir] }
}

// keptReading plants an earlier Claude Code reading in quotas.json.
func keptReading(t *testing.T, user string, ago time.Duration) {
	t.Helper()
	at := time.Now().Add(-ago)
	r5, r7 := at.Add(2*time.Hour), at.Add(24*time.Hour)
	c := &lastQuotas
	c.Lock()
	defer c.Unlock()
	c.load()
	if c.m == nil {
		c.m = map[string]lastQuota{}
	}
	c.m["claude/"+strings.ToLower(user)] = lastQuota{At: at,
		Q:     SubscriptionQuota{Provider: "claude", User: user, Windows: []QuotaWindow{{Name: "5 hours", Used: 0, ResetsAt: &r5}, {Name: "7 days", Used: 10, ResetsAt: &r7}}},
		Spans: []lastWindow{{Span: 5 * time.Hour}, {Span: 7 * 24 * time.Hour}}}
}

// retryClaudeUsage moves the native reader's retry clock forward without
// waiting or changing what the fake Claude Code answers.
func retryClaudeUsage() {
	claudeUsage.Lock()
	defer claudeUsage.Unlock()
	for k, e := range claudeUsage.m {
		e.tried = time.Now().Add(-time.Minute)
		claudeUsage.m[k] = e
	}
}

// claudeUsageCards is the retained Claude Code header/usage-card fixture.
// It reads the narrow native /usage path, not a built-in subscription
// provider.
func claudeUsageCards(t *testing.T, text string, snapshot *lastQuota) (*atomic.Value, func() SubscriptionQuota) {
	t.Helper()
	home := claudeHome(t)
	claudeSignIn(t, home, time.Now().Add(time.Hour))
	writeFile(t, filepath.Join(home, ".claude.json"), map[string]any{
		"oauthAccount": map[string]any{"emailAddress": "a@example.com"},
	})
	rememberLogins(true)
	var out atomic.Value
	out.Store(text)
	fakeClaudeUsage(t, &out, nil)
	lastQuotas.Lock()
	lastQuotas.m, lastQuotas.loaded = nil, false
	lastQuotas.Unlock()
	loginUsageCache.Lock()
	loginUsageCache.m = nil
	loginUsageCache.Unlock()
	t.Cleanup(func() {
		lastQuotas.Lock()
		lastQuotas.m, lastQuotas.loaded = nil, false
		lastQuotas.Unlock()
		loginUsageCache.Lock()
		loginUsageCache.m = nil
		loginUsageCache.Unlock()
	})
	if snapshot != nil {
		user := snapshot.Q.User
		if user == "" {
			user = "a@example.com"
		}
		writeFile(t, lastQuotasPath(), map[string]lastQuota{snapshot.Q.Provider + "/" + strings.ToLower(user): *snapshot})
	}
	return &out, func() SubscriptionQuota {
		AskClaudeUsage()
		cards := LoginUsage(context.Background(), "claude")
		q, ok := cards["a@example.com"]
		if !ok {
			t.Fatalf("no card for the signed-in account: %+v", cards)
		}
		return q
	}
}

// codexExpiredFakes keeps the narrow Codex sign-in refresh/usage contract
// under a test-owned home and endpoints. It is not a built-in provider
// account fixture.
func codexExpiredFakes(t *testing.T, refused func(tok string) (int, string), refuseRefresh bool) (home string, refreshes func() []string, reads func() map[string]int) {
	t.Helper()
	home = signIn(t)
	resetRevoked()
	t.Cleanup(resetRevoked)
	rememberLogins(true)
	codexSignIn(t, home, "work@example.com", "r-work")
	rememberLogins(true)
	loginUsageCache.Lock()
	loginUsageCache.m = nil
	loginUsageCache.Unlock()

	var mu sync.Mutex
	var sent []string
	seen := map[string]int{}
	usage := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/backend-api/wham/usage" {
			w.WriteHeader(404)
			return
		}
		tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		mu.Lock()
		seen[r.Header.Get("chatgpt-account-id")+" "+tok]++
		mu.Unlock()
		if code, body := refused(tok); code != 0 {
			w.WriteHeader(code)
			w.Write([]byte(body))
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"plan_type": "team", "rate_limit": map[string]any{
			"primary_window": map[string]any{"used_percent": 12, "limit_window_seconds": 18000}}})
	}))
	t.Cleanup(usage.Close)
	refresh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		sent = append(sent, body["refresh_token"])
		mu.Unlock()
		if refuseRefresh {
			w.WriteHeader(400)
			w.Write([]byte(`{"error":"invalid_grant"}`))
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"access_token": "fresh-" + body["refresh_token"], "refresh_token": body["refresh_token"] + "-2"})
	}))
	t.Cleanup(refresh.Close)
	oldBase, oldURL := CodexBase, codexTokenURL
	CodexBase, codexTokenURL = usage.URL+"/backend-api/codex", refresh.URL
	t.Cleanup(func() { CodexBase, codexTokenURL = oldBase, oldURL })
	refreshes = func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), sent...)
	}
	reads = func() map[string]int {
		mu.Lock()
		defer mu.Unlock()
		out := map[string]int{}
		for k, v := range seen {
			out[k] = v
		}
		return out
	}
	return home, refreshes, reads
}

func staleExpired(tok string) (int, string) {
	if strings.HasPrefix(tok, "fresh-") {
		return 0, ""
	}
	return http.StatusUnauthorized, nativeExpiredBody
}

// heldUsage is a Codex native reading with no credits left, used by the
// known-value catalog path.
func heldUsage(t *testing.T) map[string]any {
	t.Helper()
	b, err := os.ReadFile("testdata/codex_usage_pro_credits.json")
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	if err := json.Unmarshal(b, &body); err != nil {
		t.Fatal(err)
	}
	cr := body["credits"].(map[string]any)
	cr["has_credits"], cr["balance"] = false, "0"
	return body
}

type fakeWarm struct {
	now  time.Time
	ws   map[string][]QuotaWindow
	errs map[string]error
	sent []string
}

func (f *fakeWarm) warmer(path string) codexWarmer {
	return codexWarmer{path: path, now: func() time.Time { return f.now },
		usage: func(context.Context) map[string]SubscriptionQuota {
			out := map[string]SubscriptionQuota{}
			for u, ws := range f.ws {
				out[u] = SubscriptionQuota{Provider: "codex", User: u, Windows: ws}
			}
			return out
		},
		send: func(_ context.Context, user string) error {
			f.sent = append(f.sent, user)
			return f.errs[user]
		}}
}

func (f *fakeWarm) run(t *testing.T, path, which string) []CodexWarm {
	t.Helper()
	return f.warmer(path).warmNow(context.Background(), which, nil)
}
