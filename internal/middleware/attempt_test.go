package middleware

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/yetone/magpie/internal/gwmw"
	"github.com/yetone/magpie/internal/plugin"
)

func attemptEntry(t *testing.T, src string, options map[string]any, extension bool) plugin.Entry {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "x.middleware.js"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	pkg := `{"name":"attempt-scope","magpie":{"middleware":"./x.middleware.js"`
	if extension {
		pkg += `,"extensions":{"attempts":true}`
	}
	pkg += `}}`
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(pkg), 0o644); err != nil {
		t.Fatal(err)
	}
	entry := plugin.Entry{Spec: dir}
	entry.Options = options
	return entry
}

func attempted(t *testing.T, r *Run, target gwmw.Target, status int, body string) (int, string) {
	t.Helper()
	var attempts gwmw.Attempts = r
	repair := attempts.Attempt([]byte(body), gwmw.To{ID: target.Provider, Model: target.Model}, gwmw.Attempt{Status: status}, target)
	if repair.Body == nil {
		return 0, ""
	}
	if len(repair.Body) == 0 || repair.Body[0] != '{' {
		return 0, string(repair.Body)
	}
	var got struct {
		Seen int    `json:"seen"`
		Body string `json:"body"`
	}
	if err := json.Unmarshal(repair.Body, &got); err != nil {
		t.Fatalf("attempt body %s: %v", repair.Body, err)
	}
	return got.Seen, got.Body
}

// onAttempt is only served by a plugin that asks for the attempts
// extension, and only for a target in the middleware's configured scope.
// A try starts from the gateway's body; the hook's repair is used for
// that one candidate.
func TestAttemptHookHonorsItsScope(t *testing.T) {
	entry := attemptEntry(t, `export function onAttempt(body, ctx) {
  body.seen = ctx.attempt.status;
  body.body = ctx.target.provider + "/" + ctx.target.model;
  return body;
}`, map[string]any{"scope": map[string]any{"providers": []any{"art"}, "models": []any{"m1"}}}, true)
	use(t, entry)
	r := Begin(info())
	if r == nil {
		t.Fatal("no attempt run")
	}
	defer r.End()
	if seen, body := attempted(t, r, gwmw.Target{Provider: "art", Model: "m1"}, 429, `{"body":"first"}`); seen != 429 || body != "art/m1" {
		t.Fatalf("in scope: %d %q", seen, body)
	}
	if seen, body := attempted(t, r, gwmw.Target{Provider: "other", Model: "m1"}, 500, `{"body":"next"}`); seen != 0 || body != `{"body":"next"}` {
		t.Fatalf("out of scope: %d %q", seen, body)
	}
}

// A plugin that doesn't declare attempts is never asked, even when it
// exports the hook and its scope matches.
func TestAttemptNeedsTheExtension(t *testing.T) {
	use(t, attemptEntry(t, `export function onAttempt(body, ctx) { body.seen = 429; return body; }`,
		map[string]any{"scope": map[string]any{"providers": []any{"art"}}}, false))
	r := Begin(info())
	if r == nil {
		t.Fatal("no run")
	}
	defer r.End()
	if seen, body := attempted(t, r, gwmw.Target{Provider: "art", Model: "m1"}, 429, `{"body":"first"}`); seen != 0 || body != `{"body":"first"}` {
		t.Fatalf("a plugin without the extension was asked: %d %q", seen, body)
	}
}

// A plugin may answer with the body itself instead of a repair wrapper.
// The wrapper stays supported: retry still retries, and body/request
// still say what to send next.
func TestAttemptAcceptsPlainBody(t *testing.T) {
	t.Run("plain", func(t *testing.T) {
		entry := attemptEntry(t, `export function onAttempt(body, ctx) {
  return {fixed: ctx.attempt.status, model: body.model};
}`, nil, true)
		use(t, entry)
		r := Begin(info())
		if r == nil {
			t.Fatal("no attempt-only run")
		}
		defer r.End()
		repair := r.Attempt([]byte(`{"model":"m1"}`), gwmw.To{ID: "art", Model: "m1"}, gwmw.Attempt{Status: 429}, gwmw.Target{Provider: "art", Model: "m1"})
		if repair.Retry || string(repair.Body) != `{"fixed":429,"model":"m1"}` {
			t.Fatalf("plain body: %+v", repair)
		}
	})
	t.Run("wrapper", func(t *testing.T) {
		entry := attemptEntry(t, `export function onAttempt(body, ctx) {
  return {retry: true, body: {fixed: ctx.attempt.status}};
}`, nil, true)
		use(t, entry)
		r := Begin(info())
		if r == nil {
			t.Fatal("no attempt-only run")
		}
		defer r.End()
		repair := r.Attempt([]byte(`{}`), gwmw.To{ID: "art", Model: "m1"}, gwmw.Attempt{Status: 429}, gwmw.Target{Provider: "art", Model: "m1"})
		if !repair.Retry || string(repair.Body) != `{"fixed":429}` {
			t.Fatalf("wrapper: %+v", repair)
		}
	})
}

// A plugin with no hook but onAttempt still begins: its hook is called
// after a try, and a run that never begins can never call it.
func TestAttemptOnlyPluginBegins(t *testing.T) {
	use(t, attemptEntry(t, `export function onAttempt(body, ctx) { return body; }`, nil, true))
	r := Begin(info())
	if r == nil {
		t.Fatal("an attempt-only plugin had no run")
	}
	defer r.End()
	if repair := r.Attempt([]byte(`{"a":1}`), gwmw.To{}, gwmw.Attempt{Status: 500}, gwmw.Target{}); string(repair.Body) != `{"a":1}` {
		t.Fatalf("attempt body %s", repair.Body)
	}
}
