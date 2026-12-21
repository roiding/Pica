package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// stubPluginCheckin stands in for the accounts of plugins that check in
// themselves (auth.checkin): rs is what checking them in comes to, none
// signed in when rs is nil.
func stubPluginCheckin(t *testing.T, rs []provider.WorkBuddyCheckin) *int {
	t.Helper()
	oldHere, oldHas := checkinPl, hasPlugin
	t.Cleanup(func() { checkinPl, hasPlugin = oldHere, oldHas })
	calls := 0
	hasPlugin = func() bool { return rs != nil }
	checkinPl = func(context.Context) []provider.WorkBuddyCheckin {
		calls++
		return rs
	}
	return &calls
}

// c on the Usage page presses each plugin's daily check-in for its
// accounts at once, as the app's "Check in now" and `magpie accounts
// checkin` do, and says how each stands: the credits and streak, in
// already, or why not.
func TestTUIChecksPluginsIn(t *testing.T) {
	home(t)
	usagePage := model{w: 200, h: 40, page: pageUsage}

	// nothing signed in: said so, nothing asked
	calls := stubPluginCheckin(t, nil)
	m := press(t, usagePage, "c")
	wantFlash(t, m, false, "no check-in plugin account is signed in · only plugins have the daily check-in")
	if *calls != 0 {
		t.Fatal("checked in with no account")
	}

	calls = stubPluginCheckin(t, []provider.WorkBuddyCheckin{{User: "旅行者", By: "plugin:fakeco", Vendor: "FakeCo", Outcome: provider.CheckinClaimed, Credit: 100, Streak: 4, Asked: true}})
	m = press(t, usagePage, "c")
	wantFlash(t, m, true, "FakeCo 旅行者 checked in today +100 · a 4-day streak")
	if strings.Contains(m.flash, "already") || *calls != 1 {
		t.Fatalf("claimed now: %q, %d calls", m.flash, *calls)
	}
	if !strings.Contains(m.View(), "daily check-in") {
		t.Fatalf("the footer doesn't name c:\n%s", m.View())
	}

	// one in already today, one the vendor refused: the error, in red
	stubPluginCheckin(t, []provider.WorkBuddyCheckin{
		{User: "旅行者", By: "plugin:fakeco", Vendor: "FakeCo", Outcome: provider.CheckinDone, Credit: 100, Streak: 4},
		{User: "second", By: "plugin:fakeco", Vendor: "FakeCo", Outcome: provider.CheckinFailed, Msg: "401: token expired"},
	})
	m = press(t, usagePage, "c")
	wantFlash(t, m, false, "FakeCo 旅行者 checked in today +100 · a 4-day streak · already; FakeCo second couldn't check in: 401: token expired")

	stubPluginCheckin(t, []provider.WorkBuddyCheckin{
		{User: "a", By: "plugin:fakeco", Vendor: "FakeCo", Outcome: provider.CheckinIneligible},
		{User: "b", By: "plugin:fakeco", Vendor: "FakeCo", Outcome: provider.CheckinInactive},
	})
	m = press(t, usagePage, "c")
	wantFlash(t, m, true, "FakeCo a isn't eligible for the check-in; FakeCo b: no check-in event now")
}

// A plugin account's line on the Usage page says how today's check-in
// went, as its card in the app does, and points at c while it isn't in.
func TestCheckinOnTheUsageLine(t *testing.T) {
	now := time.Now()
	today := provider.CheckinDay(now)
	win := []provider.QuotaWindow{{Name: "Month", Used: 10}}
	qs := []provider.SubscriptionQuota{
		{Name: "FakeCo", User: "旅行者", Checkins: true, Windows: win, Checkin: &provider.WorkBuddyCheckin{Vendor: "FakeCo", Day: today, Outcome: provider.CheckinClaimed, Credit: 100, Streak: 4}},
		{Name: "FakeCo", User: "second", Checkins: true, Windows: win, Checkin: &provider.WorkBuddyCheckin{Vendor: "FakeCo", Day: "2020-01-01", Outcome: provider.CheckinClaimed}},
		{Name: "FakeCo", User: "third", Checkins: true, Error: "sign-in has expired", Checkin: &provider.WorkBuddyCheckin{Vendor: "FakeCo", Day: today, Outcome: provider.CheckinFailed}},
		{Name: "FakeCo", User: "fourth", Checkins: true, Windows: win, Checkin: &provider.WorkBuddyCheckin{Vendor: "FakeCo", Day: today, Outcome: provider.CheckinOwnApp}},
		{Name: "Codex", User: "me@example.com", Windows: win},
	}
	got := strings.Join(quotaLines(qs, true, false, 200, now), "\n")
	for _, want := range []string{"签到 ✓ +100 · 4-day streak", "second", "签到 not yet today · c", "sign-in has expired   签到 failed · c tries again", "签到 only in FakeCo's own app · check in there"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	for _, l := range strings.Split(got, "\n") {
		if strings.Contains(l, "Codex") && strings.Contains(l, "签到") {
			t.Errorf("a check-in on a Codex line: %s", l)
		}
	}
}

// c checks in the accounts of a plugin that checks in itself (auth.checkin)
// named by the plugin's vendor; a captcha is said as such, not as a failure.
func TestTUIChecksPluginCaptcha(t *testing.T) {
	home(t)
	usagePage := model{w: 200, h: 40, page: pageUsage}
	calls := stubPluginCheckin(t, []provider.WorkBuddyCheckin{
		{User: "a@x", By: "plugin:fakeco", Vendor: "FakeCo", Outcome: provider.CheckinClaimed, Credit: 50, Streak: 3},
		{User: "b@x", By: "plugin:fakeco", Vendor: "FakeCo", Outcome: provider.CheckinCaptcha, Msg: "slide the puzzle"},
	})
	m := press(t, usagePage, "c")
	wantFlash(t, m, true, "FakeCo a@x")
	// the plugin's message says where, in place of "in its own app"
	wantFlash(t, m, true, "FakeCo b@x asks for a captcha · slide the puzzle")
	if *calls != 1 {
		t.Fatalf("checked in %d times", *calls)
	}
}

// #3326: an "already in" magpie asks again (Again: before noon Beijing,
// with no claim magpie saw) may be the vendor's day before, so it is not
// shown as today's check-in.
func TestCheckinAgainNotShownAsToday(t *testing.T) {
	now := time.Date(2026, 10, 23, 0, 0, 28, 0, time.FixedZone("CST", 8*3600))
	r := provider.WorkBuddyCheckin{User: "177", By: "plugin:autoclaw-cn", Vendor: "AutoClaw CN", Day: "2026-10-23", Outcome: provider.CheckinDone, Credit: 200, Again: true}
	if w := checkinWords(r); strings.Contains(w, "checked in today") || !strings.Contains(w, "asks again later") {
		t.Errorf("words: %q", w)
	}
	if c := checkinCell(provider.SubscriptionQuota{Checkins: true, Checkin: &r}, now); strings.Contains(c, "✓") || !strings.Contains(c, "asked again later") {
		t.Errorf("cell: %q", c)
	}
	r.Again = false
	if w := checkinWords(r); !strings.Contains(w, "checked in today +200") {
		t.Errorf("settled done: %q", w)
	}
	if c := checkinCell(provider.SubscriptionQuota{Checkins: true, Checkin: &r}, now); !strings.Contains(c, "✓") {
		t.Errorf("settled cell: %q", c)
	}
}

// #9907: the TUI's c is a Check in all, so what the user left out of it
// stays out (provider.ForCheckinAll).
func TestCheckinKeyIsCheckInAll(t *testing.T) {
	stubPluginCheckin(t, []provider.WorkBuddyCheckin{{User: "ann", By: "plugin:fakeco", Vendor: "FakeCo", Outcome: provider.CheckinClaimed}})
	old := checkinPl
	var all bool
	checkinPl = func(ctx context.Context) []provider.WorkBuddyCheckin {
		all = provider.InCheckinAll(ctx)
		return old(ctx)
	}
	checkinCmd()
	if !all {
		t.Fatal("c's run isn't Check in all's")
	}
}
