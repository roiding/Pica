package gui

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/appdir"
	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/settings"
)

// fakeArchive is the local archive's store in memory; size, when set, is
// what it says a file's size is.
type fakeArchive struct {
	objs map[string][]byte
	size int64
}

func (f fakeArchive) Open(_ context.Context, name string) (io.ReadCloser, int64, error) {
	b, ok := f.objs[name]
	if !ok {
		return nil, 0, gateway.ErrNotArchived
	}
	if f.size != 0 {
		return io.NopCloser(bytes.NewReader(b)), f.size, nil
	}
	return io.NopCloser(bytes.NewReader(b)), int64(len(b)), nil
}

func archiveHome(t *testing.T, f fakeArchive) http.Handler {
	t.Helper()
	h := t.TempDir()
	t.Setenv("HOME", h)
	t.Setenv("USERPROFILE", h)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(h, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(h, ".cache"))
	os.MkdirAll(filepath.Join(h, "Downloads"), 0o700)
	was := localArchive
	localArchive = func() archiveStore { return f }
	t.Cleanup(func() { localArchive = was })
	return Handler(nil, nil)
}

func archivedCall(t *testing.T, req, res string) []byte {
	t.Helper()
	b, err := json.Marshal(gateway.Archived{ID: "2026-10-02/101010-00000000000000aa", Call: gateway.Call{Model: "p/m", Status: 200},
		Request:  gateway.ArchivePart{Method: "POST", Path: "/v1/messages", Body: req, Size: int64(len(req))},
		Response: gateway.ArchivePart{Status: 200, Body: res, Size: int64(len(res))}})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

const archiveQuery = "?date=2026-10-02&id=101010-00000000000000aa"
const archiveObject = "archive/2026-10-02/101010-00000000000000aa.json"

// The page is sent a body to show only when it is 256 KB or less: a longer
// one is told by its size alone, and the file downloads whole, however
// large (#447) — to the browser, or, in the app, to Downloads.
func TestArchivePreviewAndDownload(t *testing.T) {
	long := strings.Repeat("a", 20<<20) + "TAIL" // past what Get reads, 16 MiB
	obj := archivedCall(t, `{"q":"short"}`, long)
	h := archiveHome(t, fakeArchive{objs: map[string][]byte{archiveObject: obj}})

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/archive"+archiveQuery, nil))
	if rec.Code != 200 || rec.Body.Len() > 64<<10 {
		t.Fatalf("%d, %d bytes sent to the page", rec.Code, rec.Body.Len())
	}
	var p archivePreview
	json.Unmarshal(rec.Body.Bytes(), &p)
	if p.Request == nil || p.Request.Body != `{"q":"short"}` || p.Request.Omitted || p.Response == nil || !p.Response.Omitted || p.Response.Body != "" ||
		p.Response.Size != int64(len(long)) || p.Bytes != int64(len(obj)) || p.Call == nil || p.Call.Model != "p/m" {
		t.Fatalf("preview %.400s", rec.Body)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/archive/file"+archiveQuery, nil))
	if rec.Code != 200 || !bytes.Equal(rec.Body.Bytes(), obj) ||
		rec.Header().Get("Content-Disposition") != `attachment; filename="magpie-request-2026-10-02-101010-00000000000000aa.json"` {
		t.Fatalf("download %d %q, %d of %d bytes", rec.Code, rec.Header().Get("Content-Disposition"), rec.Body.Len(), len(obj))
	}

	for _, want := range []string{"magpie-request-2026-10-02-101010-00000000000000aa.json", "magpie-request-2026-10-02-101010-00000000000000aa-2.json"} {
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("POST", "/api/archive/export"+archiveQuery, strings.NewReader("{}")))
		var out struct{ Path string }
		json.Unmarshal(rec.Body.Bytes(), &out)
		if rec.Code != 200 || filepath.Base(out.Path) != want {
			t.Fatalf("export %d %s", rec.Code, rec.Body)
		}
		got, err := os.ReadFile(filepath.Join(os.Getenv("HOME"), "Downloads", want))
		if err != nil || !bytes.Equal(got, obj) {
			t.Fatalf("saved %d of %d bytes: %v", len(got), len(obj), err)
		}
	}
	if left, _ := filepath.Glob(filepath.Join(os.Getenv("HOME"), "Downloads", ".*part")); len(left) != 0 {
		t.Fatalf("left %v", left)
	}

	// one not there yet says so; a name not of the archive's shape is refused
	for _, q := range []string{"?date=2026-10-02&id=101010-00000000000000bb", "?date=2026-10-02&id=../../backup"} {
		for _, path := range []string{"GET /api/archive", "GET /api/archive/file", "POST /api/archive/export"} {
			m, u, _ := strings.Cut(path, " ")
			rec = httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(m, u+q, strings.NewReader("{}")))
			if rec.Code != http.StatusBadRequest {
				t.Errorf("%s%s: %d %s", path, q, rec.Code, rec.Body)
			}
		}
	}
}

// An archive too large to read for a preview is only said to be, and
// downloaded.
func TestArchiveTooLargeToPreview(t *testing.T) {
	h := archiveHome(t, fakeArchive{objs: map[string][]byte{archiveObject: archivedCall(t, "{}", "{}")}, size: archiveReadMost + 1})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/archive"+archiveQuery, nil))
	var p archivePreview
	json.Unmarshal(rec.Body.Bytes(), &p)
	if rec.Code != 200 || !p.Large || p.Bytes != archiveReadMost+1 || p.Request != nil {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

// An archive from before #447, its bodies cut at 256 KB with no size, is
// shown as it was, its size the body's.
func TestArchiveOldPreview(t *testing.T) {
	old := `{"id":"2026-10-02/101010-00000000000000aa","call":{"model":"p/m"},"request":{"method":"POST","headers":{},"body":"{}","truncated":true},"response":{"status":200,"headers":{},"body":"ok"}}`
	h := archiveHome(t, fakeArchive{objs: map[string][]byte{archiveObject: []byte(old)}})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/archive"+archiveQuery, nil))
	var p archivePreview
	json.Unmarshal(rec.Body.Bytes(), &p)
	if rec.Code != 200 || p.Request == nil || p.Request.Body != "{}" || !p.Request.Truncated || p.Request.Size != 2 || p.Response.Body != "ok" {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

// The switch turns on the local request archive; the page gets its
// status, and a call kept in the local archive is read back and downloaded.
func TestArchiveSwitchKeepsOnThisComputer(t *testing.T) {
	store := fakeArchive{objs: map[string][]byte{}}
	h := archiveHome(t, store)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/api/settings/archive", strings.NewReader(`{"on":true}`)))
	var a archiveJSON
	json.Unmarshal(rec.Body.Bytes(), &a)
	if rec.Code != 200 || !a.On || a.Folder == "" || a.Cap <= 0 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if s := settings.Load(); !s.RequestArchiveLocal || s.RequestDebug {
		t.Fatalf("switched request archive %v, request debug %v", s.RequestArchiveLocal, s.RequestDebug)
	}
	obj := archivedCall(t, `{"q":"here"}`, `{"a":"kept"}`)
	store.objs[archiveObject] = obj
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/archive"+archiveQuery, nil))
	var p archivePreview
	json.Unmarshal(rec.Body.Bytes(), &p)
	if rec.Code != 200 || p.Request == nil || p.Request.Body != `{"q":"here"}` || p.Bytes != int64(len(obj)) {
		t.Fatalf("read back %d %s", rec.Code, rec.Body)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/archive/file"+archiveQuery, nil))
	if rec.Code != 200 || !bytes.Equal(rec.Body.Bytes(), obj) {
		t.Fatalf("download %d, %d bytes", rec.Code, rec.Body.Len())
	}
	// one it never kept says so in this computer's words
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/archive?date=2026-10-02&id=101010-00000000000000bb", nil))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "Not in the archive on this computer") {
		t.Fatalf("missing: %d %s", rec.Code, rec.Body)
	}
	// and off again
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/api/settings/archive", strings.NewReader(`{"on":false}`)))
	if s := settings.Load(); rec.Code != 200 || s.RequestArchiveLocal || s.RequestDebug {
		t.Fatalf("off: %d %s", rec.Code, rec.Body)
	}
}

// The local request archive and on-demand request debugging are separate
// switches, statuses, routes and failure states. A failure reading the
// debug folder is returned by its API instead of reading as no records.
func TestArchiveAndRequestDebugAreSeparate(t *testing.T) {
	h := archiveHome(t, fakeArchive{})
	t.Cleanup(func() {
		_ = RequestDebugSet(false)
	})
	post := func(path, body string) *httptest.ResponseRecorder {
		t.Helper()
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("POST", path, strings.NewReader(body)))
		return rec
	}

	rec := post("/api/settings/archive", `{"on":true}`)
	var archive archiveJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &archive); err != nil || rec.Code != 200 || !archive.On || archive.Folder == "" || archive.Cap <= 0 {
		t.Fatalf("archive on: %d %s", rec.Code, rec.Body)
	}
	if s := settings.Load(); !s.RequestArchiveLocal || s.RequestDebug {
		t.Fatalf("archive switch changed debug: archive %v, debug %v", s.RequestArchiveLocal, s.RequestDebug)
	}

	rec = post("/api/debug/status", `{"on":true}`)
	var debug DebugStatus
	if err := json.Unmarshal(rec.Body.Bytes(), &debug); err != nil || rec.Code != 200 || !debug.On || !debug.Local || debug.Error != "" {
		t.Fatalf("debug on: %d %s", rec.Code, rec.Body)
	}
	if s := settings.Load(); !s.RequestArchiveLocal || !s.RequestDebug {
		t.Fatalf("debug switch changed archive: archive %v, debug %v", s.RequestArchiveLocal, s.RequestDebug)
	}

	rec = post("/api/settings/archive", `{"on":false}`)
	if rec.Code != 200 {
		t.Fatalf("archive off: %d %s", rec.Code, rec.Body)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/providers", nil))
	var providers struct {
		Gateway struct {
			Archive      archiveJSON `json:"archive"`
			RequestDebug DebugStatus `json:"requestDebug"`
		} `json:"gateway"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &providers); err != nil || rec.Code != 200 {
		t.Fatalf("providers: %d %s", rec.Code, rec.Body)
	}
	if providers.Gateway.Archive.On || !providers.Gateway.RequestDebug.On {
		t.Fatalf("providers mixed archive and debug: %+v", providers.Gateway)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/debug/requests", nil))
	if rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("empty debug list: %d %s", rec.Code, rec.Body)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/debug/requests?id=missing", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("missing debug record: %d %s", rec.Code, rec.Body)
	}

	// A cache path that cannot be read as a folder is part of the visible
	// debug status and fails list requests instead of reading as empty.
	cache := appdir.Cache()
	if err := os.MkdirAll(cache, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cache, "request-debug"), []byte("not a folder"), 0o600); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/debug/status", nil))
	debug = DebugStatus{}
	if err := json.Unmarshal(rec.Body.Bytes(), &debug); err != nil || rec.Code != 200 || !debug.On || debug.Error == "" {
		t.Fatalf("debug folder error not in status: %d %s", rec.Code, rec.Body)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/debug/requests", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("debug list hid folder error: %d %s", rec.Code, rec.Body)
	}
}
