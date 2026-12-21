package library

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/yetone/magpie/internal/testenv"
)

const fakeRTKAgy = `#!/bin/sh
case "$1" in
--version) echo "rtk 1.0.0"; exit 0 ;;
gain) exit 1 ;;
esac
echo "$*" > "$HOME/agy-rtk-ran"
exit 0
`

// Antigravity CLI is not one of Pica's product clients: a present agy
// install and a working rtk must neither list it nor let RTK install its
// hook for it.
func TestRTKAntigravity(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake rtk is a shell script")
	}
	h := sandbox(t)
	testenv.Program(t, filepath.Join(h, "bin", "rtk"), fakeRTKAgy)
	agyHere(t, h)
	for _, a := range ReadRTK().Agents {
		if a.ID == "agy" {
			t.Fatal("RTK listed Antigravity CLI, an adapter kept only for migration records")
		}
	}
	if _, err := SetRTK("agy", true); err == nil {
		t.Fatal("RTK switched on Antigravity CLI")
	}
	if _, err := RTKTakes("agy"); err == nil {
		t.Fatal("RTK resolved Antigravity CLI")
	}
	if _, err := os.Stat(filepath.Join(h, "agy-rtk-ran")); err == nil {
		t.Fatal("rtk's installer ran for Antigravity CLI")
	}
}
