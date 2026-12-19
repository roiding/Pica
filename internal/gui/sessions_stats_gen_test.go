package gui

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/sessions"
	"github.com/yetone/magpie/internal/usage"
)

// A stats read again behind that finds the same stats keeps their gen, so
// the page's next ask with its tag is answered the same without the stats
// encoded again; stats that changed are sent whole, whatever tag was kept
// for the old ones.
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
	kept := func() (uint64, bool) {
		statsMemo.Lock()
		defer statsMemo.Unlock()
		k := statsMemo.m[0]
		return k.gen, k.busy
	}
	age := func() {
		statsMemo.Lock()
		statsMemo.m[0].at = time.Now().Add(-time.Minute)
		statsMemo.Unlock()
	}
	settled := func() uint64 {
		for range 500 {
			if gen, busy := kept(); !busy {
				return gen
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("the read behind never ended")
		return 0
	}

	first := get("")
	tag := first.Header().Get("X-Magpie-Tag")
	gen := settled()
	age()
	if w := get(tag); w.Header().Get("X-Magpie-Same") != "1" {
		t.Fatalf("asked with its own tag: same %q", w.Header().Get("X-Magpie-Same"))
	}
	if got := settled(); got != gen {
		t.Errorf("read again behind with nothing changed, gen %d, want %d kept", got, gen)
	}
	if w := get(tag); w.Header().Get("X-Magpie-Same") != "1" || w.Header().Get("X-Magpie-Tag") != tag {
		t.Errorf("after the read behind, asked with its own tag: same %q, tag %q", w.Header().Get("X-Magpie-Same"), w.Header().Get("X-Magpie-Tag"))
	}

	usage.Append(usage.Record{Time: time.Now(), Agent: "opencode", Session: "two", Provider: "fake", Model: "m", Input: 20, Output: 4, Status: 200})
	age()
	get(tag)
	if got := settled(); got == gen {
		t.Fatalf("a gateway call read behind kept gen %d", got)
	}
	w := get(tag)
	if w.Header().Get("X-Magpie-Same") != "" || w.Body.Len() == 0 || w.Header().Get("X-Magpie-Tag") == tag {
		t.Errorf("after the stats changed, asked with the old tag: same %q, %d bytes, tag %q", w.Header().Get("X-Magpie-Same"), w.Body.Len(), w.Header().Get("X-Magpie-Tag"))
	}
}
