package usage

import (
	"errors"
	"os"
	"slices"
	"testing"
	"time"
)

// rdsaltbo on X (#6060): a plugin keeps its own ledger of magpie's requests
// and reads them again and again. The feed has to hand it exactly what is
// new, mended or gone since the cursor it kept.

func feedTest(t *testing.T) time.Time {
	t.Helper()
	resetUsageTest(t)
	now := holdClock(t, time.Now().Truncate(time.Second))
	ResetFeedForTest()
	t.Cleanup(ResetFeedForTest)
	return now
}

// read forgets the memo of the last read, as the next poll minutes later does
func feedRead(t *testing.T, cursor string, limit int) FeedPage {
	t.Helper()
	feed.Lock()
	feed.memo = nil
	feed.Unlock()
	p, err := FeedRead(FeedRequest{Cursor: cursor, Limit: limit})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func idsOf(p FeedPage) (live, gone []string) {
	for _, it := range p.Items {
		if it.Gone {
			gone = append(gone, it.ID)
		} else {
			live = append(live, it.ID)
		}
	}
	return
}

func TestFeedResumesWithExactlyTheNewRows(t *testing.T) {
	now := feedTest(t)
	for index := range 3 {
		Append(Record{Time: now.Add(-time.Duration(10-index) * time.Minute), Agent: "codex", Provider: "p", Model: "m", Input: 10 + index, Status: 200, Session: "s"})
	}
	first := feedRead(t, FeedStart, 2)
	if len(first.Items) != 2 || !first.More {
		t.Fatalf("first page: %d items, more %v", len(first.Items), first.More)
	}
	second := feedRead(t, first.Next, 2)
	if len(second.Items) != 1 || second.More {
		t.Fatalf("second page: %d items, more %v", len(second.Items), second.More)
	}
	seen := map[string]bool{}
	for _, page := range []FeedPage{first, second} {
		live, _ := idsOf(page)
		for _, id := range live {
			seen[id] = true
		}
	}
	if len(seen) != 3 {
		t.Fatalf("three ids expected, got %v", seen)
	}
	if again := feedRead(t, first.Next, 2); len(again.Items) != 1 || again.Items[0].ID != second.Items[0].ID {
		t.Fatalf("a replay of a page that was not committed: %+v", again.Items)
	}
	Append(Record{Time: now.Add(-time.Minute), Agent: "codex", Provider: "p", Model: "m", Input: 5, Status: 200, Session: "s"})
	Append(Record{Time: now, Agent: "codex", Provider: "p", Model: "m", Input: 6, Status: 200, Session: "s"})
	Append(Record{Time: now.Add(-24 * time.Hour), Agent: "my-app", Provider: "p", Model: "m", RequestID: "reported-late", Input: 1, Output: 1, Status: 200, Source: SourceReported})
	third := feedRead(t, second.Next, 100)
	live, gone := idsOf(third)
	if len(live) != 3 || len(gone) != 0 || third.More {
		t.Fatalf("exactly the 3 new rows expected: live %d gone %d more %v", len(live), len(gone), third.More)
	}
	for _, id := range live {
		if seen[id] {
			t.Fatalf("%s was delivered before", id)
		}
	}
	if none := feedRead(t, third.Next, 100); len(none.Items) != 0 || none.More {
		t.Fatalf("nothing new, got %+v", none.Items)
	}
}

func TestFeedIdsAndCursorsSurviveARestart(t *testing.T) {
	now := feedTest(t)
	Append(Record{Time: now.Add(-time.Hour), Agent: "codex", Provider: "p", Model: "m", Input: 10, Status: 200, Session: "s", RequestID: "r1"})
	Append(Record{Time: now.Add(-2 * time.Hour), Agent: "my-app", Provider: "p", Model: "m", Input: 3, Status: 200, RequestID: "reported-1", Source: SourceReported})
	first := feedRead(t, FeedStart, 100)
	before, _ := idsOf(first)
	if len(before) != 2 {
		t.Fatalf("two rows expected, got %d", len(before))
	}
	ResetFeedForTest()
	after, _ := idsOf(feedRead(t, FeedStart, 100))
	slices.Sort(before)
	slices.Sort(after)
	if !slices.Equal(before, after) {
		t.Fatalf("ids changed over a restart: %v then %v", before, after)
	}
	if page, err := FeedRead(FeedRequest{Cursor: first.Next, Limit: 100}); err != nil || len(page.Items) != 0 {
		t.Fatalf("resume after restart: %v %+v", err, page.Items)
	}
	Append(Record{Time: now, Agent: "codex", Provider: "p", Model: "m", Input: 1, Status: 200, Session: "s", RequestID: "r2"})
	page := feedRead(t, first.Next, 100)
	if live, _ := idsOf(page); len(live) != 1 || slices.Contains(before, live[0]) {
		t.Fatalf("one new row expected: %+v", page.Items)
	}
}

func TestFeedRefusesACursorItCannotResume(t *testing.T) {
	now := feedTest(t)
	Append(Record{Time: now.Add(-time.Hour), Agent: "codex", Provider: "p", Model: "m", Input: 1, Status: 200, Session: "s"})
	p := feedRead(t, FeedStart, 100)
	code := func(req FeedRequest) string {
		_, err := FeedRead(req)
		var fe *FeedError
		if errors.As(err, &fe) {
			return fe.Code
		}
		if err != nil {
			t.Fatal(err)
		}
		return ""
	}
	feed.Lock()
	feed.memo = nil
	feed.Unlock()
	if c := code(FeedRequest{Cursor: "garbage"}); c != "cursor_invalid" {
		t.Errorf("garbage: %q", c)
	}
	if c := code(FeedRequest{Cursor: p.Next, Filter: Filter{Agent: "claude"}}); c != "cursor_filter_changed" {
		t.Errorf("other filters: %q", c)
	}
	if c := code(FeedRequest{Cursor: p.Next, Key: "k1"}); c != "cursor_filter_changed" {
		t.Errorf("other key: %q", c)
	}
	// the journal is lost: another feed
	ResetFeedForTest()
	if err := os.Remove(FeedPath()); err != nil {
		t.Fatal(err)
	}
	if c := code(FeedRequest{Cursor: p.Next}); c != "cursor_reset" {
		t.Errorf("a lost journal: %q", c)
	}
}

func TestFeedNowReadsOnlyWhatComesAfter(t *testing.T) {
	now := feedTest(t)
	Append(Record{Time: now.Add(-time.Hour), Agent: "codex", Provider: "p", Model: "m", Input: 1, Status: 200, Session: "s"})
	p := feedRead(t, FeedNow, 100)
	if len(p.Items) != 0 || p.Next == "" {
		t.Fatalf("now has no rows: %+v", p)
	}
	Append(Record{Time: now, Agent: "codex", Provider: "p", Model: "m", Input: 2, Status: 200, Session: "s"})
	if q := feedRead(t, p.Next, 100); len(q.Items) != 1 || q.Items[0].Row.Input != 2 {
		t.Fatalf("%+v", q.Items)
	}
}

func TestFeedSameRecordTwiceKeepsTwoIds(t *testing.T) {
	now := feedTest(t)
	r := Record{Time: now.Add(-time.Hour), Agent: "codex", Provider: "p", Model: "m", Input: 1, Status: 200, Session: "s", Millis: 5}
	Append(r)
	Append(r)
	live, _ := idsOf(feedRead(t, FeedStart, 100))
	if len(live) != 2 || live[0] == live[1] {
		t.Fatalf("two identical lines are two calls: %v", live)
	}
}
