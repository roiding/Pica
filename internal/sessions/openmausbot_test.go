package sessions

import (
	"os"
	"path/filepath"
	"testing"
)

const (
	ombFruits = "301edbda-e68f-4c9c-b9da-d2a9b6ab179c"
	ombTeam   = "ed2913c7-5021-426b-8434-2af0df746c0d"
	ombGreet  = "3ec55eac-63f4-44d9-bbfd-a86ee201ec5f"
	ombChief  = "8e80165a-834e-402b-b640-7928e8a481ef"
)

func ombFixture(t *testing.T, dir string) {
	t.Helper()
	copyTree(t, "testdata/openmausbot", dir)
}

func TestOpenMausBotDirectory(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("OMB_DATA_DIR", "")
	want := filepath.Join(home, ".openmausbot")
	if got := OpenMausBotDir(); got != want {
		t.Fatalf("OpenMausBotDir() = %q, want %q", got, want)
	}
	dir := filepath.Join(t.TempDir(), "omb")
	t.Setenv("OMB_DATA_DIR", dir)
	if got := OpenMausBotDir(); got != dir {
		t.Fatalf("OpenMausBotDir() with OMB_DATA_DIR = %q, want %q", got, dir)
	}
}
