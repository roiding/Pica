package sessions

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// claudeFile builds a native fixture for the default-off read contract.
func claudeFile(t *testing.T, lines ...string) Session {
	t.Helper()
	path := filepath.Join(t.TempDir(), "11111111-2222-3333-4444-555555555555.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return Session{Agent: "claude", ID: "11111111-2222-3333-4444-555555555555", Path: path}
}

const (
	claudeAsked = `{"type":"user","message":{"role":"user","content":"Fix the   login\nbug in Auth.go please"},"uuid":"u1"}`
	claudeTool  = `{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"grep -r rainbow ."}}]},"uuid":"a1"}`
	claudeSaid  = `{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"The rainbow table lookup in auth.go skips the salt."}]},"uuid":"a2"}`
)
