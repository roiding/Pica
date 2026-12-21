package middleware

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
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
	use(t, attemptEntry(t, `export function onRequest(body) { return body; }
export function onAttempt(body, ctx) { body.seen = 429; return body; }`,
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

func TestAttemptDirectFileReadsItsExtension(t *testing.T) {
	entry := attemptEntry(t, `export function onAttempt(body, ctx) { return {provider: ctx.provider, target: ctx.target}; }`, nil, true)
	entry.Spec = filepath.Join(entry.Spec, "x.middleware.js")
	use(t, entry)
	r := Begin(info())
	if r == nil {
		t.Fatal("a direct attempt-only middleware had no run")
	}
	defer r.End()
	target := gwmw.Target{Provider: "art", Group: "g", Model: "m1", Agent: "codex", Key: "k1", Protocol: "chat", Extra: map[string]any{"nested": map[string]any{"tier": 3}}}
	repair := r.Attempt([]byte(`{}`), gwmw.To{ID: "art", Model: "m1"}, gwmw.Attempt{Status: 429}, target)
	var got map[string]any
	if err := json.Unmarshal(repair.Body, &got); err != nil {
		t.Fatal(err)
	}
	provider, ok := got["provider"].(map[string]any)
	if !ok {
		t.Fatalf("attempt provider = %v", got["provider"])
	}
	if provider["id"] != "art" || provider["model"] != "m1" {
		t.Fatalf("attempt provider = %v, want id art model m1", provider)
	}
	targetFields, ok := got["target"].(map[string]any)
	if !ok {
		t.Fatalf("attempt target = %v", got["target"])
	}
	for name, want := range map[string]string{"provider": "art", "group": "g", "model": "m1", "agent": "codex", "key": "k1", "protocol": "chat"} {
		lower, hasLower := targetFields[name]
		legacy, hasLegacy := targetFields[strings.ToUpper(name[:1])+name[1:]]
		if !hasLower || !hasLegacy || lower != want || legacy != want {
			t.Errorf("target[%q] = %v, target[%q] = %v, want both %q", name, lower, strings.ToUpper(name[:1])+name[1:], legacy, want)
		}
	}
	for _, name := range []string{"extra", "Extra"} {
		extra, ok := targetFields[name].(map[string]any)
		if !ok {
			t.Fatalf("target[%q] = %v", name, targetFields[name])
		}
		nested, ok := extra["nested"].(map[string]any)
		if !ok || nested["tier"] != float64(3) {
			t.Fatalf("target[%q][\"nested\"] = %v", name, extra["nested"])
		}
	}
}

func TestAttemptDirectFileDoesNotReadParentExtension(t *testing.T) {
	parent := t.TempDir()
	if err := os.WriteFile(filepath.Join(parent, "package.json"), []byte(`{"name":"attempt-parent","magpie":{"extensions":{"attempts":true}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(parent, "middleware")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	const source = `export function onRequest(body) { return body; }
export function onAttempt(body, ctx) { body.seen = ctx.attempt.status; return body; }`
	if err := os.WriteFile(filepath.Join(dir, "x.middleware.js"), []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	entry := plugin.Entry{Spec: filepath.Join(dir, "x.middleware.js")}
	use(t, entry)
	r := Begin(info())
	if r == nil {
		t.Fatal("a direct middleware had no run")
	}
	defer r.End()
	if seen, body := attempted(t, r, gwmw.Target{Provider: "art", Model: "m1"}, 429, `{"body":"first"}`); seen != 0 || body != `{"body":"first"}` {
		t.Fatalf("a parent package.json granted the extension: %d %q", seen, body)
	}
}
