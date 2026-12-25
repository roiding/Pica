package gui

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/testenv"
	"github.com/yetone/magpie/internal/usage"
)

func TestQuotaHistoryHoldsRequiresCompletedRange(t *testing.T) {
	sandboxHome(t)
	now := holdUsageClock(t, time.Date(2026, 10, 14, 12, 0, 0, 0, time.UTC))
	mux := http.NewServeMux()
	usageRoutes(mux, folderOnly{})
	base := "/api/usage/quotas/history/holds?provider=codex&user=sample%40example.com"
	for _, query := range []string{"", "&from=bad&to=bad", "&from=2026-10-08T00:00:00Z&to=2026-10-07T00:00:00Z", "&from=2026-10-08T00:00:00Z&to=2026-10-15T00:00:00Z"} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", base+query, nil))
		if w.Code != http.StatusBadRequest {
			t.Errorf("invalid range %q: %d %s", query, w.Code, w.Body)
		}
	}
	w := httptest.NewRecorder()
	path := base + "&from=" + now.Add(-7*24*time.Hour).Format(time.RFC3339) + "&to=" + now.Add(-time.Hour).Format(time.RFC3339)
	mux.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
	var cards []provider.SubscriptionQuota
	if err := json.Unmarshal(w.Body.Bytes(), &cards); w.Code != 200 || err != nil || len(cards) != 0 {
		t.Fatalf("unknown history: %d %s (%v)", w.Code, w.Body, err)
	}
}

func TestQuotaHistoryHoldsReadsLocalSnapshot(t *testing.T) {
	home := sandboxHome(t)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	now := holdUsageClock(t, time.Date(2026, 10, 14, 12, 0, 0, 0, time.UTC))
	write := func(path string, data any) {
		t.Helper()
		b, err := json.Marshal(data)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(path, b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("MAGPIE_BUN", testenv.Bun(t))
	t.Cleanup(plugin.Settle)
	abs, err := filepath.Abs(filepath.Join("..", "plugin", "testdata", "fake", "index.js"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if _, err := plugin.Add(ctx, abs); err != nil {
		t.Fatal(err)
	}
	const user = "a@fake"
	key, err := plugin.Import(ctx, "fakeco", map[string]any{
		"type": "oauth", "refresh": "r-a@fake", "access": "a", "expires": 9e15, "accountId": user,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := plugin.Providers(ctx); err != nil {
		t.Fatal(err)
	}
	loginPath := filepath.Join(filepath.Dir(provider.Path()), "logins.json")
	write(loginPath, []map[string]any{{"agent": "plugin:fakeco", "user": user, "home": key, "on": true}})
	provider.ForgetAccounts()
	t.Cleanup(provider.ForgetAccounts)
	if err := os.MkdirAll(filepath.Join(home, ".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	from, to := now.Add(-8*24*time.Hour), now.Add(-24*time.Hour)
	at := to.Add(-time.Hour)
	write(filepath.Join(filepath.Dir(provider.Path()), "quota-history.json"), map[string]map[string][]provider.QuotaPoint{"fakeco|" + user: {"7 days": {{At: at, Left: 60, Start: &from, ResetsAt: &to}}}})
	future := now.Add(3 * 24 * time.Hour)
	write(filepath.Join(filepath.Dir(provider.Path()), "quotas.json"), map[string]any{
		"fakeco/" + user: map[string]any{
			"at":    now,
			"quota": provider.SubscriptionQuota{Provider: "fakeco", User: user, ReadAt: &now, Windows: []provider.QuotaWindow{{Name: "7 days", Used: 1, ResetsAt: &future}}},
			"spans": []map[string]any{{"span": int64(7 * 24 * time.Hour)}},
		},
	})
	provider.ForgetKeptCardsForTest()
	t.Cleanup(provider.ForgetKeptCardsForTest)
	catalog.Reset()
	t.Cleanup(catalog.Reset)
	write(catalog.CachePath(), map[string]any{"openai": map[string]any{"id": "openai", "models": map[string]any{"gpt-5.5": map[string]any{"id": "gpt-5.5", "cost": map[string]any{"input": 1.25, "output": 10}}}}})
	for _, r := range []usage.Record{{Time: from.Add(-time.Hour), Input: 1}, {Time: at.Add(-time.Hour), Input: 1000, Output: 200}} {
		r.Provider = "fakeco"
		r.ProviderAccount = user
		r.Model = "gpt-5.5"
		r.Status = 200
		usage.Append(r)
	}
	mux := http.NewServeMux()
	usageRoutes(mux, folderOnly{})
	w := httptest.NewRecorder()
	path := "/api/usage/quotas/history/holds?provider=fakeco&user=" + user + "&from=" + from.Format(time.RFC3339) + "&to=" + to.Format(time.RFC3339)
	mux.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
	var cards []provider.SubscriptionQuota
	if err := json.Unmarshal(w.Body.Bytes(), &cards); w.Code != 200 || err != nil || len(cards) != 1 {
		t.Fatalf("historical API: %d %s (%v)", w.Code, w.Body, err)
	}
	h := cards[0].Windows[0].Holds
	if h == nil || h.Tokens != 3000 || h.Used != 40 {
		t.Fatalf("historical estimate: %+v, want 3000 at 40%%", h)
	}
}
