package gui

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/sessions"
	"github.com/yetone/magpie/internal/usage"
)

// TestOverviewSummedOncePerStats: the Sessions page asks for the overview
// on every poll, and the same stats under the same filters are summed
// once; new stats, or another filter, are summed again.
func TestOverviewSummedOncePerStats(t *testing.T) {
	sandboxHome(t)
	forget := func() {
		sessions.Reset()
		usage.ForgetGatewaySessions()
		statsMemo.Lock()
		statsMemo.m = nil
		statsMemo.Unlock()
	}
	appendCall := func(id string, out int) {
		usage.Append(usage.Record{
			Time:     time.Now().Add(-time.Hour),
			Agent:    "opencode",
			Session:  id,
			Provider: "fake",
			Model:    "m",
			Input:    10,
			Output:   out,
			Status:   200,
		})
	}
	appendCall("one", 2)
	forget()
	t.Cleanup(forget)

	mux := http.NewServeMux()
	sessionRoutes(mux, folderOnly{})
	ask := func(q string) []byte {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/sessions/overview?"+q, nil))
		if w.Code != 200 {
			t.Fatalf("overview: %d %s", w.Code, w.Body)
		}
		return w.Body.Bytes()
	}
	made := overviewsMade.Load()
	first := ask("days=7")
	if again := ask("days=7"); !bytes.Equal(first, again) {
		t.Fatalf("the same stats answered differently:\n%s\n%s", first, again)
	}
	if n := overviewsMade.Load() - made; n != 1 {
		t.Fatalf("two asks of the same stats summed %d times, want 1", n)
	}
	ask("days=7&agent=codex")
	if n := overviewsMade.Load() - made; n != 2 {
		t.Fatalf("another filter summed %d times in all, want 2", n)
	}
	// the stats read again, with a second session: summed again, and
	// the answer says so
	appendCall("two", 5)
	forget()
	if next := ask("days=7"); bytes.Equal(first, next) {
		t.Fatalf("new stats answered with the old overview: %s", next)
	}
	if n := overviewsMade.Load() - made; n != 3 {
		t.Fatalf("new stats summed %d times in all, want 3", n)
	}
}
