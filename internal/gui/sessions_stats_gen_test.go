package gui

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/sessions"
	"github.com/yetone/magpie/internal/usage"
)

// A stats read recomputes the same stats from the gateway ledger without
// moving their gen, so the page's next ask with its tag is answered the
// same without the stats encoded again; stats that changed are sent whole,
// whatever tag was kept for the old ones.
func TestStatsTagKeptWhileTheSame(t *testing.T) {
	sandboxHome(t)
	sessions.Reset()
	forgetStats()
	t.Cleanup(func() { sessions.Reset(); forgetStats() })

	usage.Append(usage.Record{Time: time.Now(), Agent: "opencode", Session: "one", Provider: "fake", Model: "m", Input: 10, Output: 2, Status: 200})
	mux := http.NewServeMux()
	sessionRoutes(mux, folderOnly{})
	get := func(had string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/api/sessions/stats?days=0", nil)
		if had != "" {
			r.Header.Set("X-Magpie-Had", had)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		return w
	}
	keptGen := func() uint64 {
		statsMemo.Lock()
		defer statsMemo.Unlock()
		return statsMemo.m[0].gen
	}
	age := func() {
		statsMemo.Lock()
		statsMemo.m[0].at = time.Now().Add(-time.Minute)
		statsMemo.Unlock()
	}

	first := get("")
	tag := first.Header().Get("X-Magpie-Tag")
	gen := keptGen()
	age()
	if w := get(tag); w.Header().Get("X-Magpie-Same") != "1" {
		t.Fatalf("asked with its own tag: same %q", w.Header().Get("X-Magpie-Same"))
	}
	if got := keptGen(); got != gen {
		t.Errorf("recomputed with nothing changed, gen %d, want %d kept", got, gen)
	}
	if w := get(tag); w.Header().Get("X-Magpie-Same") != "1" || w.Header().Get("X-Magpie-Tag") != tag {
		t.Errorf("after the recompute, asked with its own tag: same %q, tag %q", w.Header().Get("X-Magpie-Same"), w.Header().Get("X-Magpie-Tag"))
	}

	usage.Append(usage.Record{Time: time.Now(), Agent: "opencode", Session: "two", Provider: "fake", Model: "m", Input: 20, Output: 4, Status: 200})
	age()
	get(tag)
	if got := keptGen(); got == gen {
		t.Fatalf("a gateway call kept gen %d", got)
	}
	w := get(tag)
	if w.Header().Get("X-Magpie-Same") != "" || w.Body.Len() == 0 || w.Header().Get("X-Magpie-Tag") == tag {
		t.Errorf("after the stats changed, asked with the old tag: same %q, %d bytes, tag %q", w.Header().Get("X-Magpie-Same"), w.Body.Len(), w.Header().Get("X-Magpie-Tag"))
	}
}
