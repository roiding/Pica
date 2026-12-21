package gui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/sessions"
	"github.com/yetone/magpie/internal/usage"
)

// Usage › Sessions lists only the sessions the range's stats name
// (renderSessions' st.keys). A gateway session's first call is in
// /api/sessions at once, so the stats asked beside it name it too: the
// gateway-only stats never wait for a background read of client history.
func TestStatsNameANewGatewaySessionAtOnce(t *testing.T) {
	sandboxHome(t)
	sessions.Reset()
	forgetStats()
	t.Cleanup(func() { sessions.Reset(); forgetStats() })
	mux := http.NewServeMux()
	sessionRoutes(mux, folderOnly{})
	ask := func(path, had string) (*httptest.ResponseRecorder, []string) {
		t.Helper()
		r := httptest.NewRequest("GET", path, nil)
		if had != "" {
			r.Header.Set("X-Magpie-Had", had)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
		if w.Header().Get("X-Magpie-Same") == "1" {
			return w, nil
		}
		var v struct {
			Keys     []string `json:"keys"`
			Sessions []struct{ Agent, ID string }
		}
		if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
			t.Fatalf("%s: %v %s", path, err, w.Body)
		}
		keys := v.Keys
		for _, s := range v.Sessions {
			keys = append(keys, s.Agent+":"+s.ID)
		}
		return w, keys
	}
	call := func(session string) {
		usage.Append(usage.Record{Time: time.Now(), Agent: "opencode", Session: session, Provider: "fake", Model: "m", Input: 50, Output: 5, Status: 200})
	}

	call("first")
	for _, days := range []string{"0", "7"} {
		if _, keys := ask("/api/sessions/stats?days="+days, ""); !slices.Contains(keys, "opencode:first") {
			t.Fatalf("days=%s: the first session isn't named: %v", days, keys)
		}
	}
	w, _ := ask("/api/sessions/stats?days=0", "")
	tag := w.Header().Get("X-Magpie-Tag")

	call("second")
	if _, keys := ask("/api/sessions", ""); !slices.Contains(keys, "opencode:second") {
		t.Fatalf("the list doesn't have the new session: %v", keys)
	}
	w, keys := ask("/api/sessions/stats?days=0", tag)
	if w.Header().Get("X-Magpie-Same") == "1" || !slices.Contains(keys, "opencode:second") || !slices.Contains(keys, "opencode:first") {
		t.Fatalf("asked after the new session's call: same %q, keys %v", w.Header().Get("X-Magpie-Same"), keys)
	}
	if _, keys := ask("/api/sessions/stats?days=7", ""); !slices.Contains(keys, "opencode:second") {
		t.Fatalf("days=7 asked after the new session's call: %v", keys)
	}

	call("third")
	if _, keys := ask("/api/sessions/stats?days=0", ""); !slices.Contains(keys, "opencode:third") {
		t.Fatalf("asked after a new call: %v", keys)
	}

	_, gen := statsForGen(0)
	w, _ = ask("/api/sessions/stats?days=0", "")
	tag = w.Header().Get("X-Magpie-Tag")
	if _, again := statsForGen(0); again != gen {
		t.Errorf("with no call written, gen %d went to %d", gen, again)
	}
	if w, _ := ask("/api/sessions/stats?days=0", tag); w.Header().Get("X-Magpie-Same") != "1" {
		t.Errorf("with no call written, asked with its own tag: same %q", w.Header().Get("X-Magpie-Same"))
	}
}
