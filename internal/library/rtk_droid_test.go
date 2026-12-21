package library

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/yetone/magpie/internal/testenv"
)

const fakeRTKRetired = `#!/bin/sh
case "$1" in
--version) echo "rtk 1.1.0"; exit 0 ;;
gain) exit 1 ;;
esac
echo "$*" >> "$HOME/rtk-retired-ran"
exit 0
`

// Adapters kept only for migration records must stay out of the RTK page
// and its actions even when their configs and CLIs are present.
func TestRTKRetiredAdaptersAreNotProductClients(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake rtk is a shell script")
	}
	h := sandbox(t)
	testenv.Program(t, filepath.Join(h, "bin", "rtk"), fakeRTKRetired)
	write(t, filepath.Join(h, ".factory", "settings.json"), "{}")
	write(t, filepath.Join(h, ".qoder", "settings.json"), "{}")
	write(t, filepath.Join(h, ".qoder-cn", "settings.json"), "{}")
	write(t, filepath.Join(h, ".cline", "data", "settings", "providers.json"), "{}")
	write(t, filepath.Join(h, ".kimi-code", "config.toml"), "")
	for _, bin := range []string{"droid", "qodercli", "qoderclicn", "cline", "kimi"} {
		holdCLI(t, h, bin)
	}
	ids := []string{"droid", "qoder", "qoder-cn", "cline", "kimi"}
	listed := map[string]bool{}
	for _, a := range ReadRTK().Agents {
		listed[a.ID] = true
	}
	for _, id := range ids {
		if listed[id] {
			t.Fatalf("RTK listed %s, an adapter kept only for migration records", id)
		}
		if _, err := SetRTK(id, true); err == nil {
			t.Fatalf("RTK switched on %s, an adapter kept only for migration records", id)
		}
		if _, err := RTKTakes(id); err == nil {
			t.Fatalf("RTK resolved %s, an adapter kept only for migration records", id)
		}
	}
	if _, err := os.Stat(filepath.Join(h, "rtk-retired-ran")); err == nil {
		t.Fatal("rtk's installer ran for a retired adapter")
	}
}
