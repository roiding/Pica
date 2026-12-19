package sessions

import (
	"slices"
	"testing"
)

func TestCxSkillReads(t *testing.T) {
	for _, c := range []struct {
		line, name string
		want       []string
	}{
		{`{"payload":{"type":"function_call","name":"shell","arguments":"{\"command\":[\"bash\",\"-lc\",\"sed -n '1,200p' /a/skills/pdf/SKILL.md; cat /a/skills/pdf/SKILL.md /a/skills/docx/SKILL.md\"]}"}}`, "shell", []string{"pdf", "docx"}},
		{`{"payload":{"type":"local_shell_call","action":{"type":"exec","command":["cat","/a/skills/xlsx/SKILL.md"]}}}`, "local_shell_call", []string{"xlsx"}},
		{`{"payload":{"type":"function_call","name":"shell_command","arguments":"{\"command\":\"Get-Content C:\\\\Users\\\\u\\\\.codex\\\\skills\\\\pptx\\\\SKILL.md\"}"}}`, "shell_command", []string{"pptx"}},
		{`{"payload":{"type":"function_call","name":"exec_command","arguments":"{\"cmd\":\"cat SKILL.md /a/*/SKILL.md /a/x/SKILL.md.bak | tee /a/y/SKILL.md\"}"}}`, "exec_command", nil},
	} {
		if got := cxSkillReads([]byte(c.line), c.name); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", c.line, got, c.want)
		}
	}
}
