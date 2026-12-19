package sessions

import (
	"testing"
)

// Factory Droid's skills (MaxMooreMy on X: "droid 也能帮忙修复下吗",
// Sessions' Skills card said no skill was called). The four sessions in
// testdata/droid-skills are real droid 0.231.0 sessions, run headless
// (droid exec, on a custom model through magpie's gateway) in a sandbox
// home, byte for byte; only the folder of their working directory is
// named shorter. In one the model reads notes.txt and calls the Skill
// tool for greet-user; in one the user types /greet-user, and in one
// /greet-user /wave-hand, which droid sends with a <system-notification>
// per skill; one types /nonexistentzz, which no skill has and droid sends
// as typed.
func TestDroidSlashSkills(t *testing.T) {
	for _, c := range []struct {
		text string
		want []string
	}{
		{"/greet-user", nil},
		{"selected the following skill for immediate execution", nil},
		{"/a&amp;b\n\n<system-notification>\nThe user has selected the following skill for immediate execution by typing /a&amp;b in their message.\n<skill filePath=\"/s/a&amp;b/SKILL.md\">\n<name>a&amp;b</name>\n</skill>\n</system-notification>", []string{"a&b"}},
		// the builtin's wording, with no "by typing"
		{"<system-notification>\nThe user has selected the following skill for immediate execution. Begin.\n<skill filePath=\"/b/SKILL.md\">\n<name>review</name>\n<description>x (builtin)</description>\n</skill>", []string{"review"}},
		// a name cut short
		{"selected the following skill for immediate execution\n<skill filePath=\"/x\">\n<name>half", nil},
	} {
		got := droidSlashSkills(c.text)
		if len(got) != len(c.want) || len(got) > 0 && got[0] != c.want[0] {
			t.Errorf("%q: %v, want %v", c.text, got, c.want)
		}
	}
}
