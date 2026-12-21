package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/yetone/magpie/internal/claudecode"
	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/settings"
)

const claudeCodeUsage = "usage: pica claude-code                  which Claude Code the Claude subscription runs\n" +
	"       pica claude-code runs [N|auto]    the Claude Code processes running for Claude subscriptions, and how many may run at once (auto: what this machine's memory holds)\n" +
	"       pica claude-code screen [pid]     what each hidden Claude Code shows on its screen now, to see where a run is stuck"

// claudeCodeCmd: pica claude-code [runs|screen]. A Claude subscription
// runs the user's installed Claude Code; Pica never installs or updates it.
func claudeCodeCmd(args []string) error {
	if len(args) == 0 {
		return claudeCodeStatus()
	}
	switch args[0] {
	case "runs":
		return claudeCodeRuns(args[1:])
	case "screen":
		return claudeCodeScreen(args[1:])
	case "-h", "--help", "help":
		fmt.Println(claudeCodeUsage)
		return nil
	}
	return fmt.Errorf("pica claude-code: unknown %q\n%s", args[0], claudeCodeUsage)
}

// claudeCodeRuns: pica claude-code runs [N|auto]. Each Claude
// subscription conversation, test and /usage read is a Claude Code process
// of about 100 MiB; a 512 MiB service ran 16 and the kernel killed them
// (#2956). magpie holds them to what the machine's memory holds unless the
// user says how many (claudeRunsMost).
func claudeCodeRuns(args []string) error {
	s := settings.Load()
	switch {
	case len(args) > 1:
		return fmt.Errorf("pica claude-code runs takes one value\n%s", claudeCodeUsage)
	case len(args) == 1 && (args[0] == "-h" || args[0] == "--help"):
		fmt.Println(claudeCodeUsage)
		return nil
	case len(args) == 1:
		n := 0
		if args[0] != "auto" {
			v, err := strconv.Atoi(args[0])
			if err != nil || v < 1 {
				return fmt.Errorf("pica claude-code runs takes a number from 1, or auto, not %q", args[0])
			}
			n = v
		}
		s.ClaudeRunsMost = n
		if err := settings.Save(s); err != nil {
			return err
		}
	}
	auto, why := gateway.ClaudeMemRuns()
	autoSaid := "no bound: this machine's memory isn't known to magpie"
	if auto > 0 {
		autoSaid = why
	}
	switch {
	case s.ClaudeRunsMost > 0:
		fmt.Println(green.Render("●"), s.ClaudeRunsMost, "Claude Code processes may run at once", muted.Render("· your setting"))
		fmt.Println(muted.Render("  auto would be " + autoSaid + " · pica claude-code runs auto"))
	case auto > 0:
		fmt.Println(green.Render("●"), auto, "Claude Code processes may run at once", muted.Render("· "+why))
		fmt.Println(muted.Render("  pica claude-code runs N sets how many"))
	default:
		fmt.Println(green.Render("●"), "any number of Claude Code processes may run", muted.Render("· "+autoSaid))
		fmt.Println(muted.Render("  pica claude-code runs N sets how many"))
	}
	printClaudeRuns()
	return nil
}

// printClaudeRuns lists the Claude Code processes the running magpie has
// for Claude subscriptions (gateway.ClaudeRunsPath), and what they are:
// each conversation on a Claude account, a subagent's too, is answered by
// a real Claude Code with magpie's MCP helper beside it, kept for its next
// turn. A task manager shows them as Claude Code's version and "magpie"
// (@Candydidi3 on X asked why magpie started so many).
func printClaudeRuns() {
	base := claudeCode.gateway()
	runs, err := fetchClaudeRuns(base, "")
	fmt.Println()
	if err != nil {
		fmt.Println(muted.Render("  " + err.Error()))
		return
	}
	n := len(runs.Runs)
	others := max(runs.Live-n, 0)
	head := fmt.Sprintf("%d Claude Code running for Claude subscription conversations", n)
	if n == 0 {
		head = "no Claude Code running for Claude subscription conversations"
	}
	if others > 0 {
		head += fmt.Sprintf(", %d more for a test, warm-up or usage read", others)
	}
	fmt.Println(head)
	now := time.Now()
	for _, r := range runs.Runs {
		fmt.Println(claudeRunLine(r, now))
	}
	for _, l := range []string{
		"Each conversation on a Claude account (each subagent too) is answered by Claude Code, which a task",
		"manager names by its version (2.1.x), with a \"pica claude-mcp-helper\" beside it for your agent's tools.",
		fmt.Sprintf("One whose turn is over is kept up to %s for its next (%d at most), so that turn reads the prompt", runSpan(runs.IdleFor), runs.IdleMost),
		"cache instead of writing it again. magpie ends each by itself; quitting magpie ends them all.",
	} {
		fmt.Println(muted.Render("  " + l))
	}
}

// claudeRunLine is a run's line in the list: its pid, model, what it waits
// for and since when, until when it is kept, its memory and account.
func claudeRunLine(r gateway.ClaudeRun, now time.Time) string {
	state := map[string]string{"answering": "answering", "idle": "kept for its next turn", "tools": "waiting on your agent's tools"}[r.State]
	if state == "" {
		state = r.State
	}
	line := fmt.Sprintf("  pid %-7d %-22s %s %s", r.PID, r.Model, state, runSpan(now.Sub(r.Since)))
	var tail []string
	if r.State != "answering" && !r.Ends.IsZero() && r.Ends.After(now) {
		tail = append(tail, "ends in "+runSpan(r.Ends.Sub(now)))
	}
	if r.RSS > 0 {
		tail = append(tail, bytesSize(uint64(r.RSS)))
	}
	if r.Account != "" {
		tail = append(tail, shownAccount("claude", r.Account))
	}
	if len(tail) > 0 {
		line += muted.Render(" · " + strings.Join(tail, " · "))
	}
	return line
}

// claudeCodeScreen: pica claude-code screen [pid]. The Claude
// subscription's bridge runs Claude Code's interactive mode hidden, in a
// terminal of magpie's (claudetui), and one that seems stuck said nothing
// of where until it ended (FremontDango on Discord, #8075). This prints
// each one's screen as it stands, masked as the logs are; it only reads
// it, nothing is typed.
func claudeCodeScreen(args []string) error {
	pid := 0
	switch {
	case len(args) > 1:
		return fmt.Errorf("pica claude-code screen takes one pid\n%s", claudeCodeUsage)
	case len(args) == 1 && (args[0] == "-h" || args[0] == "--help"):
		fmt.Println(claudeCodeUsage)
		return nil
	case len(args) == 1:
		v, err := strconv.Atoi(args[0])
		if err != nil || v < 1 {
			return fmt.Errorf("pica claude-code screen takes a pid from pica claude-code runs, not %q", args[0])
		}
		pid = v
	}
	base := claudeCode.gateway()
	runs, err := fetchClaudeRuns(base, "?screen=1")
	if err != nil {
		return err
	}
	shown, now := 0, time.Now()
	for _, r := range runs.Runs {
		if pid != 0 && r.PID != pid {
			continue
		}
		if shown > 0 {
			fmt.Println()
		}
		shown++
		fmt.Println(claudeRunLine(r, now))
		switch {
		case len(r.Screen) > 0:
			for _, row := range r.Screen {
				fmt.Println("    " + row)
			}
		case r.ScreenWhy != "":
			fmt.Println(muted.Render("    " + r.ScreenWhy))
		default:
			return fmt.Errorf("the magpie at %s is older than this one and doesn't show Claude Code's screen: update it", base)
		}
	}
	switch {
	case pid != 0 && shown == 0:
		return fmt.Errorf("no Claude Code of magpie's has pid %d: pica claude-code runs lists them", pid)
	case shown == 0:
		fmt.Println(muted.Render("no Claude Code running for Claude subscription conversations"))
	}
	return nil
}

// runSpan says a duration the way the run list does: 45s, 12m, 1h5m.
func runSpan(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", max(int(d/time.Second), 0))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d/time.Minute))
	}
	h, m := int(d/time.Hour), int(d%time.Hour/time.Minute)
	if m == 0 {
		return fmt.Sprintf("%dh", h)
	}
	return fmt.Sprintf("%dh%dm", h, m)
}

// fetchClaudeRuns asks the gateway at base for its Claude Code runs, query
// added to the path ("?screen=1" for their screens). The
// error says why there is no list: nothing answers (no magpie running, so
// no Claude Code of magpie's either), or a magpie too old to tell.
func fetchClaudeRuns(base, query string) (gateway.ClaudeRuns, error) {
	var out gateway.ClaudeRuns
	c := gateway.SelfClient(10 * time.Second)
	res, err := c.Get(base + gateway.ClaudeRunsPath + query)
	if err != nil {
		return out, fmt.Errorf("no magpie answers at %s, so none of its Claude Code is running", base)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	switch {
	case err != nil:
		return out, fmt.Errorf("the list of Claude Code processes from %s was cut off: %v", base, err)
	case res.StatusCode == http.StatusNotFound:
		return out, fmt.Errorf("the magpie at %s is older than this one and doesn't list its Claude Code processes: update it", base)
	case res.StatusCode != http.StatusOK:
		return out, fmt.Errorf("the magpie at %s answered %s: %s", base, res.Status, strings.TrimSpace(string(body)))
	}
	if json.Unmarshal(body, &out) != nil || out.Object != "claude-runs" {
		return out, fmt.Errorf("what %s answered is not a list of Claude Code processes: is it magpie?", base)
	}
	return out, nil
}

// claudeCode is what the command reads of the machine; tests stand in for it.
var claudeCode = struct {
	own     func() string
	runs    func() string // the one the Claude subscription's runs start
	gateway func() string // the running Pica's gateway, asked for its runs
}{
	own:     claudecode.Own,
	runs:    claudecode.ForRuns,
	gateway: gateway.URL,
}

func claudeCodeStatus() error {
	own := claudeCode.own()
	switch {
	case own != "":
		fmt.Println(green.Render("●"), "Claude Code", muted.Render(own), muted.Render("· this machine's own, which the Claude subscription runs"))
	default:
		fmt.Println(amber.Render("○"), "no Claude Code here: a Claude subscription can't be signed in to or answered")
		fmt.Println(muted.Render("  " + claudecode.Hint()))
	}
	return nil
}
