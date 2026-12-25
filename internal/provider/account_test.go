package provider

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/settings"
)

// fakeJWT is a token whose payload is the given claims; nobody checks the
// signature, so "sig" will do.
func fakeJWT(claims map[string]any) string {
	b, _ := json.Marshal(claims)
	return "h." + base64.RawURLEncoding.EncodeToString(b) + ".sig"
}

func writeFile(t *testing.T, path string, v any) {
	t.Helper()
	b, _ := json.Marshal(v)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

// accountFixture gives Find a signed-in plugin account without a host or
// network. An endpoint saved with a key would be a relay on the next read.
func accountFixture(t *testing.T, id, name, user string) {
	t.Helper()
	isolate(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	spec := "@magpie-community/opencode-" + id + "-auth"
	writeFile(t, filepath.Join(settings.Dir(), "plugins.json"), map[string]any{
		"plugins": []map[string]any{{"spec": spec}},
	})
	plugin.UseCached([]plugin.Provider{{
		ID: id, Name: name, Spec: spec,
		Usage: true, SignedIn: true,
		Accounts: []plugin.Account{{Key: id, Type: "oauth", AccountID: user}},
		Models:   []plugin.Model{{ID: "gpt-5.5", Name: "GPT-5.5"}},
	}})
	t.Cleanup(func() { plugin.UseCached(nil) })
	writePluginAuth(t, map[string]any{id: map[string]any{
		"type": "oauth", "refresh": "r-" + id, "access": "a-" + id, "expires": 9e15, "accountId": user,
	}})
	saveLogins(t, savedLogin{Agent: "plugin:" + id, User: user, Home: id, On: true})
}

func addPluginFixtureAccount(t *testing.T, id, user string) {
	t.Helper()
	pp, ok := PluginOf(id)
	if !ok {
		t.Fatalf("no plugin fixture for %s", id)
	}
	key := id + "#" + user
	pp.Accounts = append(pp.Accounts, plugin.Account{Key: key, Type: "oauth", AccountID: user})
	plugin.UseCached([]plugin.Provider{pp})
	auth := make(map[string]any, len(pp.Accounts))
	for _, account := range pp.Accounts {
		auth[account.Key] = map[string]any{
			"type": "oauth", "refresh": "r-" + account.Key, "access": "a-" + account.Key,
			"expires": 9e15, "accountId": account.AccountID,
		}
	}
	writePluginAuth(t, auth)
	rows := make([]savedLogin, 0, len(pp.Accounts))
	for _, account := range pp.Accounts {
		rows = append(rows, savedLogin{Agent: "plugin:" + id, User: account.AccountID, Home: account.Key, On: true})
	}
	saveLogins(t, rows...)
	ForgetAccounts()
}

// signIn writes a Codex and a Copilot login into a temp home.
func signIn(t *testing.T) string {
	t.Helper()
	isolate(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // Windows: os.UserHomeDir reads this, not HOME
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	exp := float64(time.Now().Add(time.Hour).Unix())
	writeFile(t, filepath.Join(home, ".codex", "auth.json"), map[string]any{
		"auth_mode": "chatgpt",
		"tokens": map[string]any{
			"id_token":      fakeJWT(map[string]any{"email": "me@example.com", "https://api.openai.com/auth": map[string]any{"chatgpt_plan_type": "pro", "chatgpt_account_id": "acct-1"}}),
			"access_token":  fakeJWT(map[string]any{"exp": exp}),
			"refresh_token": "r", "account_id": "acct-1",
		},
	})
	// Codex lists its models in its own cache; magpie reads that, nothing else.
	writeFile(t, filepath.Join(home, ".codex", "models_cache.json"), map[string]any{
		"models": []any{map[string]any{"slug": "gpt-5.5", "display_name": "GPT-5.5", "visibility": "list", "priority": 1}},
	})
	writeFile(t, filepath.Join(home, ".config", "github-copilot", "apps.json"), map[string]any{
		"github.com:Iv1.x": map[string]any{"user": "octocat", "oauth_token": "gho_x"},
	})
	return home
}

// isolate keeps tests off the machine's own Claude Code Keychain
// logins and forgets anything a previous test cached.
func isolate(t testing.TB) {
	t.Helper()
	// nor a read a test before it left running, though it isolated nothing
	endReadsOut(t, "before the test")
	oldKeychain, oldBase, oldExe := claudeKeychain, claudeBase, claudeExecutable
	oldDevin := DevinExecutable
	// a read this test leaves running ends with it (#3174): registered
	// first, this runs after every other cleanup, with the test's fakes
	// let go
	t.Cleanup(func() { endReadsOut(t, "after the test") })
	claudeKeychain = false
	claudeExecutable = func() string { return "" }
	// the machine's own devin, if it has one, is no test's
	DevinExecutable = func() string { return "" }
	// nor the login shell's Gemini key (agy's, import_agy.go)
	oldAgyEnv := agyLoginEnv
	agyLoginEnv = func(string) string { return "" }
	t.Cleanup(func() { agyLoginEnv = oldAgyEnv })
	// nor agy's keyring entry (#1908): a test switching agy's account
	// gets a stand-in of its own, never the system's
	oldAgyKeyring := agyKeyringHere
	agyKeyringHere = func() (agyKeyring, error) { return nil, errors.New("no system keyring in tests") }
	t.Cleanup(func() { agyKeyringHere = oldAgyKeyring })
	// nor a keychain read another test made, or what it read (#9846)
	endKeychainRuns(t)
	t.Cleanup(func() { endKeychainRuns(t) })
	forgetClaudeCredential()
	forgetClaudeStatus()
	devinStatus.forget()
	// nor Codex's keychain item (#2367): a test's has nothing in it,
	// whatever the system
	oldCodexKeychain, oldCodexHere := codexKeychain, codexKeychainHere
	codexKeychain = &fakeKeychain{}
	resetCodexKeychain()
	// a test's keychain answers at once: however loaded the machine, a
	// read isn't taken for one waiting on a prompt
	oldHold := keychainHold
	keychainHold = time.Minute
	// nor an account's allowance another test read, which LoginUsage and
	// the Usage page share
	loginUsageCache.Lock()
	loginUsageCache.m, loginUsageCache.pending = nil, nil
	loginUsageCache.Unlock()
	// nor what Copilot refused an account, or its sessions and picks: they
	// are kept by GitHub token, and every test signed in (signIn) has the
	// same one
	ForgetCopilotForTest()
	// nor the plans' and keys' cards: PlanQuotas and KeyBalances keep them
	// a minute, and CachedCards hands them on whatever their age
	forgetPlanQuotas()
	ForgetBalances()
	// nor when another test asked a saved account's list
	codexSavedAsked.Lock()
	codexSavedAsked.m = map[string]time.Time{}
	codexSavedAsked.Unlock()
	// nor which Codex sign-in another test's ChatGPT API account was found
	// to be (siwcTwin)
	forgetSIWCTwins()
	t.Cleanup(func() {
		claudeKeychain, claudeBase, claudeExecutable = oldKeychain, oldBase, oldExe
		DevinExecutable = oldDevin
		codexKeychain, codexKeychainHere = oldCodexKeychain, oldCodexHere
		keychainHold = oldHold
		resetCodexKeychain()
		forgetClaudeCredential()
		forgetClaudeStatus()
		devinStatus.forget()
	})
}

// endKeychainRuns waits for the keychain reads run apart from their
// callers (keychainHeld) to end, a minute at most, and drops them and
// what Claude Code's sign-in was last read as: a test that starts one
// that waits (a fake `security` that hangs) lets it go first.
func endKeychainRuns(t testing.TB) {
	t.Helper()
	keychainRuns.Lock()
	runs := slices.Collect(maps.Values(keychainRuns.m))
	keychainRuns.Unlock()
	for _, r := range runs {
		select {
		case <-r.done:
		case <-time.After(time.Minute):
			t.Errorf("a keychain read still ran a minute on")
		}
	}
	keychainRuns.Lock()
	clear(keychainRuns.m)
	keychainRuns.Unlock()
	claudeCacheMu.Lock()
	claudeCacheC, claudeCacheLoc, claudeCacheOK = claudeCredentials{}, claudeCredentialLocation{}, false
	claudeCacheMu.Unlock()
	claudeKeychainUnread.Store(false)
}

// endReadsOut waits for the allowance and usage reads a test left running
// (readsOut). Left to run on, one reads the sign-in in the next test's
// home before that test has written it, and caches that there is none:
// TestClaudeAccountServesModelsListedSinceItsFetch found no Claude
// account, under load only, after TestClaudeAllSignedOutStaysListed's
// InUseLogin left its Allowances read past firstWait (#3174).
func endReadsOut(t testing.TB, when string) {
	t.Helper()
	// a read gives up after 30s
	if n := ReadsOutEnded(time.Minute); n > 0 {
		t.Errorf("%d allowance or usage reads still ran a minute %s", n, when)
	}
}

// claudeSignIn writes a Claude Code OAuth login into a temp home.
func claudeSignIn(t *testing.T, home string, expiry time.Time) string {
	t.Helper()
	path := filepath.Join(home, ".claude", ".credentials.json")
	writeFile(t, path, map[string]any{
		"claudeAiOauth": map[string]any{
			"accessToken": "sk-ant-oat01-old", "refreshToken": "sk-ant-ort01-old",
			"expiresAt": expiry.UnixMilli(), "subscriptionType": "max",
			"scopes": []string{"user:inference", "user:profile"},
		},
		// what magpie must not clobber when it writes a refreshed token back
		"mcpOAuth": map[string]any{"plugin:slack:slack|x": map[string]any{"serverName": "Slack"}},
	})
	return path
}

// claudeHome sets up a temp home with the usual env; the caller adds credentials.
func claudeHome(t *testing.T) string {
	t.Helper()
	isolate(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	// Windows finds the home in USERPROFILE
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	// a plugin host is this test's HOME's: one an earlier test left up
	// would answer a sign-out in that test's files, not these (#6761), so
	// none is up before, and the one this test starts ends with it
	stopPluginHost()
	t.Cleanup(stopPluginHost)
	forgetClaudeCredential()
	return home
}

// stopPluginHost stops a plugin host that is up, so the next call starts
// one under the HOME it is made in.
func stopPluginHost() {
	if plugin.Running() {
		plugin.Restart()
	}
}

func TestLastRole(t *testing.T) {
	for body, want := range map[string]string{
		`{"messages":[{"role":"system"},{"role":"user"}]}`: "user",
		`{"messages":[{"role":"user"},{"role":"tool"}]}`:   "tool",
		`{"input":"hi"}`: "user",
		`{"input":[{"role":"user","content":"hi"}]}`:                                                                       "user",
		`{"input":[{"role":"user"},{"type":"function_call_output","call_id":"c","output":"x"}]}`:                           "",
		`{"messages":[{"role":"user","content":[{"type":"tool_result","tool_use_id":"t","content":"x"}]}]}`:                "tool",
		`{"messages":[{"role":"user","content":[{"type":"tool_result","tool_use_id":"t"},{"type":"text","text":"and"}]}]}`: "user",
		`{"messages":[{"role":"user","content":"hi"}]}`:                                                                    "user",
		`not json`: "",
	} {
		if got := lastRole([]byte(body)); got != want {
			t.Errorf("lastRole(%s) = %q, want %q", body, got, want)
		}
	}
}

func TestCopilotAPIs(t *testing.T) {
	got := copilotAPIs([]string{"/responses", "ws:/responses", "/v1/messages", "/chat/completions", "/embeddings"})
	if strings.Join(got, " ") != "responses anthropic chat" {
		t.Errorf("copilotAPIs = %v", got)
	}
	// a model listed with no supported_endpoints (GPT-4.1, GPT-4o) is
	// served on chat completions alone (#754)
	for _, none := range [][]string{nil, {}} {
		if got := copilotAPIs(none); strings.Join(got, " ") != "chat" {
			t.Errorf("copilotAPIs(%#v) = %v, want chat", none, got)
		}
	}
}

// A sign-in magpie wrote on several lines comes back from `security -w` as
// hex; it is read, and written on one line so Claude Code can read it (#70).
func TestKeychainText(t *testing.T) {
	c := claudeCredentials{OAuth: claudeAuth{AccessToken: "a", RefreshToken: "r", Scopes: []string{"user:inference"}}}
	indented, _ := c.marshal()
	b, wasHex := keychainText([]byte(hex.EncodeToString(indented)))
	if !wasHex {
		t.Fatal("hex not recognised")
	}
	if got, ok := parseClaudeCredentials(b); !ok || got.OAuth.AccessToken != "a" {
		t.Fatalf("parsed %+v %v", got, ok)
	}
	plain := []byte(`{"claudeAiOauth":{"accessToken":"a"}}`)
	if b, wasHex := keychainText(plain); wasHex || string(b) != string(plain) {
		t.Fatal("plain JSON changed")
	}
	if _, wasHex := keychainText([]byte("abcd")); wasHex {
		t.Fatal("hex that isn't JSON taken")
	}
}

// The cached credentials are handed out by value, but their raw blob is one
// map: marshal is called on it from several goroutines at once (the
// gateway's limitHeaders beside a run's own read, CI's -race on 01e66e0f),
// so it must not write into it.
func TestClaudeCredentialsMarshalLeavesTheBlob(t *testing.T) {
	c, ok := parseClaudeCredentials([]byte(`{"claudeAiOauth":{"accessToken":"sk-ant-oat01-a","refreshToken":"sk-ant-ort01-a","expiresAt":1},"mcpOAuth":{"x":{"accessToken":"m"}}}`))
	if !ok {
		t.Fatal("not parsed")
	}
	c.OAuth.AccessToken, c.OAuth.SubscriptionType = "sk-ant-oat01-b", "max"
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if b, err := c.marshal(); err != nil || !strings.Contains(string(b), "sk-ant-oat01-b") || !strings.Contains(string(b), "mcpOAuth") {
				t.Errorf("marshal %s %v", b, err)
			}
		}()
	}
	wg.Wait()
	if o := c.raw["claudeAiOauth"].(map[string]any); o["accessToken"] != "sk-ant-oat01-a" || o["subscriptionType"] != nil {
		t.Fatalf("the blob was written into: %v", o)
	}
}
