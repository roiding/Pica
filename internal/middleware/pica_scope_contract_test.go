package middleware

import (
	"encoding/json"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/gwmw"
	"github.com/yetone/magpie/internal/plugin"
)

// scopeEntry is a middleware installed with the options a GUI scope form
// writes back: only options, no separate scope setting beside it.
func scopeEntry(t *testing.T, src string, scope map[string]any) plugin.Entry {
	t.Helper()
	entry := file(t, src)
	entry.Options = map[string]any{"scope": scope}
	return entry
}

func runBody(t *testing.T) (*Run, func()) {
	t.Helper()
	r := Begin(info())
	if r == nil {
		t.Fatal("no middleware run")
	}
	return r, r.End
}

func TestPicaScopeMatchesKnownRequestDimensions(t *testing.T) {
	entry := scopeEntry(t, `export function onRequest(body) { body.matched = true; return body; }`,
		map[string]any{"agents": []any{"codex"}, "keys": []any{"k1"}, "protocols": []any{"chat"}})
	use(t, entry)
	for name, request := range map[string]Info{
		"matching":       {Agent: "codex", Key: "k1", Protocol: "chat"},
		"other client":   {Agent: "claude", Key: "k1", Protocol: "chat"},
		"other key":      {Agent: "codex", Key: "k2", Protocol: "chat"},
		"other protocol": {Agent: "codex", Key: "k1", Protocol: "anthropic"},
	} {
		t.Run(name, func(t *testing.T) {
			r := Begin(request)
			if r == nil {
				t.Fatal("no middleware run")
			}
			defer r.End()
			body, rejected := r.Request([]byte(`{}`))
			if rejected != nil {
				t.Fatalf("request rejected: %v", rejected)
			}
			if got := strings.Contains(string(body), `"matched":true`); got != (name == "matching") {
				t.Fatalf("request body = %s", body)
			}
		})
	}
}

// A provider/model scope cannot be judged before routing. Its onRequest
// waits for a candidate and then sees that candidate's provider and target;
// an empty target must not be mistaken for a match.
func TestPicaScopeDefersProviderRequest(t *testing.T) {
	entry := scopeEntry(t, `
export function onRequest(body, ctx) {
  body.provider = ctx.provider.id;
  body.hit = ctx.target.provider + "/" + ctx.target.model;
  body.legacy = ctx.target.Provider;
  body.legacyGroup = ctx.target.Group;
  body.legacyModel = ctx.target.Model;
  body.legacyAgent = ctx.target.Agent;
  body.legacyKey = ctx.target.Key;
  body.legacyProtocol = ctx.target.Protocol;
  body.legacyExtra = ctx.target.Extra;
  return body;
}`, map[string]any{"providers": []any{"art"}, "models": []any{"m1"}})
	use(t, entry)
	r, done := runBody(t)
	defer done()

	before, rejected := r.Request([]byte(`{"model":"asked"}`))
	if rejected != nil || strings.Contains(string(before), `"hit"`) {
		t.Fatalf("scoped onRequest ran before routing: %s %v", before, rejected)
	}
	in := gwmw.Target{Provider: "art", Group: "g", Model: "m1", Agent: "codex", Key: "k1", Protocol: "chat", Extra: map[string]any{"tier": float64(3)}}
	after, rejected := r.Candidate(before, gwmw.To{ID: "art", Model: "m1"}, in)
	if rejected != nil {
		t.Fatalf("candidate reject %+v", rejected)
	}
	for _, want := range []string{
		`"hit":"art/m1"`, `"provider":"art"`,
		`"legacy":"art"`, `"legacyGroup":"g"`, `"legacyModel":"m1"`,
		`"legacyAgent":"codex"`, `"legacyKey":"k1"`, `"legacyProtocol":"chat"`,
		`"legacyExtra":{"tier":3}`,
	} {
		if !strings.Contains(string(after), want) {
			t.Fatalf("candidate body %s lacks %s", after, want)
		}
	}
	other, rejected := r.Candidate(before, gwmw.To{ID: "other", Model: "m1"}, gwmw.Target{Provider: "other", Model: "m1"})
	if rejected != nil || strings.Contains(string(other), `"hit"`) || strings.Contains(string(other), `"provider"`) {
		t.Fatalf("scoped onRequest ran on another candidate: %s %v", other, rejected)
	}
}

// A candidate's onRequest can reject that request; the gateway needs the
// reject, not just a body, to answer the agent in its own API.
func TestPicaScopeCandidateReject(t *testing.T) {
	use(t, scopeEntry(t, `
export function onRequest(body, ctx) {
  if (ctx.target.provider === "art") ctx.reject(451, "held back");
  return body;
}`, map[string]any{"providers": []any{"art"}}))
	r, done := runBody(t)
	defer done()
	_, rejected := r.Candidate([]byte(`{}`), gwmw.To{ID: "art"}, gwmw.Target{Provider: "art"})
	if rejected == nil || rejected.Status != 451 || rejected.Message != "held back" {
		t.Fatalf("candidate reject %+v", rejected)
	}
	if _, rejected := r.Candidate([]byte(`{}`), gwmw.To{ID: "other"}, gwmw.Target{Provider: "other"}); rejected != nil {
		t.Fatalf("another candidate was rejected: %+v", rejected)
	}
}

// Scope filters every hook, not only onAttempt: onAccount and onProvider
// run only for a candidate matching the provider, agent, gateway key and
// protocol in scope.
func TestPicaScopeFiltersCandidateHooks(t *testing.T) {
	entry := scopeEntry(t, `
export function onAccount(account, ctx) { return {skip: true}; }
export function onProvider(body, ctx) { body.seen = ctx.provider.id; return body; }`, map[string]any{
		"providers": []any{"art"}, "agents": []any{"codex"}, "keys": []any{"k1"}, "protocols": []any{"chat"},
	})
	use(t, entry)
	r, done := runBody(t)
	defer done()
	target := gwmw.Target{Provider: "art", Agent: "codex", Key: "k1", Protocol: "chat"}
	acct := gwmw.Account{Agent: "codex", User: "u", Plan: "p", ID: "art", Model: "m1"}
	if skip, _ := r.Account(acct, target); !skip {
		t.Fatal("onAccount didn't skip in scope")
	}
	other := target
	other.Agent = "claude"
	if skip, _ := r.Account(acct, other); skip {
		t.Fatal("onAccount ran with the wrong client")
	}
	body := r.Tried([]byte(`{}`), gwmw.To{ID: "art", Model: "m1"}, target)
	if !strings.Contains(string(body), `"seen":"art"`) {
		t.Fatalf("onProvider didn't run in scope: %s", body)
	}
	body = r.Tried([]byte(`{}`), gwmw.To{ID: "art", Model: "m1"}, other)
	if strings.Contains(string(body), `"seen"`) {
		t.Fatalf("onProvider ran out of scope: %s", body)
	}
}

// Stream events and whole replies belong to the candidate that answered.
// Bind is called again on failover, so a previous candidate's hook isn't
// left in force for the reply that reaches the client.
func TestPicaScopeBindsResponseHooks(t *testing.T) {
	entry := scopeEntry(t, `
export const events = ["message"];
export function onEvent(ev) { ev.scoped = true; return ev; }
export function onResponse(body) { body.scoped = true; return body; }`,
		map[string]any{"providers": []any{"art"}, "protocols": []any{"chat"}})
	use(t, entry)
	r, done := runBody(t)
	defer done()

	// Like the gateway, wrap the writer before the candidate is bound, so
	// a writer that snapshots the target at Wrap time is caught.
	event := func(target gwmw.Target) string {
		rec := httptest.NewRecorder()
		w, finish := r.Wrap(rec)
		r.Bind(target)
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "event: message\ndata: {\"text\":\"plain\"}\n\n")
		finish()
		return rec.Body.String()
	}
	response := func(t *testing.T, target gwmw.Target) map[string]any {
		t.Helper()
		rec := httptest.NewRecorder()
		w, finish := r.Wrap(rec)
		r.Bind(target)
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"ok":true}`))
		finish()
		var got map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		return got
	}
	check := func(target gwmw.Target, want bool) {
		t.Helper()
		if got := strings.Contains(event(target), `"scoped":true`); got != want {
			t.Fatalf("onEvent for %+v: scoped %v, want %v", target, got, want)
		}
		if _, got := response(t, target)["scoped"]; got != want {
			t.Fatalf("onResponse for %+v: scoped %v, want %v", target, got, want)
		}
	}

	art := gwmw.Target{Provider: "art", Group: "g", Model: "m1", Agent: "codex", Key: "k1", Protocol: "chat"}
	check(art, true)
	other := art
	other.Provider = "other"
	check(other, false)
	wrongProtocol := art
	wrongProtocol.Protocol = "responses"
	check(wrongProtocol, false)
	check(art, true)
}
