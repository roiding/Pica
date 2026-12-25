package provider

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/filelock"
)

// anotherMagpieRefreshing holds lock as another magpie mid-refresh would
// (a restart handing the gateway over runs two at once, xuanwo on X),
// runs refresh, gives it the time it takes to get past an in-process
// lock, then has the other magpie's refresh land and let go. What
// refresh returned.
func anotherMagpieRefreshing[T any](t *testing.T, lock string, refresh func() T, lands func()) T {
	t.Helper()
	unlock, held := filelock.Lock(lock, time.Second)
	if !held {
		t.Fatal("the lock wasn't to be had")
	}
	got := make(chan T, 1)
	go func() { got <- refresh() }()
	select {
	case v := <-got: // refreshed alongside the other magpie
		unlock()
		return v
	case <-time.After(300 * time.Millisecond):
	}
	lands()
	unlock()
	select {
	case v := <-got:
		return v
	case <-time.After(15 * time.Second):
		t.Fatal("never refreshed")
	}
	panic("unreachable")
}

// A Codex sign-in another magpie is refreshing is waited for, and its
// rotated tokens used, rather than refreshed again with the refresh token
// it spent.
func TestCodexRefreshWaitsForAnotherMagpie(t *testing.T) {
	isolate(t)
	var refreshes atomic.Int32
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		refreshes.Add(1)
		json.NewEncoder(w).Encode(map[string]any{
			"access_token":  fakeJWT(map[string]any{"exp": float64(time.Now().Add(time.Hour).Unix())}),
			"refresh_token": "r-reused"})
	}))
	t.Cleanup(fake.Close)
	old := codexTokenURL
	codexTokenURL = fake.URL
	t.Cleanup(func() { codexTokenURL = old })

	path, _ := dueCodexAuth(t)
	theirs := fakeJWT(map[string]any{"exp": float64(time.Now().Add(time.Hour).Unix()), "by": "the other magpie"})
	type answer struct {
		tok string
		err error
	}
	got := anotherMagpieRefreshing(t, loginsPath()+".codex.lock", func() answer {
		tok, _, err := codexToken(context.Background(), filepath.Dir(path))
		return answer{tok, err}
	}, func() {
		writeFile(t, path, map[string]any{"tokens": map[string]any{
			"access_token": theirs, "refresh_token": "r-rotated", "account_id": "acct-1"}})
	})
	if got.err != nil || got.tok != theirs || refreshes.Load() != 0 {
		t.Fatalf("refreshed %d times beside another magpie: %q, %v", refreshes.Load(), got.tok, got.err)
	}
}
