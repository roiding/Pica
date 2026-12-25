package provider

import (
	"os"
	"path/filepath"
	"testing"
)

// The record of the sign-in last seen that can't be read is unknown: no
// account counts as the user's own, and the switch goes on as before.
func TestSignInSeenUnreadable(t *testing.T) {
	signIn(t)
	p := signInSeenPath()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(`{"codex": {"chose": `), 0o600); err != nil {
		t.Fatal(err)
	}
	if choseSignIn("codex", "me@example.com") {
		t.Fatal("an unreadable record read as the user's own sign-in")
	}
	signedInByMagpie("codex", "me@example.com")
	bad, _ := filepath.Glob(p + ".bad-*")
	if len(bad) != 1 {
		t.Fatalf("the unreadable record wasn't kept aside: %v", bad)
	}
}
