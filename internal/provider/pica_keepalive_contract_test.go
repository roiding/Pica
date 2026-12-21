package provider

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Pica removed the background renewal loop for built-in subscription
// accounts. KeepPluginsSignedIn remains the gateway's plugin renewal loop,
// and saved built-in accounts are only refreshed on demand.
func TestPicaHasNoBackgroundBuiltinRenewal(t *testing.T) {
	src, err := os.ReadFile("keepalive.go")
	if err != nil {
		t.Fatal(err)
	}
	body := string(src)
	for _, banned := range []string{"KeepLoginsAlive", "time.NewTimer(", "time.NewTicker("} {
		if strings.Contains(body, banned) {
			t.Errorf("provider/keepalive.go still contains %q", banned)
		}
	}

	gateway, err := os.ReadFile(filepath.Join("..", "gateway", "gateway.go"))
	if err != nil {
		t.Fatal(err)
	}
	gw := string(gateway)
	if strings.Contains(gw, "KeepLoginsAlive") {
		t.Error("the gateway still starts built-in subscription background renewal")
	}
	if !strings.Contains(gw, "provider.KeepPluginsSignedIn") {
		t.Error("the gateway lost plugin sign-in renewal")
	}

	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "testdata":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if strings.Contains(string(b), "KeepLoginsAlive") {
			rel, _ := filepath.Rel(root, p)
			t.Errorf("%s still references KeepLoginsAlive", filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
