package gateway

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
	"github.com/yetone/magpie/internal/usage"
)

// JackyFill on X: Codex → magpie1 → (Remote magpie) → magpie2 → a ChatGPT
// account, Fast on in magpie2 alone (here its gateway key's tier).
// magpie1's log said "default", the ChatGPT backend's word in the body
// that tells nothing, and nothing of the priority magpie2 sent. It now
// records what magpie2 sent its vendor, and the served tier unknown, as
// magpie2 does; a request magpie2 sends at none says none.
func TestRemoteMagpieTierRecorded(t *testing.T) {
	t.Setenv("FAKE_TIERS", "1")
	var mu sync.Mutex
	var tiers []string
	pid := besideFake(t, "tiered", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var q struct {
			Tier string `json:"service_tier"`
		}
		json.Unmarshal(b, &q)
		mu.Lock()
		tiers = append(tiers, q.Tier)
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, sse(
			`data: {"type":"response.created","response":{"id":"r1","model":"fake-1","service_tier":"auto"}}`,
			`data: {"type":"response.output_text.delta","delta":"pong"}`,
			`data: {"type":"response.completed","response":{"id":"r1","service_tier":"default","usage":{"input_tokens":7,"output_tokens":1}}}`))
	}))
	old := provider.CodexBase
	provider.CodexBase = "https://tiered/backend-api/codex"
	t.Cleanup(func() { provider.CodexBase = old })
	cfg := settings.Load()
	cfg.LAN = true
	if err := settings.Save(cfg); err != nil {
		t.Fatal(err)
	}
	secret, err := access.Update("add-key", access.Change{Name: "Remote"})
	if err != nil {
		t.Fatal(err)
	}
	keys, _ := access.List()
	var keyID string
	for _, k := range keys {
		if k.Name == "Remote" {
			keyID = k.ID
		}
	}

	s := New()
	h := s.Handler()
	there := httptest.NewServer(h)
	t.Cleanup(there.Close)
	id, err := provider.Add(provider.Provider{ID: "office", Name: "Office", Key: secret, Preset: provider.RemoteMagpiePreset, Chat: strings.TrimPrefix(there.URL, "http://")})
	if err != nil {
		t.Fatal(err)
	}
	office, err := provider.Find(id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := office.Fetch(context.Background()); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct{ set, want string }{{"fast", "priority"}, {"standard", ""}} {
		if _, err := access.Update("tier-key", access.Change{Key: keyID, ServiceTier: c.set}); err != nil {
			t.Fatal(err)
		}
		model := id + "/" + pid + "/fake-1"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("POST", "/v1/responses", strings.NewReader(`{"model":"`+model+`","stream":true,"input":"ping"}`)))
		if rec.Code != 200 {
			t.Fatalf("%s: %d %s", c.set, rec.Code, rec.Body)
		}
		mu.Lock()
		got := append([]string(nil), tiers...)
		mu.Unlock()
		if len(got) == 0 || got[len(got)-1] != c.want {
			t.Fatalf("%s: backend asked %v, want %q", c.set, got, c.want)
		}
		var here *usage.Record
		recs := usage.Load(time.Time{})
		for i := len(recs) - 1; i >= 0; i-- {
			if recs[i].Provider == id {
				here = &recs[i]
				break
			}
		}
		if here == nil {
			t.Fatalf("%s: no record of the request here: %+v", c.set, recs)
		}
		if here.TierSent != c.want || here.TierServed != "" {
			t.Errorf("%s: recorded here sent %q served %q, want sent %q served unknown", c.set, here.TierSent, here.TierServed, c.want)
		}
		s.trace.mu.Lock()
		var tr *Route
		for _, r := range s.trace.routes {
			if r.Model == model {
				tr = r
			}
		}
		var try Try
		if tr != nil && len(tr.Tries) > 0 {
			try = tr.Tries[len(tr.Tries)-1]
		}
		s.trace.mu.Unlock()
		if tr == nil || try.Tier != c.want || try.TierServed != "" {
			t.Errorf("%s: route's try %+v, want tier %q", c.set, try, c.want)
		}
	}
}
