package sessions

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/tidwall/gjson"
)

func dimUser(texts ...string) string {
	var blocks []map[string]string
	for _, t := range texts {
		blocks = append(blocks, map[string]string{"type": "text", "text": t})
	}
	b, _ := json.Marshal(map[string]any{"submission_id": "sub_1", "user": map[string]any{"content": blocks}})
	return string(b)
}

func TestDimDir(t *testing.T) {
	env := map[string]string{"HOME": "/home/dev", "USERPROFILE": `C:\Users\dev`}
	get := func(k string) string { return env[k] }
	if got, want := dimDirOn("windows", get), filepath.Join(`C:\Users\dev`, ".dimcode-alpha"); got != want {
		t.Errorf("windows: %q, want %q", got, want)
	}
	if got, want := dimDirOn("linux", get), filepath.Join("/home/dev", ".dimcode-alpha"); got != want {
		t.Errorf("linux: %q, want %q", got, want)
	}
	if got := dimDirOn("windows", func(k string) string { return map[string]string{"HOME": "/home/dev"}[k] }); got != "" {
		t.Errorf("windows with no USERPROFILE: %q", got)
	}
	if got := dimDBIn(""); got != "" {
		t.Errorf("dimDBIn(\"\") = %q", got)
	}
	env["DIMCODE_HOME"] = ` D:\dim `
	if got := dimDirOn("windows", get); got != `D:\dim` {
		t.Errorf("DIMCODE_HOME: %q", got)
	}
}

func TestDimPromptText(t *testing.T) {
	for in, want := range map[string]string{
		dimUser("hi", `<dim-skill name="go">x</dim-skill>`, "and this"): "hi\nand this",
		dimUser(`<dim-hooks kind="prompt-submit">pasted</dim-hooks>`):   `<dim-hooks kind="prompt-submit">pasted</dim-hooks>`,
		dimUser("a", "<dim-notification>\ndone\n</dim-notification>"):   "a",
		dimUser("a", "<dim-skilled>mine</dim-skilled"):                  "a\n<dim-skilled>mine</dim-skilled",
		`{"text":"legacy"}`: "legacy",
	} {
		ev := gjson.Parse(`{"data":` + in + `}`)
		if got, _ := dimPromptOf(ev); got != want {
			t.Errorf("dimPromptOf(%s) = %q, want %q", in, got, want)
		}
	}
}
