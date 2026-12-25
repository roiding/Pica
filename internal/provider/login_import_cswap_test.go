package provider

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// cswapWith is the cswap export with each account's expiresAt as given
// (a missing one taken out).
func cswapWith(t *testing.T, at map[string]int64) string {
	t.Helper()
	b, err := os.ReadFile("testdata/cswap_0.29.0_export.json")
	if err != nil {
		t.Fatal(err)
	}
	var x map[string]any
	if err := json.Unmarshal(b, &x); err != nil {
		t.Fatal(err)
	}
	for _, a := range x["accounts"].([]any) {
		a := a.(map[string]any)
		o := a["credentials"].(map[string]any)["claudeAiOauth"].(map[string]any)
		if v, ok := at[a["email"].(string)]; ok && v != 0 {
			o["expiresAt"] = v
		} else if ok {
			delete(o, "expiresAt")
		}
	}
	out, _ := json.Marshal(x)
	return string(out)
}

// StringKe (#4532): importing a cswap export of the account Claude Code
// is signed in to wrote the file's sign-in over Claude Code's own. cswap
// exports what it saved when it last switched; Claude Code has refreshed
// since, and each refresh spends the refresh token before it, so the
// file's was spent and Claude Code was signed out. A sign-in magpie has
// that is no older than the file's (by expiresAt, which each refresh moves
// on) is kept, Claude Code's own or a saved one; a newer one in the file
// is taken, as before.
func TestImportCswapKeepsNewerSignIn(t *testing.T) {
	now := time.Now()
	setup := func(t *testing.T) (cred string) {
		home := claudeHome(t)
		cred = claudeSignIn(t, home, now.Add(time.Hour)) // refresh token sk-ant-ort01-old
		writeFile(t, filepath.Join(home, ".claude.json"), map[string]any{"oauthAccount": map[string]any{
			"emailAddress": "max@x.com", "accountUuid": "acct-max", "organizationUuid": "org-max"}})
		forgetClaudeCredential()
		rememberLogins(true)
		return cred
	}
	liveToken := func(t *testing.T, cred string) string {
		t.Helper()
		b, _ := os.ReadFile(cred)
		c, _ := parseClaudeCredentials(b)
		return c.OAuth.RefreshToken
	}
	t.Run("older than Claude Code's", func(t *testing.T) {
		cred := setup(t)
		rs, err := ImportLogins(context.Background(), "claude", []string{cswapWith(t, map[string]int64{"max@x.com": now.Add(-time.Hour).UnixMilli()})})
		if err != nil {
			t.Fatal(err)
		}
		if got := importStatuses(rs); got != "max@x.com:exists,team@x.com:added" || rs[0].Error == "" {
			t.Fatalf("got %s %+v", got, rs)
		}
		if tok := liveToken(t, cred); tok != "sk-ant-ort01-old" {
			t.Fatalf("Claude Code's sign-in written over with the file's spent one: %s", tok)
		}
	})
	t.Run("not dated", func(t *testing.T) {
		cred := setup(t)
		rs, err := ImportLogins(context.Background(), "claude", []string{cswapWith(t, map[string]int64{"max@x.com": 0})})
		if err != nil {
			t.Fatal(err)
		}
		if got := importStatuses(rs); got != "max@x.com:exists,team@x.com:added" || liveToken(t, cred) != "sk-ant-ort01-old" {
			t.Fatalf("got %s, live %s", got, liveToken(t, cred))
		}
	})
	t.Run("newer than Claude Code's", func(t *testing.T) {
		cred := setup(t)
		rs, err := ImportLogins(context.Background(), "claude", []string{cswapWith(t, map[string]int64{"max@x.com": now.Add(3 * time.Hour).UnixMilli()})})
		if err != nil {
			t.Fatal(err)
		}
		if got := importStatuses(rs); got != "max@x.com:updated,team@x.com:added" || liveToken(t, cred) != "sk-ant-ort01-ref-max" {
			t.Fatalf("got %s, live %s", got, liveToken(t, cred))
		}
	})
	t.Run("older than a saved one", func(t *testing.T) {
		setup(t)
		// team saved as Claude Code last had it, refreshed two hours on
		c := claudeCredentials{raw: map[string]any{}, OAuth: claudeAuth{AccessToken: "sk-ant-oat01-acc-team", RefreshToken: "sk-ant-ort01-ref-team",
			ExpiresAt: now.Add(2 * time.Hour).UnixMilli(), Scopes: claudeImportScopes}}
		l, err := claudeLogin(c, map[string]any{"emailAddress": "team@x.com", "accountUuid": "acct-team", "organizationUuid": "org-acme"})
		if err != nil {
			t.Fatal(err)
		}
		loginsMu.Lock()
		err = writeLogins(upsertLogin(readLogins(), l))
		loginsMu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
		older := strings.ReplaceAll(cswapWith(t, map[string]int64{"team@x.com": now.Add(time.Hour).UnixMilli()}), "ref-team", "ref-team-older")
		rs, err := ImportLogins(context.Background(), "claude", []string{older})
		if err != nil {
			t.Fatal(err)
		}
		if got := importStatuses(rs); !strings.Contains(got, "team@x.com:exists") {
			t.Fatalf("got %s", got)
		}
		for _, l := range readLogins() {
			if l.User == "team@x.com" && loginRefreshToken(l) != "sk-ant-ort01-ref-team" {
				t.Fatalf("team's saved sign-in replaced by an older one: %s", loginRefreshToken(l))
			}
		}
	})
}
