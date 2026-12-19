package sessions

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// putOrcaFile writes the fixture from, with the native id own made id
// and each of swaps' pairs replaced, at path, a day old, and gives back
// path. Orca runs the user's own Codex and Claude Code, so what they
// write in Orca's homes is the CLI's own transcript: the fixtures are
// real Codex and Claude Code bytes, with what Orca's launch changes in
// them (Codex's originator is Orca's app-server clientInfo name,
// "orca_desktop"; Claude Code's entrypoint is "orca", its
// CLAUDE_CODE_ENTRYPOINT) and the bot's folder as the cwd.
func putOrcaFile(t *testing.T, from, own, id, path string, swaps ...string) string {
	t.Helper()
	data, err := os.ReadFile(from)
	if err != nil {
		t.Fatal(err)
	}
	body := strings.ReplaceAll(string(data), own, id)
	body = strings.NewReplacer(swaps...).Replace(body)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-24 * time.Hour)
	os.Chtimes(path, old, old)
	return path
}

func TestOrcaCopiesFromTheListing(t *testing.T) {
	own := filepath.Join("codex", "sessions", codexDay, codexOwn)
	other := filepath.Join("codex", "sessions", codexDay, "rollout-2026-09-20T16-00-00-019b1a2c-0000-7000-8000-000000000001.jsonl")
	lists := [][]file{{{path: own, size: 100, mod: 5}, {path: other, size: 7, mod: 9}}}
	mirror := filepath.Join("orca", "codex-runtime-home", "home", "sessions", codexDay)
	fs := []file{
		{path: filepath.Join(mirror, codexOwn), size: 100, mod: 5},                               // the hard link
		{path: filepath.Join(mirror, filepath.Base(other)), size: 8, mod: 9},                     // grown since: Orca's to tell
		{path: filepath.Join(mirror, "rollout-2026-09-20T17-00-00-orca.jsonl"), size: 1, mod: 1}, // Orca's alone
	}
	got := orcaCopies(fs, lists)
	if len(got) != 2 || got[0].path != fs[1].path || got[1].path != fs[2].path {
		t.Errorf("orcaCopies = %+v, want the two that are not the user's", got)
	}
	if got := orcaCopies(fs, nil); len(got) != 3 {
		t.Errorf("with nothing of the user's listed, orcaCopies dropped %d", 3-len(got))
	}
}
