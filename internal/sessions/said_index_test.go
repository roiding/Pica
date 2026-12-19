package sessions

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestSaidWords(t *testing.T) {
	// Pure index helpers can be checked without opening a native session.
	var got []string
	saidWords("Fix the OAuth-login, 修复登录问题 ok", func(w string) { got = append(got, w) })
	want := []string{"fix", "the", "oauth", "login", "修复", "复登", "登录", "录问", "问题", "题", "ok"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("words %q, want %q", got, want)
	}
	got = nil
	saidWords(strings.Repeat("a", 100), func(w string) { got = append(got, w) })
	if len(got) != 1 || len(got[0]) != saidWordMax {
		t.Fatalf("a long run: %q", got)
	}
}

func TestSaidTerms(t *testing.T) {
	for needle, want := range map[string][]string{
		"auth bug":  {`"auth"*`, `"bug"*`},
		"登录问题":      {`"登录"`, `"录问"`, `"问题"`},
		"修":         {`"修"*`},
		"!!! ...":   nil,
		"bug bug":   {`"bug"*`},
		`say "hi"*`: {`"say"*`, `"hi"*`},
	} {
		if got := saidTerms(NeedleOf(needle)); !reflect.DeepEqual(got, want) {
			t.Errorf("%q: terms %q, want %q", needle, got, want)
		}
	}
}

// saidTestIndex is an index in a test's folder over the sessions list
// gives.
func saidTestIndex(t *testing.T, list func() []saidSession) *saidIndex {
	t.Helper()
	file := filepath.Join(t.TempDir(), "said.db")
	x := &saidIndex{where: func() string { return file }, list: list}
	t.Cleanup(func() {
		x.mu.Lock()
		run := x.running
		x.mu.Unlock()
		if run != nil {
			<-run
		}
		if x.db != nil {
			x.db.Close()
		}
	})
	return x
}

// saidFile writes lines to a session file of agent and lists it as the
// index would.
func saidFile(t *testing.T, dir, agent, id string, last time.Time, lines ...string) saidSession {
	t.Helper()
	path := filepath.Join(dir, id+".jsonl")
	writeLines(t, path, lines...)
	return saidOf(t, Session{Agent: agent, ID: id, Path: path, Last: last})
}

func saidOf(t *testing.T, s Session) saidSession {
	t.Helper()
	fi, err := os.Stat(s.Path)
	if err != nil {
		t.Fatal(err)
	}
	return saidSession{s: s, size: fi.Size(), sig: fi.ModTime().String(), grow: s.Agent == "claude" || s.Agent == "codex"}
}

func cxSaid(role, text string) string {
	kind := "input_text"
	if role == "assistant" {
		kind = "output_text"
	}
	return `{"type":"response_item","payload":{"type":"message","role":"` + role + `","content":[{"type":"` + kind + `","text":"` + text + `"}]}}`
}

func saidAgents(f SaidFound) []string {
	var out []string
	for _, h := range f.Hits {
		out = append(out, h.Session.Agent+":"+h.Session.ID)
	}
	return out
}
