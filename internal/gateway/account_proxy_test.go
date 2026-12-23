package gateway

import (
	"context"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/netproxy"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
)

// chatgptAt stands in for a plugin backend, or for a proxy in front of
// it: it notes each request's path and account (chatgpt-account-id), and
// answers a turn for acct-1 and acct-2 with their allowance used up, so a
// turn moves on through every account, and acct-3's with "pong".
type chatgptAt struct {
	mu   sync.Mutex
	name string
	got  []string // "<path> <account>"
}

func (c *chatgptAt) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	io.ReadAll(r.Body)
	acct := r.Header.Get("chatgpt-account-id")
	c.mu.Lock()
	c.got = append(c.got, r.URL.Path+" "+acct)
	c.mu.Unlock()
	switch {
	case strings.HasSuffix(r.URL.Path, "/responses"):
		if acct != "acct-3" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(429)
			io.WriteString(w, `{"error":{"type":"usage_limit_reached","message":"The usage limit has been reached","plan_type":"plus","resets_in_seconds":7200}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, sse(
			`data: {"type":"response.created","response":{"id":"r1","model":"gpt-5.5"}}`,
			`data: {"type":"response.output_text.delta","delta":"pong via `+c.name+`"}`,
			`data: {"type":"response.completed","response":{"id":"r1","usage":{"input_tokens":7,"output_tokens":1}}}`))
	case strings.HasSuffix(r.URL.Path, "/wham/usage"):
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"plan":"plus","windows":[{"name":"5 hours","used":10}]}`)
	default:
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"models":[]}`)
	}
}

// saw is the accounts sent a request to a path ending in suffix.
func (c *chatgptAt) saw(suffix string) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []string
	for _, g := range c.got {
		if path, acct, _ := strings.Cut(g, " "); strings.HasSuffix(path, suffix) {
			out = append(out, acct)
		}
	}
	return out
}

func (c *chatgptAt) reset() {
	c.mu.Lock()
	c.got = nil
	c.mu.Unlock()
}

func TestAccountProxy(t *testing.T) {
	fresh(t)
	for _, k := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy", "ALL_PROXY", "all_proxy", "NO_PROXY", "no_proxy"} {
		t.Setenv(k, "")
	}
	own, shared, global, vendor := &chatgptAt{name: "own"}, &chatgptAt{name: "shared"}, &chatgptAt{name: "global"}, &chatgptAt{name: "vendor"}
	var servers []*httptest.Server
	for _, h := range []http.Handler{own, shared, global, vendor} {
		s := httptest.NewServer(h)
		t.Cleanup(s.Close)
		servers = append(servers, s)
	}
	ownProxy, sharedProxy, globalProxy, backend := servers[0], servers[1], servers[2], servers[3]
	all := []*chatgptAt{own, shared, global, vendor}
	resetAll := func() {
		for _, x := range all {
			x.reset()
		}
	}

	st := settings.Load()
	st.Proxy = globalProxy.URL
	if err := settings.Save(st); err != nil {
		t.Fatal(err)
	}
	installPoolEndpoints(t, "http://vendor.invalid/v1", backend.URL+"/v1", "me@example.com", "spare@example.com", "third@example.com")
	findPool := func() *provider.Provider {
		t.Helper()
		pool, err := provider.Find("pool")
		if err != nil {
			t.Fatal(err)
		}
		return pool
	}
	p := findPool()
	bad := *p
	bad.AccountProxies = map[string]string{"spare@example.com": "ftp://10.0.0.1:21"}
	if err := provider.Save(bad); err == nil {
		t.Fatal("an account's ftp:// proxy was taken")
	}
	p.Proxy = sharedProxy.URL
	p.AccountProxies = map[string]string{"Me@Example.com": " " + ownProxy.URL + " ", "spare@example.com": "direct", "third@example.com": ""}
	if err := provider.Save(*p); err != nil {
		t.Fatal(err)
	}
	if p = findPool(); p.Proxy != sharedProxy.URL || len(p.AccountProxies) != 2 ||
		p.AccountProxies["me@example.com"] != ownProxy.URL || p.AccountProxies["spare@example.com"] != "direct" {
		t.Fatalf("kept %q %v", p.Proxy, p.AccountProxies)
	}
	b, err := os.ReadFile(provider.Path())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"accountProxies"`) || strings.Contains(string(b), "third@example.com") {
		t.Fatalf("providers.json: %s", b)
	}

	for _, account := range p.AccountsOn() {
		user := account.Account.User
		want := map[string]string{"me@example.com": ownProxy.URL, "spare@example.com": "direct", "third@example.com": sharedProxy.URL}[user]
		if got := netproxy.Choice(account.Via(t.Context())); got != want {
			t.Fatalf("%s's request proxy %q, want %q", user, got, want)
		}
		if got := netproxy.Choice(provider.ViaLogin(t.Context(), "pool", user)); got != want {
			t.Fatalf("%s's usage proxy %q, want %q", user, got, want)
		}
	}
	code, body := poolPost(t, New())
	if code != 200 || !strings.Contains(body, "pong via shared") {
		t.Fatalf("turn: %d %s", code, body)
	}
	want := func(what, suffix string, by map[*chatgptAt][]string) {
		t.Helper()
		for _, x := range all {
			if got := sorted(x.saw(suffix)...); !slices.Equal(got, by[x]) {
				t.Fatalf("%s: %s was sent %v, want %v", what, x.name, got, by[x])
			}
		}
	}
	want("turn", "/responses", map[*chatgptAt][]string{own: {"acct-1"}, vendor: {"acct-2"}, shared: {"acct-3"}})

	// each account's usage goes the same ways
	usage := func() {
		t.Helper()
		resetAll()
		for _, u := range []string{"me@example.com", "spare@example.com", "third@example.com"} {
			provider.StaleAllowance("plugin:pool", u)
		}
		readings := provider.LoginUsage(t.Context(), "plugin:pool")
		if len(readings) != 3 {
			t.Fatalf("usage: got %v, want three accounts", readings)
		}
		for user, quota := range readings {
			if quota.Error != "" || quota.Plan != "plus" {
				t.Fatalf("%s's usage: %+v", user, quota)
			}
		}
	}
	usage()
	want("usage", "/wham/usage", map[*chatgptAt][]string{own: {"acct-1"}, vendor: {"acct-2"}, shared: {"acct-3"}})

	p = findPool()
	delete(p.AccountProxies, "me@example.com")
	if err := provider.Save(*p); err != nil {
		t.Fatal(err)
	}
	usage()
	want("acct-1 following provider", "/wham/usage", map[*chatgptAt][]string{vendor: {"acct-2"}, shared: sorted("acct-1", "acct-3")})
	p = findPool()
	p.Proxy = ""
	if err := provider.Save(*p); err != nil {
		t.Fatal(err)
	}
	usage()
	want("provider following global", "/wham/usage", map[*chatgptAt][]string{vendor: {"acct-2"}, global: sorted("acct-1", "acct-3")})
}

func sorted(s ...string) []string { slices.Sort(s); return s }

// A Claude Code run for one of its accounts (the bridge's, a warm-up's)
// gets that account's own proxy in its *_PROXY, or else Claude's.
func TestClaudeAccountProxyEnv(t *testing.T) {
	fresh(t)
	for _, k := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy", "ALL_PROXY", "all_proxy"} {
		t.Setenv(k, "")
	}
	os.MkdirAll(filepath.Dir(provider.Path()), 0o755)
	os.WriteFile(provider.Path(), []byte(`{"providers":[{"id":"claude","key":"","proxy":"http://10.0.0.9:7890","accountProxies":{"a@example.com":"socks5://10.0.0.8:1080","b@example.com":"direct"}}]}`), 0o600)
	env := func(user string) string {
		for _, kv := range netproxy.EnvWith(claudeProxy(provider.ViaLogin(context.Background(), "claude", user)), []string{"PATH=/bin"}) {
			if v, ok := strings.CutPrefix(kv, "HTTPS_PROXY="); ok {
				return v
			}
		}
		return ""
	}
	for user, want := range map[string]string{"A@example.com": "socks5://10.0.0.8:1080", "b@example.com": "", "c@example.com": "http://10.0.0.9:7890"} {
		if got := env(user); got != want {
			t.Errorf("%s: HTTPS_PROXY %q, want %q", user, got, want)
		}
	}
}

// Each of a provider's keys goes through its own proxy (Beyfish_Wang on
// X: 不同 key 走不同的代理): of three keys, the first through the proxy it
// names, the second direct though the provider and Settings both name one,
// and the third, following the provider's, through the provider's — a turn
// moved over all three by the first two's 429s. A key removed takes its
// proxy with it, and a key's ftp:// proxy is refused.
func TestKeyProxy(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	for _, k := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy", "ALL_PROXY", "all_proxy", "NO_PROXY", "no_proxy"} {
		t.Setenv(k, "")
	}
	restingUntil.Lock()
	restingUntil.m = map[string]time.Time{}
	restingUntil.Unlock()
	type seen struct {
		mu   sync.Mutex
		keys []string
	}
	// each stands in for the vendor, or for a proxy in front of it: it
	// notes the key, and answers k-3 alone
	var own, provs, global, vendor seen
	var servers []*httptest.Server
	for _, x := range []*seen{&own, &provs, &global, &vendor} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			io.ReadAll(r.Body)
			key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			x.mu.Lock()
			x.keys = append(x.keys, key)
			x.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			if key != "k-3" {
				w.WriteHeader(429)
				io.WriteString(w, `{"error":{"type":"rate_limit_error","message":"rate limited"}}`)
				return
			}
			io.WriteString(w, `{"id":"from-`+key+`","choices":[]}`)
		}))
		t.Cleanup(s.Close)
		servers = append(servers, s)
	}
	ownProxy, provProxy, globalProxy, backend := servers[0], servers[1], servers[2], servers[3]
	// the vendor at a name no proxy stands in front of (loopback never goes
	// through one): dialled directly, vendor.test is the backend
	var d net.Dialer
	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		if host, _, _ := net.SplitHostPort(addr); strings.HasSuffix(host, ".test") {
			addr = backend.Listener.Addr().String()
		}
		return d.DialContext(ctx, network, addr)
	}
	st := settings.Load()
	st.Proxy = globalProxy.URL
	if err := settings.Save(st); err != nil {
		t.Fatal(err)
	}
	p := provider.Provider{ID: "relay", Name: "Relay", Chat: "http://vendor.test/v1", Models: []string{"m1"}, Key: "k-1",
		Keys: []provider.KeyAccount{{Key: "k-2"}, {Key: "k-3"}}, Proxy: provProxy.URL}
	p.AccountProxies = map[string]string{provider.KeyID("k-2"): "ftp://10.0.0.1:21"}
	if err := provider.Save(p); err == nil {
		t.Fatal("a key's ftp:// proxy was taken")
	}
	p.AccountProxies = map[string]string{provider.KeyID("k-1"): " " + ownProxy.URL + " ", provider.KeyID("k-2"): "direct", provider.KeyID("k-3"): "", "gone": ownProxy.URL}
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
	got, _ := provider.Find("relay")
	if want := map[string]string{provider.KeyID("k-1"): ownProxy.URL, provider.KeyID("k-2"): "direct"}; !maps.Equal(got.AccountProxies, want) {
		t.Fatalf("kept %v, want %v", got.AccountProxies, want)
	}

	s := New()
	s.client = &http.Client{Transport: netproxy.Dispatch(&http.Transport{Proxy: netproxy.Func, DialContext: dial, ResponseHeaderTimeout: 10 * time.Second})}
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"relay/m1","messages":[{"role":"user","content":"hi"}]}`)))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "from-k-3") {
		t.Fatalf("turn: %d %s", rec.Code, rec.Body.String())
	}
	for _, c := range []struct {
		name string
		x    *seen
		want []string
	}{{"own", &own, []string{"k-1"}}, {"vendor", &vendor, []string{"k-2"}}, {"provider's", &provs, []string{"k-3"}}, {"global", &global, nil}} {
		if !slices.Equal(c.x.keys, c.want) {
			t.Fatalf("%s proxy was sent %v, want %v", c.name, c.x.keys, c.want)
		}
	}

	// the first key removed: its proxy goes with it
	if err := provider.RemoveKey("relay", provider.KeyID("k-1")); err != nil {
		t.Fatal(err)
	}
	if got, _ = provider.Find("relay"); !maps.Equal(got.AccountProxies, map[string]string{provider.KeyID("k-2"): "direct"}) {
		t.Fatalf("after removing k-1: %v", got.AccountProxies)
	}
}
