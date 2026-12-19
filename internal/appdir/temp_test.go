package appdir

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

func TestTempIsolatedUnderOS(temp *testing.T) {
	tmp := temp.TempDir()
	temp.Setenv("TMPDIR", tmp)
	temp.Setenv("TMP", tmp)
	temp.Setenv("TEMP", tmp)
	temp.Setenv("USERPROFILE", tmp)
	want := filepath.Join(tmp, AppName)
	if runtime.GOOS != "windows" {
		want = filepath.Join(tmp, AppName+"-"+strconv.Itoa(os.Getuid()))
	}
	if got := Temp(); got != want {
		temp.Fatalf("Temp() = %q, want %q", got, want)
	}
	dir, err := MkdirTemp("pica-test-*")
	if err != nil {
		temp.Fatal(err)
	}
	if filepath.Dir(dir) != want {
		temp.Fatalf("MkdirTemp made %q, want under %q", dir, want)
	}
	f, err := CreateTemp("pica-*.txt")
	if err != nil {
		temp.Fatal(err)
	}
	name := f.Name()
	if err := f.Close(); err != nil {
		temp.Fatal(err)
	}
	if filepath.Dir(name) != want {
		temp.Fatalf("CreateTemp made %q, want under %q", name, want)
	}
	if fi, err := os.Lstat(want); err != nil || !fi.IsDir() {
		temp.Fatalf("temp base %q: %v, %v", want, fi, err)
	}
	if runtime.GOOS != "windows" {
		other := temp.TempDir()
		if err := os.RemoveAll(want); err != nil {
			temp.Fatal(err)
		}
		if err := os.Symlink(other, want); err != nil {
			temp.Fatal(err)
		}
		if _, err := MkdirTemp("pica-*"); err == nil || !strings.Contains(err.Error(), "not a folder") {
			temp.Fatalf("MkdirTemp through a symlink: %v", err)
		}
	}
}
