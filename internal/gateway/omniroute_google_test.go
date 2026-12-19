package gateway

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// poeGoogleRefusal is Poe's 400 for a body with Gemini's google field in
// it, behind OmniRoute, as #7821's reporter got it.
const poeGoogleRefusal = `[400]: This bot does not support these request fields: google`

// omniRoute is a local multi-backend router (OmniRoute on the LAN, #7935)
// serving poe/gemini-4-hydrogen, a Gemini-looking id on a private host
// that geminiCompat takes for Gemini's own, and g4h, an alias of the same
// Poe model. A body with extra_body (the thinking_config) gets Poe's 400.
// One with a tool call's extra_content gets nested's reply: a 500 "Internal
// server error" as the reporter saw, which magpie can't learn from, or Poe's
// 400 again. Only the full id is refused: OmniRoute is told the alias's
// backend another way, which is what the reporter saw (g4h answered).
type omniRoute struct {
	mu     sync.Mutex
	bodies []map[string]any
	nested func(w http.ResponseWriter)
}

func (o *omniRoute) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var b map[string]any
	json.Unmarshal(raw, &b)
	o.mu.Lock()
	o.bodies = append(o.bodies, b)
	o.mu.Unlock()
	model, _ := b["model"].(string)
	if model == "poe/gemini-4-hydrogen" && b["extra_body"] != nil {
		w.WriteHeader(400)
		io.WriteString(w, poeGoogleRefusal)
		return
	}
	if model == "poe/gemini-4-hydrogen" && bytes.Contains(raw, []byte(`"extra_content"`)) {
		o.nested(w)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	io.WriteString(w, sse(
		`data: {"id":"d","choices":[{"index":0,"delta":{"role":"assistant","content":"example.com is reserved by IANA."}}]}`,
		`data: {"id":"d","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":5}}`,
		`data: [DONE]`))
}

// afterSearch is every body sent after a tool result, oldest first.
func (o *omniRoute) afterSearch() []map[string]any {
	o.mu.Lock()
	defer o.mu.Unlock()
	var out []map[string]any
	for _, b := range o.bodies {
		msgs, _ := b["messages"].([]any)
		if len(msgs) == 0 {
			continue
		}
		if last, _ := msgs[len(msgs)-1].(map[string]any); last["role"] == "tool" {
			out = append(out, b)
		}
	}
	return out
}

// callExtra is the extra_content of the body's assistant tool calls, "" for
// none.
func callExtra(b map[string]any) string {
	msgs, _ := b["messages"].([]any)
	for _, m := range msgs {
		mm, _ := m.(map[string]any)
		calls, _ := mm["tool_calls"].([]any)
		for _, c := range calls {
			if x, ok := c.(map[string]any)["extra_content"]; ok {
				j, _ := json.Marshal(x)
				return string(j)
			}
		}
	}
	return ""
}

// A Chat client's own history on the same route (passthrough): magpie
// gives its unsigned call Gemini's skip signature, which Poe turns away.
// Asked again once without, and from then on sent without.
func TestChatCallsAfterGoogleRefused(t *testing.T) {
	o := &omniRoute{nested: func(w http.ResponseWriter) {
		w.WriteHeader(400)
		io.WriteString(w, poeGoogleRefusal)
	}}
	fresh(t)
	up := httptest.NewServer(o)
	t.Cleanup(up.Close)
	if err := provider.Save(provider.Provider{ID: "home-c", Name: "OmniRoute", Key: "k",
		Models: []string{"poe/gemini-4-hydrogen"}, Chat: up.URL}); err != nil {
		t.Fatal(err)
	}
	s := New()
	body := `{"model":"home-c/poe/gemini-4-hydrogen","stream":true,"messages":[
		{"role":"user","content":"Search IANA example domains."},
		{"role":"assistant","content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"web_search","arguments":"{\"query\":\"IANA example domains\"}"}}]},
		{"role":"tool","tool_call_id":"call_1","content":"example.com is reserved by IANA."}],
		"tools":[{"type":"function","function":{"name":"web_search","parameters":{"type":"object"}}}]}`
	for turn := 1; turn <= 2; turn++ {
		code, out := postTo(t, s, "/v1/chat/completions", body)
		if code != 200 || !strings.Contains(out, "example.com is reserved by IANA.") {
			t.Fatalf("turn %d: %d %s", turn, code, out)
		}
	}
	after := o.afterSearch()
	if len(after) != 3 || callExtra(after[0]) == "" || callExtra(after[1]) != "" || callExtra(after[2]) != "" {
		t.Fatalf("want one ask with the signature, refused, then each without; got %d: %v", len(after), after)
	}
}

// Only a refusal of the google field itself is read as the backend taking
// none; Google's own errors, and a refusal of thinking_config alone,
// aren't.
func TestRefusesGoogleFields(t *testing.T) {
	for _, c := range []struct {
		name   string
		status int
		body   string
		want   bool
	}{
		{"poe plain", 400, poeGoogleRefusal, true},
		{"poe behind omniroute", 400, `OmniRoute: 400 Bad Request: ` + poeGoogleRefusal, true},
		{"poe json", 400, `{"error":{"message":"` + poeGoogleRefusal + `"}}`, true},
		{"poe as 500", 500, poeGoogleRefusal, false},
		{"reporter's 500", 500, `{"error":{"message":"Internal server error","type":"server_error"}}`, false},
		{"extra_body", 400, `{"error":{"message":"Unrecognized request argument supplied: extra_body"}}`, false},
		{"gemini missing signature", 400, `{"error":{"code":400,"message":"Function call is missing a thought_signature in functionCall parts.","status":"INVALID_ARGUMENT"}}`, false},
		{"gemini bad signature", 400, `{"error":{"code":400,"message":"Thought signature is not valid.","status":"INVALID_ARGUMENT"}}`, false},
		{"gemini nested name", 400, `{"error":{"code":400,"message":"Invalid JSON payload received. Unknown name \"google\" at 'messages[1].tool_calls[0].extra_content': Cannot find field.","status":"INVALID_ARGUMENT"}}`, false},
		{"google link", 400, `{"error":{"message":"Invalid argument. See https://ai.google.dev/gemini-api/docs"}}`, false},
		{"empty", 400, ``, false},
		{"cut short", 400, `{"error":{"message":"This bot does not supp`, false},
	} {
		if got := refusesGoogleFields(c.status, []byte(c.body)); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
