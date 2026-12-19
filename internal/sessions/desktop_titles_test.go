package sessions

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Desktop titles Pica shows for gateway sessions come from the request
// ledger's ExternalSession, not from Desktop's local metadata. The shipped
// build never opens Desktop's files.
func TestDesktopGatewayTitleProjection(t *testing.T) {
	const id = "11111111-aaaa-4000-8000-000000000001"
	last := time.Unix(3, 0)
	rows := MergeExternal(nil, []ExternalSession{
		{Agent: "claude-desktop", ID: id, Title: "Desktop gateway title", Last: last},
		{Agent: "claude-desktop", ID: "missing", Last: last.Add(-time.Second)},
		{Agent: "claude", ID: id, Title: "Recorded prompt", Last: last.Add(-2 * time.Second)},
	})
	byKey := map[string]Session{}
	for _, s := range rows {
		byKey[s.Agent+":"+s.ID] = s
	}
	if len(byKey) != 3 {
		t.Fatalf("gateway rows: %+v", rows)
	}
	for _, tc := range []struct {
		key, title string
	}{
		{"claude-desktop:" + id, "Desktop gateway title"},
		{"claude-desktop:missing", "missing"},
		{"claude:" + id, "Recorded prompt"},
	} {
		s, ok := byKey[tc.key]
		if !ok || s.Title != tc.title || !s.Gateway || !s.ReadOnly || s.Path != "" || s.Resume != "" {
			t.Errorf("%s: %+v, want title %q and a fileless gateway row", tc.key, s, tc.title)
		}
	}
}

// The shipped build does not read Desktop's local metadata, even when a
// metadata folder is configured. A gateway row keeps its recorded title,
// falling back to the session ID rather than a local Desktop name.
func TestDesktopTitlesDoNotReadLocalMetadata(t *testing.T) {
	setup(t)
	data := t.TempDir()
	old, held := callDesktopDirs, desktopTitlesHeld
	callDesktopDirs, desktopTitlesHeld = func() []string { return []string{data} }, 0
	t.Cleanup(func() { callDesktopDirs, desktopTitlesHeld = old, held; Reset() })
	const id = "11111111-aaaa-4000-8000-000000000001"
	writeDesktopTitle(t, filepath.Join(data, "claude-code-sessions", "account", "org", "local_desktop.json"),
		`{"sessionId":"local_desktop","cliSessionId":"`+id+`","title":"Local Desktop title"}`)
	if dirs := DesktopDataDirs(); len(dirs) != 0 {
		t.Fatalf("Desktop metadata folders exposed: %v", dirs)
	}
	if got := DesktopTitles([]string{id}); len(got) != 0 {
		t.Fatalf("DesktopTitles read local metadata: %v", got)
	}
	if got := Titles([]string{"claude-desktop:" + id}); len(got) != 0 {
		t.Fatalf("Titles read local Desktop metadata: %v", got)
	}
	rows := MergeExternal(nil, []ExternalSession{{Agent: "claude-desktop", ID: id}})
	if len(rows) != 1 || rows[0].Title != id || !rows[0].Gateway {
		t.Fatalf("gateway row took a local Desktop title: %+v", rows)
	}
}

// The Sessions page's stats summaries name a gateway-only Desktop session
// from the ledger's title, the same as its list does.
func TestDesktopSessionTitleInStats(t *testing.T) {
	st := MergeExternalStats(Stats{From: "2026-10-01", To: "2026-10-02"}, nil, []ExternalSession{
		{Agent: "claude-desktop", ID: "cli-s", Title: "Cowork plan"},
		{Agent: "claude-desktop", ID: "other", Title: "Recorded prompt"},
	})
	got := map[string]string{}
	for _, s := range st.AllSessions() {
		got[s.ID] = s.Title
		if !s.Gateway {
			t.Errorf("stats session %q is not a gateway row", s.ID)
		}
	}
	if got["cli-s"] != "Cowork plan" || got["other"] != "Recorded prompt" {
		t.Fatalf("stats titles %v", got)
	}
}

func writeDesktopTitle(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}
