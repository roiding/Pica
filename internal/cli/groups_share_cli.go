package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/yetone/magpie/internal/provider"
)

// groupShareCmd: `pica group share <id> --text`, the Routing page's
// Copy as text: a group to paste into another magpie, nothing sent
// anywhere.
func groupShareCmd(rest []string) error {
	usage := "pica group share <id> --text"
	var id string
	text := false
	for _, a := range rest {
		switch a {
		case "--text":
			text = true
		case "-h", "--help":
			fmt.Println(usage)
			return nil
		default:
			if strings.HasPrefix(a, "-") || id != "" {
				return fmt.Errorf("pica group share has no %q\n%s", a, usage)
			}
			id = a
		}
	}
	if id == "" || !text {
		return errors.New(usage)
	}
	g, err := findGroup(id)
	if err != nil {
		return err
	}
	s, err := provider.ShareGroup(g.ID)
	if err != nil {
		return err
	}
	fmt.Println(s)
	return nil
}

// groupImportCmd: `pica group import <text|-> [--over <id>]`: a group
// copied as text from another magpie, added as a group of the user's;
// --over replaces group <id> with it.
func groupImportCmd(rest []string) error {
	usage := "pica group import <copied group text | -> [--over <id>]"
	var src, into string
	for i := 0; i < len(rest); i++ {
		switch a := rest[i]; a {
		case "--over":
			if i+1 >= len(rest) {
				return errors.New(usage)
			}
			i++
			into = rest[i]
		case "-h", "--help":
			fmt.Println(usage)
			return nil
		default:
			// a flag it doesn't know is never taken as the text
			if strings.HasPrefix(a, "-") && a != "-" {
				return fmt.Errorf("pica group import has no %q\n%s", a, usage)
			}
			if src != "" {
				src += " "
			}
			src += a
		}
	}
	if src == "-" {
		b, err := io.ReadAll(io.LimitReader(os.Stdin, 1<<20))
		if err != nil {
			return err
		}
		src = string(b)
	}
	if strings.TrimSpace(src) == "" {
		return errors.New(usage)
	}
	s, err := provider.ReadShared(src)
	if err != nil {
		return err
	}
	over := false
	if into != "" {
		g, err := findGroup(into)
		if err != nil {
			return err
		}
		s.Group.ID, over = g.ID, true
	}
	res, err := provider.ImportShared(s, nil, over)
	if err != nil {
		return err
	}
	verb := "added"
	if res.Replaced {
		verb = "replaced"
	}
	fmt.Println(green.Render("✓"), verb, bold.Render(res.Name), muted.Render("· agents pick it as group/"+res.ID))
	for _, i := range res.Instead {
		fmt.Println(muted.Render("  " + i))
	}
	if len(res.Missing) > 0 {
		fmt.Println(amber.Render("!"), "left out, not in your pica:", strings.Join(res.Missing, ", "))
	}
	if res.Rules > 0 {
		fmt.Println(amber.Render("!"), res.Rules, "rules left out with them")
	}
	if res.Classifier != "" {
		fmt.Println(amber.Render("!"), "classifies with", res.Classifier+": magpie picked it, as you can't ask the one the group names. Change it with pica group set "+res.ID+" classifier=<model>")
	}
	g, err := findGroup(res.ID)
	if err != nil {
		return err
	}
	return showGroup(g)
}
