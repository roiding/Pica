package gui

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/agentenv"
	"github.com/yetone/magpie/internal/settings"
)

// One account's daily check-in is turned off and on by itself (#1902,
// magicLaLa: 根据每个账号设置是否开启自动签到): off adds it to
// settings.CheckinOff once, on takes it out, another account's entry and
// the plugin's switch are left as they were, and a save of the Settings
// page, which doesn't send it, keeps it.
func TestCheckinAccountSetting(t *testing.T) {
	h := t.TempDir()
	t.Setenv("HOME", h)
	t.Setenv("USERPROFILE", h)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(h, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(h, ".cache"))
	t.Setenv("APPDATA", filepath.Join(h, "AppData", "Roaming"))
	t.Setenv("LOCALAPPDATA", filepath.Join(h, "AppData", "Local"))
	for _, v := range agentenv.Vars {
		t.Setenv(v, "")
	}
	s := settings.Load()
	s.PluginCheckins, s.CheckinOff = map[string]bool{"autoclaw": true}, []string{"autoclaw|u2"}
	if err := settings.Save(s); err != nil {
		t.Fatal(err)
	}
	handler := Handler(nil, nil)
	post := func(path, body string) {
		t.Helper()
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest("POST", path, strings.NewReader(body)))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s %s: %d %s", path, body, rec.Code, rec.Body)
		}
	}
	off := func(want ...string) {
		t.Helper()
		got := settings.Load()
		if !slices.Equal(got.CheckinOff, want) || !got.PluginCheckins["autoclaw"] {
			t.Fatalf("checkinOff %q (want %q), autoclaw pluginCheckins %v", got.CheckinOff, want, got.PluginCheckins)
		}
	}
	post("/api/settings/checkin-account", `{"key":"autoclaw|u1","on":false}`)
	off("autoclaw|u2", "autoclaw|u1")
	post("/api/settings/checkin-account", `{"key":"autoclaw|u1","on":false}`)
	off("autoclaw|u2", "autoclaw|u1")
	post("/api/settings", `{"theme":"dark","pluginCheckins":{"autoclaw":true}}`)
	off("autoclaw|u2", "autoclaw|u1")
	post("/api/settings/checkin-account", `{"key":"autoclaw|u1","on":true}`)
	off("autoclaw|u2")

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("POST", "/api/settings/checkin-account", strings.NewReader(`{"on":false}`)))
	if rec.Code == http.StatusOK {
		t.Fatal("no account, yet saved")
	}
}

// #9907 (wxkwxk666 on X, 参与一键签到): a vendor's check-in, or one of its
// accounts, is left out of Check in all through
// /api/settings/checkin-all; a save of the Settings page, which doesn't
// send them, keeps them, and the daily check-in's own switches are left
// as they were.
func TestCheckinAllSetting(t *testing.T) {
	h := t.TempDir()
	t.Setenv("HOME", h)
	t.Setenv("USERPROFILE", h)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(h, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(h, ".cache"))
	t.Setenv("APPDATA", filepath.Join(h, "AppData", "Roaming"))
	t.Setenv("LOCALAPPDATA", filepath.Join(h, "AppData", "Local"))
	for _, v := range agentenv.Vars {
		t.Setenv(v, "")
	}
	s := settings.Load()
	s.PluginCheckins, s.CheckinOff = map[string]bool{"autoclaw": true}, []string{"autoclaw|u2"}
	if err := settings.Save(s); err != nil {
		t.Fatal(err)
	}
	handler := Handler(nil, nil)
	post := func(path, body string) {
		t.Helper()
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest("POST", path, strings.NewReader(body)))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s %s: %d %s", path, body, rec.Code, rec.Body)
		}
	}
	out := func(keys, bys []string) {
		t.Helper()
		got := settings.Load()
		if !slices.Equal(got.CheckinAllOff, keys) || !slices.Equal(got.CheckinAllOffBy, bys) {
			t.Fatalf("checkinAllOff %q checkinAllOffBy %q, want %q %q", got.CheckinAllOff, got.CheckinAllOffBy, keys, bys)
		}
		if !slices.Equal(got.CheckinOff, []string{"autoclaw|u2"}) || !got.PluginCheckins["autoclaw"] {
			t.Fatalf("the daily check-in's switches moved: %q %v", got.CheckinOff, got.PluginCheckins)
		}
	}
	post("/api/settings/checkin-all", `{"by":"trae","off":false,"skip":["trae|u9"]}`)
	out([]string{"trae|u9"}, nil)
	post("/api/settings/checkin-all", `{"by":"plugin:autoclaw","off":true}`)
	out([]string{"trae|u9"}, []string{"plugin:autoclaw"})
	post("/api/settings", `{"theme":"dark","pluginCheckins":{"autoclaw":true}}`)
	out([]string{"trae|u9"}, []string{"plugin:autoclaw"})
	// an account not signed in here now keeps its own entry for when it is
	post("/api/settings/checkin-all", `{"by":"trae","off":false,"skip":[]}`)
	out([]string{"trae|u9"}, []string{"plugin:autoclaw"})
	post("/api/settings/checkin-all", `{"by":"plugin:autoclaw","off":false}`)
	out([]string{"trae|u9"}, nil)
}
