package sessions

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
	"time"
)

// PI-Desktop's data folder is the one it uses itself (resolveDataDir and
// storage-location.json, v0.23.0): $PI_DESKTOP_DATA_DIR, else the data
// root Settings › Storage moved it to, else ~/.pi-desktop, on each system
// with that system's userData. A relative $PI_DESKTOP_DATA_DIR, or a
// storage-location.json PI-Desktop wouldn't start with, is no folder at
// all: magpie can't tell which one it uses.
func TestPIDesktopDataFolder(t *testing.T) {
	home := t.TempDir()
	t.Setenv("PI_DESKTOP_DATA_DIR", "")
	t.Setenv("APPDATA", filepath.Join(home, "Roaming"))
	t.Setenv("XDG_CONFIG_HOME", "")
	for goos, want := range map[string]string{
		"darwin":  filepath.Join(home, "Library", "Application Support"),
		"windows": filepath.Join(home, "Roaming"),
		"linux":   filepath.Join(home, ".config"),
	} {
		if got := PIDesktopAppData(goos, home); got != want {
			t.Errorf("%s: userData's folder %q, want %q", goos, got, want)
		}
	}
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "xdg"))
	if got := PIDesktopAppData("linux", home); got != filepath.Join(home, "xdg") {
		t.Errorf("linux with XDG_CONFIG_HOME: %q", got)
	}

	appData := filepath.Join(home, "ad")
	def := filepath.Join(home, ".pi-desktop")
	if d, err := PIDesktopDataIn("darwin", home, appData); err != nil || d != def {
		t.Fatalf("no storage-location.json: %q %v", d, err)
	}
	loc := filepath.Join(appData, "PI-Desktop", "storage-location.json")
	os.MkdirAll(filepath.Dir(loc), 0o755)
	moved := filepath.Join(home, "Moved", "PI data")
	os.WriteFile(loc, []byte(`{"version":1,"roots":{"data":`+strconv.Quote(moved)+`,"browser":"/b"},"backups":[]}`), 0o644)
	if d, err := PIDesktopDataIn(runtime.GOOS, home, appData); err != nil || d != moved {
		t.Fatalf("moved in Settings › Storage: %q %v", d, err)
	}
	if d, err := PIDesktopDataIn("windows", home, appData); err == nil && runtime.GOOS != "windows" {
		t.Fatalf("a Unix path read as Windows': %q", d)
	}
	os.WriteFile(loc, []byte(`{"version":1,"roots":{"data":"D:\\PI\\data","browser":"D:\\PI\\b"}}`), 0o644)
	if d, err := PIDesktopDataIn("windows", home, appData); err != nil || d != `D:\PI\data` {
		t.Fatalf("on Windows: %q %v", d, err)
	}
	for _, bad := range []string{`{"version":1,"roots":{"data":"rel/dir"}}`, `{"version":2,"roots":{"data":"/x"}}`, `{"version":1}`, `{"version":1,"roots":`, ``} {
		os.WriteFile(loc, []byte(bad), 0o644)
		if d, err := PIDesktopDataIn("darwin", home, appData); err == nil {
			t.Errorf("%q: read as %q, want unknown", bad, d)
		}
	}
	os.WriteFile(loc, []byte(`{"version":1,"roots":{"data":"/x","browser":"/b"}}`), 0o644)
	env := filepath.Join(home, "env data")
	t.Setenv("PI_DESKTOP_DATA_DIR", "  "+env+" ")
	if d, err := PIDesktopDataIn("darwin", home, appData); err != nil || d != env {
		t.Fatalf("$PI_DESKTOP_DATA_DIR over storage-location.json: %q %v", d, err)
	}
	t.Setenv("PI_DESKTOP_DATA_DIR", "rel/data")
	if d, err := PIDesktopDataIn("darwin", home, appData); err == nil {
		t.Fatalf("a relative $PI_DESKTOP_DATA_DIR read as %q, want unknown", d)
	}
}

// An app that names a gateway session in metadata gives the gateway row a
// title without creating a native session. The title is part of the
// ExternalSession Pica is given; the shipped build does not open pi.sqlite.
func TestPIDesktopGatewayTitleProjection(t *testing.T) {
	const id = "3970a74b-bc9e-4379-a228-38474a2b6871"
	last := time.Unix(3, 0)
	rows := MergeExternal(nil, []ExternalSession{
		{Agent: "pi", ID: id, Title: "你好啊", Last: last},
		{Agent: "pi-desktop", ID: id, Title: "Plan B", Last: last.Add(time.Second)},
		{Agent: "claude", ID: id, Last: last.Add(2 * time.Second)},
	})
	for _, s := range rows {
		switch s.Agent {
		case "pi":
			if s.Title != "你好啊" {
				t.Errorf("pi title %q", s.Title)
			}
		case "pi-desktop":
			if s.Title != "Plan B" {
				t.Errorf("pi-desktop title %q", s.Title)
			}
		case "claude":
			if s.Title != id {
				t.Errorf("a session without a title fell back to %q", s.Title)
			}
		}
		if !s.Gateway || s.Path != "" {
			t.Errorf("gateway row is not a fileless projection: %+v", s)
		}
	}
	if got := PIDesktopTitles([]string{id}); len(got) != 0 {
		t.Fatalf("the shipped build read PI-Desktop's local titles: %v", got)
	}
	if titles := Titles([]string{"pi:" + id, "pi-desktop:" + id}); len(titles) != 0 {
		t.Fatalf("Titles consulted native metadata: %v", titles)
	}

	st := MergeExternalStats(Stats{From: "2026-10-01", To: "2026-10-02"}, nil, []ExternalSession{
		{Agent: "pi-desktop", ID: id, Title: "Plan B", Last: time.Unix(4, 0)},
	})
	all := st.AllSessions()
	if len(all) != 1 || all[0].Agent != "pi-desktop" || all[0].Title != "Plan B" || !all[0].Gateway {
		t.Fatalf("stats gateway projection: %+v", all)
	}
}
