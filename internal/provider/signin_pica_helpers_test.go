package provider

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func importStatuses(rs []ImportedAccount) string {
	var out []string
	for _, r := range rs {
		out = append(out, r.User+":"+r.Status)
	}
	return strings.Join(out, ",")
}

func setProxies(t *testing.T, id, proxy string, accountProxies map[string]string) {
	t.Helper()
	f, err := read()
	if err != nil {
		t.Fatal(err)
	}
	f.Providers = slices.DeleteFunc(f.Providers, func(p Provider) bool { return p.ID == id })
	f.Providers = append(f.Providers, Provider{ID: id, Proxy: proxy, AccountProxies: accountProxies})
	if err := store(f); err != nil {
		t.Fatal(err)
	}
}

func resetLoginUsage(t *testing.T) {
	t.Helper()
	clear := func() {
		loginUsageCache.Lock()
		loginUsageCache.m, loginUsageCache.pending = nil, nil
		loginUsageCache.Unlock()
	}
	clear()
	t.Cleanup(clear)
}

const signInDeadline = 90 * time.Second

func claudeAuthFixture(t *testing.T, lapse string) (Provider, savedLogin) {
	t.Helper()
	testHome := claudeHome(t)
	noAnthropic(t)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	claudeSignIn(t, testHome, time.Now().Add(time.Hour))
	writeFile(t, filepath.Join(testHome, ".claude.json"), map[string]any{"oauthAccount": map[string]any{"emailAddress": "own@example.com"}})
	side := savedLogin{Agent: "claude", User: "side@example.com", On: true, Plan: "max", Seen: time.Now().Add(-time.Hour), Lapsed: lapse,
		Auth: mustJSONRaw(t, map[string]any{"claudeAiOauth": map[string]any{
			"accessToken": "old-access", "refreshToken": "old-refresh", "expiresAt": time.Now().Add(time.Hour).UnixMilli(), "subscriptionType": "max",
		}})}
	writeFile(t, loginsPath(), []savedLogin{side})
	forgetAccountCaches()
	p, ok := find(All(), "claude")
	if !ok {
		t.Fatal("own Claude account missing")
	}
	if p.Account.User != "own@example.com" || p.Account.Unnamed() {
		t.Fatalf("own account named by its profile: %q unnamed %v", p.Account.User, p.Account.Unnamed())
	}
	return p, side
}

func noAnthropic(t *testing.T) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("asked Anthropic: %s %s", r.Method, r.URL)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)
	old := claudeBase
	claudeBase = srv.URL
	t.Cleanup(func() { claudeBase = old })
}

func writeClaudeDirCredentials(t *testing.T, user, access, refresh string) string {
	t.Helper()
	dir := claudeAccountDir(user)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, ".credentials.json")
	writeFile(t, path, map[string]any{"claudeAiOauth": map[string]any{
		"accessToken": access, "refreshToken": refresh, "expiresAt": 0, "subscriptionType": "max",
	}})
	return path
}

func fakeCodexTokens(t *testing.T, hold chan struct{}) *atomic.Int32 {
	t.Helper()
	var trades atomic.Int32
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		trades.Add(1)
		if hold != nil {
			<-hold
		}
		if r.Form.Get("code") != "cx" || r.Form.Get("code_verifier") == "" || !strings.HasSuffix(r.Form.Get("redirect_uri"), "/auth/callback") {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": "invalid_grant", "error_description": "bad code"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id_token":      fakeJWT(map[string]any{"email": "cx@example.com", "https://api.openai.com/auth": map[string]any{"chatgpt_plan_type": "plus", "chatgpt_account_id": "acct-cx"}}),
			"access_token":  fakeJWT(map[string]any{"exp": float64(time.Now().Add(time.Hour).Unix())}),
			"refresh_token": "r-cx",
		})
	}))
	t.Cleanup(fake.Close)
	oldToken, oldAddress := codexTokenURL, codexCallbackAddr
	t.Cleanup(func() { codexTokenURL, codexCallbackAddr = oldToken, oldAddress })
	codexTokenURL = fake.URL
	listener, _ := net.Listen("tcp", "127.0.0.1:0")
	codexCallbackAddr = listener.Addr().String()
	_ = listener.Close()
	return &trades
}

func callbackAddress(t *testing.T, state SignInState, code, callbackState string) string {
	t.Helper()
	u, err := url.Parse(state.URL)
	if err != nil {
		t.Fatal(err)
	}
	query := u.Query()
	if callbackState == "" {
		callbackState = query.Get("state")
	}
	return query.Get("redirect_uri") + "?" + url.Values{"code": {code}, "state": {callbackState}}.Encode()
}
