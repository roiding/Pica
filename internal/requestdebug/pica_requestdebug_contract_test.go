package requestdebug

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/usage"
)

func requestDebugHome(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	if err := os.MkdirAll(filepath.Join(home, "Downloads"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = RequestDebugSet(false)
		requestDebugMu.Lock()
		requestDebugWatch = nil
		requestDebugErr = ""
		requestDebugMu.Unlock()
	})
}

func requestDebugObserverCount() int {
	n := 0
	for _, o := range usage.Observers() {
		if _, ok := o.(requestDebugObserver); ok {
			n++
		}
	}
	return n
}

// The request-debug observer is registered once for the process. Switching
// capture on and off changes what it asks for, never how many are registered.
func TestRequestDebugRegistersOneObserver(t *testing.T) {
	requestDebugHome(t)
	if got := requestDebugObserverCount(); got != 1 {
		t.Fatalf("request debug observers = %d, want 1", got)
	}
	before := len(usage.Observers())
	for range 4 {
		if err := RequestDebugSet(true); err != nil {
			t.Fatal(err)
		}
		if got := (requestDebugObserver{}).Bodies(); got != usage.WholeBodies {
			t.Fatalf("bodies on = %v, want WholeBodies", got)
		}
		if err := RequestDebugSet(false); err != nil {
			t.Fatal(err)
		}
		if got := (requestDebugObserver{}).Bodies(); got != usage.NoBodies {
			t.Fatalf("bodies off = %v, want NoBodies", got)
		}
	}
	if got := len(usage.Observers()); got != before {
		t.Fatalf("switching changed observers from %d to %d", before, got)
	}
	if got := requestDebugObserverCount(); got != 1 {
		t.Fatalf("request debug observers after switching = %d, want 1", got)
	}
}

func watchRequestDebug(t *testing.T, session, request, response string, status int) {
	t.Helper()
	w := (requestDebugObserver{}).Begin(usage.Request{Agent: "claude", Session: session})
	if w == nil {
		t.Fatal("request debug did not watch a request while on")
	}
	w.Attempt(usage.Record{Status: status, BodyIn: request})
	w.End(usage.Record{Status: 200, BodyOut: response})
}

// A directory, serializer or file write failure is kept in status instead
// of reading as a successful empty capture, and a later save clears it.
func TestRequestDebugReportsSaveFailures(t *testing.T) {
	t.Run("folder", func(t *testing.T) {
		requestDebugHome(t)
		if err := RequestDebugSet(true); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(requestDebugDir()), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(requestDebugDir(), []byte("not a folder"), 0o600); err != nil {
			t.Fatal(err)
		}
		watchRequestDebug(t, "s1", "request", "response", 200)
		if status := RequestDebugStatus(); status.Error == "" || status.Count != 0 {
			t.Fatalf("folder failure = %+v", status)
		}
		// Repairing only the folder doesn't hide the save that failed.
		if err := os.Remove(requestDebugDir()); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(requestDebugDir(), 0o700); err != nil {
			t.Fatal(err)
		}
		if status := RequestDebugStatus(); status.Error == "" {
			t.Fatal("the failed save disappeared from status after the folder was repaired")
		}

		watchRequestDebug(t, "s2", "request2", "response2", 200)
		status := RequestDebugStatus()
		if status.Error != "" || status.Count != 1 {
			t.Fatalf("after a good save = %+v", status)
		}
		rows, err := RequestDebugList()
		if err != nil || len(rows) != 1 || rows[0].Request != "request2" || rows[0].Response != "response2" {
			t.Fatalf("records = %+v, %v", rows, err)
		}
	})

	t.Run("serializer", func(t *testing.T) {
		requestDebugHome(t)
		if err := RequestDebugSet(true); err != nil {
			t.Fatal(err)
		}
		was := requestDebugMarshal
		requestDebugMarshal = func(any, string, string) ([]byte, error) {
			return nil, errors.New("cannot encode request debug")
		}
		t.Cleanup(func() { requestDebugMarshal = was })

		watchRequestDebug(t, "s1", "request", "response", 200)
		if status := RequestDebugStatus(); !strings.Contains(status.Error, "cannot encode request debug") {
			t.Fatalf("serializer failure = %+v", status)
		}
		if _, err := requestDebugExport("", t.TempDir()); err == nil || !strings.Contains(err.Error(), "cannot encode request debug") {
			t.Fatalf("export serializer failure = %v", err)
		}
	})

	t.Run("write", func(t *testing.T) {
		requestDebugHome(t)
		if err := RequestDebugSet(true); err != nil {
			t.Fatal(err)
		}
		w := (requestDebugObserver{}).Begin(usage.Request{Agent: "claude", Session: "s1"})
		watched, ok := w.(*requestDebugWatched)
		if !ok {
			t.Fatalf("watch = %T", w)
		}
		if err := os.MkdirAll(filepath.Join(requestDebugDir(), watched.id+".json"), 0o700); err != nil {
			t.Fatal(err)
		}
		w.End(usage.Record{Status: 200})
		if status := RequestDebugStatus(); !strings.Contains(status.Error, "write request debug record") {
			t.Fatalf("write failure = %+v", status)
		}
	})
}

// A record that cannot be read or parsed is unknown, never skipped as if
// there were no records.
func TestRequestDebugListSurfacesBadRecords(t *testing.T) {
	requestDebugHome(t)
	if err := os.MkdirAll(requestDebugDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(requestDebugDir(), "bad.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := RequestDebugList(); err == nil {
		t.Fatal("list hid a corrupt record")
	}
	if _, err := RequestDebugGet("bad"); err == nil {
		t.Fatal("get hid a corrupt record")
	}
	if _, err := RequestDebugGet("missing"); err == nil || !strings.Contains(err.Error(), "no request debug record") {
		t.Fatalf("missing record = %v", err)
	}
}

func TestRequestDebugKeepsAndListsLatestRecords(t *testing.T) {
	requestDebugHome(t)
	if err := RequestDebugSet(true); err != nil {
		t.Fatal(err)
	}
	watch := (requestDebugObserver{}).Begin(usage.Request{Agent: "claude", Session: "recent"})
	if watch == nil {
		t.Fatal("request debug did not watch the new request")
	}
	if err := os.MkdirAll(requestDebugDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Duration(requestDebugMax+1) * time.Minute)
	for i := 0; i < requestDebugMax; i++ {
		id := "~" + fmt.Sprintf("%031x", i)
		record := RequestDebugRecord{ID: id, Time: old.Add(time.Duration(i) * time.Minute), Request: id}
		data, err := json.Marshal(record)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(requestDebugDir(), id+".json")
		if err := requestDebugWrite(path, data); err != nil {
			t.Fatal(err)
		}
		modified := old.Add(time.Duration(i) * time.Minute)
		if err := os.Chtimes(path, modified, modified); err != nil {
			t.Fatal(err)
		}
	}
	watch.End(usage.Record{Status: 200, BodyIn: "new request", BodyOut: "new response"})

	rows, err := RequestDebugList()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != requestDebugMax || rows[0].Request != "new request" {
		t.Fatalf("latest request missing or rows unbounded: count=%d newest=%+v", len(rows), rows[0])
	}
	if _, err := RequestDebugGet("~" + fmt.Sprintf("%031x", 0)); err == nil {
		t.Fatal("oldest request debug record was not pruned")
	}
	if got := RequestDebugStatus().Count; got != requestDebugMax {
		t.Fatalf("saved record count = %d, want %d", got, requestDebugMax)
	}
}

func TestRequestDebugExportReportsFolderFailure(t *testing.T) {
	requestDebugHome(t)
	blocked := filepath.Join(t.TempDir(), "not-a-folder")
	if err := os.WriteFile(blocked, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := requestDebugExport("", blocked); err == nil {
		t.Fatal("export succeeded into a file")
	}
}
