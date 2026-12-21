package magpieimport

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/yetone/magpie/internal/settings"
)

// Source is the Magpie configuration directory. Pica never writes here.
func Source() string {
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
		return filepath.Join(xdg, "magpie")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join("~", ".config", "magpie")
	}
	return filepath.Join(home, ".config", "magpie")
}

// Candidate is one known Magpie file a user may choose to import.
type Candidate struct {
	Name        string `json:"name"`
	From        string `json:"from"`
	To          string `json:"to"`
	Size        int64  `json:"size"`
	SHA256      string `json:"sha256"`
	Exists      bool   `json:"exists"`
	Destination bool   `json:"destination"`
}

// File is one file's import result.
type File struct {
	Name   string `json:"name"`
	Status string `json:"status"` // imported, skipped, conflict
	Why    string `json:"why,omitempty"`
	SHA256 string `json:"sha256,omitempty"`
}

// Result is what one import did.
type Result struct {
	Imported []File `json:"imported"`
	Skipped  []File `json:"skipped"`
	Conflict []File `json:"conflict"`
}

// State is the Pica-owned marker recorded after an import.
type State struct {
	Source string    `json:"source"`
	At     time.Time `json:"at"`
	Files  []File    `json:"files"`
}

// known files are the configuration files Pica can safely take as a
// whole. Cache files, agent configs and Magpie's own tree are never
// imported.
var known = []string{
	"settings.json",
	"providers.json",
	"migrations.json",
	"plugins.json",
	"usage.jsonl",
}

func markerPath() string {
	return filepath.Join(settings.Dir(), "magpie-import.json")
}

// Done reports whether a first import has been recorded.
func Done() bool {
	_, err := os.Stat(markerPath())
	return err == nil
}

// Candidates lists the known Magpie files with their Pica destinations
// and whether either side already has one.
func Candidates() ([]Candidate, error) {
	from, to := Source(), settings.Dir()
	out := []Candidate{}
	for _, name := range known {
		src := filepath.Join(from, name)
		dst := filepath.Join(to, name)
		c := Candidate{Name: name, From: src, To: dst}
		if st, err := os.Stat(src); err == nil && !st.IsDir() {
			c.Exists = true
			c.Size = st.Size()
			if b, err := os.ReadFile(src); err == nil {
				sum := sha256.Sum256(b)
				c.SHA256 = hex.EncodeToString(sum[:])
			}
		}
		if _, err := os.Stat(dst); err == nil {
			c.Destination = true
		}
		out = append(out, c)
	}
	return out, nil
}

// Import copies only the named candidates into Pica's settings folder.
// It never overwrites an existing Pica file, never writes to Magpie's
// folder, and records a Pica-owned marker so the chooser is shown once.
func Import(names []string) (*Result, error) {
	if len(names) == 0 {
		return nil, errors.New("no files selected")
	}
	if err := os.MkdirAll(settings.Dir(), 0o755); err != nil {
		return nil, err
	}
	pick := map[string]bool{}
	for _, name := range names {
		pick[filepath.Base(name)] = true
	}
	all, err := Candidates()
	if err != nil {
		return nil, err
	}
	result := &Result{}
	var written []File
	for _, c := range all {
		if !pick[c.Name] {
			result.Skipped = append(result.Skipped, File{Name: c.Name, Status: "skipped", Why: "not selected"})
			continue
		}
		if !c.Exists {
			result.Skipped = append(result.Skipped, File{Name: c.Name, Status: "skipped", Why: "no Magpie file"})
			continue
		}
		if c.Destination {
			result.Conflict = append(result.Conflict, File{Name: c.Name, Status: "conflict", Why: "a Pica file already exists"})
			continue
		}
		in, err := os.Open(c.From)
		if err != nil {
			result.Conflict = append(result.Conflict, File{Name: c.Name, Status: "conflict", Why: err.Error()})
			continue
		}
		out, err := os.OpenFile(c.To, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			in.Close()
			result.Conflict = append(result.Conflict, File{Name: c.Name, Status: "conflict", Why: err.Error()})
			continue
		}
		_, cerr := io.Copy(out, in)
		inErr, outErr := in.Close(), out.Close()
		if cerr == nil {
			cerr = inErr
		}
		if cerr == nil {
			cerr = outErr
		}
		if cerr != nil {
			os.Remove(c.To)
			result.Conflict = append(result.Conflict, File{Name: c.Name, Status: "conflict", Why: cerr.Error()})
			continue
		}
		file := File{Name: c.Name, Status: "imported", SHA256: c.SHA256}
		result.Imported = append(result.Imported, file)
		written = append(written, file)
	}
	state := State{Source: Source(), At: time.Now().UTC(), Files: written}
	state.Files = append(state.Files, result.Conflict...)
	state.Files = append(state.Files, result.Skipped...)
	sort.Slice(state.Files, func(i, j int) bool { return state.Files[i].Name < state.Files[j].Name })
	b, err := json.MarshalIndent(state, "", "  ")
	if err == nil {
		_ = os.WriteFile(markerPath(), append(b, '\n'), 0o600)
	}
	return result, nil
}

// Dismiss records that the user does not want an import. It writes only
// Pica's marker and never touches Magpie.
func Dismiss() error {
	if err := os.MkdirAll(settings.Dir(), 0o755); err != nil {
		return err
	}
	state := State{Source: Source(), At: time.Now().UTC(), Files: []File{}}
	b, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(markerPath(), append(b, '\n'), 0o600)
}
