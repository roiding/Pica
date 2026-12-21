package agent

// The product's lists are Supported, SupportedKnown and what they build
// (Clients, DetectedIn(Supported)). All and AllKnown are the package's whole
// shelf of adapters, which migration records and this package's own tests
// read. Find and Detected stay adapter-complete for that compatibility; a
// production file that calls them must narrow to Supported before touching
// a client Pica no longer ships.

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// allCallers are the production files that call an adapter-complete list:
// outside this package agent.All, agent.AllKnown, agent.Detected and
// agent.Find; inside it the package-level Detected and Find.
func allCallers(t *testing.T, root string) []string {
	t.Helper()
	// `agent.All()`, `agent.AllKnown()`, and this package's own name for a
	// list they build from (local, builtins)
	re := regexp.MustCompile(`\bagent\.(All|AllKnown)\(|\bagent\.Detected\(|\bagent\.Find\b`)
	// package-level Detected()/Find(), not a method or an ...In call
	local := regexp.MustCompile(`(^|[^\w.])(Detected|Find)\(`)
	var out []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "testdata", "docs":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		// this package's own files are where the adapters and the moves
		// that read them live; agent.go defines Detected and Find, and the
		// migrations read the complete shelf.
		if filepath.Dir(rel) == filepath.Join("internal", "agent") {
			if name := filepath.Base(rel); name == "agent.go" || strings.HasPrefix(name, "migrate") || name == "legacy.go" {
				return nil
			}
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			for i, line := range strings.Split(string(b), "\n") {
				if strings.HasPrefix(strings.TrimSpace(line), "//") {
					continue
				}
				if local.MatchString(line) {
					out = append(out, filepath.ToSlash(rel)+":"+strconv.Itoa(i+1)+": "+strings.TrimSpace(line))
				}
			}
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		for i, line := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), "//") {
				continue
			}
			if re.MatchString(line) {
				out = append(out, filepath.ToSlash(rel)+":"+strconv.Itoa(i+1)+": "+strings.TrimSpace(line))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// Nothing a user touches lists or resolves every adapter: the Agents page,
// the CLI, the TUI, the Library, profiles, catalog sync and the Usage page
// take Supported (or SupportedKnown, or what those build), never All.
func TestNoProductionCallerListsEveryAdapter(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if got := allCallers(t, root); len(got) > 0 {
		t.Fatalf("production files list or resolve every adapter; narrow to agent.Supported():\n  %s", strings.Join(got, "\n  "))
	}
}
