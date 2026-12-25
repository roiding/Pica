package gateway

import (
	"cmp"
	"context"
	"encoding/csv"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/usage"
)

// tierPlugin installs a Responses plugin "tiered" whose gpt-6-luna offers
// priority and ultrafast, returning the upstream server and a reader of
// "<who>:<service_tier>" for each request it received.
func tierPlugin(t *testing.T, out, echo *bool) (*httptest.Server, func() []string) {
	t.Helper()
	fresh(t)
	bun, err := exec.LookPath("bun")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("MAGPIE_BUN", bun)
	t.Cleanup(plugin.Settle)

	var mu sync.Mutex
	var tried []string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var q struct {
			Tier string `json:"service_tier"`
		}
		json.Unmarshal(b, &q)
		who := cmp.Or(r.Header.Get("X-Tier-Who"), "codex")
		mu.Lock()
		tried = append(tried, who+":"+q.Tier)
		mu.Unlock()
		if who == "tiered" && out != nil && *out {
			w.WriteHeader(http.StatusTooManyRequests)
			io.WriteString(w, `{"error":{"message":"You've hit your usage limit"}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		if strings.HasSuffix(r.URL.Path, "/chat/completions") {
			tierField := ""
			if echo != nil && *echo {
				tierField = `,"service_tier":"` + cmp.Or(q.Tier, "default") + `"`
			}
			io.WriteString(w, sse(
				`data: {"id":"c1","object":"chat.completion.chunk","model":"gpt-6-sol"`+tierField+`,"choices":[{"index":0,"delta":{"role":"assistant","content":"pong"}}]}`,
				`data: {"id":"c1","object":"chat.completion.chunk","model":"gpt-6-sol"`+tierField+`,"choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":7,"completion_tokens":1}}`,
				`data: [DONE]`))
			return
		}
		ended := ""
		if echo != nil && *echo {
			ended = `,"service_tier":"` + cmp.Or(q.Tier, "default") + `"`
		}
		io.WriteString(w, sse(
			`data: {"type":"response.created","response":{"id":"r1","model":"gpt-6-luna"}}`,
			`data: {"type":"response.output_text.delta","delta":"pong"}`,
			`data: {"type":"response.completed","response":{"id":"r1"`+ended+`,"usage":{"input_tokens":7,"output_tokens":1}}}`))
	}))
	t.Cleanup(up.Close)

	file := filepath.Join(t.TempDir(), "tiered.js")
	src := `const base = ` + strconv.Quote(up.URL+"/v1") + `
export const Tiered = async () => ({
  config: async cfg => {
    cfg.provider ??= {}
    cfg.provider.tiered = {
      name: "Tiered",
      api: base,
      npm: "@ai-sdk/openai",
      models: {
        "gpt-6-luna": { name: "GPT-6 Luna" }
      }
    }
  },
  provider: {
    id: "tiered",
    models: async p => {
      p.models["gpt-6-luna"].serviceTiers = ["priority", "ultrafast"]
      return p.models
    }
  },
  auth: {
    provider: "tiered",
    methods: [{ type: "api", label: "API key" }],
    loader: async getAuth => ({
      baseURL: base,
      apiKey: (await getAuth()).key,
      async fetch(url, init) {
        const headers = new Headers(init.headers)
        headers.set("X-Tier-Who", "tiered")
        return fetch(url, { ...init, headers })
      }
    })
  }
})`
	if err := os.WriteFile(file, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	if _, err := plugin.Add(ctx, file); err != nil {
		t.Fatal(err)
	}
	if _, err := plugin.Import(ctx, "tiered", map[string]any{"type": "api", "accountId": "pro@example.com", "key": "k-pro"}); err != nil {
		t.Fatal(err)
	}
	if _, err := plugin.Providers(ctx); err != nil {
		t.Fatal(err)
	}
	plugin.WaitListed(ctx)
	return up, func() []string {
		mu.Lock()
		defer mu.Unlock()
		got := tried
		tried = nil
		return got
	}
}

// #1784, zhenghaowen0967: OMP, with gpt-6.1-sol switched fast in its
// picker (fastPicks.omp), asked for Ultrafast and went as priority, the
// fast mode's rewrite writing over the client's own, faster ask.
func TestFastPickKeepsTheClientsUltrafast(t *testing.T) {
	_, tried := tierPlugin(t, nil, nil)
	if err := provider.SetFastPick("pi", "tiered/gpt-6-luna", true); err != nil {
		t.Fatal(err)
	}
	s := New()
	pi := func(tier string) string {
		t.Helper()
		r := postFrom(t, s, "pi", "/v1/responses", `{"model":"tiered/gpt-6-luna","input":"ping"`+tier+`}`)
		if len(r.Tries) == 0 || !r.Tries[0].Fast {
			t.Errorf("%s: not traced as sent fast: %+v", tier, r.Tries)
		}
		return strings.Join(tried(), ",")
	}
	if got := pi(`,"service_tier":"ultrafast"`); got != "tiered:ultrafast" {
		t.Errorf("ultrafast tried %s", got)
	}
	if got := pi(""); got != "tiered:priority" {
		t.Errorf("no tier asked: tried %s", got)
	}
	if b := withFast(provider.Chat, []byte(`{"model":"m","service_tier":"ultrafast"}`)); askedTier(b) != "ultrafast" {
		t.Errorf("chat: %s", b)
	}
}

// Codex's Fast for another agent (莫 on Discord: "gpt在自己里面有1.5倍速，
// 现在接入后别人agent怎么用1.5倍速呢"): a ChatGPT account's GPT switched
// fast in Claude Code's or OpenCode's picker (#954) goes to the ChatGPT
// backend at service_tier "priority", as Codex's own /fast sends it,
// whatever API the agent spoke; Claude Code's own speed "fast" asks it too.
// Not switched, and not asked, it goes at the default tier.
func TestCodexFastForOtherAgents(t *testing.T) {
	_, tried := tierPlugin(t, nil, nil)
	s := New()
	asks := []struct{ agent, path, body string }{
		{"claude", "/v1/messages", `{"model":"tiered/gpt-6-luna","max_tokens":64,"messages":[{"role":"user","content":"ping"}]}`},
		{"opencode", "/v1/chat/completions", `{"model":"tiered/gpt-6-luna","messages":[{"role":"user","content":"ping"}]}`},
	}
	last := func() string {
		got := tried()
		if len(got) == 0 {
			return ""
		}
		return got[len(got)-1]
	}
	for _, a := range asks {
		postFrom(t, s, a.agent, a.path, a.body)
		if got := last(); !strings.HasSuffix(got, ":") {
			t.Errorf("%s not switched: went at %q, want no tier", a.agent, got)
		}
		if err := provider.SetFastPick(a.agent, "tiered/gpt-6-luna", true); err != nil {
			t.Fatal(err)
		}
		r := postFrom(t, s, a.agent, a.path, a.body)
		if got := last(); !strings.HasSuffix(got, ":priority") {
			t.Errorf("%s switched fast: went at %q, want priority", a.agent, got)
		}
		if len(r.Tries) == 0 || !r.Tries[0].Fast {
			t.Errorf("%s: not traced as sent fast: %+v", a.agent, r.Tries)
		}
	}
	// Claude Code's own fast mode, not switched in the picker
	if err := provider.SetFastPick("claude", "tiered/gpt-6-luna", false); err != nil {
		t.Fatal(err)
	}
	postFrom(t, s, "claude", "/v1/messages", `{"model":"tiered/gpt-6-luna","max_tokens":64,"speed":"fast","messages":[{"role":"user","content":"ping"}]}`)
	if got := last(); !strings.HasSuffix(got, ":priority") {
		t.Errorf("speed fast: went at %q, want priority", got)
	}
}

// #1784: the service tier the client asked for, the one each try went out
// at and the one the reply said it ran at are in the route, the usage log
// and its CSV, and the served one only when the reply said one.
func TestTierRecordedPerTry(t *testing.T) {
	proOut, echo := true, false
	up, tried := tierPlugin(t, &proOut, &echo)
	to, _ := url.Parse(up.URL)
	if err := provider.Save(provider.Provider{ID: "oa", Name: "OpenAI", Key: "sk-oa", Chat: "https://api.openai.com/v1", Models: []string{"gpt-6-sol"}}); err != nil {
		t.Fatal(err)
	}
	if err := provider.SaveGroup(provider.Group{ID: "u", Name: "U", Members: []string{"tiered/gpt-6-luna", "oa/gpt-6-sol"}, Routing: provider.Ordered}); err != nil {
		t.Fatal(err)
	}
	was := provider.CodexBase
	provider.CodexBase = "https://tiered/backend-api/codex"
	t.Cleanup(func() { provider.CodexBase = was })
	s := New()
	s.client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "api.openai.com" {
			r.Header.Set("X-Tier-Who", "oa")
			r.URL.Scheme, r.URL.Host = to.Scheme, to.Host
		}
		return http.DefaultTransport.RoundTrip(r)
	})}
	r := postFrom(t, s, "pi", "/v1/chat/completions", `{"model":"group/u","messages":[{"role":"user","content":"ping"}],"service_tier":"ultrafast"}`)
	if got := strings.Join(tried(), ","); got != "tiered:ultrafast,oa:priority" {
		t.Fatalf("tried %s", got)
	}
	sr := sessionRouteOf(r)
	if sr.AskedTier != "ultrafast" || len(sr.Tries) != 2 || sr.Tries[0].Tier != "ultrafast" || sr.Tries[1].Tier != "priority" ||
		sr.Tier != "priority" || sr.TierServed != "" || sr.Tries[1].TierServed != "" {
		t.Errorf("route: %+v", sr)
	}
	recs := usage.Load(time.Time{})
	if n := len(recs); n == 0 || recs[n-1].TierAsked != "ultrafast" || recs[n-1].TierSent != "priority" || recs[n-1].TierServed != "" {
		t.Fatalf("usage: %+v", recs)
	}

	// The 429 left the plugin resting in the group. Ask it directly
	// for the replies that report their own tier.
	proOut, echo = false, true
	r = postFrom(t, s, "pi", "/v1/chat/completions", `{"model":"tiered/gpt-6-luna","messages":[{"role":"user","content":"ping"}],"service_tier":"ultrafast"}`)
	tried()
	if sr := sessionRouteOf(r); sr.Tier != "ultrafast" || sr.TierServed != "ultrafast" {
		t.Errorf("route: %+v", sr)
	}
	// none asked: none in the log, and the ChatGPT backend's "default"
	// kept as unknown, which it is there (servedTierAt)
	postFrom(t, s, "pi", "/v1/chat/completions", `{"model":"tiered/gpt-6-luna","messages":[{"role":"user","content":"ping"}]}`)
	tried()
	recs = usage.Load(time.Time{})
	if n := len(recs); n < 3 || recs[n-2].TierAsked != "ultrafast" || recs[n-2].TierSent != "ultrafast" || recs[n-2].TierServed != "ultrafast" ||
		recs[n-1].TierAsked != "" || recs[n-1].TierSent != "" || recs[n-1].TierServed != "" {
		t.Fatalf("usage: %+v", recs)
	}

	// the CSV's last columns
	var b strings.Builder
	first, _ := answersOf(recs)
	if err := usage.WriteCSV(&b, []usage.Row{{Record: first[0]}}); err != nil {
		t.Fatal(err)
	}
	cells, err := csv.NewReader(strings.NewReader(b.String())).ReadAll()
	if err != nil || len(cells) != 2 {
		t.Fatalf("%v %q", err, b.String())
	}
	for col, want := range map[string]string{"tier_asked": "ultrafast", "tier_sent": "priority", "tier_served": ""} {
		if i := slices.Index(usage.CSVHeader, col); i < 0 || cells[1][i] != want {
			t.Errorf("%s: %v", col, cells)
		}
	}

}

// #1954, zhenghaowen0967: a fast pick switched to Ultrafast is asked for
// Ultrafast without the client saying a tier, first of the account that
// offers it, and for priority of one that doesn't when that one can't
// answer; whatever API the agent spoke. Another agent's requests go as
// they did, and a Chat client's own Ultrafast ask is kept too.
func TestUltraPickSentUltrafast(t *testing.T) {
	_, tried := tierPlugin(t, nil, nil)
	s := New()
	p, err := provider.Find("tiered")
	if err != nil || !provider.CanUltra(*p, "gpt-6-luna") {
		t.Fatalf("the plugin's Ultrafast not seen: %+v, %v", p, err)
	}
	if err := provider.SetFastTier("pi", "tiered/gpt-6-luna", "ultrafast"); err != nil {
		t.Fatal(err)
	}
	if !provider.IsFastPick("pi", "tiered/gpt-6-luna") || !provider.IsUltraPick("pi", "tiered/gpt-6-luna") {
		t.Fatal("not picked")
	}
	send := func(agent, path, body string) string {
		t.Helper()
		r := postFrom(t, s, agent, path, body)
		if len(r.Tries) == 0 {
			t.Errorf("%s: no tries", agent)
		}
		return strings.Join(tried(), ",")
	}
	responses := `{"model":"tiered/gpt-6-luna","input":"ping"}`
	if got := send("pi", "/v1/responses", responses); got != "tiered:ultrafast" {
		t.Errorf("pi: tried %s", got)
	}
	if got := send("opencode", "/v1/responses", responses); got != "tiered:" {
		t.Errorf("another agent: tried %s", got)
	}

	chat := `{"model":"tiered/gpt-6-luna","messages":[{"role":"user","content":"ping"}]}`
	messages := `{"model":"tiered/gpt-6-luna","max_tokens":64,"messages":[{"role":"user","content":"ping"}]}`
	for _, a := range []struct{ agent, path, body string }{
		{"opencode", "/v1/chat/completions", chat},
		{"claude", "/v1/messages", messages},
	} {
		if err := provider.SetFastTier(a.agent, "tiered/gpt-6-luna", "ultrafast"); err != nil {
			t.Fatal(err)
		}
		if got := send(a.agent, a.path, a.body); got != "tiered:ultrafast" {
			t.Errorf("%s: tried %s", a.agent, got)
		}
		// switched back to Fast, it is priority
		if err := provider.SetFastPick(a.agent, "tiered/gpt-6-luna", true); err != nil {
			t.Fatal(err)
		}
		if provider.IsUltraPick(a.agent, "tiered/gpt-6-luna") {
			t.Errorf("%s: still Ultrafast", a.agent)
		}
		if got := send(a.agent, a.path, a.body); got != "tiered:priority" {
			t.Errorf("%s fast: tried %s", a.agent, got)
		}
	}
	// a Chat client's own Ultrafast, not switched in the picker
	if got := send("dsh", "/v1/chat/completions", `{"model":"tiered/gpt-6-luna","service_tier":"ultrafast","messages":[{"role":"user","content":"ping"}]}`); got != "tiered:ultrafast" {
		t.Errorf("chat's own ultrafast: tried %s", got)
	}
	// off: none of it is kept
	if err := provider.SetFastPick("pi", "tiered/gpt-6-luna", false); err != nil {
		t.Fatal(err)
	}
	if provider.IsUltraPick("pi", "tiered/gpt-6-luna") {
		t.Error("Ultrafast kept after the pick was switched off")
	}
	if got := send("pi", "/v1/responses", responses); got != "tiered:" {
		t.Errorf("off: tried %s", got)
	}
}
