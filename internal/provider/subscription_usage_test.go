package provider

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/testenv"
)

func TestCodexQuotaUsesProviderWindowDuration(t *testing.T) {
	for _, tt := range []struct {
		seconds int64
		want    string
	}{{5 * 60 * 60, "5 hours"}, {7 * 24 * 60 * 60, "7 days"}, {0, "Allowance"}} {
		if got := quotaDurationName(tt.seconds); got != tt.want {
			t.Errorf("quotaDurationName(%d) = %q, want %q", tt.seconds, got, tt.want)
		}
	}

	w := codexWindow{UsedPercent: 16, LimitWindowSecs: 7 * 24 * 60 * 60}
	if got := w.window(); got.Name != "7 days" || got.Used != 16 {
		t.Fatalf("Codex window = %+v", got)
	}
}

func TestCompactQuotaNumber(t *testing.T) {
	for _, tt := range []struct {
		in   float64
		want string
	}{{7, "7"}, {7.5, "7.5"}, {7.25, "7.25"}} {
		if got := compactNumber(tt.in); got != tt.want {
			t.Errorf("compactNumber(%v) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

// A stale copy comes back at once while it refreshes, and accounts removed
// from magpie in the meantime are left out of it.
func TestSubscriptionUsageServesStale(t *testing.T) {
	bun := testenv.Bun(t)
	claudeHome(t)
	t.Setenv("MAGPIE_BUN", bun)
	ForgetKeptCardsForTest()
	plugin.ForgetLoads()
	t.Cleanup(func() {
		plugin.Settle()
		ForgetKeptCardsForTest()
		plugin.ForgetLoads()
	})
	arrived, releaseCh := make(chan struct{}), make(chan struct{})
	var releaseOnce, arrivedOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseCh) }) }
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		arrivedOnce.Do(func() { close(arrived) })
		select {
		case <-releaseCh:
		case <-r.Context().Done():
			return
		}
		w.Write([]byte(`{"plan":"Fake Pro","windows":[{"name":"5 hours","used":37,"span":18000}]}`))
	}))
	t.Cleanup(func() { release(); srv.Close() })
	t.Setenv("FAKE_USAGE", srv.URL)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	abs, _ := filepath.Abs("../plugin/testdata/fake/index.js")
	if _, err := plugin.Add(ctx, abs); err != nil {
		t.Fatal(err)
	}
	key, err := plugin.Import(ctx, "fakeco", map[string]any{
		"type": "oauth", "refresh": "r-ok", "access": "a", "expires": 9e15, "accountId": "me@example.com",
	})
	if err != nil {
		t.Fatal(err)
	}
	saveLogins(t, savedLogin{Agent: "plugin:fakeco", User: "me@example.com", Home: key, On: true})
	if _, err := plugin.Providers(ctx); err != nil {
		t.Fatal(err)
	}
	if err := Save(Provider{ID: "gone", Name: "Gone", Chat: srv.URL, Off: true}); err != nil {
		t.Fatal(err)
	}

	c := &subscriptionUsageCache
	c.Lock()
	// all four fields the call reads: asked is part of the state this test
	// primes, not something to inherit from whatever ran before it
	c.at, c.asked, c.pending = time.Now().Add(-time.Hour), false, nil
	c.data = []SubscriptionQuota{{Provider: "fakeco", Name: "FakeCo"}, {Provider: "gone", Name: "Gone"}}
	c.Unlock()
	t.Cleanup(func() {
		release()
		for {
			c.Lock()
			p := c.pending
			if p == nil {
				c.data, c.at, c.asked = nil, time.Time{}, false
				c.Unlock()
				break
			}
			c.Unlock()
			<-p
		}
		loginUsageCache.Lock()
		loginUsageCache.m, loginUsageCache.pending = nil, nil
		loginUsageCache.Unlock()
	})
	// The deadline is only so a copy that did wait fails as a FAIL rather
	// than hanging the run: nothing here is measured against it.
	got := SubscriptionUsage(ctx)
	if len(got) != 1 || got[0].Provider != "fakeco" || len(got[0].Windows) != 0 {
		t.Fatalf("got %+v, want only stale fakeco: a copy that waited for the held refresh comes back with nothing", got)
	}
	if !SubscriptionUsageReading() {
		t.Fatal("the copy came back with no refresh in flight")
	}
	select {
	case <-arrived:
	case <-time.After(15 * time.Second):
		t.Fatal("a stale copy did not start a refresh")
	}
	got = SubscriptionUsage(ctx)
	if len(got) != 1 || got[0].Provider != "fakeco" || len(got[0].Windows) != 0 {
		t.Fatalf("second call while refresh in flight: got %+v, want stale fakeco", got)
	}
	if !SubscriptionUsageReading() {
		t.Fatal("second call saw no refresh in flight")
	}
	c.Lock()
	p := c.pending
	c.Unlock()
	if p == nil {
		t.Fatal("pending refresh cleared before release")
	}
	release()
	select {
	case <-p:
	case <-time.After(15 * time.Second):
		t.Fatal("refresh did not finish")
	}
	if SubscriptionUsageReading() {
		t.Fatal("refresh still in flight after done")
	}
	got = SubscriptionUsage(ctx)
	if len(got) != 1 || got[0].Provider != "fakeco" || got[0].Error != "" || len(got[0].Windows) != 1 || got[0].Windows[0].Used != 37 {
		t.Fatalf("after refresh landed: %+v, want fakeco at 37%%", got)
	}
	ForgetKeptCardsForTest()
	persisted, ok := lastReading("fakeco/me@example.com")
	if !ok || persisted.Error != "" || len(persisted.Windows) != 1 || persisted.Windows[0].Used != 37 {
		t.Fatalf("persisted reading: %+v (ok=%v), want 37%%", persisted, ok)
	}
}

func TestChosenWindows(t *testing.T) {
	ws := []QuotaWindow{{Name: "Gemini 3.8 Flash (High)", Model: "gemini-3.8-flash-high"}, {Name: "Gemini 3 Flash", Model: "gemini-3-flash"}, {Name: "Weekly"}}
	got := chosenWindows(ws, map[string]bool{"gemini-3.8-flash-high": true}, nil)
	if len(got) != 2 || got[0].Model != "gemini-3.8-flash-high" || got[1].Name != "Weekly" {
		t.Fatalf("got %+v", got)
	}
	// ids the quota names that none of the enabled ones match: keep them all
	if got := chosenWindows(ws[:2], map[string]bool{"gemini-pro-agent": true}, nil); len(got) != 2 {
		t.Fatalf("kept %d of 2", len(got))
	}
	// Antigravity's levels of a model enabled as one (#150): each level's
	// window is kept for the family picked, and only those
	ag := []QuotaWindow{{Model: "gemini-3.7-flash-high"}, {Model: "gemini-3.7-flash-low"}, {Model: "gemini-3.1-pro-high"},
		{Model: "claude-opus-4-6-thinking"}, {Model: "gemini-3.5-flash-lite"}}
	base := func(id string) string {
		if b, _, ok := antigravityBaseIn(antigravityListed, id); ok {
			return b
		}
		return id
	}
	got = chosenWindows(ag, map[string]bool{"gemini-3.7-flash": true, "claude-opus-4-6-thinking": true}, base)
	if len(got) != 3 || got[0].Model != "gemini-3.7-flash-high" || got[1].Model != "gemini-3.7-flash-low" || got[2].Model != "claude-opus-4-6-thinking" {
		t.Fatalf("antigravity: %+v", got)
	}
}
