//go:build !windows

package backup

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Collect is a product path: an adapter kept only for migration records
// is not probed, so its blocking look cannot hold a backup up or enter the
// collected agents.
func TestCollectIgnoresUnsupportedAdapterLook(t *testing.T) {
	home(t)
	h := os.Getenv("HOME")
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
		b   Bundle
		err error
	}, 1)
	go func() {
		b, err := Collect(false, "magpie")
		got <- struct {
			b   Bundle
			err error
		}{b, err}
	}()
	select {
	case out := <-got:
		if out.err != nil {
			t.Fatalf("Collect waited on an unsupported adapter: %v", out.err)
		}
		for k := range out.b.Agents {
			if strings.HasPrefix(k, "copilot-jetbrains.") {
				t.Fatalf("Collect captured an unsupported adapter: %s", k)
			}
		}
	case <-time.After(30 * time.Second):
		t.Fatal("Collect still waiting on an unsupported adapter's FIFO")
	}
}
