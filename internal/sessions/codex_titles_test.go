package sessions

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCodexTitlesRenameAndIsolation(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	path := filepath.Join(t.TempDir(), "session_index.jsonl")
	old := []byte("{\"id\":\"main\",\"thread_name\":\"查询长沙天气\"}\n{\"id\":\"other\",\"thread_name\":\"另一个聊天\"}\n")
	if err := os.WriteFile(path, old, 0600); err != nil {
		t.Fatal(err)
	}
	got := codexTitlesAt(path, []string{"main", "missing"})
	if got["main"] != "查询长沙天气" || len(got) != 1 {
		t.Fatalf("names: %#v", got)
	}
	if err := os.WriteFile(path, append(old, []byte("{\"id\":\"main\",\"thread_name\":\"  长沙天气更新  \\n \"}\n{broken")...), 0600); err != nil {
		t.Fatal(err)
	}
	got = codexTitlesAt(path, []string{"main"})
	if got["main"] != "长沙天气更新" {
		t.Fatalf("rename: %#v", got)
	}
	got["main"] = "caller mutation"
	if codexTitlesAt(path, []string{"main"})["main"] != "长沙天气更新" {
		t.Fatal("returned internal cache")
	}
	if got := codexTitlesAt(filepath.Join(t.TempDir(), "missing"), []string{"main"}); len(got) != 0 {
		t.Fatalf("cross installation name leak: %#v", got)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if got := codexTitlesAt(path, []string{"main"}); len(got) != 0 {
		t.Fatalf("deleted index used stale names: %#v", got)
	}
}

func BenchmarkCodexTitleIndex(b *testing.B) {
	b.Setenv("XDG_CONFIG_HOME", b.TempDir())
	dir := b.TempDir()
	path := filepath.Join(dir, "session_index.jsonl")
	var data strings.Builder
	at := time.Now().UTC().Format(time.RFC3339Nano)
	for i := 0; i < 10000; i++ {
		fmt.Fprintf(&data, "{\"id\":\"chat-%d\",\"thread_name\":\"Title %d\",\"updated_at\":%q}\n", i, i, at)
	}
	os.WriteFile(path, []byte(data.String()), 0600)
	ids := []string{"chat-1", "chat-500", "chat-9999"}
	codexTitlesAt(path, ids)
	b.Run("Cold10k", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			codexTitles.path = ""
			codexTitlesAt(path, ids)
		}
	})
	b.Run("Cached10k", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			codexTitlesAt(path, ids)
		}
	})
	b.Run("Append10k", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			f, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
			f.WriteString("{\"id\":\"chat-1\",\"thread_name\":\"Update\"}\n")
			f.Close()
			codexTitlesAt(path, ids)
		}
	})
}

// A pass's codexTitleOf looks at the index on its first ask only, there or
// not, so assembling every Codex session stats it once; the next pass sees
// it as it is then.
func TestCodexTitleOfLooksOnce(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	dir := t.TempDir()
	t.Setenv("CODEX_HOME", dir)
	path := filepath.Join(dir, "session_index.jsonl")
	none := codexTitleOf()
	if got := none("main"); got != "" {
		t.Fatalf("no index: %q", got)
	}
	write := func(name string, at time.Time) {
		t.Helper()
		if err := os.WriteFile(path, []byte(fmt.Sprintf("{\"id\":\"main\",\"thread_name\":%q}\n", name)), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	at := time.Now().Add(-time.Hour)
	write("天气", at)
	if got := none("main"); got != "" {
		t.Fatalf("an index made after the first ask: %q, want none in this pass", got)
	}
	pass := codexTitleOf()
	if got := pass("main"); got != "天气" {
		t.Fatalf("next pass: %q", got)
	}
	write("长沙", at.Add(time.Minute))
	if got := pass("main"); got != "天气" {
		t.Fatalf("a rename in the pass: %q, want the name of its first ask", got)
	}
	if got := codexTitleOf()("main"); got != "长沙" {
		t.Fatalf("a pass after the rename: %q", got)
	}
}
