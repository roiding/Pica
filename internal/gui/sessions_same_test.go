package gui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/sessions"
	"github.com/yetone/magpie/internal/usage"
)

// The Sessions tab asks for its list and stats every 15 s. An ask that
// says the tag of the answer it has gets no body while the answer is the
// same; a gateway call makes them again and the list sends a delta.
func TestSessionsSentOnceWhileTheSame(t *testing.T) {
	sandboxHome(t)
	sessions.Reset()
	usage.ForgetGatewaySessions()
	forgetStats()
	t.Cleanup(func() { sessions.Reset(); usage.ForgetGatewaySessions(); forgetStats() })

	mux := http.NewServeMux()
	sessionRoutes(mux, folderOnly{})
	get := func(path, had string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", path, nil)
		if had != "" {
			r.Header.Set("X-Magpie-Had", had)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
		return w
	}
	for _, path := range []string{"/api/sessions", "/api/sessions/stats?days=0"} {
		first := get(path, "")
		tag := first.Header().Get("X-Magpie-Tag")
		if tag == "" || first.Body.Len() == 0 || first.Header().Get("X-Magpie-Same") != "" {
			t.Fatalf("%s: the first answer has tag %q and %d bytes, same %q", path, tag, first.Body.Len(), first.Header().Get("X-Magpie-Same"))
		}
		again := get(path, tag)
		if again.Header().Get("X-Magpie-Same") != "1" || again.Body.Len() != 0 || again.Header().Get("X-Magpie-Tag") != tag {
			t.Errorf("%s: asked with the answer's own tag, got same %q, %d bytes, tag %q", path, again.Header().Get("X-Magpie-Same"), again.Body.Len(), again.Header().Get("X-Magpie-Tag"))
		}
		if other := get(path, "0123"); other.Header().Get("X-Magpie-Same") != "" || other.Body.String() != first.Body.String() {
			t.Errorf("%s: asked with another tag, got same %q and %d bytes, want the whole answer", path, other.Header().Get("X-Magpie-Same"), other.Body.Len())
		}
	}

	usage.Append(usage.Record{Time: time.Now().Add(-time.Minute), Agent: "opencode", Session: "gw-1", Provider: "fake", Model: "m", Input: 10, Output: 2, Status: 200})
	tags := map[string]string{}
	bodies := map[string]string{}
	for _, path := range []string{"/api/sessions", "/api/sessions/stats?days=0"} {
		w := get(path, "")
		tags[path], bodies[path] = w.Header().Get("X-Magpie-Tag"), w.Body.String()
	}
	usage.Append(usage.Record{Time: time.Now(), Agent: "opencode", Session: "gw-2", Provider: "fake", Model: "m", Input: 10, Output: 2, Status: 200})
	for path, had := range tags {
		w := get(path, had)
		if w.Header().Get("X-Magpie-Same") != "" || w.Body.Len() == 0 || w.Header().Get("X-Magpie-Tag") == had {
			t.Errorf("%s: after a gateway call, asked with the old tag, got same %q, %d bytes, tag %q", path, w.Header().Get("X-Magpie-Same"), w.Body.Len(), w.Header().Get("X-Magpie-Tag"))
		}
		whole := get(path, "")
		if path != "/api/sessions" {
			if w.Body.String() != whole.Body.String() {
				t.Errorf("%s: asked with the old tag, got %s, want the whole answer", path, w.Body)
			}
			continue
		}
		if w.Header().Get("X-Magpie-Delta") != "sessions" {
			t.Fatalf("the list after a gateway call: delta %q, want sessions", w.Header().Get("X-Magpie-Delta"))
		}
		var delta, old, want struct {
			Sessions []json.RawMessage `json:"sessions"`
			Terminal bool              `json:"terminal"`
			Dirs     []string          `json:"dirs"`
		}
		for _, b := range []struct {
			s  string
			to any
		}{{w.Body.String(), &delta}, {bodies[path], &old}, {whole.Body.String(), &want}} {
			if err := json.Unmarshal([]byte(b.s), b.to); err != nil {
				t.Fatal(err)
			}
		}
		if len(delta.Sessions) != 2 || string(delta.Sessions[1]) != "[0,1]" || !strings.Contains(string(delta.Sessions[0]), `"id":"gw-2"`) {
			t.Fatalf("the delta's list is %s, want the new row and [0,1]", w.Body)
		}
		var back []json.RawMessage
		for _, r := range delta.Sessions {
			var run []int
			if json.Unmarshal(r, &run) == nil {
				back = append(back, old.Sessions[run[0]:run[0]+run[1]]...)
				continue
			}
			back = append(back, r)
		}
		delta.Sessions = back
		got, _ := json.Marshal(delta)
		if wantB, _ := json.Marshal(want); string(got) != string(wantB) {
			t.Errorf("the delta read on the old list is %s, want %s", got, wantB)
		}
	}
}
