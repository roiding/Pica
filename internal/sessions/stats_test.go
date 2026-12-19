package sessions

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/yetone/magpie/internal/testenv"
)

// inZone runs the test with the local time zone at a fixed offset. The
// background cache writer (saveCache) reads time.Local, and one started by
// this or an earlier test's List can still be running, so it is drained
// before the zone is swapped and again before it is put back (cleanups run
// last-in first-out).
func inZone(t *testing.T, hours int) {
	savesDone()
	testenv.Zone(t, time.FixedZone("test", hours*3600))
	t.Cleanup(savesDone)
}

// savesDone waits for the background cache writer to finish.
func savesDone() {
	saving.Lock()
	for saving.running {
		saving.Wait()
	}
	saving.Unlock()
}

func itoa(n int) string { return strconv.Itoa(n) }

// usageOn sums what a day of the stats spent, of one folder.
func usageOn(s Stats, date, cwd string) (Tokens, int64) {
	var t Tokens
	var sec int64
	for _, d := range s.Days {
		if d.Date != date {
			continue
		}
		for _, u := range d.Usage {
			if u.Cwd == cwd {
				t.add(u.Tokens)
			}
		}
		for _, a := range d.Active {
			if a.Cwd == cwd {
				sec += a.Seconds
			}
		}
	}
	return t, sec
}

var statsNow = time.Date(2026, 9, 28, 12, 0, 0, 0, time.UTC)

// Sum rolls days up as the app's Sessions view does: every date of the
// range, totals under a model or folder, and no active time under a model.
func TestSum(t *testing.T) {
	inZone(t, 0)
	st := Stats{
		From: "2026-09-22",
		To:   "2026-09-28",
		Days: []Day{
			{Date: "2026-09-22", Usage: []Usage{{Agent: "codex", Cwd: "/work/it's", Model: "gpt-6-astra", Tokens: Tokens{Input: 2000, Output: 100, CacheRead: 6000}, Cost: 0.1, Priced: true}}, Active: []Active{{Agent: "codex", Cwd: "/work/it's", Seconds: 30}}},
			{Date: "2026-09-28", Usage: []Usage{{Agent: "claude", Cwd: "/work/app", Model: "claude-opus-5-5", Tokens: Tokens{Input: 1110, Output: 170, CacheRead: 5200, CacheWrite: 1000}, Cost: 0.2, Priced: true}}, Active: []Active{{Agent: "claude", Cwd: "/work/app", Seconds: 300}}},
		},
	}
	r := st.Sum("", "")
	if len(r.Days) != 7 || r.Days[0].Date != "2026-09-22" || r.Days[6].Date != "2026-09-28" {
		t.Fatalf("days %+v", r.Days)
	}
	if r.Tokens != (Tokens{3110, 270, 11200, 1000, 0}) || r.DaysUsed != 2 || r.Days[0].Tokens.Spent() != 2100 || r.Days[6].Tokens.Spent() != 1280 {
		t.Fatalf("%+v", r)
	}
	if len(r.Models) != 2 || len(r.Folders) != 2 {
		t.Fatalf("models %+v folders %+v", r.Models, r.Folders)
	}
	app := st.Sum("", "/work/app")
	// Folders is under the model filter, not the folder filter, so both
	// folders remain.
	if app.Tokens != (Tokens{1110, 170, 5200, 1000, 0}) || app.Active != 300 || len(app.Folders) != 2 {
		t.Fatalf("app: %+v", app)
	}
	opus := st.Sum("claude-opus-5-5", "")
	if opus.Active != -1 || opus.Days[0].Active != -1 || len(opus.Folders) != 1 || opus.Folders[0].Name != "/work/app" {
		t.Fatalf("opus: %+v", opus)
	}
	if none := st.Sum("no-such-model", ""); none.Spent() != 0 || none.DaysUsed != 0 {
		t.Fatalf("none: %+v", none)
	}
	if Duration(-1) != "—" || Duration(20) != "<1m" || Duration(300) != "5m" || Duration(3*3600+12*60) != "3h 12m" {
		t.Fatal(Duration(20), Duration(300))
	}
}

// The overview's title of a long first prompt is the session's own string:
// cut again to 160, it was a new copy of every title in each range kept.
func TestStatsTitleIsTheSessionsOwn(t *testing.T) {
	long := title(strings.Repeat("写一个很长的提示词", 40))
	got := clip(long, titleKept)
	if got != long || unsafe.StringData(got) != unsafe.StringData(long) {
		t.Fatalf("clipped again: %q", got)
	}
}

func sortedByLast(ss []Summary) bool {
	for i := 1; i < len(ss); i++ {
		if ss[i].Last.After(ss[i-1].Last) {
			return false
		}
	}
	return true
}

func TestOverviewTopTokensWithCache(t *testing.T) {
	for _, last := range []Tokens{
		{Input: 91, Output: 1, CacheRead: 10000},
		{Input: 91, Output: 1, CacheWrite: 10000},
		{CacheRead: 10000},
	} {
		st := Stats{From: "2026-01-01", To: "2026-01-01"}
		for i := 1; i <= 9; i++ {
			s := Summary{Key: strconv.Itoa(i), Tokens: Tokens{Input: 100 - i, Output: 1}}
			if i == 9 {
				s.Tokens = last
			}
			st.Sessions = append(st.Sessions, s)
		}
		top := st.Overview("", "", "", 8).Top
		for by, want := range map[string]string{"tokens": "12345678", "tokens_with_cache": "91234567"} {
			var got string
			for _, s := range top[by] {
				got += s.Key
			}
			if got != want {
				t.Errorf("last=%+v %s: got %q, want %q", last, by, got, want)
			}
		}
	}
}

func TestStatsAllSessionsIncludesGatewayOnce(t *testing.T) {
	st := Stats{
		From:     "2026-01-01",
		To:       "2026-01-02",
		Sessions: []Summary{{Key: "claude:a", Agent: "claude", ID: "a", Last: time.Unix(20, 0)}},
		gateway:  []Summary{{Key: "opencode:g", Agent: "opencode", ID: "g", Gateway: true, Last: time.Unix(10, 0)}},
	}
	all := st.AllSessions()
	if len(all) != 2 || all[0].Agent != "claude" || all[1].Agent != "opencode" || !all[1].Gateway {
		t.Fatalf("all sessions: %+v", all)
	}
	if !sortedByLast(all) {
		t.Fatalf("not newest first: %+v", all)
	}
	if !slices.Equal(st.Keys, []string{}) {
		t.Fatalf("a constructed Stats gained keys: %v", st.Keys)
	}
}
