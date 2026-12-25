package gateway

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/provider"
)

func installAccountPool(t *testing.T, base string, users ...string) {
	t.Helper()
	installPoolEndpoints(t, base, "", users...)
}

func installPoolEndpoints(t *testing.T, base, secondBase string, users ...string) {
	t.Helper()
	bun, err := exec.LookPath("bun")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("MAGPIE_BUN", bun)
	t.Cleanup(plugin.Settle)
	file := filepath.Join(t.TempDir(), "pool.js")
	src := `const base = ` + strconv.Quote(base) + `
const secondBase = ` + strconv.Quote(secondBase) + `
const endpoint = account => account === "acct-2" && secondBase || base
export const Pool = async () => ({
  config: async cfg => {
    cfg.provider ??= {}
    const ids = ["gpt-5.5", "gpt-5.4-mini", "codex-auto-review", "gpt-6.2-sol", "gpt-6.2-astra", "gpt-6.1-terra", "gpt-6.1-sol", "gpt-6-astra", "gpt-6-luna", "gpt-6-spark"]
    cfg.provider.pool = { name: "Pool", api: base, npm: "@ai-sdk/openai", models: Object.fromEntries(ids.map(id => [id, { name: id }])) }
  },
  auth: {
    provider: "pool",
    methods: [{ type: "api", label: "API key" }],
    usage: secondBase ? async getAuth => {
      const account = (await getAuth()).key
      const response = await fetch(endpoint(account) + "/wham/usage", {headers: {"chatgpt-account-id": account}})
      return response.json()
    } : undefined,
    loader: async getAuth => ({
      baseURL: endpoint((await getAuth()).key),
      apiKey: "fixture",
      async fetch(url, init) {
        const headers = new Headers(init.headers)
        headers.set("chatgpt-account-id", (await getAuth()).key)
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
	for index, user := range users {
		importPoolAccount(t, ctx, user, "acct-"+strconv.Itoa(index+1))
	}
	if _, err := plugin.Providers(ctx); err != nil {
		t.Fatal(err)
	}
	plugin.WaitListed(ctx)
	pool, err := provider.Find("pool")
	if err != nil || !pool.IsPlugin() || len(pool.AccountsOn()) != len(users) {
		t.Fatalf("pool plugin: %+v, %v; want %d accounts", pool, err, len(users))
	}
	if err := provider.SetRouting("pool", provider.Ordered); err != nil {
		t.Fatal(err)
	}
}

func importPoolAccount(t *testing.T, ctx context.Context, user, key string) {
	t.Helper()
	if _, err := plugin.Import(ctx, "pool", map[string]any{"type": "api", "accountId": user, "key": key}); err != nil {
		t.Fatal(err)
	}
}

func twoAccounts(t *testing.T) *[]http.Header {
	t.Helper()
	return namedPool(t, "spare@example.com")
}

func namedPool(t *testing.T, second string) *[]http.Header {
	t.Helper()
	fresh(t)
	var heads []http.Header
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.ReadAll(r.Body)
		heads = append(heads, r.Header.Clone())
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, sse(
			`data: {"type":"response.created","response":{"id":"r1","model":"gpt-5.5"}}`,
			`data: {"type":"response.output_text.delta","delta":"from `+r.Header.Get("chatgpt-account-id")+`"}`,
			`data: {"type":"response.completed","response":{"id":"r1","usage":{"input_tokens":7,"output_tokens":1}}}`))
	}))
	t.Cleanup(up.Close)
	installAccountPool(t, up.URL+"/v1", "me@example.com", second)
	return &heads
}

// pinnedPost asks for model at path, magpie's /v1/responses or Codex's
// own endpoint, pinned to account, from this computer.
func pinnedPost(t *testing.T, s *Server, path, model, account string) (int, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", path, strings.NewReader(`{"model":"`+model+`","stream":true,"input":"ping"}`))
	req.RemoteAddr = "127.0.0.1:5000"
	req.Header.Set("Authorization", "Bearer magpie")
	if path != "/v1/responses" {
		req.Header.Set("Authorization", "Bearer chatgpt-token")
		req.Header.Set("chatgpt-account-id", "acct-1")
	}
	req.Header.Set(AccountHeader, account)
	s.Handler().ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

// poolResponsesAsk posts body to magpie's /v1/responses from this
// computer, as an agent does.
func poolResponsesAsk(t *testing.T, s *Server, body string) (int, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/v1/responses", strings.NewReader(body))
	req.RemoteAddr = "127.0.0.1:5000"
	req.Header.Set("Authorization", "Bearer magpie")
	s.Handler().ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

var pinPaths = map[string]string{"/v1/responses": "pool/gpt-5.5", CodexPath + "/responses": "pool/gpt-5.5"}

// X-Magpie-Account names the account that answers, over the one routing
// would pick first (acct-1), on magpie's endpoint and on
// Codex's; the header isn't sent on, and the trace says it was pinned.
func TestAccountPinned(t *testing.T) {
	heads := twoAccounts(t)
	s := New()
	for path, model := range pinPaths {
		*heads = nil
		code, body := pinnedPost(t, s, path, model, "Spare@example.com")
		if code != 200 || !strings.Contains(body, "from acct-2") {
			t.Fatalf("%s: %d %s", path, code, body)
		}
		if len(*heads) != 1 || (*heads)[0].Get("chatgpt-account-id") != "acct-2" {
			t.Fatalf("%s: upstream %v", path, *heads)
		}
		if (*heads)[0].Get(AccountHeader) != "" {
			t.Errorf("%s: %s went upstream", path, AccountHeader)
		}
		r := s.trace.routes[len(s.trace.routes)-1]
		if r.Pinned != "Spare@example.com" || len(r.Order) != 1 || r.Order[0].Who != "spare@example.com" {
			t.Errorf("%s: route pinned %q order %+v", path, r.Pinned, r.Order)
		}
	}
	// the first account, by its user, is pinned as well
	*heads = nil
	if code, body := pinnedPost(t, s, "/v1/responses", "pool/gpt-5.5", "me@example.com"); code != 200 || !strings.Contains(body, "from acct-1") {
		t.Fatalf("own account: %d %s", code, body)
	}
}

func TestPinnedAccountLocalModelList(t *testing.T) {
	heads := twoAccounts(t)
	const who = "spare@example.com"
	if err := provider.SetAccountModels("pool", who, []string{"gpt-5.4-mini"}); err != nil {
		t.Fatal(err)
	}
	s := New()
	for _, on := range []bool{true, false} {
		if !on {
			if err := provider.SetLoginOn("pool", who, false); err != nil {
				t.Fatal(err)
			}
		}
		code, body := pinnedPost(t, s, "/v1/responses", "pool/gpt-5.5", who)
		if code != http.StatusBadRequest || !strings.Contains(body, who) || !strings.Contains(body, "gpt-5.5") || !strings.Contains(body, "account-models") || strings.Contains(body, "plan doesn't list") {
			t.Errorf("account on=%t: %d %s", on, code, body)
		}
	}
	if len(*heads) != 0 {
		t.Errorf("local model list rejection reached the vendor %d times", len(*heads))
	}
}

// An account magpie doesn't have is an error, not another account's reply.
func TestAccountPinnedUnknown(t *testing.T) {
	heads := twoAccounts(t)
	s := New()
	for path, model := range pinPaths {
		code, body := pinnedPost(t, s, path, model, "nobody@example.com")
		if code != 404 || !strings.Contains(body, "nobody@example.com") || !strings.Contains(body, "spare@example.com") {
			t.Fatalf("%s: %d %s", path, code, body)
		}
	}
	if len(*heads) != 0 {
		t.Fatalf("asked upstream: %v", *heads)
	}
}

// A resting account pinned is an error saying so, with the other account,
// ready, not asked in its place.
func TestAccountPinnedResting(t *testing.T) {
	heads := twoAccounts(t)
	restingUntil.Lock()
	restingUntil.m["pool@me@example.com"] = time.Now().Add(time.Hour)
	restingUntil.note["pool@me@example.com"] = Rest{Why: failQuota}
	restingUntil.Unlock()
	t.Cleanup(func() {
		restingUntil.Lock()
		delete(restingUntil.m, "pool@me@example.com")
		delete(restingUntil.note, "pool@me@example.com")
		restingUntil.Unlock()
	})
	s := New()
	for path, model := range pinPaths {
		code, body := pinnedPost(t, s, path, model, "me@example.com")
		if code != 429 || !strings.Contains(body, "rests until") {
			t.Fatalf("%s: %d %s", path, code, body)
		}
	}
	if len(*heads) != 0 {
		t.Fatalf("asked upstream: %v", *heads)
	}
	// unpinned, the other one answers
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/v1/responses", strings.NewReader(`{"model":"pool/gpt-5.5","stream":true,"input":"ping"}`))
	req.Header.Set("Authorization", "Bearer magpie")
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "from acct-2") {
		t.Fatalf("unpinned: %d %s", rec.Code, rec.Body.String())
	}
}

// An account whose user isn't ASCII (StockRabbit's 北冥, plugins#615) is
// named percent-encoded, as fetch can send no other header value; it is
// pinned as its user, on magpie's endpoint and on Codex's, and the trace
// names it decoded.
func TestAccountPinnedPercentEncoded(t *testing.T) {
	heads := namedPool(t, "北冥")
	s := New()
	for path, model := range pinPaths {
		*heads = nil
		code, body := pinnedPost(t, s, path, model, url.PathEscape("北冥"))
		if code != 200 || !strings.Contains(body, "from acct-2") {
			t.Fatalf("%s: %d %s", path, code, body)
		}
		if len(*heads) != 1 || (*heads)[0].Get("chatgpt-account-id") != "acct-2" {
			t.Fatalf("%s: upstream %v", path, *heads)
		}
		if r := s.trace.routes[len(s.trace.routes)-1]; r.Pinned != "北冥" || len(r.Order) != 1 || r.Order[0].Who != "北冥" {
			t.Errorf("%s: route pinned %q order %+v", path, r.Pinned, r.Order)
		}
	}
	// one it doesn't have is named decoded in the error
	code, body := pinnedPost(t, s, "/v1/responses", "pool/gpt-5.5", url.PathEscape("南海"))
	if code != 404 || !strings.Contains(body, "南海") || !strings.Contains(body, "北冥") {
		t.Fatalf("unknown: %d %s", code, body)
	}
	// a value that isn't an encoding is the name as written
	if got := pinnedName("50%off"); got != "50%off" {
		t.Errorf("pinnedName(50%%off) = %q", got)
	}
	if got := pinnedName("%E5%8C"); got != "%E5%8C" {
		t.Errorf("pinnedName(half a rune) = %q", got)
	}
}
