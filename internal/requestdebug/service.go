package requestdebug

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/yetone/magpie/internal/appdir"
	"github.com/yetone/magpie/internal/settings"
	"github.com/yetone/magpie/internal/usage"
)

// RequestDebug is the local, on-demand gateway request debugging contract.
// It is off by default. While on, the gateway's existing observer point
// gives it redacted bodies; no client history is read and nothing is sent.

const requestDebugMax = 200

var (
	requestDebugMu     sync.Mutex
	requestDebugFileMu sync.Mutex
	requestDebugWatch  map[string]*capture
	requestDebugErr    string
	// requestDebugMarshal is json.MarshalIndent, a var so a test can make
	// serialization fail on a record that otherwise always encodes.
	requestDebugMarshal = json.MarshalIndent
)

type capture struct {
	request usage.Request
	start   time.Time
	attempt []usage.Record
}

type RequestDebugRecord struct {
	ID       string         `json:"id"`
	Time     time.Time      `json:"time"`
	Agent    string         `json:"agent,omitempty"`
	Session  string         `json:"session,omitempty"`
	Kind     string         `json:"kind,omitempty"`
	Status   int            `json:"status,omitempty"`
	Error    string         `json:"error,omitempty"`
	Attempts []usage.Record `json:"attempts"`
	Request  string         `json:"request,omitempty"`
	Response string         `json:"response,omitempty"`
}

// DebugStatus is the stable shape shared with the Settings MCP package.
type DebugStatus struct {
	On    bool   `json:"on"`
	Local bool   `json:"local"`
	Count int    `json:"count"`
	Error string `json:"error,omitempty"`
}

type requestDebugObserver struct{}

func (requestDebugObserver) Serve() func() { return nil }

// Bodies reports no bodies while the switch is off, so the gateway does no
// extra capture at all in the default configuration.
func (requestDebugObserver) Bodies() usage.Bodies {
	if requestDebugEnabled() {
		return usage.WholeBodies
	}
	return usage.NoBodies
}

func (requestDebugObserver) Begin(req usage.Request) usage.Watch {
	if !requestDebugEnabled() {
		return nil
	}
	now := time.Now()
	id := hashedRequestID(req, now)
	requestDebugMu.Lock()
	if requestDebugWatch == nil {
		requestDebugWatch = map[string]*capture{}
	}
	requestDebugWatch[id] = &capture{request: req, start: now}
	requestDebugMu.Unlock()
	return &requestDebugWatched{id: id}
}

func (requestDebugObserver) Ledger(usage.Record) {}

type requestDebugWatched struct{ id string }

func (w *requestDebugWatched) Attempt(rec usage.Record) {
	if !requestDebugEnabled() {
		return
	}
	requestDebugMu.Lock()
	defer requestDebugMu.Unlock()
	if cur := requestDebugWatch[w.id]; cur != nil {
		cur.attempt = append(cur.attempt, rec)
	}
}

func (w *requestDebugWatched) End(rec usage.Record) {
	requestDebugFinish(w.id, rec)
}

func hashedRequestID(req usage.Request, at time.Time) string {
	var v [64]byte
	copy(v[:], req.Agent)
	copy(v[32:], req.Session)
	sum := sha256.Sum256(append(v[:], []byte(at.Format(time.RFC3339Nano))...))
	return hex.EncodeToString(sum[:16])
}

func requestDebugEnabled() bool {
	return settings.Shared().RequestDebug
}

// RequestDebugStatus reports the switch, the local record count and the
// last failure that kept a capture or the cache folder from being read.
func RequestDebugStatus() DebugStatus {
	count, countErr := requestDebugCount()
	status := DebugStatus{On: requestDebugEnabled(), Local: true, Count: count, Error: requestDebugLastError()}
	if countErr != nil {
		status.Error = countErr.Error()
	}
	return status
}

// RequestDebugSet switches the observer on or off. The observer is
// registered once at package start; the switch only changes what it asks
// the gateway to capture. Off drops the in-memory watches and stops asking
// for bodies; it never starts a timer to turn itself off again.
func RequestDebugSet(on bool) error {
	wasOn := requestDebugEnabled()
	if err := settings.Edit(func(s *settings.Settings) error {
		s.RequestDebug = on
		return nil
	}); err != nil {
		return err
	}
	requestDebugMu.Lock()
	if !on {
		requestDebugWatch = nil
	}
	if wasOn != on {
		requestDebugErr = ""
	}
	requestDebugMu.Unlock()
	return nil
}

func RequestDebugGet(id string) (RequestDebugRecord, error) {
	return requestDebugGet(id)
}

func RequestDebugList() ([]RequestDebugRecord, error) {
	return requestDebugList()
}

func RequestDebugExport(id string) (string, error) { return requestDebugExport(id, "") }

func requestDebugLastError() string {
	requestDebugMu.Lock()
	defer requestDebugMu.Unlock()
	return requestDebugErr
}

func requestDebugNoteError(err error) {
	if err == nil {
		return
	}
	requestDebugMu.Lock()
	requestDebugErr = err.Error()
	requestDebugMu.Unlock()
	log.Printf("request debug: %v", err)
}

func requestDebugSaved() {
	requestDebugMu.Lock()
	requestDebugErr = ""
	requestDebugMu.Unlock()
}

func requestDebugCount() (int, error) {
	requestDebugFileMu.Lock()
	defer requestDebugFileMu.Unlock()
	files, err := requestDebugFiles()
	if err != nil {
		return 0, err
	}
	return len(files), nil
}

func requestDebugDir() string { return filepath.Join(appdir.Cache(), "request-debug") }

func requestDebugPath(id string) (string, error) {
	if id == "" || strings.ContainsAny(id, `/\`) || strings.Contains(id, "..") {
		return "", errors.New("no such request debug id")
	}
	return filepath.Join(requestDebugDir(), id+".json"), nil
}

var errNoRequestDebug = errors.New("no request debug record with that id")

func requestDebugGet(id string) (RequestDebugRecord, error) {
	requestDebugFileMu.Lock()
	defer requestDebugFileMu.Unlock()
	return requestDebugGetLocked(id)
}

func requestDebugGetLocked(id string) (RequestDebugRecord, error) {
	path, err := requestDebugPath(id)
	if err != nil {
		return RequestDebugRecord{}, err
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return RequestDebugRecord{}, errNoRequestDebug
	}
	if err != nil {
		return RequestDebugRecord{}, fmt.Errorf("read request debug record %s: %w", id, err)
	}
	var rec RequestDebugRecord
	if err := json.Unmarshal(b, &rec); err != nil {
		return RequestDebugRecord{}, fmt.Errorf("decode request debug record %s: %w", id, err)
	}
	return rec, nil
}

func requestDebugList() ([]RequestDebugRecord, error) {
	requestDebugFileMu.Lock()
	defer requestDebugFileMu.Unlock()
	files, err := requestDebugFiles()
	if err != nil {
		return nil, err
	}
	if len(files) > requestDebugMax {
		files = files[:requestDebugMax]
	}
	out := make([]RequestDebugRecord, 0, len(files))
	for _, file := range files {
		rec, err := requestDebugGetLocked(file.id)
		if errors.Is(err, errNoRequestDebug) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, nil
}

type requestDebugFile struct {
	id       string
	modified time.Time
}

func requestDebugFiles() ([]requestDebugFile, error) {
	entries, err := os.ReadDir(requestDebugDir())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read request debug folder: %w", err)
	}
	files := make([]requestDebugFile, 0, len(entries))
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".json") || entry.IsDir() {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return nil, fmt.Errorf("inspect request debug record %s: %w", entry.Name(), err)
		}
		if !info.Mode().IsRegular() {
			continue
		}
		files = append(files, requestDebugFile{id: strings.TrimSuffix(entry.Name(), ".json"), modified: info.ModTime()})
	}
	sort.Slice(files, func(i, j int) bool {
		if files[i].modified.Equal(files[j].modified) {
			return files[i].id > files[j].id
		}
		return files[i].modified.After(files[j].modified)
	})
	return files, nil
}

func requestDebugPrune() error {
	files, err := requestDebugFiles()
	if err != nil {
		return err
	}
	for _, file := range files[min(len(files), requestDebugMax):] {
		if err := os.Remove(filepath.Join(requestDebugDir(), file.id+".json")); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("remove old request debug record %s: %w", file.id, err)
		}
	}
	return nil
}

// requestDebugExport writes one record, or all of them when id is empty,
// to a local JSON file and returns its path. It copies the redacted local
// records only; there is no network call.
func requestDebugExport(id, dir string) (string, error) {
	var data []byte
	var err error
	name := "request-debug"
	if id == "" {
		var rows []RequestDebugRecord
		rows, err = requestDebugList()
		if err == nil {
			data, err = requestDebugMarshal(rows, "", "  ")
		}
	} else {
		var rec RequestDebugRecord
		rec, err = requestDebugGet(id)
		if err == nil {
			data, err = requestDebugMarshal(rec, "", "  ")
		}
		name += "-" + id
	}
	if err != nil {
		return "", fmt.Errorf("export request debug records: %w", err)
	}
	if dir == "" {
		dir = appdir.Downloads()
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("request debug export folder %s: %w", dir, err)
	}
	path := filepath.Join(dir, name+".json")
	for i := 2; ; i++ {
		_, err := os.Stat(path)
		if errors.Is(err, os.ErrNotExist) {
			break
		}
		if err != nil {
			return "", fmt.Errorf("inspect request debug export %s: %w", path, err)
		}
		path = filepath.Join(dir, fmt.Sprintf("%s-%d.json", name, i))
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return "", fmt.Errorf("write request debug export %s: %w", path, err)
	}
	return path, nil
}

// requestDebugFinish persists a watched request after the gateway has
// recorded it. The debug record comes only from the observer's own
// attempt and end records, which carry gateway metadata and redacted bodies.
func requestDebugFinish(id string, row usage.Record) {
	requestDebugMu.Lock()
	cur := requestDebugWatch[id]
	if cur != nil {
		delete(requestDebugWatch, id)
	}
	requestDebugMu.Unlock()
	if cur == nil || !requestDebugEnabled() {
		return
	}
	entry := RequestDebugRecord{
		ID: id, Time: cur.start, Agent: cur.request.Agent, Session: cur.request.Session,
		Kind: cur.request.Kind, Status: row.Status, Error: row.Error, Attempts: cur.attempt,
	}
	for _, rec := range cur.attempt {
		if rec.BodyIn != "" {
			entry.Request = rec.BodyIn
		}
		if rec.BodyOut != "" {
			entry.Response = rec.BodyOut
		}
	}
	if entry.Request == "" {
		entry.Request = row.BodyIn
	}
	if entry.Response == "" {
		entry.Response = row.BodyOut
	}
	path, err := requestDebugPath(id)
	if err != nil {
		requestDebugNoteError(err)
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		requestDebugNoteError(fmt.Errorf("request debug folder %s: %w", filepath.Dir(path), err))
		return
	}
	b, err := requestDebugMarshal(entry, "", "  ")
	if err != nil {
		requestDebugNoteError(fmt.Errorf("encode request debug record %s: %w", id, err))
		return
	}
	requestDebugFileMu.Lock()
	err = requestDebugWrite(path, b)
	if err == nil {
		err = requestDebugPrune()
	}
	requestDebugFileMu.Unlock()
	if err != nil {
		requestDebugNoteError(fmt.Errorf("write request debug record %s: %w", path, err))
		return
	}
	requestDebugSaved()
}

// requestDebugWrite replaces path with data through a temporary file beside
// it, so list and get never see a partially written record.
func requestDebugWrite(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+"-*.part")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(name, path)
	}
	if err != nil {
		os.Remove(name)
		return err
	}
	return nil
}

func init() { usage.Observe(requestDebugObserver{}) }
