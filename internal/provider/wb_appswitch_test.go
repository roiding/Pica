package provider

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAppSignInPathPerSystem(t *testing.T) {
	defer func(o string) { wbOS = o }(wbOS)
	home, _ := os.UserHomeDir()
	for goos, want := range map[string]string{
		"darwin":  filepath.Join(home, "Library", "Application Support", "CodeBuddyExtension", "Data", "Public", "auth", "workbuddy-desktop-ai.info"),
		"windows": filepath.Join(home, "AppData", "Local", "CodeBuddyExtension", "Data", "Public", "auth", "workbuddy-desktop-ai.info"),
		"linux":   filepath.Join(home, ".local", "share", "CodeBuddyExtension", "Data", "Public", "auth", "workbuddy-desktop-ai.info"),
	} {
		wbOS = goos
		if got := wbAuthPath(wbAI); got != want {
			t.Errorf("%s: %s, want %s", goos, got, want)
		}
	}
}
