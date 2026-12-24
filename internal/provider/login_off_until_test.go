package provider

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/settings"
)

// holdOffClock holds the clock a timed stop is measured against at *now.
func holdOffClock(t *testing.T, now *time.Time) {
	t.Helper()
	old := offClock
	offClock = func() time.Time { return *now }
	t.Cleanup(func() { offClock = old })
}

// savedOf is the saved account of agent named user, as logins.json has it.
func savedOf(t *testing.T, agent, user string) savedLogin {
	t.Helper()
	b, err := os.ReadFile(loginsPath())
	if err != nil {
		t.Fatal(err)
	}
	var ls []savedLogin
	if err := json.Unmarshal(b, &ls); err != nil {
		t.Fatal(err)
	}
	for _, l := range ls {
		if l.Agent == agent && strings.EqualFold(l.User, user) {
			return l
		}
	}
	t.Fatalf("no saved %s %s in %s", agent, user, b)
	return savedLogin{}
}

func usersOn(p *Provider) []string {
	var out []string
	for _, a := range p.AccountsOn() {
		out = append(out, a.Account.User)
	}
	return out
}

// offUntilFixture is a plugin-backed account pool: Pica no longer turns
// an agent's own sign-in into a general provider account, but a plugin's
// accounts still keep the timed stop and hand work to the next account.
func offUntilFixture(t *testing.T, users ...string) *Provider {
	t.Helper()
	const id, name = "offuntilco", "Off Until Co"
	isolate(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	const spec = "@magpie-community/opencode-" + id + "-auth"
	writeFile(t, filepath.Join(settings.Dir(), "plugins.json"), map[string]any{
		"plugins": []map[string]any{{"spec": spec}},
	})
	plugin.UseCached([]plugin.Provider{{
		ID: id, Name: name, Spec: spec,
		Usage: true, SignedIn: true,
		Accounts: pluginAccountsForUsers(id, users),
		Models:   []plugin.Model{{ID: "m", Name: "M"}},
	}})
	t.Cleanup(func() { plugin.UseCached(nil) })
	auth := map[string]any{}
	rows := make([]savedLogin, 0, len(users))
	for i, user := range users {
		key := id
		if i > 0 {
			key = id + "#" + user
		}
		auth[key] = map[string]any{"type": "oauth", "refresh": "r-" + user, "access": "a-" + user, "expires": 9e15, "email": user}
		rows = append(rows, savedLogin{Agent: "plugin:" + id, User: user, Home: key, On: true})
	}
	writePluginAuth(t, auth)
	saveLogins(t, rows...)
	ForgetAccounts()
	p, err := Find(id)
	if err != nil || p.Account == nil {
		t.Fatalf("%s: %+v %v", id, p, err)
	}
	return p
}

func pluginAccountsForUsers(id string, users []string) []plugin.Account {
	out := make([]plugin.Account, 0, len(users))
	for i, user := range users {
		key := id
		if i > 0 {
			key += "#" + user
		}
		out = append(out, plugin.Account{Key: key, Type: "oauth", AccountID: user})
	}
	return out
}

// infiniter on Discord: an account whose month's free allowance is spent
// is stopped for seven days, and is used again by itself after them —
// routing passes it over until then, and takes it again at the time.
func TestTimedOffComesBack(t *testing.T) {
	p := offUntilFixture(t, "me@example.com", "spent@example.com")
	now := time.Date(2026, 12, 2, 23, 30, 0, 0, time.UTC)
	holdOffClock(t, &now)
	if got := usersOn(p); len(got) != 2 {
		t.Fatalf("before: %v", got)
	}

	until := now.Add(7 * 24 * time.Hour)
	if err := SetLoginOffFor("plugin:offuntilco", "spent@example.com", until); err != nil {
		t.Fatal(err)
	}
	// kept with the account, as the time it is
	if s := savedOf(t, "plugin:offuntilco", "spent@example.com"); s.On || s.OffUntil != until.Format(time.RFC3339) {
		t.Fatalf("saved %+v", s)
	}
	check := func(when string, on bool) {
		t.Helper()
		got := usersOn(p)
		if (len(got) == 2) != on || len(got) == 0 || got[0] != "me@example.com" {
			t.Fatalf("%s: accounts on %v, want spent@ on %v", when, got, on)
		}
		for _, l := range Logins("offuntilco") {
			if l.User != "spent@example.com" {
				continue
			}
			if l.On != on || on != (l.OffUntil == nil) || !on && !l.OffUntil.Equal(until) {
				t.Fatalf("%s: listed %+v (off until %v)", when, l, l.OffUntil)
			}
		}
	}
	check("stopped", false)
	now = until.Add(-time.Second)
	check("a second before", false)
	if wakeTimedOff() {
		t.Fatal("woken before its time")
	}

	now = until
	check("at its time", true)
	// and written so, once
	if !wakeTimedOff() {
		t.Fatal("not written as on")
	}
	if s := savedOf(t, "plugin:offuntilco", "spent@example.com"); !s.On || s.OffUntil != "" {
		t.Fatalf("written %+v", s)
	}
	if wakeTimedOff() {
		t.Fatal("written twice")
	}
	check("after", true)
}

// Turned off, or on, by hand while stopped for a while: the time is gone,
// and off stays off.
func TestTimedOffTurnedByHand(t *testing.T) {
	offUntilFixture(t, "me@example.com", "two@example.com")
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	holdOffClock(t, &now)
	if err := SetLoginOffFor("plugin:offuntilco", "two@example.com", now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := SetLoginOn("plugin:offuntilco", "two@example.com", false); err != nil {
		t.Fatal(err)
	}
	if s := savedOf(t, "plugin:offuntilco", "two@example.com"); s.On || s.OffUntil != "" {
		t.Fatalf("off by hand: %+v", s)
	}
	now = now.Add(2 * time.Hour)
	if wakeTimedOff() || savedOf(t, "plugin:offuntilco", "two@example.com").On {
		t.Fatal("an account turned off by hand came back")
	}
	if err := SetLoginOffFor("plugin:offuntilco", "two@example.com", now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := SetLoginOn("plugin:offuntilco", "two@example.com", true); err != nil {
		t.Fatal(err)
	}
	if s := savedOf(t, "plugin:offuntilco", "two@example.com"); !s.On || s.OffUntil != "" {
		t.Fatalf("on by hand: %+v", s)
	}
}

// A time that doesn't read is reached: the account was on before it was
// stopped, and is never left off for good by a value no one can see.
func TestTimedOffUnreadTimeIsOn(t *testing.T) {
	p := offUntilFixture(t, "me@example.com", "odd@example.com")
	loginsMu.Lock()
	ls := readLogins()
	for i := range ls {
		if strings.EqualFold(ls[i].User, "odd@example.com") {
			ls[i].OffUntil = "next tuesday"
		}
	}
	if err := writeLogins(ls); err != nil {
		loginsMu.Unlock()
		t.Fatal(err)
	}
	loginsMu.Unlock()
	ForgetAccounts()
	if got := usersOn(p); len(got) != 2 {
		t.Fatalf("accounts on %v", got)
	}
	// any write from here keeps it on: the next one of the agent's own
	// list, else the loop's
	wakeTimedOff()
	if s := savedOf(t, "plugin:offuntilco", "odd@example.com"); !s.On || s.OffUntil != "" {
		t.Fatalf("not written as on: %+v", s)
	}
}

// The first account in a plugin's pool stopped for a day hands first to
// the next, takes it back at the time, and cannot be stopped when it is
// the only account left in use.
func TestTimedOffSideLogin(t *testing.T) {
	offUntilFixture(t, "a@x.com", "b@x.com")
	current := func() *Provider {
		t.Helper()
		p, err := Find("offuntilco")
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	now := time.Date(2026, 12, 2, 8, 0, 0, 0, time.UTC)
	holdOffClock(t, &now)
	until := now.Add(24 * time.Hour)
	if err := SetLoginOffFor("plugin:offuntilco", "a@x.com", until); err != nil {
		t.Fatal(err)
	}
	ForgetAccounts()
	ls := Logins("offuntilco")
	if len(ls) != 2 || ls[0].User != "b@x.com" || !ls[0].Active || ls[1].On || ls[1].OffUntil == nil || !ls[1].OffUntil.Equal(until) {
		t.Fatalf("stopped: %+v", ls)
	}
	if got := usersOn(current()); len(got) != 1 || got[0] != "b@x.com" {
		t.Fatalf("routing accounts while a is stopped: %v", got)
	}

	now = until
	ForgetAccounts()
	ls = Logins("offuntilco")
	if len(ls) != 2 || ls[0].User != "b@x.com" || !ls[1].On || ls[1].OffUntil != nil {
		t.Fatalf("after the day: %+v", ls)
	}
	if got := usersOn(current()); len(got) != 2 || got[0] != "b@x.com" {
		t.Fatalf("routing accounts after a is back: %v", got)
	}

	if err := SetLoginOffFor("plugin:offuntilco", "b@x.com", now.Add(time.Hour)); err != nil {
		t.Fatalf("with a on again, b can stop: %v", err)
	}
	ForgetAccounts()
	if err := SetLoginOffFor("plugin:offuntilco", "a@x.com", now.Add(time.Hour)); err == nil {
		t.Fatal("the only account in use was stopped")
	}
}
