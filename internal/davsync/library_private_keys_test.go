package davsync

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/appdir"
	"github.com/yetone/magpie/internal/backup"
	"github.com/yetone/magpie/internal/library"
	"github.com/yetone/magpie/internal/provider"
)

// Every sync carries the library's credentials sealed with the bundle, so a
// library edit on one computer preserves the token another computer synced.
func TestLibraryUploadPreservesSyncedSecrets(t *testing.T) {
	f, _, cfg := newFakeWebDAV(t)
	cfg.Keys, cfg.Agents = false, false
	a, c := newComputer(t), newComputer(t)
	use := func(computer computer) {
		t.Helper()
		computer.use(t)
		appdir.UseExecutable("")
		provider.ForgetAccounts()
	}
	t.Cleanup(provider.ForgetAccounts)
	now := func() {
		t.Helper()
		if err := Now(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	collect := func() *library.Bundle {
		t.Helper()
		b, err := library.Collect()
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	remote := func() backup.Bundle {
		t.Helper()
		f.mu.Lock()
		data := slices.Clone(f.files[backupFile])
		f.mu.Unlock()
		b, err := backup.Open(data, cfg.Passphrase)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}

	use(c)
	if _, err := library.SaveServer("", library.Server{Name: "github", Transport: "stdio", Command: "fixture-mcp",
		Env: map[string]string{"GITHUB_TOKEN": "fixture-c-mcp"}, Agents: []string{}}); err != nil {
		t.Fatal(err)
	}
	if err := Configure(cfg); err != nil {
		t.Fatal(err)
	}
	now()
	if got := remote(); !got.Keys || got.Library.MCP[0].Env["GITHUB_TOKEN"] != "fixture-c-mcp" {
		t.Fatalf("C's first upload did not carry the sealed library credentials: %+v", got)
	}
	if raw := string(onServer(f, backupFile)); strings.Contains(raw, "fixture-c-mcp") {
		t.Fatal("C's private token reached the server in the clear")
	}

	use(a)
	if err := Configure(cfg); err != nil {
		t.Fatal(err)
	}
	now()
	if collect().MCP[0].Env["GITHUB_TOKEN"] != "fixture-c-mcp" {
		t.Fatal("A did not receive C's synced library token")
	}
	text := "Instructions edited by A."
	if _, err := library.SaveInstructions(library.InstructionsChange{Shared: &text}); err != nil {
		t.Fatal(err)
	}
	now()
	if got := remote(); got.LibraryKeys == nil || !*got.LibraryKeys || got.Library.MCP[0].Env["GITHUB_TOKEN"] != "fixture-c-mcp" {
		t.Fatal("A's library upload lost the synced token")
	}

	use(c)
	now()
	got := collect()
	if got.Texts["default"] != text || got.MCP[0].Env["GITHUB_TOKEN"] != "fixture-c-mcp" {
		t.Fatalf("C must receive A's instructions and keep its own token: text=%q, token=%q", got.Texts["default"], got.MCP[0].Env["GITHUB_TOKEN"])
	}
	now()
	if remote().Library.MCP[0].Env["GITHUB_TOKEN"] != "fixture-c-mcp" {
		t.Fatal("C's sync lost its token")
	}
}
