package sessions

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSaidIndexTakesTheOldOneAway(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"said-v1.db", "said-v1.db-wal", "said-v1.db-shm", "said-v2.db", "said-v2.db-wal", "said-v2.db-shm"} {
		if err := os.WriteFile(filepath.Join(dir, f), []byte("old"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(dir, filepath.Base(SaidPath()))
	x := &saidIndex{where: func() string { return file }, list: func() []saidSession { return nil }}
	db, err := x.open()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, f := range []string{"said-v1.db", "said-v1.db-wal", "said-v1.db-shm", "said-v2.db", "said-v2.db-wal", "said-v2.db-shm"} {
		if _, err := os.Stat(filepath.Join(dir, f)); !os.IsNotExist(err) {
			t.Errorf("%s is still there: %v", f, err)
		}
	}
}

var readHow = TextHow{
	From:  func(_ Session, n int) string { return fmt.Sprintf("from=%d", n) },
	Whole: func(_ Session, n int) string { return fmt.Sprintf("from=%d full", n) },
}

// Pica does not offer a client-facing read of a native session, even with
// an explicit find. Every reader stops before opening the file.
func TestNativeHistoryReadIsOffByDefault(t *testing.T) {
	s := claudeFile(t, claudeAsked, claudeTool, claudeSaid)
	for _, agent := range []string{"claude", "codex", "pi", "pi-desktop", "raft", "opencode", "workbuddy", "zcode"} {
		if Reads(agent) {
			t.Fatalf("Pica enabled native session reads for %s", agent)
		}
	}
	if found := Found(); len(found) != 0 {
		t.Fatalf("Found native agents: %v", found)
	}
	if got := allowed([]file{{agent: "claude", path: s.Path}}); len(got) != 0 {
		t.Fatalf("allowed native files: %+v", got)
	}
	if listed := List(0); len(listed) != 0 {
		t.Fatalf("List exposed native sessions: %+v", listed)
	}
	if listed, ok := Find("claude", s.ID); ok {
		t.Fatalf("Find exposed native session: %+v", listed)
	}
	if got, ok := Get("claude:" + s.ID); ok {
		t.Fatalf("Get exposed native session: %+v", got)
	}
	if _, err := SessionText(s, ReadAsk{Find: "rainbow"}, readHow); !errors.Is(err, ErrNotRead) {
		t.Fatalf("SessionText read native history: %v", err)
	}
	if _, err := ReadTranscript(s, ReadAsk{Find: "rainbow"}); !errors.Is(err, ErrNotRead) {
		t.Fatalf("ReadTranscript read native history: %v", err)
	}
	if _, err := TranscriptOf(s); !errors.Is(err, ErrNotRead) {
		t.Fatalf("TranscriptOf read native history: %v", err)
	}
	if _, _, err := SearchSession(t.Context(), s, "rainbow"); !errors.Is(err, ErrNotRead) {
		t.Fatalf("SearchSession read native history: %v", err)
	}
	ctx := t.Context()
	if _, err := SearchSaid(ctx, "rainbow", "", "", 10); !errors.Is(err, ErrNotRead) {
		t.Fatalf("SearchSaid read native history: %v", err)
	}
	if _, err := SearchSaid(ctx, "rainbow", "claude", "", 10); !errors.Is(err, ErrNotRead) {
		t.Fatalf("SearchSaid(agent) read native history: %v", err)
	}
	if _, err := SearchSaidTyped(ctx, "rainbow", "", "", 10); !errors.Is(err, ErrNotRead) {
		t.Fatalf("SearchSaidTyped read native history: %v", err)
	}
	if _, err := SearchSaidSince(ctx, "rainbow", "", time.Now(), 10); !errors.Is(err, ErrNotRead) {
		t.Fatalf("SearchSaidSince read native history: %v", err)
	}
	if _, err := SearchSaidSince(ctx, "rainbow", "codex", time.Now(), 10, Caller{Agent: "claude", ID: s.ID}); !errors.Is(err, ErrNotRead) {
		t.Fatalf("SearchSaidSince(agent, callers) read native history: %v", err)
	}
	if err := SaidReady(ctx, 0, nil); !errors.Is(err, ErrNotRead) {
		t.Fatalf("SaidReady read native history: %v", err)
	}
}

// 4. At the most a search gives, the reply says to narrow it, never to
// ask for more; a search out of time says the same.
func TestSaidTextAtTheMost(t *testing.T) {
	how := TextHow{More: "ask for a higher limit (up to 50)", Most: 50, Narrow: "an agent, days, or more words"}
	hits := make([]SaidHit, 50)
	for i := range hits {
		hits[i] = SaidHit{Session: Session{Agent: "codex", ID: fmt.Sprint(i)}, Hit: Hit{Match: "x"}}
	}
	text := SaidText(SaidFound{Hits: hits, Cut: true}, "x", how)
	if strings.Contains(text, "higher limit") || !strings.Contains(text, "50 is the most one search gives. Narrow it: an agent, days, or more words.") {
		t.Fatalf("at 50:\n%s", text[strings.LastIndex(text, "\n"):])
	}
	text = SaidText(SaidFound{Hits: hits[:10], Cut: true}, "x", how)
	if !strings.Contains(text, "ask for a higher limit (up to 50), or narrow it") {
		t.Fatalf("at 10:\n%s", text[strings.LastIndex(text, "\n"):])
	}
	text = SaidText(SaidFound{Hits: hits[:3], Cut: true, Slow: true}, "x", how)
	if strings.Contains(text, "higher limit") || !strings.Contains(text, "Narrow it") {
		t.Fatalf("out of time:\n%s", text[strings.LastIndex(text, "\n"):])
	}
}
