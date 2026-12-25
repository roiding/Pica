package library

import (
	"os"
	"path/filepath"
	"testing"
)

// Pi reads AGENTS.override.md in its agent folder when it is there, else
// the first there is of AGENTS.md, AGENTS.MD, CLAUDE.md and CLAUDE.MD, so a
// user's own CLAUDE.md is written into rather than hidden by a new AGENTS.md.
func TestPiInstructionsFirstThere(t *testing.T) {
	h := sandbox(t)
	d := filepath.Join(h, ".pi", "agent")
	if tg := targetByID("pi"); tg == nil || tg.Instructions != filepath.Join(d, "AGENTS.md") ||
		tg.Override != filepath.Join(d, "AGENTS.override.md") {
		t.Fatalf("with no file there: %+v", tg)
	}
	write(t, filepath.Join(d, "CLAUDE.md"), "# Mine\n")
	if tg := targetByID("pi"); tg == nil || tg.Instructions != filepath.Join(d, "CLAUDE.md") {
		t.Fatalf("pi's instructions: %+v, want %s", tg, filepath.Join(d, "CLAUDE.md"))
	}
	shared := "Use tabs."
	ok(t)(SaveInstructions(InstructionsChange{Shared: &shared, Agents: []string{"pi"}}))
	if s := read(t, filepath.Join(d, "CLAUDE.md")); s != "# Mine\n\n"+blockBegin+"\nUse tabs.\n"+blockEnd+"\n" {
		t.Fatalf("pi's CLAUDE.md:\n%s", s)
	}
	if _, err := os.Stat(filepath.Join(d, "AGENTS.md")); !os.IsNotExist(err) {
		t.Fatalf("pi got an AGENTS.md that hides CLAUDE.md: %v", err)
	}
	// an AGENTS.md there comes first again
	write(t, filepath.Join(d, "AGENTS.md"), "")
	if tg := targetByID("pi"); tg.Instructions != filepath.Join(d, "AGENTS.md") {
		t.Fatalf("AGENTS.md comes before CLAUDE.md: %q", tg.Instructions)
	}
	// AGENTS.MD comes before CLAUDE.md too
	os.Remove(filepath.Join(d, "AGENTS.md"))
	write(t, filepath.Join(d, "AGENTS.MD"), "")
	if tg := targetByID("pi"); tg.Instructions != filepath.Join(d, "AGENTS.MD") {
		t.Fatalf("AGENTS.MD comes before CLAUDE.md: %q", tg.Instructions)
	}
	// CLAUDE.MD comes after CLAUDE.md
	os.Remove(filepath.Join(d, "AGENTS.MD"))
	os.Remove(filepath.Join(d, "CLAUDE.md"))
	write(t, filepath.Join(d, "CLAUDE.MD"), "")
	if tg := targetByID("pi"); tg.Instructions != filepath.Join(d, "CLAUDE.MD") {
		t.Fatalf("CLAUDE.MD is found when CLAUDE.md is absent: %q", tg.Instructions)
	}
}
