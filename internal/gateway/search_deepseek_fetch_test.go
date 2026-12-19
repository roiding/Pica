package gateway

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func newDeepSeekFetchServer(t *testing.T, handler http.HandlerFunc, ps ...provider.Provider) *Server {
	t.Helper()
	fresh(t)
	up := httptest.NewServer(handler)
	t.Cleanup(up.Close)
	for _, p := range ps {
		if err := provider.Save(p); err != nil {
			t.Fatal(err)
		}
	}
	s := New()
	addr := strings.TrimPrefix(up.URL, "http://")
	s.client = &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}}}
	return s
}

func dsPresetProvider(nativeFetch bool) provider.Provider {
	return provider.Provider{
		ID:          "ds",
		Preset:      "deepseek",
		Name:        "DeepSeek",
		Key:         "sk-ds-secret-1234",
		KeyName:     "DS Primary",
		Chat:        "http://api.deepseek.com/v1",
		Responses:   "http://api.deepseek.com/v1",
		Anthropic:   "http://api.deepseek.com/anthropic",
		Models:      []string{"deepseek-flash", "deepseek-v4-pro"},
		NativeFetch: nativeFetch,
	}
}

func TestTranslateWebSearchProtocolUnchangedForNonDeepSeek(t *testing.T) {
	// A non-DeepSeek provider that searches on both Responses and Anthropic
	// (with usable() ordering Responses before Anthropic) must keep pre-change
	// translate() selection: when an Anthropic request with web_search leaves
	// relay (e.g. for advisor), translate() still picks the first self-searching
	// protocol in usable() (Responses), rather than staying on Anthropic.
	var gotPath string
	s := newDeepSeekFetchServer(t, func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "text/event-stream")
		if strings.HasSuffix(r.URL.Path, "/responses") {
			io.WriteString(w, sse(
				`event: response.created`+"\n"+`data: {"type":"response.created","response":{"id":"resp_1","model":"m1"}}`,
				`event: response.output_text.delta`+"\n"+`data: {"type":"response.output_text.delta","delta":"ok"}`,
				`event: response.completed`+"\n"+`data: {"type":"response.completed","response":{"id":"resp_1","model":"m1","status":"completed","usage":{"input_tokens":10,"output_tokens":2}}}`,
			))
			return
		}
		io.WriteString(w, sse(
			`event: message_start`+"\n"+`data: {"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"m1","content":[],"usage":{"input_tokens":10,"output_tokens":1}}}`,
			`event: content_block_start`+"\n"+`data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":"ok"}}`,
			`event: content_block_stop`+"\n"+`data: {"type":"content_block_stop","index":0}`,
			`event: message_delta`+"\n"+`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":2}}`,
			`event: message_stop`+"\n"+`data: {"type":"message_stop"}`,
		))
	},
		provider.Provider{
			ID: "relay", Name: "Relay", Key: "k", Searches: true,
			Responses: "http://relay.example/v1",
			Anthropic: "http://relay.example/anthropic",
			Models:    []string{"m1"},
		},
		provider.Provider{
			ID: "adv", Name: "Advisor", Key: "k",
			Anthropic: "http://adv.example/anthropic",
			Models:    []string{"adv-pro"},
		},
	)

	body := `{"model":"relay/m1","max_tokens":1024,"stream":true,"tools":[{"type":"advisor_20260301","name":"advisor","model":"adv/adv-pro"},{"type":"web_search_20250305","name":"web_search","max_uses":5}],"messages":[{"role":"user","content":"search something"}]}`
	code, reply := postTo(t, s, "/v1/messages", body)
	if code != 200 {
		t.Fatalf("status=%d reply=%s", code, reply)
	}
	if gotPath != "/v1/responses" {
		t.Fatalf("non-DeepSeek translate() picked upstream path %q, want /v1/responses (first self-searching API in usable)", gotPath)
	}
}
