package sessions

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// orcaAgySlot is the agy data folder Orca runs its chat's agy in:
// <userData>/agy-sessions/<the first 32 hex digits of the sha256 of the
// chat id> (antigravitySessionSlotDir, nativeChatScratchFolderName).
func orcaAgySlot(data, chat string) string {
	sum := sha256.Sum256([]byte(chat))
	return filepath.Join(data, "agy-sessions", hex.EncodeToString(sum[:])[:32])
}

// orcaAgyChat is Orca's record of an Antigravity chat: provider
// "antigravity", its last handle the neutral form Orca stores an ACP
// handle in (encodePersistedAgentSessionProviderHandle), agy's
// conversation id the native id.
func orcaAgyChat(t *testing.T, id, conversation, name, source string, updated int64) orcaChat {
	t.Helper()
	return orcaChatWith(t, id, "antigravity", map[string]any{"transport": "acp", "agent": "antigravity", "nativeId": conversation}, name, source, updated)
}

// Orca's agy folders on each system: its userData folder is the one its
// store is in (orcaAppData), and on Windows a Google chat's slot is under
// ~/.gemini/sessions when the userData folder is on another drive than the
// home (resolveAntigravitySessionSlot), a folder no other system has.
func TestOrcaAgyDirsOnEachSystem(t *testing.T) {
	home := t.TempDir()
	t.Setenv("APPDATA", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	const chat = "5f0c2b8e-6c1d-4a7e-9b3f-2d1e0a9c8b7a"
	sum := sha256.Sum256([]byte(chat))
	name := hex.EncodeToString(sum[:])[:32]
	conversation := func(dir string) string {
		t.Helper()
		copyTree(t, "testdata/agy-sessions", dir)
		return dir
	}
	fallback := conversation(filepath.Join(home, ".gemini", "sessions", name))
	// a slot with no conversation yet, and a file of a slot's name
	os.MkdirAll(filepath.Join(home, ".gemini", "sessions", strings.Repeat("0", 32), "conversations-not"), 0o755)
	for goos, appData := range map[string]string{
		"darwin":  filepath.Join(home, "Library", "Application Support"),
		"windows": filepath.Join(home, "AppData", "Roaming"),
		"linux":   filepath.Join(home, ".config"),
	} {
		data := filepath.Join(orcaAppData(goos, home), "orca")
		if data != filepath.Join(appData, "orca") {
			t.Fatalf("%s: Orca's userData %s", goos, data)
		}
		slot := conversation(orcaAgySlot(data, chat))
		agyChat := conversation(filepath.Join(data, "antigravity-agy-chat", "antigravity-acp"))
		legacy := conversation(filepath.Join(data, "antigravity-chat", "antigravity-acp"))
		os.WriteFile(filepath.Join(data, "agy-sessions", strings.Repeat("a", 32)), nil, 0o644)
		want := []string{agyChat, legacy, slot}
		if goos == "windows" {
			want = append(want, fallback)
		}
		if got := orcaAgyDirsIn(goos, home, data); !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", goos, got, want)
		}
		if got := orcaAgyShown(slot); got != filepath.Join(data, "agy-sessions") {
			t.Errorf("%s: slot shown as %s", goos, got)
		}
		if got := orcaAgyShown(agyChat); got != agyChat {
			t.Errorf("%s: Orca's agy folder shown as %s", goos, got)
		}
	}
	if got := orcaAgyDirsIn("linux", home, ""); got != nil {
		t.Errorf("no userData folder: %v", got)
	}
}
