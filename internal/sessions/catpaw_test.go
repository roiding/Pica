package sessions

import (
	"os"
	"strings"
	"testing"
)

// catpawBytes is a database's file and its WAL, read as they are.
func catpawBytes(t *testing.T, path string) []byte {
	t.Helper()
	var out []byte
	for _, p := range []string{path, path + "-wal"} {
		b, err := os.ReadFile(p)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		out = append(out, b...)
	}
	return out
}

func TestCatPawTitleAndCwd(t *testing.T) {
	for in, want := range map[string]string{
		"新对话":                           "",
		"对话 2026/11/18 19:06:40":        "",
		strings.Repeat("字", 47) + "...": "",
		"修一下登录页":                        "修一下登录页",
	} {
		if got := catpawTitle(in); got != want {
			t.Errorf("catpawTitle(%q) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{
		"defaultWorkspace":                      "",
		"":                                      "",
		`c:\Users\dev\shop`:                     `c:\Users\dev\shop`,
		`c:\Users\dev\all.code-workspace`:       `c:\Users\dev`,
		"/Users/dev/multi/multi.code-workspace": "/Users/dev/multi",
	} {
		if got := catpawCwd(in); got != want {
			t.Errorf("catpawCwd(%q) = %q, want %q", in, got, want)
		}
	}
}
