//go:build !windows

package profile

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Snapshot is a product path: an adapter kept only for migration records
// is not probed, so its blocking look cannot hold a profile up or enter the
// saved fields.
func TestSnapshotIgnoresUnsupportedAdapterLook(t *testing.T) {
	h := sandbox(t)
	t.Setenv("XDG_DATA_HOME", "")
	byok := filepath.Join(h, ".config", "github-copilot", "byok.json")
	if err := os.MkdirAll(filepath.Dir(byok), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(byok, 0o600); err != nil {
		t.Skipf("no FIFO here: %v", err)
	}
	t.Cleanup(func() { os.Remove(byok) })
	got := make(chan struct {
		p   Profile
		err error
	}, 1)
	go func() {
		p, err := Snapshot()
		got <- struct {
			p   Profile
			err error
		}{p, err}
	}()
	select {
	case out := <-got:
		if out.err != nil {
			t.Fatalf("Snapshot waited on an unsupported adapter: %v", out.err)
		}
		for k := range out.p.Fields {
			if strings.HasPrefix(k, "copilot-jetbrains.") {
				t.Fatalf("Snapshot captured an unsupported adapter: %s", k)
			}
		}
	case <-time.After(30 * time.Second):
		t.Fatal("Snapshot still waiting on an unsupported adapter's FIFO")
	}
}
