package gui

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/sessions"
	"github.com/yetone/magpie/internal/usage"
)

// An unchanged Sessions poll made every row, encoded and hashed the whole
// list again only to answer X-Magpie-Same. A gateway call makes the rows
// again; the page's own repeated ask does not.
func TestSessionsSameWithoutRows(t *testing.T) {
	sandboxHome(t)
	sessions.Reset()
	usage.ForgetGatewaySessions()
	forgetStats()
	t.Cleanup(func() { sessions.Reset(); usage.ForgetGatewaySessions(); forgetStats() })

	mux := http.NewServeMux()
	sessionRoutes(mux, folderOnly{})
	tag := ""
	poll := func(what string, wantSame bool) {
		t.Helper()
		r := httptest.NewRequest("GET", "/api/sessions", nil)
		r.Header.Set("X-Magpie-Had", tag)
		w := httptest.NewRecorder()
		rowed := listsRowed.Load()
		mux.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", what, w.Code, w.Body)
		}
		same, made := w.Header().Get("X-Magpie-Same") == "1", listsRowed.Load()-rowed
		if same != wantSame || wantSame && (made != 0 || w.Body.Len() != 0) || !wantSame && made != 1 {
			t.Fatalf("%s: same %v, rows made %d times, %d bytes; want same %v", what, same, made, w.Body.Len(), wantSame)
		}
		if got := w.Header().Get("X-Magpie-Tag"); got == "" || wantSame && got != tag {
			t.Fatalf("%s: tag %q, had %q", what, got, tag)
		}
		tag = w.Header().Get("X-Magpie-Tag")
	}
	poll("the first ask", false)
	for range 3 {
		poll("an unchanged poll", true)
	}

	usage.Append(usage.Record{Time: time.Now(), Agent: "opencode", Session: "gw-only", Provider: "fake", Model: "m", Status: 200})
	poll("after a gateway call", false)
	poll("the poll after it", true)

	tag = "0123"
	poll("an ask with another tag", false)
}
