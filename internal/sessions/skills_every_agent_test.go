package sessions

import (
	"reflect"
	"testing"
)

// skillsCounted says, for the agents whose skill calls the parsers still
// recognize, how the Sessions parser learns of their skills: a test that
// counts them, an agent that reads with the same parser as one that has
// such a test, or why none is counted. Pica does not browse native history,
// so this is a parser-contract list, not a list of discovered agents.
var skillsCounted = map[string]struct {
	helper string // a production helper that counts this agent's skills
	parser string // or: reads with this agent's parser
	none   string // or: why its skills are not counted
}{
	"claude":         {helper: "claudeLine"},
	"claude-desktop": {parser: "claude"},
	"qoder":          {parser: "claude"},
	"qoder-cn":       {parser: "claude"},
	"codex":          {helper: "codexBody"},
	"pi":             {helper: "piParse"},
	"raft":           {parser: "pi"},
	"cindy":          {parser: "pi"},
	"stepcode":       {parser: "pi"},
	"omp":            {parser: "pi"},
	"grok":           {helper: "parseGrok"},
	"alma":           {helper: "parseAlma"},
	"droid":          {helper: "droidLine"},
	"liveagent":      {helper: "parseLiveAgent"},

	"opencode":     {helper: "parseOpenCode"},
	"cline":        {helper: "parseCline"},
	"dsh":          {helper: "parseDsh"},
	"zcode":        {none: "its sessions are OpenCode 1's tables, whose tool parts are not read; no real ZCode session with a skill to build a fixture from"},
	"kimi":         {none: "Kimi Code's wire tool.call is counted by name, but how it brings in a skill was not seen in a real session (only the retired Python kimi-cli 1.52 was run)"},
	"workbuddy":    {none: "its Skill function_call lines are not read; no real session with tool lines"},
	"codebuddy":    {none: "reads with WorkBuddy's parser, which counts no skills"},
	"workbuddy-ai": {none: "reads with WorkBuddy's parser, which counts no skills"},
	"hermes":       {none: "its skill_view tool is not read; hermes is not run in a sandbox (it rewrites the live launcher)"},
	"openmausbot":  {none: "a bot finds a skill with skills_list and reads its SKILL.md with its file tools, no tool of its own; the real sample has no such turn"},
	"catpaw":       {none: "a skill reaches CatPaw's agent as a skill_chunk message whose fields were not seen in a real conversation (no signed-in CatPaw to have one)"},
	"dim":          {none: "Dim's skills reach its model through its own skills capability, whose events were not seen in a real session (no Dim store on a test machine to read one from)"},
	"cursor":       {none: "selected skills live in selectedContext; needs a signed-in Cursor for a real session"},
	"agy":          {none: "skill_lookup's keys are not known from a real session"},
	"antigravity":  {none: "its steps' payloads are encrypted at rest; only the usage in steps.metadata is read"},
	"minimax-code": {none: "calls only: no Sessions summaries"},
	"devin":        {none: "tools are counted by name; how a skill reaches Devin CLI was not seen in a real session (testdata/devin has none)"},
	"gemini":       {none: "calls only: no Sessions summaries"},
}

func samePtr(a, b any) bool {
	return reflect.ValueOf(a).Pointer() == reflect.ValueOf(b).Pointer()
}

func sameParser(a, b sessionParser) bool {
	return samePtr(a.whole, b.whole) && samePtr(a.grow, b.grow) && samePtr(a.line, b.line) && a.claude == b.claude
}

// TestEverySkillsParserSaysItsSkills keeps the parser aliases honest without
// consulting a native discovery list: Pica ships with every native reader
// closed, and any parser still aliased here must point at a counted parser.
func TestEverySkillsParserSaysItsSkills(t *testing.T) {
	if found := Found(); len(found) != 0 {
		t.Fatalf("Pica discovered native agents: %v", found)
	}
	for a, c := range skillsCounted {
		if Reads(a) {
			t.Errorf("Pica enabled native session reads for %s", a)
		}
		switch {
		case c.helper != "" || c.none != "":
		case c.parser != "":
			if p, ok := skillsCounted[c.parser]; !ok || p.helper == "" {
				t.Errorf("%s reads with %s's parser, which has no skills test", a, c.parser)
			} else if !sameParser(parserFor(a), parserFor(c.parser)) {
				t.Errorf("%s doesn't read with %s's parser any more", a, c.parser)
			}
		default:
			t.Errorf("%s: say how its skills are counted, or why not", a)
		}
	}
}
