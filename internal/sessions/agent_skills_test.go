package sessions

import "testing"

func TestDshSkill(t *testing.T) {
	for _, c := range []struct{ tool, args, want string }{
		{"skill", `{"name":"greet-user"}`, "greet-user"},
		{"bash", `{"name":"greet-user"}`, ""},
		{"skill", `{"name":"greet`, ""},
		{"skill", ``, ""},
	} {
		if got := dshSkill(c.tool, c.args); got != c.want {
			t.Errorf("%s %q: %q, want %q", c.tool, c.args, got, c.want)
		}
	}
}
