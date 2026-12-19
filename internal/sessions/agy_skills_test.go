package sessions

import (
	"slices"
	"testing"
)

// What agy adds after a prompt for a skill it puts in whole: the notes for
// /<name> and a mention count; one that only gives the path doesn't (the
// model's read counts it), nor do the user's own words.
func TestAgyAskedSkills(t *testing.T) {
	for _, c := range []struct {
		content string
		want    []string
	}{
		// agy 1.5.13's print mode, byte for byte
		{"<USER_REQUEST>\n/antigravity-guide how do I add a skill\n</USER_REQUEST>\n<ADDITIONAL_METADATA>\nThe current local time is: 2026-11-22T10:35:41+08:00.\n\nThe user has mentioned some items in the form @[ITEM]. Here is extra information about the items that were mentioned by the user, in the order that they appear:\n\n/antigravity-guide is a [Slash Command]:\n<SKILL>The user has explicitly invoked the (antigravity-guide) skill. You must strictly follow the instructions in this skill to process their request. Here are its contents:\n# Guide</SKILL>\n</ADDITIONAL_METADATA>", []string{"antigravity-guide"}},
		{"<USER_REQUEST>\nx\n</USER_REQUEST>\n<ADDITIONAL_METADATA>\n<SKILL>The user mentioned the (pdf-tools) skill. Here are its contents:\nbody</SKILL>\n</ADDITIONAL_METADATA>", []string{"pdf-tools"}},
		{"<USER_REQUEST>\nx\n</USER_REQUEST>\n<ADDITIONAL_METADATA>\n<SKILL>The user requested you read and use the \"pdf-tools\" skill. The path to the skill file is:\n/a/pdf-tools/SKILL.md</SKILL>\n</ADDITIONAL_METADATA>", nil},
		{"<USER_REQUEST>\n<SKILL>The user has explicitly invoked the (typed) skill.\n</USER_REQUEST>\n<ADDITIONAL_METADATA>\n</ADDITIONAL_METADATA>", nil},
		{"<USER_REQUEST>\nplease use /pdf-tools\n</USER_REQUEST>\n<ADDITIONAL_METADATA>\nThe current local time is: 2026-11-22T10:35:41+08:00.\n</ADDITIONAL_METADATA>", nil},
	} {
		if got := agyAskedSkills(c.content); !slices.Equal(got, c.want) {
			t.Errorf("%q: %v, want %v", c.content, got, c.want)
		}
	}
}
