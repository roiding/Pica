package provider

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"
	"time"
)

func same(s string) string { return s }

func TestChatGPTAPIBody(t *testing.T) {
	in := `{"model":"gpt-5.5","instructions":"You are my agent.","store":true,"stream":false,"max_output_tokens":100,
		"temperature":0.2,"top_p":1,"metadata":{"a":"b"},"user":"u","truncation":"auto","previous_response_id":"resp_1",
		"prompt_cache_retention":"24h","safety_identifier":"s","prompt_cache_key":"k","reasoning":{"effort":"high"},
		"input":[{"role":"system","content":"be brief"},{"type":"message","role":"user","content":[{"type":"input_text","text":"hi"}]},
			{"type":"additional_tools","role":"developer","tools":[{"type":"tool_search","execution":"client"},{"type":"namespace","name":"functions","tools":[]}]}],
		"tools":[{"type":"function","name":"shell","parameters":{"type":"object"}},{"type":"image_generation"},{"type":"web_search"}],
		"tool_choice":"auto"}`
	var m map[string]any
	if err := json.Unmarshal(siwcBody([]byte(in)), &m); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"max_output_tokens", "temperature", "top_p", "metadata", "user", "truncation",
		"previous_response_id", "prompt_cache_retention", "safety_identifier"} {
		if _, ok := m[k]; ok {
			t.Errorf("%s left in", k)
		}
	}
	if m["store"] != false || m["stream"] != true || m["instructions"] != "You are my agent." || m["prompt_cache_key"] != "k" || m["reasoning"] == nil {
		t.Errorf("body %v", m)
	}
	input := m["input"].([]any)
	if input[0].(map[string]any)["role"] != "developer" {
		t.Errorf("system message %v", input[0])
	}
	if at := input[2].(map[string]any)["tools"].([]any); len(at) != 1 || at[0].(map[string]any)["type"] != "namespace" {
		t.Errorf("additional tools %v", at)
	}
	tools := m["tools"].([]any)
	if len(tools) != 2 || tools[0].(map[string]any)["name"] != "shell" || tools[1].(map[string]any)["type"] != "web_search" {
		t.Errorf("tools %v", tools)
	}
	if m["tool_choice"] != "auto" {
		t.Errorf("tool_choice %v", m["tool_choice"])
	}

	// a string input is a user message
	m = nil
	_ = json.Unmarshal(siwcBody([]byte(`{"model":"gpt-5.5","input":"hello","tools":[{"type":"file_search"}],"tool_choice":"auto"}`)), &m)
	if in, ok := m["input"].([]any); !ok || len(in) != 1 {
		t.Errorf("input %v", m["input"])
	}
	if _, ok := m["tools"]; ok {
		t.Errorf("tools %v", m["tools"])
	}
}
func TestChatGPTAPIExplain(t *testing.T) {
	for _, tt := range []struct {
		status int
		body   string
		want   string
	}{
		{429, `{"error":{"code":"subscription_sharing_usage_limit_exceeded","message":"limit"}}`, "chatgpt.com/settings/usage"},
		{403, `{"detail":{"code":"subscription_sharing_user_not_eligible"}}`, "isn't eligible"},
		{503, `{"detail":"subscription_sharing_usage_unavailable: try later"}`, "try again"},
		{400, `{"error":{"code":"subscription_sharing_unsupported_capability","param":"tools[0].type"}}`, "tools[0].type"},
		{401, `{"detail":"Unauthorized"}`, "sign in again"},
		{500, `{"error":{"message":"boom"}}`, ""},
	} {
		got := siwcExplain(tt.status, []byte(tt.body))
		if tt.want == "" && got != "" || !strings.Contains(got, tt.want) {
			t.Errorf("%d %s: %q", tt.status, tt.body, got)
		}
	}
}
func TestChatGPTAPIStaleHintLeftOut(t *testing.T) {
	stale := fakeJWT(map[string]any{"sub": "user-1", "exp": float64(time.Now().Add(-2 * time.Hour).Unix())})
	live := fakeJWT(map[string]any{"sub": "user-1", "exp": float64(time.Now().Add(time.Hour).Unix())})
	for _, c := range []struct {
		id   string
		hint bool
	}{{stale, false}, {live, true}, {"", false}, {"not-a-jwt", false}} {
		u, _ := url.Parse(siwcAuthorize("http://127.0.0.1:1/auth/callback", "s", "n", "c", "urn:uuid:x",
			siwcCreds{ClientID: "oaiapp_123", IDToken: c.id, Email: "me@example.com"}))
		q := u.Query()
		if q.Has("id_token_hint") != c.hint {
			t.Errorf("token %.12q: id_token_hint sent = %v, want %v", c.id, q.Has("id_token_hint"), c.hint)
		}
		if q.Get("login_hint") != "me@example.com" || q.Get("client_id") != "oaiapp_123" {
			t.Errorf("token %.12q: %v", c.id, q)
		}
	}
}
