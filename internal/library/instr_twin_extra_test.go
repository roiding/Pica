package library

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Two twin agents reading one instructions file keep the extra text of the
// one switched on when the other takes the file over, refuse conflicting
// extra texts without overwriting either, and empty both when cleared.
func TestTwinExtraFollowsTheFileOwner(t *testing.T) {
	h := sandbox(t)
	cfg := plugTwinPair(t, h)
	p := filepath.Join(cfg, "AGENTS.md")
	for _, id := range []string{"twin-app", "twin-cli"} {
		if tg := targetByID(id); tg == nil || tg.Instructions != p {
			t.Fatalf("%s: %+v", id, tg)
		}
	}
	rowExtra := func() string {
		t.Helper()
		v, err := ReadInstructions()
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range v.Agents {
			if a.Path == p {
				return a.Extra
			}
		}
		t.Fatalf("no row for %s", p)
		return ""
	}
	terse := "Be terse."
	ok(t)(SaveInstructions(InstructionsChange{Agents: []string{"twin-app"}, Extra: map[string]*string{"twin-app": &terse}}))
	if b, _ := os.ReadFile(p); !strings.Contains(string(b), terse) {
		t.Fatalf("twin-app on, the file: %q", b)
	}
	ok(t)(SaveInstructions(InstructionsChange{Agents: []string{"twin-cli"}}))
	if b, _ := os.ReadFile(p); !strings.Contains(string(b), terse) {
		t.Errorf("twin-cli on, the text kept for twin-app is gone: %q", b)
	}
	if x := rowExtra(); x != terse {
		t.Errorf("twin-cli on, the row's text: %q", x)
	}
	short := "Be short."
	gb, _ := os.ReadFile(p)
	if _, err := SaveInstructions(InstructionsChange{Extra: map[string]*string{"twin-cli": &short}}); err == nil || !strings.Contains(err.Error(), "extra twin-app none") {
		t.Fatalf("a different text beside twin-app's: %v", err)
	}
	if x := ExtraText("twin-app"); x != terse {
		t.Errorf("twin-app's text after the refusal: %q", x)
	}
	if x := ExtraText("twin-cli"); x != "" {
		t.Errorf("twin-cli's text after the refusal: %q", x)
	}
	if b, _ := os.ReadFile(p); string(b) != string(gb) {
		t.Errorf("refused, the file changed: %q, was %q", b, gb)
	}
	res, err := SaveInstructions(InstructionsChange{Extra: map[string]*string{"twin-cli": &terse}})
	if err != nil {
		t.Fatal(err)
	}
	if x := ExtraText("twin-app"); x != "" {
		t.Errorf("twin-app's copy of twin-cli's text left: %q", x)
	}
	if x := ExtraText("twin-cli"); x != terse {
		t.Errorf("twin-cli's text: %q", x)
	}
	if res.Backup == "" {
		t.Error("twin-app's copy taken out with no backup")
	} else if b, _ := os.ReadFile(filepath.Join(res.Backup, "twin-app", "twin-app.md")); strings.TrimSpace(string(b)) != terse {
		t.Errorf("twin-app's copy in the backup: %q (%s)", b, res.Backup)
	}
	none := ""
	ok(t)(SaveInstructions(InstructionsChange{Extra: map[string]*string{"twin-cli": &none}}))
	if x := rowExtra(); x != "" {
		t.Errorf("emptied, the row still has %q", x)
	}
	if b, _ := os.ReadFile(p); strings.Contains(string(b), terse) {
		t.Errorf("emptied, the file: %q", b)
	}
}

// Both twins holding texts of their own that differ: setting either is
// refused, and both files stay byte for byte.
func TestTwinExtrasThatDifferAreBothKept(t *testing.T) {
	h := sandbox(t)
	plugTwinPair(t, h)
	write(t, extraPath("twin-cli"), "Use tabs.\n")
	write(t, extraPath("twin-app"), "Use spaces.\n")
	readExtra := func(id string) string {
		b, err := os.ReadFile(extraPath(id))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	for _, id := range []string{"twin-cli", "twin-app"} {
		x := "Something else."
		if _, err := SaveInstructions(InstructionsChange{Agents: []string{"twin-cli"}, Extra: map[string]*string{id: &x}}); err == nil {
			t.Fatalf("setting %s beside a twin's different text went through", id)
		}
		if a, b := readExtra("twin-cli"), readExtra("twin-app"); a != "Use tabs.\n" || b != "Use spaces.\n" {
			t.Fatalf("after refusing %s: twin-cli %q, twin-app %q", id, a, b)
		}
	}
}

// A twin's own file that is a hard link is never emptied: that would
// empty the file it shares.
func TestTwinExtraHardLinkNotEmptied(t *testing.T) {
	h := sandbox(t)
	plugTwinPair(t, h)
	shared := filepath.Join(h, "mine.md")
	write(t, shared, "Be terse.\n")
	if err := os.MkdirAll(filepath.Dir(extraPath("twin-app")), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(shared, extraPath("twin-app")); err != nil {
		t.Skip("no hard links here:", err)
	}
	terse := "Be terse."
	ok(t)(SaveInstructions(InstructionsChange{Agents: []string{"twin-cli"}, Extra: map[string]*string{"twin-cli": &terse}}))
	none := ""
	ok(t)(SaveInstructions(InstructionsChange{Extra: map[string]*string{"twin-cli": &none}}))
	if b, _ := os.ReadFile(shared); string(b) != "Be terse.\n" {
		t.Errorf("the hard-linked file was emptied: %q", b)
	}
	if b, _ := os.ReadFile(extraPath("twin-app")); string(b) != "Be terse.\n" {
		t.Errorf("twin-app's linked name: %q", b)
	}
}

// The target agent's own extra file is never overwritten or emptied when
// it is a link (symlink or hard link) to another file.
func TestExtraTargetHardLinkRefused(t *testing.T) {
	h := sandbox(t)
	shared := filepath.Join(h, "owner.md")
	write(t, shared, "Keep me.\n")
	if err := os.MkdirAll(filepath.Dir(extraPath("codex")), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(shared, extraPath("codex")); err != nil {
		t.Skip("no hard links here:", err)
	}
	for _, val := range []string{"Overwrite.", ""} {
		v := val
		if _, err := SaveInstructions(InstructionsChange{Agents: []string{"codex"}, Extra: map[string]*string{"codex": &v}}); err == nil {
			t.Fatalf("SaveInstructions(%q) succeeded on hard-linked target extra file", val)
		}
		if b, _ := os.ReadFile(shared); string(b) != "Keep me.\n" {
			t.Fatalf("hard-linked owner file was modified after %q: %q", val, b)
		}
	}
}
