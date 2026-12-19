package gateway

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/testenv"
	"github.com/yetone/magpie/internal/usage"
)

const deepSeekNative = `{"id":"m","type":"message","role":"assistant","model":"deepseek-flash","content":[
	{"type":"thinking","thinking":"Let me search.","signature":"sig"},
	{"type":"server_tool_use","id":"call_00_x","name":"web_search","input":{"query":"今天上海天气"},"caller":{"type":"direct"}},
	{"type":"web_search_tool_result","tool_use_id":"call_00_x","content":[
		{"type":"web_search_result","title":"上海天气预报","url":"https://www.weather.com.cn/weather/101020100.shtml","encrypted_content":"DEEPSEEK-SEALED","page_age":null},
		{"type":"web_search_result","title":"上海当前天气","url":"http://pc.weathercn.com/weather/106577/","encrypted_content":"DEEPSEEK-SEALED-2","page_age":"October 3, 2026"}]},
	{"type":"text","text":"上海今天小雨，22/17℃。"}],
	"stop_reason":"end_turn","usage":{"input_tokens":4672,"output_tokens":825,"server_tool_use":{"web_search_requests":1}}}`

func searchesOn(t *testing.T, proto provider.Protocol, url string) {
	hosts := searchHosts[proto]
	searchHosts[proto] = append(slices.Clone(hosts), provider.HostOf(url))
	t.Cleanup(func() { searchHosts[proto] = hosts })
}

// servesSearches marks a saved provider as one whose upstream runs the
// web search a client offers, on every API it speaks. Tests about another
// behaviour that use a Codex turn (which offers web_search every turn)
// call this so that Pica's retained contract -- refuse search on a provider
// that does not run it -- does not turn the test into a 400.
func servesSearches(t *testing.T, id string) {
	t.Helper()
	p, err := provider.Find(id)
	if err != nil {
		t.Fatal(err)
	}
	if !p.IsPlugin() {
		for _, proto := range p.Speaks() {
			searchesOn(t, proto, p.Base(proto))
		}
	}
	p.Searches = true
	if err := provider.Save(*p); err != nil {
		t.Fatal(err)
	}
	if p.IsPlugin() {
		if q, err := provider.Find(id); err != nil || !q.Searches {
			t.Fatalf("%s: the plugin's provider wasn't marked as searching: %+v, %v", id, q, err)
		}
	}
}

func save(t *testing.T, ps ...provider.Provider) {
	t.Helper()
	for _, p := range ps {
		if err := provider.Save(p); err != nil {
			t.Fatal(err)
		}
		if _, err := p.Fetch(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
}

func besideFakePlugin(t *testing.T, id string, chatOnly bool, up http.Handler) string {
	t.Helper()
	bun := testenv.Bun(t)
	fresh(t)
	t.Setenv("MAGPIE_BUN", bun)
	t.Setenv("FAKE_ID", id)
	if chatOnly {
		t.Setenv("FAKE_CHAT_ONLY", "1")
		t.Setenv("FAKE_CHAT_SEARCHES", "1")
	} else {
		t.Setenv("FAKE_SEARCHES", "1")
	}
	t.Cleanup(plugin.Settle)
	testenv.FakeVendor(t, up)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	abs, _ := filepath.Abs("../plugin/testdata/fake/index.js")
	if _, err := plugin.Add(ctx, abs); err != nil {
		t.Fatal(err)
	}
	if _, err := plugin.Providers(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := plugin.APIKey(ctx, id, 0, nil, "k1", plugin.NewAccount); err != nil {
		t.Fatal(err)
	}
	return provider.PluginID(id)
}

func parseResponsesFinalAndEvents(t *testing.T, stream bool, raw string) (map[string]any, []map[string]any) {
	t.Helper()
	if !stream {
		var body map[string]any
		if err := json.Unmarshal([]byte(raw), &body); err != nil {
			t.Fatalf("unmarshal responses json: %v\n%s", err, raw)
		}
		return body, nil
	}
	var events []map[string]any
	var final map[string]any
	for _, line := range strings.Split(raw, "\n") {
		data, ok := strings.CutPrefix(line, "data: ")
		if !ok || strings.TrimSpace(data) == "" {
			continue
		}
		var ev map[string]any
		if err := json.Unmarshal([]byte(data), &ev); err != nil {
			t.Fatalf("unmarshal responses sse %q: %v", data, err)
		}
		events = append(events, ev)
		if ev["type"] == "response.completed" {
			final, _ = ev["response"].(map[string]any)
		}
	}
	if final == nil {
		t.Fatalf("no response.completed in stream:\n%s", raw)
	}
	return final, events
}

func searchRows(t *testing.T) ([]usage.Record, string) {
	t.Helper()
	all, text := loggedRows(t)
	var out []usage.Record
	for _, r := range all {
		if r.Source == usage.SourceSearch {
			out = append(out, r)
		}
	}
	return out, text
}

// extractFinalAnthropicUsage reads the final Anthropic usage object from
// either a whole JSON reply or an SSE stream's message_delta event, along
// with message_start's usage when streamed.
func extractFinalAnthropicUsage(t *testing.T, stream bool, raw string) (startUsageMap, finalUsageMap map[string]any) {
	t.Helper()
	if !stream {
		var msg struct {
			Usage map[string]any `json:"usage"`
		}
		if err := json.Unmarshal([]byte(raw), &msg); err != nil {
			t.Fatalf("unmarshal whole message: %v\nraw: %s", err, raw)
		}
		return nil, msg.Usage
	}
	for _, line := range strings.Split(raw, "\n") {
		data, ok := strings.CutPrefix(strings.TrimRight(line, "\r"), "data: ")
		if !ok {
			continue
		}
		var ev struct {
			Type    string `json:"type"`
			Message struct {
				Usage map[string]any `json:"usage"`
			} `json:"message"`
			Usage map[string]any `json:"usage"`
		}
		if json.Unmarshal([]byte(data), &ev) != nil {
			continue
		}
		switch ev.Type {
		case "message_start":
			startUsageMap = ev.Message.Usage
		case "message_delta":
			finalUsageMap = ev.Usage
		}
	}
	if finalUsageMap == nil {
		t.Fatalf("missing message_delta usage in stream:\n%s", raw)
	}
	return startUsageMap, finalUsageMap
}

func startFakeClaudeBridge(t *testing.T, script string) (*Server, *httptest.Server, string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("a shell script stands in for Claude Code")
	}
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("the script makes its MCP calls with curl")
	}
	fresh(t)
	home := os.Getenv("HOME")
	_ = os.MkdirAll(filepath.Join(home, ".claude"), 0o755)
	_ = os.WriteFile(filepath.Join(home, ".claude.json"), []byte(`{"oauthAccount":{"emailAddress":"sf@example.com","accountUuid":"u-sf"}}`), 0o600)
	_ = os.WriteFile(filepath.Join(home, ".claude", ".credentials.json"), []byte(`{"claudeAiOauth":{"accessToken":"tok-sf","expiresAt":9999999999999}}`), 0o600)
	dir := t.TempDir()
	testenv.Program(t, filepath.Join(dir, "claude"), script)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	runsEndWithTest(t, dir)
	provider.ForgetAccounts()
	t.Cleanup(provider.ForgetAccounts)

	s := New()
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	t.Cleanup(s.subscription.abortAll)
	t.Setenv("PICA_ADDR", srv.Listener.Addr().String())
	return s, srv, dir
}

// codexImage is a Codex turn with the user's own image.
func codexImage(model string) string {
	return `{"model":"` + model + `","stream":true,"input":[{"role":"user","content":[{"type":"input_text","text":"read"},{"type":"input_image","image_url":"data:image/png;base64,aGVsbG8="}]}]}`
}

func blindAsk(s *Server, path, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest("POST", path, strings.NewReader(body)))
	return rec
}

func must(b []byte, _ error) []byte { return b }

// dsBigPNG is a picture's base64 of about n bytes, unlike any other of
// the same n by its tag.
func dsBigPNG(n int, tag string) string {
	raw := make([]byte, n/4*3)
	copy(raw, "\x89PNG\r\n\x1a\n"+tag)
	for i := 8 + len(tag); i < len(raw); i++ {
		raw[i] = byte(i * 7)
	}
	return base64.StdEncoding.EncodeToString(raw)
}

// keptImagesHolding is how many kept pictures there are, and the bytes
// they take.
func keptImagesHolding() (n, size int) {
	keptImages.Lock()
	defer keptImages.Unlock()
	return keptImages.lru.Len(), keptImages.size
}
