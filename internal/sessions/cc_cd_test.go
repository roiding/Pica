package sessions

import (
	"strings"
	"testing"
)

// A path whose folder name Claude Code cuts at 200 and ends with a hash.
func TestClaudeCdLongFolder(t *testing.T) {
	cwd := "/" + strings.Repeat("a", 230)
	name := claudeSlug(cwd)[:200] + "-1x2y3z"
	if !ccInProject(name, cwd) {
		t.Error("the hashed folder isn't the cwd's")
	}
	if ccInProject(name, "/"+strings.Repeat("b", 230)) {
		t.Error("another cwd's")
	}
	if !ccInProject("-w-projB", "/w/projB") || ccInProject("-w-projA", "/w/projB") {
		t.Error("short names")
	}
}
