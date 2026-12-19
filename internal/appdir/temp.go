package appdir

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
)

// Temp is the folder pica keeps temporary files in, under the OS temp
// folder. On systems with a shared temp folder it carries the user's uid,
// as claudeWorkName does, so another user can't take the folder first.
// It is separate from magpie's temp files and is not created until needed.
func Temp() string {
	dir := os.TempDir()
	if runtime.GOOS == "windows" {
		return filepath.Join(dir, AppName)
	}
	return filepath.Join(dir, AppName+"-"+strconv.Itoa(os.Getuid()))
}

// tempDir makes Temp and checks that it is a real folder, not a link
// someone put there, before a temp file is made in it.
func tempDir() (string, error) {
	dir := Temp()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	fi, err := os.Lstat(dir)
	if err != nil {
		return "", err
	}
	if !fi.IsDir() {
		return "", fmt.Errorf("%s is not a folder", dir)
	}
	return dir, nil
}

// MkdirTemp makes a temporary folder in Temp, as os.MkdirTemp does in the
// OS temp folder.
func MkdirTemp(pattern string) (string, error) {
	dir, err := tempDir()
	if err != nil {
		return "", err
	}
	return os.MkdirTemp(dir, pattern)
}

// CreateTemp makes a temporary file in Temp, as os.CreateTemp does in the
// OS temp folder.
func CreateTemp(pattern string) (*os.File, error) {
	dir, err := tempDir()
	if err != nil {
		return nil, err
	}
	return os.CreateTemp(dir, pattern)
}
