package cli

import (
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// `pica group share <id> --text` prints a group as text to paste into
// another magpie, and `pica group import <text|->` adds it back there.
// Neither reaches the network, and a flag either command doesn't know is
// refused, never taken as a value.
func TestGroupShareAndImportCLI(t *testing.T) {
	groupsHome(t)
	if err := provider.SaveGroup(provider.Group{ID: "fast", Name: "Fast", Members: []string{"a/m", "b/gpt-5.5"}, Routing: provider.Ordered}); err != nil {
		t.Fatal(err)
	}

	out, err := stdoutOf(t, func() error { return groupCmd([]string{"group", "share", "fast", "--text"}) })
	if err != nil || !strings.Contains(out, `"routing-group"`) {
		t.Fatalf("share --text: %v %q", err, out)
	}
	if strings.Contains(out, "ka") || strings.Contains(out, "kb") || strings.Contains(out, "127.0.0.1") {
		t.Fatalf("the text carries a key or address: %s", out)
	}

	if imported, err := stdoutOf(t, func() error { return groupCmd([]string{"group", "import", out}) }); err != nil || !strings.Contains(imported, "added") {
		t.Fatalf("import: %v %q", err, imported)
	}
	if g, _, ok := provider.FindGroup("group/fast-2"); !ok || strings.Join(g.Members, ",") != "a/m,b/gpt-5.5" {
		t.Fatalf("the imported group: %+v", g)
	}
	// --over replaces the group it names, with the same text
	if _, err = stdoutOf(t, func() error { return groupCmd([]string{"group", "import", out, "--over", "fast-2"}) }); err != nil {
		t.Fatalf("import --over: %v", err)
	}

	before := len(provider.Groups())
	for _, args := range [][]string{
		{"group", "share", "fast", "--bogus"},
		{"group", "share", "fast"},
		{"group", "import", "--bogus"},
		{"group", "import", out, "--bogus"},
	} {
		if err := groupCmd(args); err == nil || !strings.Contains(err.Error(), "--bogus") && !strings.Contains(err.Error(), "pica group share") {
			t.Errorf("%v: %v, want refused", args, err)
		}
	}
	if len(provider.Groups()) != before {
		t.Fatal("a refused command added a group")
	}
	if out, err = stdoutOf(t, func() error { return groupCmd([]string{"group", "import", "--help"}) }); err != nil || !strings.Contains(out, "pica group import") {
		t.Fatalf("import --help: %v %q", err, out)
	}
}
