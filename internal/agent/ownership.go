package agent

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"

	toml "github.com/pelletier/go-toml/v2/unstable"
	"github.com/tidwall/jsonc"
	"github.com/yetone/magpie/internal/appdir"
	"github.com/yetone/magpie/internal/edit"
	"github.com/yetone/magpie/internal/filelock"
	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/lastgood"
	"github.com/yetone/magpie/internal/lazyre"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/steady"
	"gopkg.in/yaml.v3"
)

// Pica and Magpie use the same provider name in a client, so ownership is
// kept in Pica's own config folder, never in the shared stash. The record
// holds the exact files from before Pica's first successful connect and
// the bytes after it; Pica's disconnect restores the originals only when
// those files still match its own wiring.
const ownershipFile = "agent-ownership.json"

type agentOwnership struct {
	Owner              string            `json:"owner"`
	PreviousOwner      string            `json:"previousOwner,omitempty"`
	Path               string            `json:"path,omitempty"`
	Target             string            `json:"target,omitempty"`
	Files              map[string][]byte `json:"files,omitempty"`
	Wired              map[string][]byte `json:"wired,omitempty"`
	Absent             map[string]bool   `json:"absent,omitempty"`
	WiredAbsent        map[string]bool   `json:"wiredAbsent,omitempty"`
	Disconnecting      bool              `json:"disconnecting,omitempty"`
	DisconnectUnwired  bool              `json:"disconnectUnwired,omitempty"`
	DisconnectRestored []string          `json:"disconnectRestored,omitempty"`
	DisconnectBefore   map[string][]byte `json:"disconnectBefore,omitempty"`
	EndpointBefore     string            `json:"endpointBefore,omitempty"`
	EndpointWired      string            `json:"endpointWired,omitempty"`
	// Ready says the user switched a foreign-owned client by hand.
	Ready bool `json:"ready,omitempty"`
}

// ownershipOperationLock serializes one agent's client changes across Pica
// processes. The ownership record's lock covers only one record update; a
// Connect, Sync, Apply or Disconnect reads and writes the client between
// several of them, so without this another process can change ownership
// midway and the first change then restores or records a stale stage.
var ownershipOperationLocks sync.Map

type ownershipOperationKey struct {
	dir string
	id  string
}

func ownershipOperationLock(a *Agent) (func(), error) {
	if a == nil || a.ID == "" {
		return func() {}, nil
	}
	lockID := a.LockID
	if lockID == "" {
		lockID = a.ID
	}
	key := ownershipOperationKey{dir: ownershipDir(), id: lockID}
	value, _ := ownershipOperationLocks.LoadOrStore(key, &sync.Mutex{})
	mu := value.(*sync.Mutex)
	mu.Lock()
	unlockProcess := func() { mu.Unlock() }
	if !ownershipHeld(a) && a.LockID == "" {
		return unlockProcess, nil
	}
	dirSum := sha256.Sum256([]byte(filepath.Clean(ownershipDir())))
	agentSum := sha256.Sum256([]byte(lockID))
	lockDir := filepath.Join(appdir.Cache(), "agent-locks", hex.EncodeToString(dirSum[:8]))
	path := filepath.Join(lockDir, "agent-"+hex.EncodeToString(agentSum[:8])+".lock")
	unlockFile, held := filelock.Lock(path, ownershipLockWait)
	if !held {
		unlockProcess()
		return nil, fmt.Errorf("lock %s for a change: another Pica held it; the change was refused", a.Name)
	}
	return func() {
		unlockFile()
		unlockProcess()
	}, nil
}

func ownershipAgentPath(a *Agent) string {
	if a == nil || a.Path == "" {
		return ""
	}
	path, err := filepath.Abs(a.Path)
	if err != nil {
		return filepath.Clean(a.Path)
	}
	return filepath.Clean(path)
}

// sameOwnershipFile says old and logical name one file. A record written by
// an older Pica may still hold the path made by EvalSymlinks, where a later
// read stores the path the agent names. A path saved in the record is an
// identity: after migration, a link at logical that names a different
// target must not inherit the old record. Resolve the logical path now and
// keep the resolved target in the record, so a retry with the link gone can
// still verify it. A broken link is refused, unless a pending Disconnect
// may be completing the Unwire that removed or broke it.
func sameOwnershipFile(old, logical string, pending bool) (same bool, resolved string, err error) {
	if old == logical {
		return true, logical, nil
	}
	if old == "" || logical == "" {
		return false, "", nil
	}
	resolved, err = filepath.EvalSymlinks(logical)
	if err != nil {
		if info, lstatErr := os.Lstat(logical); lstatErr == nil && info.Mode()&os.ModeSymlink != 0 {
			if pending {
				return true, filepath.Clean(old), nil
			}
			return false, "", fmt.Errorf("verify ownership record path %s through link %s: %w", old, logical, err)
		}
		if pending {
			return true, filepath.Clean(old), nil
		}
		return false, "", nil
	}
	resolved = filepath.Clean(resolved)
	return resolved == filepath.Clean(old), resolved, nil
}

// ownershipTarget is the identity a migrated record keeps beside its
// logical path. A record without it still names its old resolved path.
func ownershipTarget(entry agentOwnership, logical string) string {
	if entry.Target != "" {
		return entry.Target
	}
	if entry.Path != logical {
		return entry.Path
	}
	return ""
}

func ownershipLinkTarget(logical string, pending bool) (string, bool, error) {
	if logical == "" {
		return "", false, nil
	}
	info, err := os.Lstat(logical)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", false, nil
		}
		return "", false, fmt.Errorf("read ownership path %s: %w", logical, err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return "", false, nil
	}
	resolved, err := filepath.EvalSymlinks(logical)
	if err != nil {
		if pending {
			return "", true, nil
		}
		return "", false, fmt.Errorf("verify ownership record path through link %s: %w", logical, err)
	}
	return filepath.Clean(resolved), true, nil
}

// ownershipNewTarget is the target saved with a new record when the
// logical client path is a symlink.
func ownershipNewTarget(logical string) (string, error) {
	target, isLink, err := ownershipLinkTarget(logical, false)
	if err != nil || !isLink {
		return "", err
	}
	return target, nil
}

// ownershipEntryPath matches an entry to the logical client path and, for a
// migrated symlink record, to the target it was saved under. same is false
// for a different target; err refuses a link whose target cannot be read.
func ownershipEntryPath(entry agentOwnership, logical string) (same bool, target string, err error) {
	if entry.Path == logical {
		linkTarget, isLink, err := ownershipLinkTarget(logical, entry.Disconnecting)
		if err != nil {
			return false, "", err
		}
		if entry.Target == "" {
			return true, linkTarget, nil
		}
		savedTarget := filepath.Clean(entry.Target)
		if isLink {
			if linkTarget != "" {
				if linkTarget != savedTarget {
					if entry.Disconnecting {
						return false, "", fmt.Errorf("verify ownership record path %s: link %s now names %s", entry.Target, logical, linkTarget)
					}
					return false, "", nil
				}
				return true, entry.Target, nil
			}
			if entry.Disconnecting {
				return true, entry.Target, nil
			}
			return false, "", fmt.Errorf("verify ownership record path %s through link %s", entry.Target, logical)
		}
		_, statErr := os.Lstat(logical)
		if errors.Is(statErr, os.ErrNotExist) {
			if entry.Disconnecting {
				return true, entry.Target, nil
			}
			return false, "", nil
		}
		if statErr != nil {
			return false, "", fmt.Errorf("read ownership path %s: %w", logical, statErr)
		}
		if entry.Disconnecting && entry.DisconnectUnwired {
			// Unwire removed the link and restore put the original bytes at
			// the logical path. The saved target still identifies that
			// pending Disconnect; a regular file needs no link now.
			return true, entry.Target, nil
		}
		return false, "", nil
	}
	savedTarget := ownershipTarget(entry, logical)
	same, resolved, err := sameOwnershipFile(savedTarget, logical, entry.Disconnecting)
	if err != nil || !same {
		return same, "", err
	}
	return true, resolved, nil
}

// ownershipEntryAt is ownershipEntry for a known logical path. An entry
// whose path is an old resolved one is rewritten to the logical path after
// the change that read it, under the record's locks.
func ownershipEntryAt(a *Agent, path string) (agentOwnership, bool, error) {
	if !ownershipHeld(a) {
		return agentOwnership{}, false, nil
	}
	var entry agentOwnership
	found := false
	err := ownershipUpdate(func(m map[string]agentOwnership) (bool, error) {
		current, ok := m[a.ID]
		if !ok {
			return false, nil
		}
		same, target, err := ownershipEntryPath(current, path)
		if err != nil {
			return false, err
		}
		if !same {
			return false, nil
		}
		entry, found = current, true
		if current.Path == path && current.Target == target {
			return false, nil
		}
		current.Path = path
		current.Target = target
		m[a.ID] = current
		entry = current
		return true, nil
	})
	if err != nil {
		return agentOwnership{}, false, err
	}
	return entry, found, nil
}

func ownershipEntry(a *Agent) (agentOwnership, error) {
	entry, ok, err := ownershipEntryAt(a, ownershipAgentPath(a))
	if err != nil {
		return agentOwnership{}, err
	}
	if !ok {
		return agentOwnership{}, nil
	}
	return entry, nil
}

var ownershipMu sync.Mutex

// ownershipLockWait is how long a change waits for another Pica before it
// refuses the change. Unlike filelock.Mutex, losing this lock is an error:
// proceeding without it would read a record another process is changing
// and write that stale copy back over its records.
var ownershipLockWait = filelock.Wait

// ownershipDir is Pica's own config folder, not the client's and never
// Magpie's stash. A var so tests can use a sandbox folder.
var ownershipDir = func() string { return filepath.Dir(provider.Path()) }

func ownershipPath() string {
	dir := ownershipDir()
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, ownershipFile)
}

// ownershipHeld says the agent's ownership record is read and written:
// none for a generation (gen.go), which makes another computer's files
// and holds its values in memory, so nothing of it reaches this one's
// disk. A generation's agent carries genMark, which no real agent's id
// does.
func ownershipHeld(a *Agent) bool {
	return a != nil && a.ID != "" && !isGenKey(a.ID) && ownershipPath() != ""
}

func ownershipLoad() (map[string]agentOwnership, error) {
	out := map[string]agentOwnership{}
	p := ownershipPath()
	if p == "" {
		return out, nil
	}
	b, err := steady.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read ownership record: %w", err)
	}
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, fmt.Errorf("parse ownership record %s: %w", p, err)
	}
	if out == nil {
		return nil, fmt.Errorf("parse ownership record %s: top level is not an object", p)
	}
	for id, entry := range out {
		out[id] = normalizeOwnership(entry)
	}
	return out, nil
}

// normalizeOwnership reads a record written before absent files had their
// own fields: there, a nil value meant the file did not exist.
func normalizeOwnership(entry agentOwnership) agentOwnership {
	var absent []string
	for path, contents := range entry.Files {
		if contents == nil {
			absent = append(absent, path)
		}
	}
	for path := range entry.Absent {
		delete(entry.Files, path)
	}
	for _, path := range absent {
		if entry.Absent == nil {
			entry.Absent = map[string]bool{}
		}
		entry.Absent[path] = true
		delete(entry.Files, path)
	}
	var wiredAbsent []string
	for path, contents := range entry.Wired {
		if contents == nil {
			wiredAbsent = append(wiredAbsent, path)
		}
	}
	for path := range entry.WiredAbsent {
		delete(entry.Wired, path)
	}
	for _, path := range wiredAbsent {
		if entry.WiredAbsent == nil {
			entry.WiredAbsent = map[string]bool{}
		}
		entry.WiredAbsent[path] = true
		delete(entry.Wired, path)
	}
	return entry
}

func ownershipSave(m map[string]agentOwnership) error {
	p := ownershipPath()
	if p == "" {
		return nil
	}
	ownershipMu.Lock()
	defer ownershipMu.Unlock()
	unlock, held := filelock.Lock(p+".lock", ownershipLockWait)
	if !held {
		return fmt.Errorf("lock ownership record %s: another Pica held it; the record was left unchanged", p)
	}
	defer unlock()
	return ownershipSaveLocked(p, m)
}

// ownershipSaveLocked writes the record while the caller holds both the
// process lock and the record's file lock.
func ownershipSaveLocked(p string, m map[string]agentOwnership) error {
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return fmt.Errorf("encode ownership record: %w", err)
	}
	if current, err := steady.ReadFile(p); err == nil {
		if bytes.Equal(current, b) {
			return nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read ownership record before saving: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return fmt.Errorf("create ownership directory: %w", err)
	}
	// The record holds client config snapshots, including API keys. Keep
	// a bad one aside rather than replacing it, and keep every generation
	// private even when an older file was 0644.
	if err := lastgood.KeepEdited(p, ownershipParses, 0o600); err != nil {
		return fmt.Errorf("keep ownership record %s: %w", p, err)
	}
	if err := steady.WriteFile(p, b, 0o600); err != nil {
		return fmt.Errorf("save ownership record %s: %w", p, err)
	}
	return nil
}

// ownershipParses is valid for lastgood: a JSON value that is also an
// object. `null` unmarshals into a nil map without an error, yet it is not
// a record and must be kept aside rather than written over.
func ownershipParses(b []byte) bool {
	var m map[string]agentOwnership
	return json.Unmarshal(b, &m) == nil && m != nil
}

// ownershipUpdate runs one complete read-modify-write under both locks, so
// two agents or two Pica processes cannot overwrite each other's records.
func ownershipUpdate(fn func(map[string]agentOwnership) (bool, error)) error {
	p := ownershipPath()
	if p == "" {
		return nil
	}
	ownershipMu.Lock()
	defer ownershipMu.Unlock()
	unlock, held := filelock.Lock(p+".lock", ownershipLockWait)
	if !held {
		return fmt.Errorf("lock ownership record %s: another Pica held it; the change was refused", p)
	}
	defer unlock()
	m, err := ownershipLoad()
	if err != nil {
		return err
	}
	changed, err := fn(m)
	if err != nil || !changed {
		return err
	}
	return ownershipSaveLocked(p, m)
}

func (a *Agent) configFiles() ([]string, error) {
	return a.configFilesFor(true)
}

func (a *Agent) foreignScanFiles() ([]string, error) {
	return a.configFilesFor(false)
}

func (a *Agent) configFilesFor(includeOwnership bool) ([]string, error) {
	if a.Path == "" || strings.EqualFold(filepath.Ext(a.Path), ".sqlite") || strings.EqualFold(filepath.Ext(a.Path), ".db") {
		return nil, nil
	}
	if info, err := os.Stat(a.Path); err == nil && info.IsDir() {
		return nil, nil
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read %s for ownership: %w", a.Path, err)
	}
	paths := []string{a.Path}
	if includeOwnership && a.OwnershipFiles != nil {
		extra, err := a.OwnershipFiles()
		if err != nil {
			return nil, fmt.Errorf("list %s config files for ownership: %w", a.Name, err)
		}
		paths = append(paths, extra...)
	}
	dir := filepath.Dir(a.Path)
	for _, name := range []string{"settings.json", "models.json"} {
		p := filepath.Join(dir, name)
		if p == a.Path {
			continue
		}
		b, err := steady.ReadFile(p)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("read %s for ownership: %w", p, err)
		}
		if !validOwnershipJSON(b) {
			return nil, fmt.Errorf("read %s for ownership: it doesn't parse as JSON", p)
		}
		paths = append(paths, p)
	}
	seen := make(map[string]bool, len(paths))
	unique := paths[:0]
	for _, path := range paths {
		path = filepath.Clean(path)
		if path == "." {
			continue
		}
		key := path
		if absolute, err := filepath.Abs(path); err == nil {
			key = absolute
		}
		if resolved, err := filepath.EvalSymlinks(key); err == nil {
			key = filepath.Clean(resolved)
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		unique = append(unique, path)
	}
	return unique, nil
}

func (a *Agent) configSnapshot() (map[string][]byte, error) {
	paths, err := a.configFiles()
	if err != nil {
		return nil, err
	}
	return snapshotFiles(paths)
}

func (a *Agent) pendingOwnershipDisconnect() (map[string][]byte, bool, bool, error) {
	if !ownershipHeld(a) {
		return nil, false, false, nil
	}
	unlock, err := ownershipOperationLock(a)
	if err != nil {
		return nil, false, false, err
	}
	defer unlock()
	return a.pendingOwnershipDisconnectLocked(ownershipAgentPath(a))
}

// ownershipDisconnectPoint is for a caller already holding the operation
// lock: it finds a pending attempt's snapshot without starting another.
func (a *Agent) ownershipDisconnectPoint() (before map[string][]byte, pending, unwired bool, err error) {
	if !ownershipHeld(a) {
		return nil, false, false, nil
	}
	return a.pendingOwnershipDisconnectLocked(ownershipAgentPath(a))
}

func (a *Agent) pendingOwnershipDisconnectLocked(path string) (map[string][]byte, bool, bool, error) {
	entry, pending, err := a.ownershipStageAtLocked(path)
	if err != nil {
		return nil, false, false, err
	}
	if entry.Owner != "pica" || !pending {
		return nil, false, false, nil
	}
	return cloneSnapshot(entry.DisconnectBefore), true, entry.DisconnectUnwired, nil
}

// ownershipStageAtLocked reads the Pica-owned entry for a known path under
// the record's lock. The caller holds the operation lock, so path matching
// may inspect the client link while no other operation can replace it.
func (a *Agent) ownershipStageAtLocked(path string) (agentOwnership, bool, error) {
	var entry agentOwnership
	pending := false
	err := ownershipUpdate(func(m map[string]agentOwnership) (bool, error) {
		current, ok := m[a.ID]
		if !ok {
			return false, nil
		}
		same, target, err := ownershipEntryPath(current, path)
		if err != nil {
			return false, err
		}
		if !same {
			return false, nil
		}
		entry, pending = current, current.Owner == "pica" && current.Disconnecting
		if current.Path == path && current.Target == target {
			return false, nil
		}
		current.Path = path
		current.Target = target
		m[a.ID] = current
		entry = current
		return true, nil
	})
	if err != nil {
		return agentOwnership{}, false, err
	}
	return entry, pending, nil
}

func (a *Agent) beginOwnershipDisconnect(before map[string][]byte) (map[string][]byte, error) {
	unlock, err := ownershipOperationLock(a)
	if err != nil {
		return nil, err
	}
	defer unlock()
	return a.beginOwnershipDisconnectLocked(ownershipAgentPath(a), before)
}

func (a *Agent) beginOwnershipDisconnectLocked(path string, before map[string][]byte) (map[string][]byte, error) {
	before = cloneSnapshot(before)
	if !ownershipHeld(a) {
		return before, nil
	}
	saved := before
	err := ownershipUpdate(func(m map[string]agentOwnership) (bool, error) {
		entry, ok := m[a.ID]
		if !ok || entry.Owner != "pica" {
			return false, nil
		}
		same, target, err := ownershipEntryPath(entry, path)
		if err != nil {
			return false, err
		}
		if !same {
			return false, nil
		}
		entry.Path = path
		entry.Target = target
		if entry.Disconnecting {
			saved = cloneSnapshot(entry.DisconnectBefore)
			m[a.ID] = entry
			return false, nil
		}
		entry = cloneOwnership(entry)
		entry.Disconnecting = true
		entry.DisconnectUnwired = false
		entry.DisconnectRestored = nil
		entry.DisconnectBefore = cloneSnapshot(before)
		m[a.ID] = entry
		return true, nil
	})
	return saved, err
}

func (a *Agent) markOwnershipDisconnectUnwired() error {
	if !ownershipHeld(a) {
		return nil
	}
	var restored []string
	if a.DisconnectRestores != nil {
		restored = a.DisconnectRestores()
	}
	path := ownershipAgentPath(a)
	return ownershipUpdate(func(m map[string]agentOwnership) (bool, error) {
		entry, ok := m[a.ID]
		if !ok || entry.Owner != "pica" || !entry.Disconnecting || entry.DisconnectUnwired {
			return false, nil
		}
		same, target, err := ownershipEntryPath(entry, path)
		if err != nil {
			return false, err
		}
		if !same {
			return false, nil
		}
		entry.Path = path
		if target != "" || entry.Target == "" {
			entry.Target = target
		}
		entry.DisconnectUnwired = true
		entry.DisconnectRestored = slices.Clone(restored)
		m[a.ID] = entry
		return true, nil
	})
}

func ownershipSnapshot(paths []string) (files, wired map[string][]byte, err error) {
	files, wired = map[string][]byte{}, map[string][]byte{}
	for _, path := range paths {
		b, err := steady.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, nil, fmt.Errorf("read %s for ownership: %w", path, err)
		}
		files[path] = b
		wired[path] = b
	}
	return files, wired, nil
}

func cloneSnapshot(files map[string][]byte) map[string][]byte {
	if files == nil {
		return nil
	}
	cloned := make(map[string][]byte, len(files))
	for path, contents := range files {
		if contents == nil {
			cloned[path] = nil
			continue
		}
		cloned[path] = make([]byte, len(contents))
		copy(cloned[path], contents)
	}
	return cloned
}

func cloneOwnership(entry agentOwnership) agentOwnership {
	if entry.Files != nil {
		entry.Files = cloneSnapshot(entry.Files)
	}
	if entry.Wired != nil {
		entry.Wired = cloneSnapshot(entry.Wired)
	}
	if entry.DisconnectBefore != nil {
		entry.DisconnectBefore = cloneSnapshot(entry.DisconnectBefore)
	}
	entry.DisconnectRestored = slices.Clone(entry.DisconnectRestored)
	entry.Absent = cloneBoolMap(entry.Absent)
	entry.WiredAbsent = cloneBoolMap(entry.WiredAbsent)
	return entry
}

func cloneBoolMap(values map[string]bool) map[string]bool {
	if values == nil {
		return nil
	}
	cloned := make(map[string]bool, len(values))
	for path, value := range values {
		cloned[path] = value
	}
	return cloned
}

func validOwnershipJSON(raw []byte) bool {
	decoder := json.NewDecoder(bytes.NewReader(jsonc.ToJSON(edit.TrimBOM(raw))))
	var value any
	if decoder.Decode(&value) != nil {
		return false
	}
	var extra any
	return errors.Is(decoder.Decode(&extra), io.EOF)
}

// markOwned records a successful Pica connect. before is the snapshot
// taken before that connect wrote anything.
func (a *Agent) markOwned(before map[string][]byte) error {
	if !ownershipHeld(a) {
		return nil
	}
	path := ownershipAgentPath(a)
	newTarget, err := ownershipNewTarget(path)
	if err != nil {
		return err
	}
	return ownershipUpdate(func(m map[string]agentOwnership) (bool, error) {
		entry, held := m[a.ID]
		target := newTarget
		if held {
			same, savedTarget, err := ownershipEntryPath(entry, path)
			if err != nil {
				return false, err
			}
			if !same {
				held = false
			} else {
				target = savedTarget
			}
		}
		if held && entry.Owner == "pica" {
			after, err := a.configSnapshot()
			if err != nil {
				return false, err
			}
			entry = refreshOwnedEntry(entry, before, after)
			entry.Target = target
			m[a.ID] = entry
			return true, nil
		}
		// A connect that was first refused because another gateway owned the
		// client left its exact originals here. Use those, not the config as
		// it reads after the user switched it by hand.
		var endpointBefore string
		previousOwner := ""
		if held && entry.Owner == "foreign" {
			before = cloneSnapshot(entry.Files)
			endpointBefore = entry.EndpointBefore
			previousOwner = entry.Owner
		} else {
			before = cloneSnapshot(before)
		}
		paths, err := a.configFiles()
		if err != nil {
			return false, err
		}
		_, after, err := ownershipSnapshot(paths)
		if err != nil {
			return false, err
		}
		absent := map[string]bool{}
		for path := range after {
			if _, ok := before[path]; !ok {
				absent[path] = true
			}
		}
		endpointWired := ""
		if a.ForeignEndpoint != nil {
			endpointWired = a.ForeignEndpoint()
		}
		m[a.ID] = agentOwnership{Owner: "pica", PreviousOwner: previousOwner, Path: path, Target: target, Files: before, Wired: after, Absent: absent, EndpointBefore: endpointBefore, EndpointWired: endpointWired, Ready: true}
		return true, nil
	})
}

func (a *Agent) beginOwnership(before map[string][]byte) (func(bool) error, error) {
	if !ownershipHeld(a) || !a.handWired() {
		return func(bool) error { return nil }, nil
	}
	path := ownershipAgentPath(a)
	newTarget, err := ownershipNewTarget(path)
	if err != nil {
		return nil, err
	}
	var previous agentOwnership
	var existed bool
	err = ownershipUpdate(func(m map[string]agentOwnership) (bool, error) {
		previous, existed = m[a.ID]
		same := false
		target := newTarget
		if existed {
			var savedTarget string
			var err error
			same, savedTarget, err = ownershipEntryPath(previous, path)
			if err != nil {
				return false, err
			}
			if same {
				target = savedTarget
			}
		}
		if same && previous.Owner == "pica" {
			return false, nil
		}
		files := cloneSnapshot(before)
		wired := cloneSnapshot(before)
		entry := agentOwnership{Owner: "pica", Path: path, Target: target, Files: files, Wired: wired}
		if same && previous.Owner == "foreign" {
			entry.PreviousOwner = "foreign"
			entry.Files = cloneSnapshot(previous.Files)
			for file, contents := range before {
				previousContents, hadPrevious := previous.Files[file]
				if !hadPrevious || !bytes.Equal(previousContents, contents) {
					entry.Files[file] = mergeForeignSwitch(previousContents, contents, file)
				}
			}
			entry.EndpointBefore = previous.EndpointBefore
		}
		m[a.ID] = entry
		return true, nil
	})
	if err != nil {
		return nil, err
	}
	return func(success bool) error {
		if success {
			return nil
		}
		return ownershipUpdate(func(current map[string]agentOwnership) (bool, error) {
			if current[a.ID].Path != path || current[a.ID].Owner != "pica" || current[a.ID].Files == nil {
				return false, nil
			}
			if existed {
				current[a.ID] = previous
			} else {
				delete(current, a.ID)
			}
			return true, nil
		})
	}, nil
}

// refreshOwned updates the wired snapshot after Pica rewrote a config,
// keeping changes the user made before or after Pica's write apart from
// what Pica itself set.
func (a *Agent) refreshOwned(before, after map[string][]byte) error {
	return a.refreshOwnedAt(ownershipAgentPath(a), before, after)
}

func (a *Agent) refreshOwnedAt(path string, before, after map[string][]byte) error {
	if !ownershipHeld(a) {
		return nil
	}
	return ownershipUpdate(func(m map[string]agentOwnership) (bool, error) {
		entry, held := m[a.ID]
		if !held || entry.Owner != "pica" {
			return false, nil
		}
		same, target, err := ownershipEntryPath(entry, path)
		if err != nil {
			return false, err
		}
		if !same || entry.Disconnecting {
			return false, nil
		}
		entry.Path = path
		entry.Target = target
		previous := cloneOwnership(entry)
		updated := refreshOwnedEntry(entry, before, after)
		if a.ForeignEndpoint != nil {
			updated.EndpointWired = a.ForeignEndpoint()
		}
		if reflect.DeepEqual(previous, updated) {
			return false, nil
		}
		m[a.ID] = updated
		return true, nil
	})
}

// refreshOwnedEntry applies the changes Pica made between before and after
// to the last wired snapshot, without folding unrelated user edits into it.
func refreshOwnedEntry(entry agentOwnership, before, after map[string][]byte) agentOwnership {
	entry = normalizeOwnership(entry)
	if entry.Files == nil {
		entry.Files = map[string][]byte{}
	}
	if entry.Wired == nil {
		entry.Wired = map[string][]byte{}
	}
	paths := map[string]bool{}
	for p := range entry.Wired {
		paths[p] = true
	}
	for p := range entry.WiredAbsent {
		paths[p] = true
	}
	for p := range before {
		paths[p] = true
	}
	for p := range after {
		paths[p] = true
	}
	for p := range paths {
		old, hadOld := entry.Wired[p]
		pre, hadPre := before[p]
		post, hadPost := after[p]
		if !hadPost {
			// A file present before this write and absent after it was
			// removed by Pica. One already absent before the write was
			// removed by the user, even if an older wiring still names it.
			if hadPre {
				delete(entry.Wired, p)
				if entry.WiredAbsent == nil {
					entry.WiredAbsent = map[string]bool{}
				}
				entry.WiredAbsent[p] = true
			}
			continue
		}
		delete(entry.WiredAbsent, p)
		if _, ok := entry.Files[p]; !ok {
			// A file Pica made after its first connect was absent then.
			if entry.Absent == nil {
				entry.Absent = map[string]bool{}
			}
			entry.Absent[p] = true
		}
		switch {
		case !hadPre:
			entry.Wired[p] = post
		case bytes.Equal(pre, post):
			// Pica did not change this file; keep the last wiring so a
			// user's own edit stays a difference from it.
			if hadOld {
				entry.Wired[p] = old
			}
		case hadOld && bytes.Equal(pre, old):
			entry.Wired[p] = post
		case hadOld:
			if merged, ok := mergeWired(old, pre, post, p); ok {
				entry.Wired[p] = merged
			}
		default:
			entry.Wired[p] = post
		}
	}
	return entry
}

// mergeWired folds Pica's change (pre to post) into the last wired snapshot,
// leaving values the user changed in pre out of the new snapshot so a
// later disconnect still sees them as the user's.
func mergeWired(base, pre, post []byte, path string) ([]byte, bool) {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".json", ".jsonc":
		return mergeWiredJSON(base, pre, post)
	case ".toml":
		return mergeWiredTOML(base, pre, post)
	case ".yaml", ".yml":
		return mergeWiredYAML(base, pre, post)
	case ".env":
		return mergeWiredEnv(base, pre, post)
	default:
		return base, true
	}
}

type missingWired struct{}

var wiredMissing any = missingWired{}

func mergeWiredJSON(base, pre, post []byte) ([]byte, bool) {
	decode := func(raw []byte) (any, bool) {
		if raw == nil {
			return nil, false
		}
		var value any
		d := json.NewDecoder(bytes.NewReader(jsonc.ToJSON(edit.TrimBOM(raw))))
		d.UseNumber()
		if d.Decode(&value) != nil {
			return nil, false
		}
		var extra any
		if err := d.Decode(&extra); !errors.Is(err, io.EOF) {
			return nil, false
		}
		return value, true
	}
	after, afterOK := decode(pre)
	now, nowOK := decode(post)
	if !afterOK || !nowOK {
		return base, false
	}
	was, wasOK := decode(base)
	if !wasOK {
		return base, false
	}
	merged := mergeWiredValue(was, after, now)
	if reflect.DeepEqual(merged, now) {
		return post, true
	}
	out, err := json.MarshalIndent(merged, "", "  ")
	if err != nil {
		return base, false
	}
	return append(out, '\n'), true
}

func mergeWiredYAML(base, pre, post []byte) ([]byte, bool) {
	decode := func(raw []byte) (any, bool) {
		root, err := parseOwnedYAMLDocument(raw)
		if err != nil {
			return nil, false
		}
		if root == nil {
			return map[string]any{}, true
		}
		var value any
		if err := root.Decode(&value); err != nil {
			return nil, false
		}
		return value, true
	}
	was, wasOK := decode(base)
	before, beforeOK := decode(pre)
	after, afterOK := decode(post)
	if !wasOK || !beforeOK || !afterOK {
		return base, false
	}
	merged := mergeWiredValue(was, before, after)
	if reflect.DeepEqual(merged, after) {
		return post, true
	}
	out, err := yaml.Marshal(merged)
	if err != nil {
		return base, false
	}
	return out, true
}

var ownershipEnvLine = lazyre.New(`^\s*(?:export\s+)?([A-Za-z_][A-Za-z0-9_]*)\s*=\s*(.*?)\s*$`)

func ownershipEnvState(raw []byte) (map[string]any, map[string]string, bool) {
	values := map[string]any{}
	lines := map[string]string{}
	unique := true
	for _, line := range strings.Split(string(edit.TrimBOM(raw)), "\n") {
		plain := strings.TrimSuffix(line, "\r")
		match := ownershipEnvLine.FindStringSubmatch(plain)
		if match == nil {
			continue
		}
		if _, seen := values[match[1]]; seen {
			unique = false
		}
		values[match[1]] = ownershipEnvValueText(match[2])
		lines[match[1]] = line
	}
	return values, lines, unique
}

func ownershipEnvValueText(raw string) string {
	if raw != "" && (raw[0] == '"' || raw[0] == '\'') {
		quote := raw[0]
		for i := 1; i < len(raw); i++ {
			if quote == '"' && raw[i] == '\\' {
				i++
				continue
			}
			if raw[i] == quote {
				if quote == '"' {
					if value, err := strconv.Unquote(raw[:i+1]); err == nil {
						return value
					}
				}
				return raw[1:i]
			}
		}
		return raw[1:]
	}
	if comment := strings.IndexByte(raw, '#'); comment >= 0 {
		raw = strings.TrimSpace(raw[:comment])
	}
	return raw
}

func ownershipEnvValue(raw []byte, key string) (string, bool) {
	values, _, _ := ownershipEnvState(raw)
	value, ok := values[key].(string)
	return value, ok
}

func mergeWiredEnv(base, pre, post []byte) ([]byte, bool) {
	was, _, wasUnique := ownershipEnvState(base)
	before, _, beforeUnique := ownershipEnvState(pre)
	after, _, afterUnique := ownershipEnvState(post)
	if !wasUnique || !beforeUnique || !afterUnique {
		return base, false
	}
	merged, ok := mergeWiredValue(was, before, after).(map[string]any)
	if !ok {
		return base, false
	}
	if reflect.DeepEqual(merged, after) {
		return post, true
	}
	return writeOwnershipEnv(base, merged, base, pre, post), true
}

func mergeOwnedEnv(now, wired, before []byte, beforeExists bool) ([]byte, bool) {
	current, _, currentUnique := ownershipEnvState(now)
	after, _, afterUnique := ownershipEnvState(wired)
	if !currentUnique || !afterUnique {
		return nil, false
	}
	original := map[string]any{}
	hasOriginal := false
	if beforeExists {
		var originalUnique bool
		original, _, originalUnique = ownershipEnvState(before)
		if !originalUnique {
			return nil, false
		}
		hasOriginal = true
	}
	if hasOriginal && reflect.DeepEqual(after, original) {
		return now, true
	}
	merged, mergedOK, changed := restoreOwnedValue(current, true, after, true, original, true)
	if !changed {
		return now, true
	}
	restored, ok := merged.(map[string]any)
	if !mergedOK || !ok {
		return nil, false
	}
	out := writeOwnershipEnv(now, restored, before, wired, now)
	outValues, _, _ := ownershipEnvState(out)
	if !beforeExists && len(outValues) == 0 && ownershipEnvEmpty(out) {
		return nil, true
	}
	return out, true
}

func ownershipEnvEmpty(raw []byte) bool { return len(bytes.TrimSpace(edit.TrimBOM(raw))) == 0 }

func writeOwnershipEnv(current []byte, target map[string]any, sources ...[]byte) []byte {
	bom := ""
	if bytes.HasPrefix(current, []byte("\xef\xbb\xbf")) {
		bom = "\xef\xbb\xbf"
		current = current[len(bom):]
	}
	currentValues, _, _ := ownershipEnvState(current)
	lines := strings.Split(string(current), "\n")
	lineKey := func(line string) string {
		match := ownershipEnvLine.FindStringSubmatch(strings.TrimSuffix(line, "\r"))
		if match == nil {
			return ""
		}
		return match[1]
	}
	remove := map[string]bool{}
	for key := range currentValues {
		if _, ok := target[key]; !ok {
			remove[key] = true
		}
	}
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		if remove[lineKey(line)] {
			continue
		}
		kept = append(kept, line)
	}
	lines = kept

	keys := make([]string, 0, len(target))
	for key := range target {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	for _, key := range keys {
		value := target[key]
		text, ok := value.(string)
		if !ok || currentValues[key] == text {
			continue
		}
		line := ""
		found := false
		for _, source := range sources {
			values, sourceLines, unique := ownershipEnvState(source)
			if !unique {
				continue
			}
			if sourceValue, ok := values[key]; ok && sourceValue == text {
				line, found = sourceLines[key], true
			}
		}
		if !found {
			line = key + "=" + text
		}
		line = strings.TrimSuffix(line, "\r")
		last := -1
		for i, existing := range lines {
			if lineKey(existing) == key {
				last = i
			}
		}
		if last >= 0 {
			if strings.HasSuffix(lines[last], "\r") {
				line += "\r"
			}
			lines[last] = line
			continue
		}
		if strings.Contains(string(current), "\r\n") {
			line += "\r"
		}
		if len(lines) > 0 && lines[len(lines)-1] == "" {
			lines = append(lines[:len(lines)-1], line, "")
		} else if len(lines) == 1 && lines[0] == "" && len(current) == 0 {
			lines[0] = line
		} else {
			lines = append(lines, line)
		}
	}
	return []byte(bom + strings.Join(lines, "\n"))
}

func mergeWiredValue(base, pre, post any) any {
	if reflect.DeepEqual(pre, post) {
		return base
	}
	if reflect.DeepEqual(base, pre) {
		return post
	}
	if reflect.DeepEqual(base, post) {
		return base
	}
	bm, bOK := base.(map[string]any)
	pm, pOK := pre.(map[string]any)
	qm, qOK := post.(map[string]any)
	if !bOK || !pOK || !qOK {
		return post
	}
	keys := map[string]bool{}
	for k := range bm {
		keys[k] = true
	}
	for k := range pm {
		keys[k] = true
	}
	for k := range qm {
		keys[k] = true
	}
	out := map[string]any{}
	for k := range keys {
		b, bok := bm[k]
		if !bok {
			b = wiredMissing
		}
		p, pok := pm[k]
		if !pok {
			p = wiredMissing
		}
		q, qok := qm[k]
		if !qok {
			q = wiredMissing
		}
		v := mergeWiredValue(b, p, q)
		if _, missing := v.(missingWired); !missing {
			out[k] = v
		}
	}
	return out
}

func mergeWiredTOML(base, pre, post []byte) ([]byte, bool) {
	was, wasOK := ownedTOMLValues(base)
	if !wasOK {
		was = map[string]string{}
	}
	before, beforeOK := ownedTOMLValues(pre)
	after, afterOK := ownedTOMLValues(post)
	if !beforeOK || !afterOK {
		return base, false
	}
	keys := map[string]bool{}
	for k := range was {
		keys[k] = true
	}
	for k := range before {
		keys[k] = true
	}
	for k := range after {
		keys[k] = true
	}
	merged := map[string]string{}
	for k := range keys {
		b, bok := was[k]
		p, pok := before[k]
		q, qok := after[k]
		switch {
		case pok == qok && (!pok || p == q):
			if bok {
				merged[k] = b
			}
		case bok == pok && (!bok || b == p):
			if qok {
				merged[k] = q
			}
		case bok && qok && b == q:
			merged[k] = b
		default:
			if qok {
				merged[k] = q
			}
		}
	}
	var out strings.Builder
	for k, v := range merged {
		out.WriteString(tomlQuotedPath(k))
		out.WriteString(" = ")
		out.WriteString(v)
		out.WriteByte('\n')
	}
	return []byte(out.String()), true
}

func tomlQuotedPath(escaped string) string {
	var parts []string
	var b strings.Builder
	for i := 0; i < len(escaped); i++ {
		c := escaped[i]
		if c == '\\' && i+1 < len(escaped) {
			i++
			b.WriteByte(escaped[i])
			continue
		}
		if c == '.' {
			parts = append(parts, b.String())
			b.Reset()
			continue
		}
		b.WriteByte(c)
	}
	parts = append(parts, b.String())
	for i, p := range parts {
		parts[i] = strconv.Quote(p)
	}
	return strings.Join(parts, ".")
}

// MarkReady records that the user switched a foreign-owned client by
// hand. It writes only Pica's ownership record, never the client's config.
func (a *Agent) MarkReady() error {
	return a.setForeignReady(ownershipAgentPath(a))
}

func (a *Agent) setForeignReady(path string) error {
	if !ownershipHeld(a) {
		return nil
	}
	return ownershipUpdate(func(m map[string]agentOwnership) (bool, error) {
		entry, held := m[a.ID]
		if !held || entry.Owner != "foreign" {
			return false, nil
		}
		same, target, err := ownershipEntryPath(entry, path)
		if err != nil {
			return false, err
		}
		if !same {
			return false, nil
		}
		entry.Path = path
		entry.Target = target
		entry.Ready = true
		m[a.ID] = entry
		return true, nil
	})
}

// unmarkOwned forgets Pica's claim after a successful disconnect.
func (a *Agent) unmarkOwned() error {
	if !ownershipHeld(a) {
		return nil
	}
	path := ownershipAgentPath(a)
	return ownershipUpdate(func(m map[string]agentOwnership) (bool, error) {
		entry, ok := m[a.ID]
		if !ok {
			return false, nil
		}
		same, _, err := ownershipEntryPath(entry, path)
		if err != nil {
			return false, err
		}
		if !same {
			return false, nil
		}
		delete(m, a.ID)
		return true, nil
	})
}

func (a *Agent) restoreBeforePica() error {
	return a.restoreBeforePicaFrom(nil)
}

// restoreBeforePicaFrom puts back what Pica changed. previous is the
// config as it read just before Disconnect started: a file there and gone
// now was removed by the adapter's own Disconnect, not by the user before
// it. nil leaves a file that was there before Pica and is gone now alone,
// as an unknown user deletion.
func (a *Agent) restoreBeforePicaFrom(previous map[string][]byte) error {
	if !ownershipHeld(a) {
		return nil
	}
	unlock, err := ownershipOperationLock(a)
	if err != nil {
		return err
	}
	defer unlock()
	return a.restoreBeforePicaFromLocked(previous)
}

func (a *Agent) restoreBeforePicaFromLocked(previous map[string][]byte) error {
	if !ownershipHeld(a) {
		return nil
	}
	path := ownershipAgentPath(a)
	entry, _, err := a.ownershipStageAtLocked(path)
	if err != nil {
		return err
	}
	if entry.Owner != "pica" {
		return nil
	}
	entry = normalizeOwnership(entry)
	if previous == nil && entry.Disconnecting {
		previous = cloneSnapshot(entry.DisconnectBefore)
	}
	paths := map[string]bool{}
	for path := range entry.Files {
		paths[path] = true
	}
	for path := range entry.Absent {
		paths[path] = true
	}
	for path := range entry.Wired {
		paths[path] = true
	}
	for path := range entry.WiredAbsent {
		paths[path] = true
	}
	for path := range paths {
		was, wasExists := entry.Files[path]
		if entry.Absent[path] {
			was, wasExists = nil, false
		}
		now, err := steady.ReadFile(path)
		if os.IsNotExist(err) {
			now, err = nil, nil
		}
		if err != nil {
			return err
		}
		wired, wiredExists := entry.Wired[path]
		if entry.WiredAbsent[path] {
			wired, wiredExists = nil, false
		}
		knownWired := wiredExists || entry.WiredAbsent[path]
		if !knownWired {
			continue
		}
		// A file Pica made after its first connect goes only while what is
		// left is Pica's own values. A user key Pica cannot remove safely
		// keeps the whole file, and is reported.
		if !wasExists {
			wasAtDisconnect, present := previous[path]
			if now == nil {
				if !present {
					continue
				}
				// Pica made the file and the user never changed it: the
				// adapter's Disconnect removed it as its own wiring.
				if bytes.Equal(wasAtDisconnect, wired) {
					continue
				}
				if err := edit.WriteAtomic(path, wasAtDisconnect); err != nil {
					return err
				}
				return fmt.Errorf("restore %s: the adapter removed a file with changes Pica cannot merge; the pre-disconnect file was restored", path)
			}
			if !wiredExists {
				continue
			}
			if bytes.Equal(now, wired) {
				if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
					return err
				}
				continue
			}
			if present {
				if bytes.Equal(wasAtDisconnect, wired) {
					if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
						return err
					}
					continue
				}
				if err := edit.WriteAtomic(path, wasAtDisconnect); err != nil {
					return err
				}
				return fmt.Errorf("restore %s: the file has changes Pica cannot merge with its ownership snapshot; the pre-disconnect file was restored", path)
			}
			return fmt.Errorf("restore %s: the file was absent before Pica connected and no longer matches Pica's wiring; left it as it is", path)
		}
		// Pica itself removed the file before Disconnect: the original
		// belongs back, even though Disconnect began with the file absent.
		if entry.WiredAbsent[path] {
			if now != nil {
				continue
			}
			if err := edit.WriteAtomic(path, was); err != nil {
				return err
			}
			continue
		}
		// Pica's wiring still names the file, and it is gone now: the
		// adapter's Disconnect removed it after Disconnect began with it
		// present. A file Disconnect began without was the user's removal.
		if !wiredExists {
			continue
		}
		// A file that was there before Pica and is gone after Disconnect
		// was deleted by the adapter only when Disconnect began with it
		// present. Disconnect began without it means the user had already
		// removed it, and that stays their change.
		if now == nil {
			wasAtDisconnect, present := previous[path]
			if !present {
				continue
			}
			restored, ok := restoreOwnedFile(wasAtDisconnect, wired, was, present, path, a.ID)
			if !ok {
				if err := edit.WriteAtomic(path, wasAtDisconnect); err != nil {
					return err
				}
				return fmt.Errorf("restore %s: the adapter removed a file with changes Pica cannot merge; the pre-disconnect file was restored", path)
			}
			if restored == nil {
				if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
					return err
				}
			} else if err := edit.WriteAtomic(path, restored); err != nil {
				return err
			}
			continue
		}
		restored, ok := restoreOwnedFile(now, wired, was, wasExists, path, a.ID)
		if !ok {
			return fmt.Errorf("restore %s: the file has changes Pica cannot merge with its ownership snapshot; left it as it is", path)
		}
		if bytes.Equal(restored, now) {
			continue
		}
		if restored == nil {
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				return err
			}
		} else if err := edit.WriteAtomic(path, restored); err != nil {
			return err
		}
	}
	return nil
}

func restoreOwnedFile(now, wired, before []byte, beforeExists bool, path, agentID string) ([]byte, bool) {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".env":
		return mergeOwnedEnv(now, wired, before, beforeExists)
	case ".json", ".jsonc":
		return mergeOwnedJSON(now, wired, before, beforeExists)
	case ".toml":
		if agentID == "codex" {
			return mergeOwnedCodexTOML(now, wired, before, beforeExists)
		}
		return mergeOwnedTOML(now, wired, before, beforeExists)
	case ".yaml", ".yml":
		return mergeOwnedYAML(now, wired, before, beforeExists)
	default:
		if bytes.Equal(now, wired) {
			return before, true
		}
		return nil, false
	}
}

func (a *Agent) finishOwnershipAfterDisconnect() error {
	if !ownershipHeld(a) {
		return nil
	}
	path := ownershipAgentPath(a)
	return ownershipUpdate(func(m map[string]agentOwnership) (bool, error) {
		entry, ok := m[a.ID]
		if !ok || entry.Owner != "pica" {
			return false, nil
		}
		same, target, err := ownershipEntryPath(entry, path)
		if err != nil {
			return false, err
		}
		if !same {
			return false, nil
		}
		entry.Path = path
		entry.Target = target
		entry.Disconnecting = false
		entry.DisconnectUnwired = false
		entry.DisconnectRestored = nil
		entry.DisconnectBefore = nil
		if entry.PreviousOwner == "foreign" {
			entry.Owner = "foreign"
			entry.PreviousOwner = ""
			entry.Wired = entry.Files
			entry.WiredAbsent = entry.Absent
			entry.Ready = false
			m[a.ID] = entry
			return true, nil
		}
		if a.ID == "codex" {
			paths, err := a.configFiles()
			if err != nil {
				return false, err
			}
			files, err := snapshotFiles(paths)
			if err != nil {
				return false, err
			}
			if hasForeignGatewayEndpoint(a, files) {
				entry.Owner = "foreign"
				entry.PreviousOwner = ""
				entry.Files = files
				entry.Wired = files
				entry.Absent = nil
				entry.WiredAbsent = nil
				entry.Ready = false
				if a.ForeignEndpoint != nil {
					entry.EndpointBefore = a.ForeignEndpoint()
				}
				m[a.ID] = entry
				return true, nil
			}
			entry.Wired = files
			entry.WiredAbsent = nil
			if a.ForeignEndpoint != nil {
				entry.EndpointWired = a.ForeignEndpoint()
			}
			m[a.ID] = entry
			return true, nil
		}
		delete(m, a.ID)
		return true, nil
	})
}

// tomlPath spells a key path for edit.SetTOML, escaping a dot or quote in a
// key so it stays one part of the path.
func tomlPath(parts []string) string {
	escaped := make([]string, len(parts))
	for i, p := range parts {
		escaped[i] = strings.ReplaceAll(strings.ReplaceAll(p, `\`, `\\`), ".", `\.`)
	}
	return strings.Join(escaped, ".")
}

// tableHasKey says whether path now names an ordinary table or array table,
// whole or through a key part of the user's. Pica must not turn such a table
// back into a scalar when a key it wrote is missing after Disconnect.
func tableHasKey(raw []byte, path string) bool {
	parts := strings.Split(strings.ReplaceAll(path, `\.`, "\x00"), ".")
	for i := range parts {
		parts[i] = strings.ReplaceAll(parts[i], "\x00", ".")
	}
	var p toml.Parser
	p.Reset(edit.TrimBOM(raw))
	if !p.NextExpression() {
		return false
	}
	var table []string
	for {
		expr := p.Expression()
		switch expr.Kind {
		case toml.Table, toml.ArrayTable:
			table = nil
			it := expr.Key()
			for it.Next() {
				table = append(table, unquoteTOMLKey(string(it.Node().Data)))
			}
			if slices.Equal(table, parts) {
				return true
			}
		case toml.KeyValue:
			it := expr.Key()
			for it.Next() {
				key := unquoteTOMLKey(string(it.Node().Data))
				if len(table) > 0 && slices.Equal(table, parts[:min(len(parts), len(table))]) && key == parts[len(table)] && len(parts) > len(table) {
					return true
				}
			}
		}
		if !p.NextExpression() {
			return false
		}
	}
}

// ownedTOMLValues is a scalar's value as it parses, keyed by its full dotted
// path. A quoted key part is taken as one part, and a table's keys are kept
// under that table. Only scalars matter: whole tables of the user's are not
// what Pica's connect writes.
func ownedTOMLValues(raw []byte) (map[string]string, bool) {
	out := map[string]string{}
	var p toml.Parser
	p.Reset(edit.TrimBOM(raw))
	if !p.NextExpression() {
		return out, p.Error() == nil
	}
	var table []string
	for {
		expr := p.Expression()
		switch expr.Kind {
		case toml.Table, toml.ArrayTable:
			table = nil
			it := expr.Key()
			for it.Next() {
				table = append(table, unquoteTOMLKey(string(it.Node().Data)))
			}
		case toml.KeyValue:
			value := expr.Value()
			if value == nil {
				if !p.NextExpression() {
					break
				}
				continue
			}
			path := append([]string(nil), table...)
			it := expr.Key()
			for it.Next() {
				path = append(path, unquoteTOMLKey(string(it.Node().Data)))
			}
			collectOwnedTOMLValue(out, path, value)
		}
		if !p.NextExpression() {
			break
		}
	}
	return out, p.Error() == nil
}

func collectOwnedTOMLValue(out map[string]string, path []string, value *toml.Node) {
	if value == nil {
		return
	}
	rendered, ok := ownedTOMLValue(value)
	if ok {
		out[tomlPath(path)] = rendered
	}
}

func ownedTOMLValue(value *toml.Node) (string, bool) {
	if value == nil {
		return "", false
	}
	switch value.Kind {
	case toml.String:
		return strconv.Quote(string(value.Data)), true
	case toml.Array:
		var values []string
		children := value.Children()
		for children.Next() {
			child := children.Node()
			if child.Kind == toml.Comment {
				continue
			}
			rendered, ok := ownedTOMLValue(child)
			if !ok {
				return "", false
			}
			values = append(values, rendered)
		}
		return "[" + strings.Join(values, ", ") + "]", true
	case toml.InlineTable:
		var values []string
		children := value.Children()
		for children.Next() {
			child := children.Node()
			if child.Kind != toml.KeyValue {
				continue
			}
			key := child.Key()
			var parts []string
			for key.Next() {
				parts = append(parts, unquoteTOMLKey(string(key.Node().Data)))
			}
			rendered, ok := ownedTOMLValue(child.Value())
			if !ok {
				return "", false
			}
			values = append(values, tomlQuotedPath(strings.Join(parts, "."))+" = "+rendered)
		}
		return "{ " + strings.Join(values, ", ") + " }", true
	default:
		if len(value.Data) == 0 {
			return "", false
		}
		return string(value.Data), true
	}
}

func unquoteTOMLKey(key string) string {
	if len(key) > 1 && key[0] == '"' {
		if unquoted, err := strconv.Unquote(key); err == nil {
			return unquoted
		}
	}
	if len(key) > 1 && key[0] == '\'' {
		return key[1 : len(key)-1]
	}
	return key
}

// mergeOwnedTOML puts Pica's TOML scalars back where the config still has
// what Pica wrote, or where Disconnect already took it out. A scalar the
// user changed afterwards stays; a table of the user's is not turned into
// Pica's table by a value Pica left in a child. The edit runs through the
// same key-path writer the agents use, so comments and formatting stay.
func mergeOwnedTOML(now, wired, before []byte, beforeExists bool) ([]byte, bool) {
	return mergeOwnedTOMLWithRetained(now, wired, before, beforeExists, nil)
}

func mergeOwnedCodexTOML(now, wired, before []byte, beforeExists bool) ([]byte, bool) {
	return mergeOwnedTOMLWithRetained(now, wired, before, beforeExists, retainedCodexProviderFields(wired))
}

func retainedCodexProviderFields(wired []byte) map[string]bool {
	values, ok := ownedTOMLValues(wired)
	if !ok {
		return nil
	}
	retained := map[string]bool{}
	for path, value := range values {
		if strings.HasPrefix(path, "model_providers.magpie.") && (strings.HasSuffix(path, ".http_headers") || strings.HasSuffix(path, ".capabilities")) && strings.Contains(value, "magpie") {
			retained[path] = true
		}
	}
	return retained
}

func mergeOwnedTOMLWithRetained(now, wired, before []byte, beforeExists bool, retainedKeys map[string]bool) ([]byte, bool) {
	current, currentOK := ownedTOMLValues(now)
	after, afterOK := ownedTOMLValues(wired)
	if !currentOK || !afterOK {
		return nil, false
	}
	original := map[string]string{}
	if beforeExists {
		var ok bool
		original, ok = ownedTOMLValues(before)
		if !ok {
			return nil, false
		}
	}
	if beforeExists && len(original) == 0 && len(bytes.TrimSpace(before)) == 0 && len(bytes.TrimSpace(now)) == 0 {
		return cloneBytes(before), true
	}
	var puts []edit.KV
	for path, wire := range after {
		was, wiredOK := original[path]
		beforeOK := wiredOK
		if retainedKeys[path] && !beforeOK {
			continue
		}
		if wiredOK && beforeOK && wire == was {
			continue
		}
		cur, currentOK := current[path]
		if !currentOK || cur == wire {
			if beforeOK {
				puts = append(puts, edit.KV{Path: path, Value: edit.TOMLText{Text: was}})
			} else {
				puts = append(puts, edit.KV{Path: path, Value: nil})
			}
			continue
		}
		// Disconnect may already have taken the key out. Put the original
		// back only where doing so cannot turn a table of the user's into
		// Pica's scalar or Pica's table.
		if !beforeOK || was == cur {
			continue
		}
		if tableHasKey(now, path) {
			continue
		}
		puts = append(puts, edit.KV{Path: path, Value: edit.TOMLText{Text: was}})
	}
	if len(puts) == 0 {
		return now, true
	}
	if !beforeExists {
		return nil, true
	}
	path, err := os.CreateTemp("", "pica-owned-toml-*.toml")
	if err != nil {
		return nil, false
	}
	name := path.Name()
	defer os.Remove(name)
	if _, err := path.Write(now); err != nil {
		path.Close()
		return nil, false
	}
	if err := path.Close(); err != nil {
		return nil, false
	}
	if err := edit.SetTOML(name, puts...); err != nil {
		return nil, false
	}
	out, err := os.ReadFile(name)
	if err != nil {
		return nil, false
	}
	if beforeExists && len(original) == 0 && len(bytes.TrimSpace(before)) == 0 && len(bytes.TrimSpace(out)) == 0 {
		return cloneBytes(before), true
	}
	return cloneBytes(out), true
}

// mergeOwnedJSON restores what Pica changed, including keys Disconnect has
// already taken out, and leaves changes the user made after the connect.
func mergeOwnedJSON(now, wired, before []byte, beforeExists bool) ([]byte, bool) {
	decode := func(raw []byte) (any, bool) {
		if raw == nil {
			return nil, false
		}
		var value any
		d := json.NewDecoder(bytes.NewReader(jsonc.ToJSON(edit.TrimBOM(raw))))
		d.UseNumber()
		if d.Decode(&value) != nil {
			return nil, false
		}
		var extra any
		if err := d.Decode(&extra); !errors.Is(err, io.EOF) {
			return nil, false
		}
		return value, true
	}
	current, currentOK := decode(now)
	after, afterOK := decode(wired)
	var original any
	originalOK := false
	if beforeExists {
		original, originalOK = decode(before)
		if !originalOK {
			return nil, false
		}
	}
	if !currentOK || !afterOK {
		return nil, false
	}
	if reflect.DeepEqual(after, original) {
		return now, true
	}
	restored, _, changed := restoreOwnedValue(current, currentOK, after, afterOK, original, originalOK)
	if !changed {
		return now, true
	}
	if originalOK && reflect.DeepEqual(restored, original) {
		return append([]byte(nil), before...), true
	}
	if !originalOK {
		// There was no original document to merge into. Removing the file
		// is safe only while it is still exactly what Pica wrote; anything
		// else is a user's later file and must stay.
		if reflect.DeepEqual(current, after) {
			return nil, true
		}
		return nil, false
	}
	out, err := json.MarshalIndent(restored, "", "  ")
	if err != nil {
		return nil, false
	}
	return append(out, '\n'), true
}

func mergeForeignSwitch(before, switched []byte, path string) []byte {
	if strings.ToLower(filepath.Ext(path)) != ".json" && strings.ToLower(filepath.Ext(path)) != ".jsonc" {
		return append([]byte(nil), switched...)
	}
	decode := func(raw []byte) (any, bool) {
		if raw == nil {
			return nil, false
		}
		var value any
		decoder := json.NewDecoder(bytes.NewReader(jsonc.ToJSON(edit.TrimBOM(raw))))
		decoder.UseNumber()
		if decoder.Decode(&value) != nil {
			return nil, false
		}
		return value, true
	}
	was, wasOK := decode(before)
	now, nowOK := decode(switched)
	if !nowOK || !wasOK {
		return append([]byte(nil), switched...)
	}
	merged := mergeForeignValues(was, now)
	encoded, err := json.MarshalIndent(merged, "", "  ")
	if err != nil {
		return append([]byte(nil), switched...)
	}
	return append(encoded, '\n')
}

// mergeOwnedYAML restores what Pica changed in a YAML config without
// replacing the rest of the user's document. It edits yaml.v3's node tree,
// so key order, comments and styles stay. Sequences are restored only as a
// whole: merging a list by index would attach Pica's values to items the
// user added at the front.
func mergeOwnedYAML(now, wired, before []byte, beforeExists bool) ([]byte, bool) {
	root, err := parseOwnedYAMLDocument(now)
	if err != nil {
		return nil, false
	}
	wiredRoot, err := parseOwnedYAMLDocument(wired)
	if err != nil || wiredRoot == nil {
		return nil, false
	}
	var beforeRoot *yaml.Node
	if beforeExists {
		beforeRoot, err = parseOwnedYAMLDocument(before)
		if err != nil {
			return nil, false
		}
	}
	if root == nil {
		if beforeExists && beforeRoot == nil {
			return now, true
		}
		return nil, false
	}
	if sameOwnedYAML(wiredRoot, beforeRoot) {
		return now, true
	}
	if !beforeExists {
		// No original document to merge into. Removing the file is safe
		// only while it is still exactly what Pica wrote; anything else is
		// the user's later file and must stay.
		if sameOwnedYAML(root, wiredRoot) {
			return nil, true
		}
		return nil, false
	}
	if beforeRoot == nil {
		// The file existed but was empty. Once Disconnect removes Pica's
		// wiring, its original bytes are the file to put back. A document
		// that is no longer exactly Pica's wiring is the user's.
		if sameOwnedYAML(root, wiredRoot) {
			return cloneBytes(before), true
		}
		return nil, false
	}
	changed, ok := restoreOwnedYAMLNode(root, wiredRoot, beforeRoot)
	if !ok {
		return nil, false
	}
	if !changed {
		return now, true
	}
	if sameOwnedYAML(root, beforeRoot) {
		// The whole document is the original one again. Returning the
		// original bytes keeps its comments and formatting exactly.
		return cloneBytes(before), true
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(root); err != nil {
		return nil, false
	}
	if err := enc.Close(); err != nil {
		return nil, false
	}
	if _, err := parseOwnedYAMLDocument(buf.Bytes()); err != nil {
		return nil, false
	}
	return buf.Bytes(), true
}

func cloneBytes(raw []byte) []byte {
	copyOfRaw := make([]byte, len(raw))
	copy(copyOfRaw, raw)
	return copyOfRaw
}

func parseOwnedYAMLDocument(raw []byte) (*yaml.Node, error) {
	raw = edit.TrimBOM(raw)
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, nil
	}
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil {
		return nil, err
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, errors.New("more than one YAML document")
	}
	if len(doc.Content) == 0 {
		return nil, nil
	}
	root := doc.Content[0]
	var decoded any
	if err := root.Decode(&decoded); err != nil {
		return nil, err
	}
	return root, nil
}

func ownedYAMLTag(n *yaml.Node) string {
	if n == nil {
		return ""
	}
	return n.ShortTag()
}

func sameOwnedYAML(a, b *yaml.Node) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	if ownedYAMLTag(a) != ownedYAMLTag(b) {
		return false
	}
	switch a.Kind {
	case yaml.DocumentNode:
		if b.Kind != yaml.DocumentNode || len(a.Content) != len(b.Content) {
			return false
		}
		for i := range a.Content {
			if !sameOwnedYAML(a.Content[i], b.Content[i]) {
				return false
			}
		}
		return true
	case yaml.AliasNode:
		return a.Value == b.Value
	case yaml.ScalarNode:
		if b.Kind != yaml.ScalarNode {
			return false
		}
		return a.Value == b.Value
	case yaml.SequenceNode:
		if b.Kind != yaml.SequenceNode || len(a.Content) != len(b.Content) {
			return false
		}
		for i := range a.Content {
			if !sameOwnedYAML(a.Content[i], b.Content[i]) {
				return false
			}
		}
		return true
	case yaml.MappingNode:
		if b.Kind != yaml.MappingNode || len(a.Content) != len(b.Content) || len(a.Content)%2 != 0 {
			return false
		}
		for i := 0; i < len(a.Content); i += 2 {
			key := a.Content[i].Value
			var other *yaml.Node
			for j := 0; j < len(b.Content); j += 2 {
				if b.Content[j].Value == key {
					other = b.Content[j+1]
					break
				}
			}
			if other == nil || !sameOwnedYAML(a.Content[i+1], other) {
				return false
			}
		}
		return true
	}
	return false
}

// restoreOwnedYAMLNode puts wired's original values back into current
// where the user has not changed them. ok is false for a pair whose shape
// cannot be merged safely, so the caller leaves the user's file untouched
// rather than guessing.
func restoreOwnedYAMLNode(current, wired, before *yaml.Node) (changed, ok bool) {
	if sameOwnedYAML(wired, before) {
		return false, true
	}
	if current == nil {
		return false, true
	}
	if wired == nil {
		return false, true
	}
	if current.Kind != wired.Kind || (before != nil && before.Kind != wired.Kind) {
		return false, false
	}
	switch current.Kind {
	case yaml.MappingNode:
		beforeMap := ownedYAMLMap(before)
		wiredMap := ownedYAMLMap(wired)
		currentMap := ownedYAMLMap(current)
		if len(wiredMap) == 0 {
			return false, true
		}
		for key, wire := range wiredMap {
			was := beforeMap[key]
			if sameOwnedYAML(wire, was) {
				continue
			}
			cur := currentMap[key]
			if cur == nil {
				if was != nil {
					setYAMLMapValue(current, key, cloneYAMLNode(was))
					changed = true
				} else {
					removeYAMLMapKey(current, key)
				}
				continue
			}
			if sameOwnedYAML(cur, wire) {
				if was == nil {
					removeYAMLMapKey(current, key)
					changed = true
				} else {
					setYAMLMapValue(current, key, cloneYAMLNode(was))
					changed = true
				}
				continue
			}
			sub, ok := restoreOwnedYAMLNode(cur, wire, was)
			if !ok {
				return false, false
			}
			changed = changed || sub
		}
		return changed, true
	case yaml.SequenceNode:
		// A list Pica still wrote in full goes back to the original whole.
		// One the user changed is theirs; merging by index can't tell an
		// added item from a moved one.
		if sameOwnedYAML(current, wired) {
			return true, true
		}
		return false, false
	case yaml.ScalarNode:
		if sameOwnedYAML(current, wired) {
			return true, true
		}
		return false, true
	}
	return false, false
}

func ownedYAMLMap(n *yaml.Node) map[string]*yaml.Node {
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	out := map[string]*yaml.Node{}
	for i := 0; i+1 < len(n.Content); i += 2 {
		out[n.Content[i].Value] = n.Content[i+1]
	}
	return out
}

func setYAMLMapValue(m *yaml.Node, key string, value *yaml.Node) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			mergeYAMLComments(value, m.Content[i+1])
			m.Content[i+1] = value
			return
		}
	}
	m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, value)
}

// mergeYAMLComments keeps the comments on the user's current value when
// Pica's original value replaces it.
func mergeYAMLComments(to, from *yaml.Node) {
	if from == nil {
		return
	}
	if from.HeadComment != "" {
		to.HeadComment = from.HeadComment
	}
	if from.LineComment != "" {
		to.LineComment = from.LineComment
	}
	if from.FootComment != "" {
		to.FootComment = from.FootComment
	}
}

func removeYAMLMapKey(m *yaml.Node, key string) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content = append(m.Content[:i], m.Content[i+2:]...)
			return
		}
	}
}

func cloneYAMLNode(n *yaml.Node) *yaml.Node {
	if n == nil {
		return nil
	}
	out := *n
	out.Content = make([]*yaml.Node, len(n.Content))
	for i, child := range n.Content {
		out.Content[i] = cloneYAMLNode(child)
	}
	out.Alias = cloneYAMLNode(n.Alias)
	out.Anchor = n.Anchor
	return &out
}

func mergeForeignValues(before, switched any) any {
	beforeMap, beforeOK := before.(map[string]any)
	switchedMap, switchedOK := switched.(map[string]any)
	if !beforeOK || !switchedOK {
		return switched
	}
	merged := make(map[string]any, len(beforeMap)+len(switchedMap))
	for key, old := range beforeMap {
		if current, ok := switchedMap[key]; ok {
			merged[key] = mergeForeignValues(old, current)
		} else {
			merged[key] = old
		}
	}
	for key, current := range switchedMap {
		if _, ok := beforeMap[key]; !ok {
			merged[key] = current
		}
	}
	return merged
}

// restoreOwnedValue puts back original where current still holds Pica's
// value or where Disconnect took that value away. A value the user changed
// to something else stays. The bools say whether each side was present.
func restoreOwnedValue(current any, currentOK bool, wired any, wiredOK bool, before any, beforeOK bool) (any, bool, bool) {
	if wiredOK == beforeOK && reflect.DeepEqual(wired, before) {
		return current, currentOK, false
	}
	if wiredOK {
		if currentOK && reflect.DeepEqual(current, wired) || !currentOK {
			return before, beforeOK, true
		}
	} else if beforeOK && !currentOK {
		return before, true, true
	}
	currentMap, currentIsMap := current.(map[string]any)
	wiredMap, wiredIsMap := wired.(map[string]any)
	beforeMap, beforeIsMap := before.(map[string]any)
	if currentOK && wiredOK && currentIsMap && wiredIsMap && !beforeOK {
		out := map[string]any{}
		changed := false
		keys := map[string]bool{}
		for key := range currentMap {
			keys[key] = true
		}
		for key := range wiredMap {
			keys[key] = true
		}
		for key := range keys {
			cur, curOK := currentMap[key]
			wire, wireOK := wiredMap[key]
			value, ok, sub := restoreOwnedValue(cur, curOK, wire, wireOK, nil, false)
			if sub {
				changed = true
			}
			if ok {
				out[key] = value
			}
		}
		if !changed {
			return current, currentOK, false
		}
		if len(out) == 0 {
			return nil, false, true
		}
		return out, true, changed
	}
	if currentOK && wiredOK && beforeOK && currentIsMap && wiredIsMap && beforeIsMap {
		out := map[string]any{}
		changed := false
		keys := map[string]bool{}
		for key := range currentMap {
			keys[key] = true
		}
		for key := range wiredMap {
			keys[key] = true
		}
		for key := range beforeMap {
			keys[key] = true
		}
		for key := range keys {
			cur, curOK := currentMap[key]
			wire, wireOK := wiredMap[key]
			was, wasOK := beforeMap[key]
			value, ok, sub := restoreOwnedValue(cur, curOK, wire, wireOK, was, wasOK)
			if sub {
				changed = true
			}
			if ok {
				out[key] = value
			}
		}
		return out, true, changed
	}
	return current, currentOK, false
}

// ForeignOwnedError is the prompt an agent already on another gateway
// gets: the caller writes nothing and the user switches by hand.
type ForeignOwnedError struct {
	ID       string `json:"id"`
	Agent    string `json:"agent"`
	Endpoint string `json:"endpoint"`
}

func (e *ForeignOwnedError) Error() string {
	return fmt.Sprintf("%s is already connected to another gateway; switch it by hand before connecting it to Pica", e.Agent)
}

// foreignOwner reports whether a's config names a gateway other than
// this one. The generic "magpie" provider name is not an identity: the
// endpoint is. Reusing sameGateway keeps localhost/127.0.0.1 equivalence
// and avoids a second address parser.
func foreignOwnerChecked(a *Agent) error {
	return foreignOwnerCheckedMode(a, ownershipCheck{})
}

func foreignOwnerCheckedForDisconnect(a *Agent) error {
	return foreignOwnerCheckedMode(a, ownershipCheck{allowPendingDisconnect: true})
}

type ownershipCheck struct {
	allowPendingDisconnect bool
	allowForeignEndpoint   bool
}

func foreignOwnerCheckedForApply(a *Agent, key, value string) error {
	if a != nil && a.handWired() {
		if field := a.Field(key); field != nil {
			values := a.Values()
			values[key] = value
			connects := !field.owns(value) && (value == magpieID || magpieValue(a, *field, value, values))
			if value != "" && !connects {
				return foreignOwnerCheckedMode(a, ownershipCheck{allowForeignEndpoint: true})
			}
		}
	}
	return foreignOwnerChecked(a)
}

func foreignOwnerCheckedForReapply(a *Agent) error {
	return foreignOwnerChecked(a)
}

func foreignOwnerCheckedForSync(a *Agent) error {
	return foreignOwnerChecked(a)
}

func foreignOwnerCheckedMode(a *Agent, mode ownershipCheck) error {
	if a == nil || a.Path == "" {
		return nil
	}
	entry, err := ownershipEntry(a)
	if err != nil {
		return fmt.Errorf("read ownership for %s: %w", a.Name, err)
	}
	if entry.Owner == "pica" && entry.Disconnecting && !mode.allowPendingDisconnect {
		return fmt.Errorf("%s has an unfinished disconnect; retry Disconnect before changing it", a.Name)
	}
	if mode.allowForeignEndpoint {
		return nil
	}
	paths, err := a.foreignScanFiles()
	if err != nil {
		return fmt.Errorf("read %s for ownership: %w", a.Name, err)
	}
	var endpoints []string
	for _, path := range paths {
		if strings.EqualFold(filepath.Ext(path), ".env") {
			continue
		}
		b, err := steady.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("read %s for ownership: %w", path, err)
		}
		if !configMayNameMagpie(b) {
			continue
		}
		found, err := configGatewayEndpointsChecked(b, path)
		if err != nil {
			return fmt.Errorf("read the gateway in %s: %w", path, err)
		}
		endpoints = append(endpoints, found...)
	}
	// Gemini CLI keeps its gateway in a sibling .env rather than settings.json.
	envEndpoints, err := agentEnvGatewayEndpoints(a)
	if err != nil {
		return fmt.Errorf("read Gemini CLI's gateway: %w", err)
	}
	endpoints = append(endpoints, envEndpoints...)
	for _, endpoint := range endpoints {
		if endpointAccepted(a, entry, endpoint) {
			continue
		}
		if parsed, err := url.Parse(endpoint); err == nil && parsed.Scheme != "" && parsed.Host != "" {
			if entry.Owner == "foreign" && entry.Ready && (endpointOwnedBy(endpoint, entry.Files) || endpointMatchesSaved(endpoint, entry.EndpointBefore)) {
				continue
			}
			if err := rememberForeign(a); err != nil {
				return fmt.Errorf("remember the gateway owning %s: %w", a.Name, err)
			}
			return &ForeignOwnedError{ID: a.ID, Agent: a.Name, Endpoint: parsed.Scheme + "://" + parsed.Host}
		}
	}
	if a.ForeignEndpoint != nil {
		endpoint := strings.TrimSpace(a.ForeignEndpoint())
		if endpoint != "" && !endpointAccepted(a, entry, endpoint) && !(entry.Owner == "foreign" && entry.Ready && endpointMatchesSaved(endpoint, entry.EndpointBefore)) {
			if parsed, err := url.Parse(endpoint); err == nil && parsed.Scheme != "" && parsed.Host != "" {
				if err := rememberForeign(a); err != nil {
					return fmt.Errorf("remember the gateway owning %s: %w", a.Name, err)
				}
				return &ForeignOwnedError{ID: a.ID, Agent: a.Name, Endpoint: parsed.Scheme + "://" + parsed.Host}
			}
		}
	}
	return nil
}

// endpointAccepted is every way endpoint may belong to this Pica or to the
// user without being another gateway's.
func endpointAccepted(a *Agent, entry agentOwnership, endpoint string) bool {
	if endpointOwnedByPica(endpoint, entry) {
		// Owner/Wired is positive evidence that this address is the
		// Pica wiring, ahead of a foreign guess from a path or port.
		return true
	}
	if ownsGatewayEndpoint(endpoint) || ownsAgentGatewayEndpoint(a, endpoint) {
		return true
	}
	if entry.Owner == "foreign" && entry.Ready && (endpointOwnedBy(endpoint, entry.Files) || endpointMatchesSaved(endpoint, entry.EndpointBefore)) {
		return true
	}
	return false
}

// ownsAgentGatewayEndpoint says endpoint is the gateway as this agent
// reaches it: a WSL distro's way to Windows, or an address a WSL distro
// reached Windows at now or before.
func ownsAgentGatewayEndpoint(a *Agent, endpoint string) bool {
	if a != nil && a.ID != "codex" && a.Gateway != nil {
		if base := strings.TrimSpace(a.Gateway()); base != "" && endpointMatchesGateway(endpoint, base) {
			return true
		}
	}
	return wslGatewayEndpoint(endpoint)
}

func wslGatewayEndpoint(endpoint string) bool {
	current, err := url.Parse(gateway.URL())
	if err != nil || current.Scheme == "" || current.Host == "" {
		return false
	}
	wsl.Lock()
	defer wsl.Unlock()
	for _, d := range wsl.seen {
		if d == nil {
			continue
		}
		hosts := append([]string{d.host()}, d.Was...)
		for _, host := range hosts {
			host = strings.Trim(strings.TrimSpace(host), "[]")
			if host == "" {
				continue
			}
			base := *current
			if port := current.Port(); port != "" {
				base.Host = net.JoinHostPort(host, port)
			} else {
				base.Host = host
			}
			if endpointMatchesGateway(endpoint, base.String()) {
				return true
			}
		}
	}
	return false
}

// endpointOwnedByPica says endpoint is what this Pica wired into the
// client: this gateway's own address, or the endpoint/wiring saved in the
// ownership record. The record's File snapshot is intentionally not used:
// it predates Pica and may name another gateway, even while a hand switch
// is only half done.
func endpointOwnedByPica(endpoint string, entry agentOwnership) bool {
	if entry.Owner == "pica" {
		if entry.Disconnecting && (endpointOwnedBy(endpoint, entry.DisconnectBefore) || endpointOwnedBy(endpoint, entry.Files)) {
			return true
		}
		if endpointMatchesSaved(endpoint, entry.EndpointWired) || endpointOwnedBy(endpoint, entry.Wired) {
			return true
		}
	}
	return endpointIsProxiedPica(endpoint, entry)
}

// endpointIsProxiedPica says endpoint is a proxy in front of this gateway:
// it carries the saved wiring's path, and the address before it answered
// as this Pica's own. This is the #1985 case where the user kept the
// proxy and Pica's key: a proxy alone is not proof, so the probe must
// have answered yes, and an unasked or foreign address stays refused.
func endpointIsProxiedPica(endpoint string, entry agentOwnership) bool {
	savedBases := []string{gateway.URL(), gateway.PublicURL()}
	if entry.Owner == "pica" {
		savedBases = append(savedBases, entry.EndpointWired)
	}
	probed := map[string]bool{}
	for _, saved := range savedBases {
		if saved == "" {
			continue
		}
		for _, suffix := range []string{"", "/v1", gateway.CodexPath} {
			base, ok := proxyBase(endpoint, strings.TrimRight(saved, "/")+suffix)
			if !ok {
				continue
			}
			yes, checked := probed[base]
			if !checked {
				yes = probedNow("magpie "+base, func() bool { return magpieProbe(base) })
				probed[base] = yes
			}
			if yes {
				return true
			}
		}
	}
	return false
}

// configMayNameMagpie is the cheap look at a config before it is parsed:
// a file with none of these in it names no Magpie gateway of the shapes
// foreignOwner looks for, so its keys and URLs are the user's own.
func configMayNameMagpie(raw []byte) bool {
	lower := bytes.ToLower(raw)
	for _, marker := range [][]byte{
		[]byte("magpie"),
		[]byte(legacyID),
		[]byte("local-"),
		[]byte("anthropic_base_url"),
		[]byte("google_gemini_base_url"),
		[]byte("openai_base_url"),
		[]byte(":4410"),
		[]byte(gateway.CodexPath),
	} {
		if bytes.Contains(lower, marker) {
			return true
		}
	}
	return false
}

// configGatewayEndpoints reads the endpoints a config names for magpie or
// dial from the parsed file, never every URL in it. A user's relay or an
// unrelated URL elsewhere in the same file is not another gateway.
func configGatewayEndpoints(raw []byte, path string) []string {
	endpoints, _ := configGatewayEndpointsChecked(raw, path)
	return endpoints
}

// configGatewayEndpointsChecked is configGatewayEndpoints for a caller
// deciding whether it may write the client: a config meant to name a
// gateway that cannot be parsed is unknown, never one that names none.
func configGatewayEndpointsChecked(raw []byte, path string) ([]string, error) {
	root, ok := decodeConfigValue(raw, path)
	if !ok {
		return nil, fmt.Errorf("%s does not parse", path)
	}
	var out []string
	walkGatewayEndpoints(root, false, false, nil, &out)
	return out, nil
}

func decodeConfigValue(raw []byte, path string) (any, bool) {
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".toml":
		var v any
		if bytes.Contains(raw, []byte("[projects.")) {
			raw = edit.TOMLWithout(raw, "projects")
		}
		if edit.UnmarshalTOML(raw, &v) != nil {
			return nil, false
		}
		return v, true
	case ".yaml", ".yml":
		var v any
		if yaml.Unmarshal(raw, &v) != nil {
			return nil, false
		}
		return v, true
	case ".json", ".jsonc":
		var v any
		if json.Unmarshal(jsonc.ToJSON(edit.TrimBOM(raw)), &v) != nil {
			return nil, false
		}
		return v, true
	}
	trimmed := bytes.TrimSpace(edit.TrimBOM(raw))
	if len(trimmed) > 0 && (trimmed[0] == '{' || trimmed[0] == '[') {
		var v any
		if json.Unmarshal(jsonc.ToJSON(trimmed), &v) == nil {
			return v, true
		}
	}
	var v any
	if edit.UnmarshalTOML(raw, &v) == nil {
		return v, true
	}
	if yaml.Unmarshal(raw, &v) == nil {
		return v, true
	}
	return nil, false
}

func walkGatewayEndpoints(v any, underMagpie, inherited bool, path []string, out *[]string) {
	switch x := v.(type) {
	case map[string]any:
		objMagpie := inherited || mapGatewayIdentity(x, path)
		for k, child := range x {
			if s, ok := child.(string); ok && endpointKey(k) && isHTTPURL(s) {
				if underMagpie || gatewayIdentity(k) || objMagpie || codexGatewayPath(k, s) || gatewayEnvEndpoint(k, s, x) {
					*out = append(*out, strings.ToLower(strings.TrimSpace(s)))
				}
				continue
			}
			childUnder := underMagpie
			childInherited := objMagpie
			switch {
			case gatewayIdentity(k):
				childUnder = true
			case providerContainerKey(k):
				// A provider object named by itself (OpenCode's
				// provider: {id: magpie, options: {baseURL: ...}}) passes
				// that identity down, while a generic providers/instances
				// container does not lend its parent's identity to every
				// provider in it.
				childInherited = false
			}
			childPath := append(path, k)
			walkGatewayEndpoints(child, childUnder, childInherited, childPath, out)
		}
	case []any:
		for _, child := range x {
			walkGatewayEndpoints(child, underMagpie, inherited, path, out)
		}
	}
}

func envEndpointKey(k string) bool {
	switch strings.ToLower(strings.TrimSpace(k)) {
	case "anthropic_base_url", "google_gemini_base_url":
		return true
	}
	return false
}

// gatewayEnvEndpoint says an environment's own endpoint (Claude Code's
// ANTHROPIC_BASE_URL, Gemini CLI's GOOGLE_GEMINI_BASE_URL) is a Magpie's:
// Magpie's default address, or a Magpie key beside it. The variable's
// name alone says nothing, since a user's relay and a vendor's own
// endpoint live in the same variable.
func gatewayEnvEndpoint(k, endpoint string, obj map[string]any) bool {
	if !envEndpointKey(k) {
		return false
	}
	if magpieDefaultEndpoint(endpoint) {
		return true
	}
	for key, value := range obj {
		s, ok := value.(string)
		if !ok || strings.EqualFold(key, k) {
			continue
		}
		n := strings.ToLower(strings.TrimSpace(key))
		if !strings.Contains(n, "key") && !strings.Contains(n, "token") {
			continue
		}
		if magpieKeyShaped(s) {
			return true
		}
	}
	return false
}

// magpieKeyShaped says a key is one Magpie gives an agent: its token,
// an agent's token, or a local key.
func magpieKeyShaped(s string) bool {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == gateway.Token || gateway.LocalKeySegment(s) {
		return true
	}
	agent, ok := strings.CutPrefix(s, gateway.Token+"-")
	if !ok || agent == "" {
		return false
	}
	for _, r := range agent {
		if r != '-' && (r < 'a' || r > 'z') && (r < '0' || r > '9') {
			return false
		}
	}
	return true
}

// magpieDefaultEndpoint says endpoint is Magpie's default address on this
// machine. Pica's own default is 4425.
func magpieDefaultEndpoint(endpoint string) bool {
	u, err := url.Parse(strings.TrimSpace(endpoint))
	if err != nil || u.Port() != "4410" {
		return false
	}
	switch strings.ToLower(u.Hostname()) {
	case "127.0.0.1", "localhost", "::1":
		return true
	}
	return false
}

func agentEnvGatewayEndpoints(a *Agent) ([]string, error) {
	if a == nil || a.Path == "" {
		return nil, nil
	}
	kind, _, _ := strings.Cut(a.ID, "@wsl:")
	kind, _, _ = strings.Cut(kind, "#")
	if kind != "gemini" {
		return nil, nil
	}
	envPath := filepath.Join(filepath.Dir(a.Path), ".env")
	if _, err := steady.ReadFile(envPath); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	endpoint, ok := edit.GetEnvFile(envPath, "GOOGLE_GEMINI_BASE_URL")
	if !ok || !isHTTPURL(endpoint) {
		return nil, nil
	}
	key, _ := edit.GetEnvFile(envPath, "GEMINI_API_KEY")
	if !magpieDefaultEndpoint(endpoint) && !magpieKeyShaped(key) {
		// a user's own Gemini-compatible endpoint, not a gateway's
		return nil, nil
	}
	return []string{strings.ToLower(strings.TrimSpace(endpoint))}, nil
}

func mapGatewayIdentity(m map[string]any, path []string) bool {
	for k, v := range m {
		switch strings.ToLower(k) {
		case "model_provider", "modelprovider", "name", "id", "slug", "provider":
			if strings.EqualFold(k, "provider") && hermesModelObject(path) {
				continue
			}
			if s, ok := v.(string); ok && gatewayIdentity(s) {
				return true
			}
		}
	}
	return false
}

func hermesModelObject(path []string) bool {
	return len(path) == 1 && strings.EqualFold(path[0], "model")
}

func gatewayIdentity(s string) bool {
	s = strings.ToLower(strings.TrimSpace(s))
	for _, id := range []string{magpieID, legacyID} {
		if s == id || strings.HasPrefix(s, id+"/") || strings.HasPrefix(s, id+"-") || strings.HasPrefix(s, id+"_") {
			return true
		}
	}
	return false
}

func providerContainerKey(k string) bool {
	switch strings.ToLower(k) {
	case "provider", "providers", "model_providers", "instances", "endpoints":
		return true
	}
	return false
}

func endpointKey(k string) bool {
	n := strings.NewReplacer("_", "", "-", "", ".", "").Replace(strings.ToLower(k))
	switch n {
	case "url", "endpoint", "baseurl", "apibase", "apiurl", "baseapiurl", "gatewayurl":
		return true
	}
	return strings.HasSuffix(n, "baseurl") || strings.HasSuffix(n, "apiurl") || strings.HasSuffix(n, "endpointurl")
}

func isHTTPURL(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" || strings.Contains(s, "{{") || strings.ContainsAny(s, " \t\n\r") {
		return false
	}
	u, err := url.Parse(s)
	return err == nil && (strings.EqualFold(u.Scheme, "http") || strings.EqualFold(u.Scheme, "https")) && u.Host != ""
}

// codexGatewayPath recognizes Codex joined to a magpie by openai_base_url
// alone, where the file may name no magpie provider at all.
func codexGatewayPath(key, raw string) bool {
	if !strings.EqualFold(key, "openai_base_url") {
		return false
	}
	u, err := url.Parse(strings.ToLower(strings.TrimSpace(raw)))
	return err == nil && strings.HasSuffix(strings.TrimRight(u.Path, "/"), gateway.CodexPath)
}

// syncOwned runs an agent's catalog sync and refreshes Pica's wired
// snapshot for what the sync wrote, leaving user edits outside it.
func (a *Agent) syncOwned() error {
	if a.Sync == nil {
		return nil
	}
	return a.syncAsOwner()
}

// syncAsOwner is syncOwned for a caller that already found no other
// gateway. A client Pica doesn't own is synced as it was before
// ownership: its config is read once, by its own sync, and not copied
// around it (a Codex config of 1.5 MB, on every round's no-op).
func (a *Agent) syncAsOwner() error {
	unlock, err := ownershipOperationLock(a)
	if err != nil {
		return err
	}
	defer unlock()
	return a.syncAsOwnerLocked()
}

func (a *Agent) syncAsOwnerLocked() error {
	if a.Sync == nil || a.Disconnected() {
		return nil
	}
	if a.handWired() {
		return nil
	}
	if err := foreignOwnerCheckedForSync(a); err != nil {
		warnForeign(a)
		return err
	}
	path := ownershipAgentPath(a)
	entry, pending, err := a.ownershipStageAtLocked(path)
	if err != nil {
		return err
	}
	if pending {
		return fmt.Errorf("%s has an unfinished disconnect; retry Disconnect before syncing it", a.Name)
	}
	if entry.Owner != "pica" {
		return synced(a.Sync)
	}
	before, err := a.configSnapshot()
	if err != nil {
		return err
	}
	err = synced(a.Sync)
	after, snapshotErr := a.configSnapshot()
	if snapshotErr != nil {
		return errors.Join(err, snapshotErr)
	}
	return errors.Join(err, a.refreshOwnedAt(path, before, after))
}

func endpointOwnedBy(endpoint string, files map[string][]byte) bool {
	for path, contents := range files {
		if strings.EqualFold(filepath.Ext(path), ".env") {
			if saved, ok := ownershipEnvValue(contents, "GOOGLE_GEMINI_BASE_URL"); ok && endpointMatchesSaved(endpoint, saved) {
				return true
			}
			continue
		}
		for _, saved := range configGatewayEndpoints(contents, path) {
			if endpointMatchesSaved(endpoint, saved) {
				return true
			}
		}
	}
	return false
}

func hasForeignGatewayEndpoint(a *Agent, files map[string][]byte) bool {
	for path, contents := range files {
		for _, endpoint := range configGatewayEndpoints(contents, path) {
			if !ownsGatewayEndpoint(endpoint) && !ownsAgentGatewayEndpoint(a, endpoint) {
				return true
			}
		}
	}
	return false
}

func endpointMatchesSaved(endpoint, saved string) bool {
	endpoint = gateway.WithoutLocalKey(strings.TrimRight(strings.TrimSpace(endpoint), "/"))
	saved = gateway.WithoutLocalKey(strings.TrimRight(strings.TrimSpace(saved), "/"))
	if saved == "" || endpoint == "" {
		return false
	}
	for _, got := range gatewayAddressVariants(endpoint) {
		for _, want := range gatewayAddressVariants(saved) {
			if sameGateway(got, want) || chainsToGateway(got, want) || chainsToGateway(got, want+"/v1") {
				return true
			}
		}
	}
	return false
}

func ownsGatewayEndpoint(endpoint string) bool {
	if codexAtGateway(endpoint) || craftAtGateway(endpoint) {
		return true
	}
	// a generation's own address (gen.go), which its files name
	if r := genActive.Load(); r != nil && endpointMatchesGateway(endpoint, r.base) {
		return true
	}
	own := append([]string{gateway.URL(), gateway.PublicURL()}, gateway.LANURLs()...)
	for _, base := range own {
		if endpointMatchesGateway(endpoint, base) {
			return true
		}
	}
	return false
}

// gatewayAddressVariants are the paths Pica gives this gateway's address:
// itself, its /v1, Codex's backend path, and the agent path both
// <base>/agent/<id>[/v1] (gateway.AgentURL) and its /v1-first spelling
// reach. Agent ids are one safe path segment; a path before base, such as
// a reverse proxy's /magpie, is not one of these.
func gatewayAddressVariants(base string) []string {
	base = gateway.WithoutLocalKey(strings.TrimRight(strings.TrimSpace(base), "/"))
	if base == "" {
		return nil
	}
	return []string{base, base + "/v1", base + gateway.CodexPath}
}

// endpointMatchesGateway says endpoint is base, one of its /v1 or agent
// paths, or a local proxy that carries that address in its path. A path
// naming an agent is accepted only on a gateway address Pica owns; the
// foreign check must not take another gateway's /agent path for this one.
func endpointMatchesGateway(endpoint, base string) bool {
	endpoint = gateway.WithoutLocalKey(strings.TrimRight(strings.TrimSpace(endpoint), "/"))
	base = gateway.WithoutLocalKey(strings.TrimRight(strings.TrimSpace(base), "/"))
	if endpoint == "" || base == "" {
		return false
	}
	for _, want := range gatewayAddressVariants(base) {
		if sameGateway(endpoint, want) || chainsToGateway(endpoint, want) || chainsToGateway(endpoint, want+"/v1") {
			return true
		}
	}
	if gatewayOwnPath(endpoint, base) {
		return true
	}
	return false
}

// gatewayOwnPath says endpoint is one of base's own agent paths, with the
// local key aside: /agent/<id>, /agent/<id>/v1 or /v1/agent/<id>. The id is
// one non-empty path segment; any other suffix, a second segment, or an
// empty id is a different address, not this gateway's.
func gatewayOwnPath(endpoint, base string) bool {
	if !strings.HasPrefix(endpoint, base+"/") {
		return false
	}
	rest := strings.TrimPrefix(endpoint, base)
	if id, ok := strings.CutPrefix(rest, gateway.AgentPath); ok {
		if id, tail, cut := strings.Cut(id, "/"); cut {
			return tail == "v1" && safeAgentPathID(id)
		}
		return safeAgentPathID(id)
	}
	id, ok := strings.CutPrefix(rest, "/v1"+gateway.AgentPath)
	return ok && safeAgentPathID(id)
}

// safeAgentPathID is a single gateway agent id: the characters the
// gateway's own names use, never a second path segment.
func safeAgentPathID(id string) bool {
	if id == "" || strings.Contains(id, "/") {
		return false
	}
	for _, r := range id {
		if r != '-' && r != '_' && (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') {
			return false
		}
	}
	return true
}

// craftAtGateway says endpoint is this gateway's Craft Agents address,
// <gateway>[/<local key>]/agent/craft-agents with or without /v1
// (craftagents.go's keyedAgentURL). Any other agent path stays the
// user's own.
func craftAtGateway(endpoint string) bool {
	u := gateway.WithoutLocalKey(strings.TrimRight(strings.TrimSpace(endpoint), "/"))
	u = strings.TrimSuffix(u, "/v1")
	own := append([]string{gateway.URL(), gateway.PublicURL()}, gateway.LANURLs()...)
	for _, base := range own {
		base = gateway.WithoutLocalKey(strings.TrimRight(base, "/"))
		if base != "" && sameGateway(u, base+gateway.AgentPath+"craft-agents") {
			return true
		}
	}
	return false
}

// ForeignOwner reports an agent config connected to another gateway, or
// why the ownership record could not be read. An unknown record is never
// treated as an empty one: the callers must fail closed.
func ForeignOwner(a *Agent) (*ForeignOwnedError, error) {
	err := foreignOwnerChecked(a)
	if err == nil {
		return nil, nil
	}
	var foreign *ForeignOwnedError
	if errors.As(err, &foreign) {
		return foreign, nil
	}
	return nil, err
}

// foreignOwner is ForeignOwner for callers that only ask whether this
// agent points at another gateway. It must not guard a write: an ownership
// record that can't be read is unknown, and those callers use
// foreignOwnerChecked so the error stops them.
func foreignOwner(a *Agent) *ForeignOwnedError {
	foreign, _ := ForeignOwner(a)
	return foreign
}

// rememberForeign keeps the exact config a refused connect found, in
// Pica's own folder. It writes no client file.
func rememberForeign(a *Agent) error {
	if !ownershipHeld(a) {
		return nil
	}
	paths, err := a.configFiles()
	if err != nil {
		return err
	}
	path := ownershipAgentPath(a)
	newTarget, err := ownershipNewTarget(path)
	if err != nil {
		return err
	}
	return ownershipUpdate(func(m map[string]agentOwnership) (bool, error) {
		target := newTarget
		if entry, held := m[a.ID]; held {
			same, savedTarget, err := ownershipEntryPath(entry, path)
			if err != nil {
				return false, err
			}
			if same {
				return false, nil
			}
			target = savedTarget
		}
		files, err := snapshotFiles(paths)
		if err != nil {
			return false, err
		}
		endpoint := ""
		if a.ForeignEndpoint != nil {
			endpoint = a.ForeignEndpoint()
		}
		m[a.ID] = agentOwnership{Owner: "foreign", Path: path, Target: target, Files: files, EndpointBefore: endpoint}
		return true, nil
	})
}

func snapshotFiles(paths []string) (map[string][]byte, error) {
	before, _, err := ownershipSnapshot(paths)
	return before, err
}

func endpointsIn(text string) []string {
	var out []string
	for i := 0; i+3 < len(text); i++ {
		if text[i] != 'h' || text[i+1] != 't' || text[i+2] != 't' || text[i+3] != 'p' {
			continue
		}
		j := strings.IndexAny(text[i:], " \t\n\r\"'`,;)")
		if j < 0 {
			j = len(text) - i
		}
		s := text[i : i+j]
		if !strings.Contains(s, "://") || strings.Contains(s, "\\") || strings.Contains(s, "{{") {
			continue
		}
		out = append(out, s)
	}
	return out
}

func foreignOwned(err error) bool {
	var foreign *ForeignOwnedError
	return errors.As(err, &foreign)
}

var warnedForeign = map[string]bool{}
var warnedForeignMu sync.Mutex

func warnForeign(a *Agent) {
	if a == nil {
		return
	}
	warnedForeignMu.Lock()
	defer warnedForeignMu.Unlock()
	if warnedForeign[a.ID] {
		return
	}
	warnedForeign[a.ID] = true
	log.Printf("agent: %s is connected to another gateway at %s; switch it by hand before connecting it to Pica", a.Name, a.Path)
}
