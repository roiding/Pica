package gui

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/settings"
	"github.com/yetone/magpie/internal/update"
)

// A poll of /api/state, and the state kept for the next start, carry no
// current credentials: a saved proxy's password, the LAN key, the GitHub
// token and an update hook's path, query and token stay on disk. The
// Settings read keeps their safe markers for the page.
func TestPicaStateSendsNoCurrentCredentials(t *testing.T) {
	forgetLastState()
	t.Cleanup(forgetLastState)
	sandboxHome(t)
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("GH_TOKEN", "")
	t.Setenv("MAGPIE_UPDATE_HOOK", "")
	t.Setenv("MAGPIE_UPDATE_HOOK_TOKEN", "")
	const proxyPass = "hunter2-proxy-pass"
	const lanKey = "pica-lan-key-0123"
	const hookToken = "pica-hook-token-0123"
	const githubToken = "{{SECRET_wq2r8n4c}}"

	handler := Handler(nil, nil)
	call := func(method, path, body string) string {
		t.Helper()
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
		if rec.Code != 200 {
			t.Fatalf("%s %s: %d %s", method, path, rec.Code, rec.Body)
		}
		return rec.Body.String()
	}

	call("POST", "/api/proxies/save", `{"name":"Office","url":"http://10.0.0.1:8080","user":"me","pass":"`+proxyPass+`"}`)
	s := settings.Load()
	if len(s.Proxies) != 1 || s.Proxies[0].Pass != proxyPass {
		t.Fatalf("the proxy was not saved: %+v", s.Proxies)
	}
	s.Theme = "dark"
	s.LANKey = lanKey
	s.GitHubToken = githubToken
	s.UpdateHook, s.UpdateHookToken = "http://watchtower:8080/v1/update?key=path", hookToken
	if err := settings.Save(s); err != nil {
		t.Fatal(err)
	}

	fresh := call("GET", "/api/state", "")
	last := call("GET", "/api/state?last=1", "")
	if strings.TrimSpace(last) == "null" {
		t.Fatal("no state was kept for the next start")
	}
	for _, resp := range []struct {
		name, body string
		wantLast   bool
	}{
		{"fresh", fresh, false},
		{"last", last, true},
	} {
		var got struct {
			Last     bool              `json:"last"`
			Settings settings.Settings `json:"settings"`
		}
		if err := json.Unmarshal([]byte(resp.body), &got); err != nil {
			t.Fatalf("%s state: %v", resp.name, err)
		}
		if got.Last != resp.wantLast {
			t.Errorf("%s state last=%v, want %v", resp.name, got.Last, resp.wantLast)
		}
		if got.Settings.Theme != "dark" {
			t.Errorf("%s state lost the theme: %q", resp.name, got.Settings.Theme)
		}
		if len(got.Settings.Proxies) != 0 || got.Settings.LANKey != "" || got.Settings.GitHubToken != "" ||
			got.Settings.UpdateHook != "" || got.Settings.UpdateHookToken != "" {
			t.Errorf("%s state's settings carry credentials: %+v", resp.name, got.Settings)
		}
	}

	// The Settings read keeps the page's safe markers, none of them a secret.
	settingsBody := call("GET", "/api/settings", "")
	var ui struct {
		Proxies []struct {
			HasPass bool `json:"hasPass"`
		} `json:"proxies"`
		UpdateHookHost     string `json:"updateHookHost"`
		UpdateHookTokenSet bool   `json:"updateHookTokenSet"`
		GitHubTokenMask    string `json:"githubTokenMask"`
	}
	if err := json.Unmarshal([]byte(settingsBody), &ui); err != nil {
		t.Fatal(err)
	}
	if len(ui.Proxies) != 1 || !ui.Proxies[0].HasPass || ui.UpdateHookHost != "watchtower:8080" || !ui.UpdateHookTokenSet ||
		ui.GitHubTokenMask == "" || ui.GitHubTokenMask == githubToken {
		t.Fatalf("/api/settings safe markers: %+v", ui)
	}

	for _, body := range []struct {
		name, body string
	}{
		{"fresh state", fresh},
		{"last state", last},
		{"settings", settingsBody},
	} {
		for _, secret := range []string{proxyPass, lanKey, hookToken, "key=path", githubToken} {
			if strings.Contains(body.body, secret) {
				t.Errorf("%s carries %q", body.name, secret)
			}
		}
	}

	got := settings.Load()
	if len(got.Proxies) != 1 || got.Proxies[0].Pass != proxyPass || got.LANKey != lanKey || got.GitHubToken != githubToken || got.UpdateHookToken != hookToken {
		t.Fatal("serving state changed the credentials on disk")
	}
	if h := update.HookOf(got); h.Token != hookToken || h.URL != "http://watchtower:8080/v1/update?key=path" {
		t.Fatal("the update hook token is no longer usable")
	}
}
