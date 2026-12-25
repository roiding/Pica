package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
)

// copilotTemperatureRefusal is the reporter's error, word for word
// (plugins#2053, AlanWu-lab's app.log: "Copilot: Unsupported parameter:
// 'temperature' is not supported with this model."), in the envelope
// Copilot's API gives an error in.
const copilotTemperatureRefusal = `{"error":{"message":"Unsupported parameter: 'temperature' is not supported with this model."}}`

func TestRefusedSamplingNamesTheField(t *testing.T) {
	request := []byte(`{"model":"gpt-5-mini","temperature":0.2,"top_p":0.9,"store":false}`)
	for _, tt := range []struct {
		name, reply string
		status      int
		body        []byte
		want        []string
	}{
		{"copilot-auto", copilotTemperatureRefusal, 400, request, []string{"temperature"}},
		{"openai-coded", `{"error":{"message":"Unsupported parameter: 'temperature' is not supported with this model.","type":"invalid_request_error","param":"temperature","code":"unsupported_parameter"}}`, 400, request, []string{"temperature"}},
		{"top-p", `{"error":{"message":"Unsupported parameter: 'top_p' is not supported with this model."}}`, 400, request, []string{"top_p"}},
		// a value's refusal names the field but takes it: it goes back as it came
		{"value", `{"error":{"message":"Unsupported value: 'temperature' does not support 0.2 with this model.","type":"invalid_request_error","param":"temperature","code":"unsupported_value"}}`, 400, request, nil},
		// unless the default is the one value it takes: without the
		// field the model runs at it (#7867)
		{"only-default", `{"error":{"message":"Unsupported value: 'temperature' does not support 0.2 with this model. Only the default (1) value is supported.","type":"invalid_request_error","param":"temperature","code":"unsupported_value"}}`, 400, request, []string{"temperature"}},
		{"not-sent", copilotTemperatureRefusal, 400, []byte(`{"model":"gpt-5-mini"}`), nil},
		{"rate-limit", copilotTemperatureRefusal, 429, request, nil},
		{"optional-field", `{"error":{"message":"Unsupported parameter: 'store' is not supported with this model."}}`, 400, request, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := refusedSampling(tt.status, []byte(tt.reply), tt.body); !slices.Equal(got, tt.want) {
				t.Errorf("refused %v, want %v", got, tt.want)
			}
			// never remembered for the provider as an optional field is
			if got := refusedOptional(tt.status, []byte(tt.reply), tt.body); slices.Contains(got, "temperature") || slices.Contains(got, "top_p") {
				t.Errorf("optional fields %v name a sampling field", got)
			}
		})
	}
}

// The same refusal to a request relayed on Claude's API is asked once more
// without the sampling parameters (samplingDeprecated), as Claude's own
// "is deprecated for this model" is.
func TestSamplingNotSupportedWithThisModel(t *testing.T) {
	for _, msg := range []string{
		"Unsupported parameter: 'temperature' is not supported with this model.",
		"`temperature` is deprecated for this model.",
		"`top_p` is not supported for this model.",
	} {
		if !samplingDeprecated.MatchString(msg) {
			t.Errorf("%q not read as a sampling refusal", msg)
		}
	}
	for _, msg := range []string{
		"Unsupported value: 'temperature' does not support 0.2 with this model.",
		"The model 'temperature-1' is not supported.",
	} {
		if samplingDeprecated.MatchString(msg) {
			t.Errorf("%q read as a sampling refusal", msg)
		}
	}
}

// A plugin's provider shares the path: its model that turns temperature
// away by name is asked again without it, and from then on, while the
// plugin's other model keeps it.
func TestPluginModelTurnsTemperatureAwayByName(t *testing.T) {
	t.Setenv("FAKE_OFF", "1")
	var mu sync.Mutex
	var asked []string // "<model> <temperature sent>"
	pid := besideFake(t, "opencode-zen-free", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var q map[string]json.RawMessage
		json.Unmarshal(b, &q)
		_, temp := q["temperature"]
		model := modelOf(b)
		mu.Lock()
		asked = append(asked, model+" "+map[bool]string{true: "temperature", false: "none"}[temp])
		mu.Unlock()
		if model == "fake-1" && temp {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(400)
			io.WriteString(w, copilotTemperatureRefusal)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, sse(
			`data: {"id":"c1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"content":"hello"},"finish_reason":null}]}`,
			`data: {"id":"c1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
			`data: [DONE]`))
	}))
	h := New().Handler()
	ask := func(path, body string) (int, string) {
		req := httptest.NewRequest("POST", path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer magpie")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code, rec.Body.String()
	}
	took := func() []string {
		mu.Lock()
		defer mu.Unlock()
		out := asked
		asked = nil
		return out
	}
	chat := `{"model":"` + pid + `/fake-1","stream":true,"temperature":0.2,"messages":[{"role":"user","content":"hi"}]}`
	if code, reply := ask("/v1/chat/completions", chat); code != 200 {
		t.Fatalf("first request: %d %s (asked %q)", code, reply, took())
	}
	if got := strings.Join(took(), "|"); got != "fake-1 temperature|fake-1 none" {
		t.Errorf("first request asked %q, want the refusal and once more without temperature", got)
	}
	// remembered, on Claude's API too (translated)
	msgs := `{"model":"` + pid + `/fake-1","max_tokens":100,"stream":true,"temperature":0.2,"messages":[{"role":"user","content":"hi"}]}`
	if code, reply := ask("/v1/messages", msgs); code != 200 {
		t.Fatalf("translated request: %d %s", code, reply)
	}
	if got := strings.Join(took(), "|"); got != "fake-1 none" {
		t.Errorf("translated request asked %q, want once, without temperature", got)
	}
	other := strings.Replace(chat, "/fake-1", "/fake-on", 1)
	if code, reply := ask("/v1/chat/completions", other); code != 200 {
		t.Fatalf("other model: %d %s", code, reply)
	}
	if got := took(); len(got) != 1 || got[0] != "fake-on temperature" {
		t.Errorf("the plugin's other model was asked %q, want once with temperature", got)
	}
}
