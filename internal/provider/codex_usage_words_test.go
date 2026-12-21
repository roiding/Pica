package provider

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// realCodexUsage is /wham/usage's answer for a Pro account on 2026-11-02,
// with email and ids taken out and reset credits at 0. It is kept as the
// literal reply shape the Codex native usage reader must still parse.
const realCodexUsage = `{"plan_type": "pro", "rate_limit": {"allowed": true, "limit_reached": false, "primary_window": {"used_percent": 0, "limit_window_seconds": 604800, "reset_after_seconds": 155647, "reset_at": 1793774287}, "secondary_window": null}, "code_review_rate_limit": null, "additional_rate_limits": null, "model_usage": {"gpt-6-astra": {"available": true, "available_at": null, "credits_would_enable": false}}, "credits": {"has_credits": true, "unlimited": false, "overage_limit_reached": false, "balance": "62500.0000000000", "approx_local_messages": [15625, 81250], "approx_cloud_messages": [2500, 15625]}, "spend_control": {"reached": false, "individual_limit": null}, "rate_limit_reached_type": null, "promo": null, "rate_limit_reset_credits": {"available_count": 0, "applicable_available_count": 0}}`

const cloudflareChallengePage = `<!DOCTYPE html><html lang="en-US"><head><title>Just a moment...</title><meta http-equiv="Content-Type" content="text/html; charset=UTF-8"></head><body><div class="main-wrapper" role="main"><div class="main-content"><noscript>Enable JavaScript and cookies to continue</noscript></div></div></body></html>`

func codexUsageServing(t *testing.T, code int, body string) {
	t.Helper()
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/backend-api/wham/usage" {
			w.WriteHeader(404)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if strings.HasPrefix(body, "<") {
			w.Header().Set("Content-Type", "text/html; charset=UTF-8")
		}
		w.WriteHeader(code)
		w.Write([]byte(body))
	}))
	t.Cleanup(fake.Close)
	old := CodexBase
	CodexBase = fake.URL + "/backend-api/codex"
	t.Cleanup(func() { CodexBase = old })
}

// The narrow Codex native usage reader says why a read failed in words the
// card can tell apart, and still parses the backend's real reply.
func TestCodexUsageSaysWhy(t *testing.T) {
	isolate(t)
	for _, c := range []struct {
		name, body, want string
		code             int
		passing          bool
	}{
		{"cloudflare", cloudflareChallengePage, "ChatGPT's Cloudflare check turned the usage read away (HTTP 403 Forbidden)", 403, false},
		{"401 parse", `{"detail":"Could not parse your authentication token. Please try signing in again."}`, "ChatGPT answered the usage read with HTTP 401 Unauthorized: Could not parse your authentication token. Please try signing in again.", 401, false},
		{"429", `{"detail":"Too many requests"}`, "ChatGPT answered the usage read with HTTP 429 Too Many Requests: Too many requests", 429, true},
		{"502 empty", ``, "ChatGPT answered the usage read with HTTP 502 Bad Gateway", 502, true},
		{"cut short", realCodexUsage[:300], "ChatGPT's usage reply isn't one magpie reads: unexpected end of JSON input", 200, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			codexUsageServing(t, c.code, c.body)
			_, _, _, _, _, err := codexWindows(context.Background(), "tok", "acct")
			if err == nil || !strings.HasPrefix(err.Error(), c.want) {
				t.Fatalf("said %v, want it to begin %q", err, c.want)
			}
			if got := passing.MatchString(err.Error()); got != c.passing {
				t.Fatalf("passing %v, want %v: %q", got, c.passing, err)
			}
			var se *accountStatusError
			if c.code != 200 && (!errors.As(err, &se) || se.status != c.code) {
				t.Fatalf("the vendor's answer isn't under %q", err)
			}
		})
	}

	t.Run("the real answer reads", func(t *testing.T) {
		codexUsageServing(t, 200, realCodexUsage)
		plan, ws, _, credits, held, err := codexWindows(context.Background(), "tok", "acct")
		if err != nil || plan != "pro" || len(ws) != 1 || ws[0].Used != 0 || credits != "62500 credits" || held {
			t.Fatalf("plan %q windows %+v credits %q held %v err %v", plan, ws, credits, held, err)
		}
	})
}
