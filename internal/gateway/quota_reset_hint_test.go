package gateway

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tidwall/gjson"

	"github.com/yetone/magpie/internal/provider"
)

// The countdown is what Claude Code's API-token clients receive in the
// error text. It is the actual reset, not the capped Retry-After.
func checkQuotaResetHint(t *testing.T, rec *httptest.ResponseRecorder, reset time.Time) {
	t.Helper()
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	msg := gjson.Get(rec.Body.String(), "error.message").String()
	m := regexp.MustCompile(`\(reset after ([0-9hms]+)\)`).FindStringSubmatch(msg)
	if len(m) != 2 {
		t.Fatalf("no reset countdown in %q", msg)
	}
	d, err := time.ParseDuration(m[1])
	if err != nil || d < time.Until(reset)-2*time.Second || d > time.Until(reset)+2*time.Second {
		t.Fatalf("countdown %q, want about %v (err %v)", m[1], time.Until(reset), err)
	}
}

// Both initial failover and the next refusal must use the first eligible
// reset, not the last vendor's deadline or a guessed cooldown.
func TestQuotaResetHintPool(t *testing.T) {
	for _, tc := range []struct {
		name       string
		second     string
		known      bool
		wantStatus int
		path       string
		pass       bool
	}{
		{name: "both spent", second: "quota", known: true, wantStatus: 429},
		{name: "unknown reset", second: "unknown", wantStatus: 429},
		{name: "rate limit", second: "rate", wantStatus: 429},
		{name: "fallback answers", second: "ok", wantStatus: 200},
		{name: "chat protocol", second: "quota", wantStatus: 429, path: "/v1/chat/completions"},
		{name: "pass errors", second: "quota", wantStatus: 429, pass: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fresh(t)
			now := time.Now().Truncate(time.Second)
			first, later := now.Add(2*time.Hour), now.Add(3*time.Hour)
			var asked atomic.Int32
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.Copy(io.Discard, r.Body)
				asked.Add(1)
				w.Header().Set("Content-Type", "application/json")
				kind, reset := "quota", first
				if r.Header.Get("x-api-key") == "b-key" {
					kind, reset = tc.second, later
				}
				if kind == "ok" {
					io.WriteString(w, `{"id":"m1","type":"message","role":"assistant","model":"m","content":[{"type":"text","text":"hi"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`)
					return
				}
				msg := "you have reached your weekly usage limit"
				if kind == "rate" {
					msg = "Rate limited. Please try again later."
				}
				w.WriteHeader(429)
				if kind == "unknown" {
					fmt.Fprintf(w, `{"type":"error","error":{"type":"rate_limit_error","message":%q}}`, msg)
				} else {
					fmt.Fprintf(w, `{"type":"error","error":{"type":"rate_limit_error","message":%q,"resets_at":%d}}`, msg, reset.Unix())
				}
			}))
			t.Cleanup(up.Close)
			p := provider.Provider{ID: "mockquota", Name: "Mock quota", Key: "a-key", Keys: []provider.KeyAccount{{Key: "b-key"}}, Models: []string{"m"}, Anthropic: up.URL + "/v1", Routing: provider.Ordered, PassErrors: tc.pass}
			if err := provider.Save(p); err != nil {
				t.Fatal(err)
			}
			s := New()
			path := tc.path
			if path == "" {
				path = "/v1/messages"
			}
			post := func() *httptest.ResponseRecorder {
				rec := httptest.NewRecorder()
				s.Handler().ServeHTTP(rec, httptest.NewRequest("POST", path, strings.NewReader(`{"model":"mockquota/m","max_tokens":100,"messages":[{"role":"user","content":"hi"}]}`)))
				return rec
			}
			rec := post()
			if rec.Code != tc.wantStatus {
				t.Fatalf("status %d, want %d: %s", rec.Code, tc.wantStatus, rec.Body)
			}
			if tc.known {
				if got := asked.Load(); got != 2 {
					t.Fatalf("asked %d keys, want 2", got)
				}
				checkQuotaResetHint(t, rec, first)
				rec = post()
				checkQuotaResetHint(t, rec, first)
				if got := asked.Load(); got != 2 {
					t.Fatalf("asked %d keys on held response, want still 2", got)
				}
			} else if strings.Contains(rec.Body.String(), "(reset after ") {
				t.Fatalf("unexpected countdown: %s", rec.Body)
			}
		})
	}
}

func TestQuotaResetHintPreservesError(t *testing.T) {
	b := []byte(`{"type":"error","error":{"type":"rate_limit_error","message":"quota & limit","code":"spent"},"request_id":"req-1"}`)
	back := time.Now().Add(time.Hour)
	out := withQuotaResetHint(b, back)
	msg := gjson.GetBytes(out, "error.message").String()
	if !strings.HasPrefix(msg, "quota & limit"+magpieSays) || !strings.Contains(msg, "(reset after ") {
		t.Fatalf("message %q", msg)
	}
	if restored := setErrorField(out, "message", "quota & limit"); string(restored) != string(b) {
		t.Fatalf("other fields changed: %s", restored)
	}
	if twice := withQuotaResetHint(out, back); string(twice) != string(out) {
		t.Fatalf("duplicate hint: %s", twice)
	}
	if expired := withQuotaResetHint(b, time.Now().Add(-time.Second)); string(expired) != string(b) {
		t.Fatalf("expired hint: %s", expired)
	}
}
