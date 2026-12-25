package provider

import (
	"testing"
	"time"
)

func forgetClaudeRefused() {
	claudeRefused.Lock()
	claudeRefused.at, claudeRefused.until, claudeRefused.said, claudeRefused.kept, claudeRefused.family = time.Time{}, time.Time{}, "", false, ""
	claudeRefused.Unlock()
	claudeOnModels.Lock()
	claudeOnModels.at = nil
	claudeOnModels.Unlock()
}

// Until when a refusal says the account is out, from what it holds: the
// reset Anthropic named; else the one its words name; else the window's
// longest from the refusal, five hours for the 5-hour one and a day for
// any other; else an hour. A reset named that is gone already is not it.
func TestClaudeRefusalUntil(t *testing.T) {
	at := time.Date(2026, 11, 10, 7, 19, 36, 0, time.UTC)
	noon := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		name string
		q    claudeRefusalQuota
		said string
		want time.Time
	}{
		{"resetsAt", claudeRefusalQuota{ResetsAt: 1794463200, Type: "seven_day"}, "You've hit your weekly limit · resets Nov 12 at 2pm (Asia/Shanghai)", time.Unix(1794463200, 0)},
		{"words", claudeRefusalQuota{}, "You've hit your 5-hour limit · resets 12pm (UTC)", noon},
		{"gone resetsAt, words", claudeRefusalQuota{ResetsAt: at.Add(-time.Minute).Unix(), Type: "five_hour"}, "You've hit your 5-hour limit · resets 12pm (UTC)", noon},
		{"5-hour", claudeRefusalQuota{Type: "five_hour"}, "You've hit your 5-hour limit", at.Add(5 * time.Hour)},
		{"week", claudeRefusalQuota{Type: "seven_day"}, "You've hit your weekly limit", at.Add(24 * time.Hour)},
		{"nothing", claudeRefusalQuota{}, "API Error: Rate limited", at.Add(claudeSaidUnknownFor)},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := claudeRefusalUntil(c.q, c.said, at); !got.Equal(c.want) {
				t.Fatalf("until %v, want %v", got, c.want)
			}
		})
	}
}
