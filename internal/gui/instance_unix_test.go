//go:build !windows

package gui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A second Pica on the same config finds the first one's lock held, a
// copy elsewhere (pica-dev) has its own, and a lock whose holder ended,
// as when the Mac shuts down with Pica running, is free again.
func TestOnePicaAtATime(t *testing.T) {
	dir := t.TempDir()
	if os.Getenv("PICA_HOLD_LOCK") != "" {
		if held, err := holdInstance(os.Getenv("PICA_HOLD_LOCK")); err != nil || !held {
			os.Exit(3)
		}
		os.Stdout.WriteString("held\n")
		select {}
	}
	lock := instanceLock(dir, "/Applications/Pica.app/Contents/MacOS/pica")
	if !strings.HasPrefix(filepath.Base(lock), "pica-app-") {
		t.Fatalf("lock %s is not Pica's own", lock)
	}
	if dev := instanceLock(dir, "/src/pica/pica-dev"); dev == lock {
		t.Fatal("pica-dev shares the app's lock")
	}
	// every installed copy shares the lock: another Pica.app (one the
	// Mac reopens, one run translocated from Downloads) and Homebrew's of
	// any version
	for _, other := range []string{
		"/Users/u/Downloads/Pica.app/Contents/MacOS/pica",
		"/private/var/folders/x/T/AppTranslocation/1F2E/d/Pica.app/Contents/MacOS/pica",
		"/opt/homebrew/Cellar/pica/0.1.900/bin/pica",
		"/nix/store/abc123-pica-0.1.900/bin/pica",
	} {
		if instanceLock(dir, other) != lock {
			t.Errorf("%s has a lock of its own", other)
		}
	}
	// Magpie's installed copies are a different app: neither shares Pica's
	// lock nor collapses into one another as Pica's installed copies do.
	magpieApp := instanceLock(dir, "/Applications/Magpie.app/Contents/MacOS/magpie")
	magpieCellar := instanceLock(dir, "/opt/homebrew/Cellar/magpie/0.1.900/bin/magpie")
	if magpieApp == lock || magpieCellar == lock || magpieApp == magpieCellar {
		t.Fatalf("Magpie shares Pica's installed lock: app=%s cellar=%s pica=%s", magpieApp, magpieCellar, lock)
	}
	if filepath.Dir(lock) != dir {
		t.Fatalf("lock %s not in the config dir", lock)
	}

	// the first Pica: another process, killed as a shutdown would
	cmd := exec.Command(os.Args[0], "-test.run=^TestOnePicaAtATime$")
	cmd.Env = append(os.Environ(), "PICA_HOLD_LOCK="+lock)
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 5)
	if _, err := out.Read(buf); err != nil || string(buf[:4]) != "held" {
		cmd.Process.Kill()
		t.Fatalf("the first Pica didn't take the lock: %q %v", buf, err)
	}
	if held, err := holdInstance(lock); err != nil || held {
		cmd.Process.Kill()
		t.Fatalf("a second Pica took the held lock: %v %v", held, err)
	}
	cmd.Process.Kill()
	cmd.Wait()
	if held, err := holdInstance(lock); err != nil || !held {
		t.Fatalf("the lock of a Pica that was killed stayed held: %v %v", held, err)
	}
	heldInstance.Close()
	heldInstance = nil
}

// installedCopy matches Pica's installed paths only, never Magpie's.
func TestInstalledCopyIsPicaOnly(t *testing.T) {
	for _, c := range []struct {
		path string
		want bool
	}{
		{"/Applications/Pica.app/Contents/MacOS/pica", true},
		{"/Users/u/Downloads/pica.app/Contents/MacOS/pica", true},
		{"/opt/homebrew/Cellar/pica/0.1.900/bin/pica", true},
		{"/nix/store/abc123-pica-0.1.900/bin/pica", true},
		{"/gnu/store/abc123-pica-0.1.900/bin/pica", true},
		{"/Applications/Magpie.app/Contents/MacOS/magpie", false},
		{"/opt/homebrew/Cellar/magpie/0.1.900/bin/magpie", false},
		{"/nix/store/abc123-magpie-0.1.900/bin/magpie", false},
		{"/src/pica/pica-dev", false},
	} {
		if got := installedCopy(c.path); got != c.want {
			t.Errorf("installedCopy(%q) = %v, want %v", c.path, got, c.want)
		}
	}
}
