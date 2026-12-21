package cli

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/yetone/magpie/internal/agent"
	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/termsafe"
)

// accountsCmd: `pica accounts [<plugin>] [--json]`, `pica accounts add <plugin>`,
// `pica accounts import <plugin> <file>...`, plugin account switching, plugin
// check-in, and the agy-cli-only switch paths. Built-in official subscription
// accounts are gone; a plugin that reuses a retired built-in's id is still
// reached through `pica accounts <retired-id>`.
func accountsCmd(args []string) error {
	const usage = "usage: pica accounts [<plugin>] [--json] | pica accounts add <plugin> | pica accounts import <plugin> <file>... [--yes] | pica accounts switch|forget <plugin> <email> | pica accounts alias <plugin> <email> [<name>|--clear] | pica accounts checkin [--json] | pica accounts switch-only agy-cli [on|off] | pica accounts auto-switch agy-cli [on|off]"
	agentID := func(s string) (string, error) {
		// A plugin's exact id, magpie id or name wins: a retired built-in id
		// such as zed is now served by a plugin under that same id
		if pp, err := pluginProvider(context.Background(), s); err == nil {
			return provider.PluginID(pp.ID), nil
		}
		switch strings.ToLower(s) {
		case "antigravity", "ag":
			return "antigravity", nil
		}
		return "", fmt.Errorf("%q: only plugins' accounts can be listed and switched — add one: pica plugin login <provider>\n%s", s, usage)
	}
	if len(args) > 1 && args[1] == "alias" {
		// a name of the user's own for an account (#1515): pica's,
		// never written to the vendor's or plugin's sign-in
		if len(args) < 4 {
			return fmt.Errorf("%s", usage)
		}
		if !(len(args) == 5 && args[4] == "--clear") {
			for _, w := range args[4:] {
				if err := notFlag(w, "a name"); err != nil {
					return err
				}
			}
		}
		id, err := agentID(args[2])
		if err != nil {
			return err
		}
		user, err := accountNamed(id, args[3])
		if err != nil {
			return err
		}
		name := strings.Join(args[4:], " ")
		if name == "--clear" {
			name = ""
		}
		if len(args) == 4 {
			// no name: say what it is
			if a := provider.AccountNameOf(id, user); a != "" {
				fmt.Println(a)
			} else if s := provider.SeatNameOf(id, user); s != "" {
				fmt.Println(s, muted.Render("· the key plan this account stands in for; name it: pica accounts alias "+args[2]+" "+args[3]+" <name>"))
			} else {
				fmt.Println(muted.Render(user + " has no name of its own · name it: pica accounts alias " + args[2] + " " + args[3] + " <name>"))
			}
			return nil
		}
		if err := provider.SetAccountName(id, user, name); err != nil {
			return err
		}
		if name = provider.AccountNameOf(id, user); name == "" {
			fmt.Println(green.Render("✓"), user, "no longer has a name of its own")
		} else {
			fmt.Println(green.Render("✓"), user, "is now named", name)
		}
		return nil
	}
	if len(args) > 1 && args[1] == "switch-only" {
		return switchOnlyCmd(args[2:])
	}
	if len(args) > 1 && args[1] == "auto-switch" {
		return autoSwitchCmd(args[2:])
	}
	if len(args) > 1 && args[1] == "import" {
		return importAccounts(args[2:])
	}
	if len(args) > 1 && args[1] == "checkin" {
		return checkinPlugins(len(args) > 2 && args[2] == "--json")
	}
	if len(args) > 1 && args[1] == "add" {
		if len(args) != 3 {
			return fmt.Errorf("%s", usage)
		}
		id, err := agentID(args[2])
		if err != nil {
			return err
		}
		return addAccount(id)
	}
	if len(args) > 1 && (args[1] == "switch" || args[1] == "forget") {
		if len(args) != 4 {
			return fmt.Errorf("%s", usage)
		}
		id, err := agentID(args[2])
		if err != nil {
			return err
		}
		if id == "antigravity" && args[1] == "switch" {
			if id, err = antigravitySwitched(); err != nil {
				return err
			}
		}
		if args[3], err = accountNamed(id, args[3]); err != nil {
			return err
		}
		who := shownAccount(id, args[3]) // by the name the user gave it
		if args[1] == "forget" {
			moved, err := agent.Reseat(func() error { return provider.ForgetLogin(id, args[3]) })
			if err != nil {
				return err
			}
			fmt.Println(green.Render("✓"), "forgot", who)
			printMoved(moved)
			return nil
		}
		if err := provider.SwitchLogin(id, args[3]); err != nil {
			return err
		}
		provider.NoteReordered(id)
		// first now, so first for requests through pica too: Smart
		// would keep them on the account renewing soonest (dugujie62)
		if moved, err := provider.MadeFirst(id); err != nil {
			return err
		} else if moved {
			fmt.Println(muted.Render("routing for " + id + " is now In order, so requests through pica go to " + who + " first"))
		}
		if p, err := provider.Find(id); err == nil && id == provider.PluginID(provider.AgyCLIID) && p.SwitchOnly {
			fmt.Println(green.Render("✓"), "agy is now signed in as", who, muted.Render("· the Antigravity app takes it when it starts again"))
			return nil
		}
		if _, plug := provider.PluginOf(id); plug || id == "gemini" || id == "antigravity" {
			fmt.Println(green.Render("✓"), "pica now uses", who, "for", id)
			if id == provider.PluginID(provider.AgyCLIID) {
				// pica's order only: agy and the app keep their sign-in (#1762)
				fmt.Println(" ", muted.Render("agy and the Antigravity app stay signed in as they are; to switch them too: pica accounts switch-only agy-cli on"))
			}
			if _, agy := provider.PluginOf(provider.PluginID(provider.AgyCLIID)); agy && id == "antigravity" {
				// the withdrawn plugin's accounts: agy's are agy-cli's
				fmt.Println(" ", muted.Render("agy keeps its own account; switch it with: pica accounts switch agy-cli <email>"))
			}
			return nil
		}
		return nil
	}
	which, asJSON := "", false
	for _, a := range args[1:] {
		switch strings.ToLower(a) {
		case "--json":
			asJSON = true
		default:
			id, err := agentID(a)
			if err != nil {
				return err
			}
			which = id
		}
	}
	ls := provider.Logins(which)
	rows := accountRows(ls, time.Now())
	agyLine := agySignInLine(which, rows)
	if asJSON {
		b, _ := json.MarshalIndent(rows, "", "  ")
		fmt.Println(string(b))
		return nil
	}
	if len(ls) == 0 {
		if agyLine != "" {
			fmt.Println(agyLine)
		}
		fmt.Println(muted.Render("no accounts yet ·"), "add one: pica plugin login <provider>")
		return nil
	}
	// an account named by the user, or for the key plan it stands in
	// for, by that name first (#1515)
	who := func(r accountRow) string {
		if r.Alias != "" {
			return r.Alias + " · " + r.User
		}
		return r.User
	}
	width := 0
	for _, r := range rows {
		width = max(width, lipgloss.Width(who(r)))
	}
	now := time.Now() // one instant for every window's reset time
	for _, r := range rows {
		mark := "  "
		switch {
		case r.Active:
			mark = green.Render("● ")
		case r.On:
			mark = muted.Render("○ ")
		}
		plan := ""
		if r.Plan != "" {
			plan = " · " + r.Plan
		}
		line := fmt.Sprintf("%s%-7s %s %s", mark, r.Agent, pad(who(r), width), muted.Render(fmt.Sprintf("%-8s", plan)))
		for _, w := range r.Windows {
			line += "  " + quotaCell(w, now)
		}
		if r.Balance != "" {
			line += "  " + balanceCell(r.Balance, r.Agent, r.User)
		}
		if r.Resets != nil {
			line += "  " + resetsCell(r.Resets, r.Agent, r.User)
		}
		if r.Lapsed != "" {
			line += "  " + muted.Render(r.Lapsed)
		} else if r.Error != "" {
			line += "  " + muted.Render(termsafe.Text(r.Error))
		}
		line += quotaReadingCell(r.AsOf, r.ReadAt, r.Windows)
		// a vendor's or plugin's words (a plan, a window's name or text,
		// a balance) can't drive the terminal; pica's colours stay
		fmt.Println(termsafe.Frame(line))
	}
	if agyLine != "" {
		fmt.Println(agyLine)
	}
	fmt.Println(faint.Render("  ● signed in · ○ takes over when it runs out · sign in through the plugin, or pica plugin login <provider> · switch: pica accounts switch <agent> <email>"))
	return nil
}

// agySignInLine is, for Antigravity's and agy-cli's accounts, the account
// agy and the Antigravity app are really signed in to (agyOn), and rows
// marked as it: pica's list says only what pica last did, and agy can
// have been signed in to another account since, outside pica (#1762).
// The retired built-in's list serves nothing, so none of it is marked
// signed in. "" when there is nothing to say: Only switch agy's sign-in
// off, or the list's first is the one agy is on.
func agySignInLine(which string, rows []accountRow) string {
	agy := provider.PluginID(provider.AgyCLIID)
	retired := false
	if which == "antigravity" {
		id, err := provider.AntigravitySwitchesAs()
		retired = err != nil || id != "antigravity"
	}
	if which != agy && !retired {
		return ""
	}
	on, where, err := agyOn()
	if err != nil {
		return "  " + muted.Render(fmt.Sprintf("pica couldn't read which account agy is signed in to (%s: %v)", where, err))
	}
	first := ""
	for i := range rows {
		email, _, _ := strings.Cut(rows[i].User, " · ")
		if rows[i].Active && first == "" {
			first = rows[i].User
		}
		if on != "" && which == agy {
			rows[i].Active = strings.EqualFold(strings.TrimSpace(email), on)
		} else if retired {
			rows[i].Active = false
		}
	}
	switch {
	case on == "":
		return ""
	case which == agy && first != "" && !strings.EqualFold(first, on):
		return "  " + bold.Render("!") + fmt.Sprintf(" agy and the Antigravity app are signed in to %s (%s), not %s: signed in outside pica", shownAccount(agy, on), where, shownAccount(agy, first))
	case which == agy:
		return ""
	}
	return "  " + muted.Render(fmt.Sprintf("agy and the Antigravity app are signed in to %s (%s) · switch it: pica accounts switch agy-cli <email>", shownAccount(agy, on), where))
}

// antigravitySwitched is the subscription `pica accounts switch
// antigravity` switches (provider.AntigravitySwitchesAs): agy-cli's once
// the built-in is retired, whose list nothing reads (#1762), said so, so
// that an account is looked for, and refused, among agy-cli's.
func antigravitySwitched() (string, error) {
	id, err := provider.AntigravitySwitchesAs()
	if err != nil || id == "antigravity" {
		return id, err
	}
	fmt.Println(muted.Render("Antigravity's accounts are agy-cli's: switching agy's sign-in (pica accounts switch agy-cli <email>)"))
	return id, nil
}

// agyOn is provider.AgyOn; tests stand in for agy's keyring.
var agyOn = provider.AgyOn

// accountRow is one account and its allowance, as `pica accounts` shows it.
type accountRow struct {
	Agent   string      `json:"agent"`
	User    string      `json:"user"`
	Plan    string      `json:"plan,omitempty"`
	Active  bool        `json:"active"` // the agent is signed in to it
	On      bool        `json:"on"`     // in use: the active one, or next in line
	Windows []quotaSpan `json:"windows"`
	Error   string      `json:"error,omitempty"`
	Lapsed  string      `json:"lapsed,omitempty"` // its sign-in has to be made again
	AsOf    *time.Time  `json:"asOf,omitempty"`   // last reading when it couldn't be read now
	ReadAt  *time.Time  `json:"readAt,omitempty"` // when what is shown was read, when known
	// Resets are a Codex account's rate-limit resets, when it holds any.
	Resets *provider.ResetCredits `json:"resets,omitempty"`
	// Balance is what the account holds beside its windows, a ChatGPT
	// account's credits, when the vendor tells it.
	Balance string `json:"balance,omitempty"`
	// Alias is the account's name of the user's own, else Seat: the name
	// of the key plan whose card this account's stands in for (#1515).
	Alias string `json:"alias,omitempty"`
	Seat  string `json:"seat,omitempty"`
}

type quotaSpan = provider.QuotaSpan

// accountRows asks each agent's accounts for their allowance at once; what
// was asked less than a minute ago comes from pica's cache.
func accountRows(ls []provider.Login, now time.Time) []accountRow {
	// the user asking, read even when allowances are read only when asked
	ctx, cancel := context.WithTimeout(provider.Asked(context.Background()), 15*time.Second)
	defer cancel()
	usage := map[string]map[string]provider.SubscriptionQuota{}
	seen := map[string]bool{}
	provider.AskClaudeUsage()
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, l := range ls {
		if seen[l.Agent] {
			continue
		}
		seen[l.Agent] = true
		wg.Add(1)
		go func(agent string) {
			defer wg.Done()
			u := provider.LoginUsageShown(ctx, agent)
			mu.Lock()
			usage[agent] = u
			mu.Unlock()
		}(l.Agent)
	}
	wg.Wait()
	rows := []accountRow{}
	for _, l := range ls {
		r := accountRow{Agent: l.Agent, User: l.User, Plan: l.Plan, Active: l.Active, On: l.On, Windows: []quotaSpan{}, Lapsed: l.Lapsed}
		r.Seat = provider.SeatNameOf(l.Agent, l.User)
		r.Alias = provider.AccountAlias(l.Agent, l.User, r.Seat)
		read := false
		for user, q := range usage[l.Agent] {
			if !strings.EqualFold(user, l.User) {
				continue
			}
			read = true
			// a Claude or Codex account's plan as its reading says, as the
			// GUI names it: Codex's sign-in says the plan it was signed in
			// on, not one upgraded since (CoderMaurice on X); a ChatGPT API
			// account's reading is its Codex twin's, the plan's now too
			// (tmr11235 on X)
			if r.Plan == "" || q.Plan != "" && q.Error == "" && (l.Agent == "claude" || l.Agent == "codex" || l.Agent == provider.ChatGPTAPIID) {
				r.Plan = cmp.Or(q.Plan, r.Plan)
			}
			r.Error, r.Resets, r.AsOf, r.ReadAt, r.Balance = q.Error, q.Resets, q.AsOf, q.ReadAt, q.Balance
			if provider.UsageNotAsked(q) || q.Error == provider.ErrUsageNotOn {
				// agy-cli's or agy-tui's, read when asked: how to ask (agy_asked.go)
				r.Error = provider.UsageUnread(l.Agent)
			}
			// a pool's own windows stand in for the models' drawing on it,
			// as the usage page shows them
			for _, w := range provider.PooledWindows(q.Windows) {
				s := quotaSpan{Name: w.Name, Used: w.Used, Remaining: max(0, 100-w.Used), ResetsAt: w.ResetsAt, NotReadSince: w.NotReadSince, Display: w.Display, Text: w.Text, Pool: w.Pool, Unit: w.Unit, Balance: w.Balance, BalanceText: w.BalanceText}
				if s.ResetsAt == nil && w.ResetSecs > 0 {
					t := now.Add(time.Duration(w.ResetSecs) * time.Second)
					s.ResetsAt = &t
				}
				r.Windows = append(r.Windows, s)
			}
		}
		if !read {
			// no reading, as no one is asked for: say why (#1762)
			r.Error = provider.UsageUnread(l.Agent)
		}
		rows = append(rows, r)
	}
	return rows
}

// quotaCell is one window in a line as of now: "5h 42% ↻2h13m 14:13".
func quotaCell(w quotaSpan, now time.Time) string {
	name := strings.NewReplacer(" hours", "h", " hour", "h", " days", "d", " day", "d", " · ", " ").Replace(w.Name)
	if w.Unlimited {
		// no cap is not 0% of one: a remote pica's gateway key held to
		// no limit (#1547) read "Limit 0%"
		return name + " unlimited"
	}
	if w.NotReadSince != nil {
		// started again since the reading kept for it: unknown, not 0%
		// (plugins#1923)
		return name + " " + muted.Render("reset "+w.NotReadSince.Local().Format("Jan 2 15:04")+", not read since")
	}
	cell := fmt.Sprintf("%s %.0f%%", name, w.Used)
	if w.Balance != nil {
		// a wallet tells what is left, never a share (#3950)
		cell = name + " " + provider.WalletText(*w.Balance, w.Unit, w.BalanceText)
	} else if w.Text {
		// a row of text alone has no share to tell
		cell = name + " " + w.Display
	} else if c := (provider.QuotaWindow{Display: w.Display, Amount: w.Amount, Limit: w.Limit, Unit: w.Unit}).Count(false); c != "" {
		// the window's own count, as the card says it: a ChatGPT seat's
		// spend limit "12.34 / 100 USD" (#8431)
		cell += " (" + c + ")"
	}
	if w.ResetsAt != nil {
		if !w.ResetsAt.After(now) {
			cell += muted.Render(" · reset time passed " + w.ResetsAt.Local().Format("Jan 2 15:04"))
		} else {
			cell += muted.Render(" ↻" + untilShort(w.ResetsAt.Sub(now)) + " " + provider.ResetClock(*w.ResetsAt, now))
		}
	}
	return cell
}

// quotaReadingCell says when a line was read: "as of … (cached)" for a
// reading kept in place of one that failed, "read 12m ago" for one a
// cache handed back (a Claude account's waits for Claude Code to tell it
// again), nothing for one just read.
func quotaReadingCell(at, readAt *time.Time, ws []quotaSpan) string {
	if at == nil {
		if readAt != nil && time.Since(*readAt) >= 2*time.Minute {
			return "  " + muted.Render("read "+ago(*readAt))
		}
		return ""
	}
	cell := "  " + muted.Render("as of "+at.Local().Format("Jan 2 15:04")+" (cached)")
	if slices.ContainsFunc(ws, func(w quotaSpan) bool {
		return w.NotReadSince != nil || w.ResetsAt != nil && !w.ResetsAt.After(time.Now())
	}) {
		cell += muted.Render(" · expired window; current allowance unknown")
	}
	return cell
}

// untilShort is a time left as "45m", "2h13m" or "3d4h".
func untilShort(d time.Duration) string {
	switch {
	case d <= 0:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh%dm", int(d.Hours()), int(d.Minutes())%60)
	}
	return fmt.Sprintf("%dd%dh", int(d.Hours())/24, int(d.Hours())%24)
}

// signInRisks are what is said before a sign-in to a subscription whose
// vendor may suspend an account used from another agent, as the window's
// risk step says it.
var signInRisks = map[string]string{"antigravity": provider.AntigravityRisk, "agy-cli": provider.AntigravityRisk, "agy-tui": provider.AntigravityRisk,
	"claude": provider.ClaudeRisk, "workbuddy": provider.WorkBuddyRisk, "workbuddy-ai": provider.WorkBuddyRisk}

// askRisk says id's risk, if it has one, and asks before signing in: pica's
// own for a subscription it warns about, else the one a plugin's package
// declares for its provider (provider.PluginSignInRisk, #9171), which can
// add a warning but never take pica's away.
func askRisk(id string) error {
	risk := signInRisks[id]
	if risk == "" {
		risk = provider.PluginSignInRisk(id)
	}
	if risk == "" {
		return nil
	}
	fmt.Println(bold.Render("!"), risk)
	fmt.Print("Sign in anyway? [y/N] ")
	var yes string
	fmt.Scanln(&yes)
	if !strings.EqualFold(strings.TrimSpace(yes), "y") && !strings.EqualFold(strings.TrimSpace(yes), "yes") {
		return fmt.Errorf("sign-in canceled")
	}
	return nil
}

// agyTUI adds agy-tui's plugin and signs in to it; tests stand in for it.
var agyTUI = struct {
	installed func() bool
	add       func(ctx context.Context) error
	login     func(ctx context.Context, id, method string) error
}{
	installed: func() bool {
		for _, e := range plugin.Load().Plugins {
			if plugin.Name(e.Spec) == provider.AgyTUIPackage {
				return true
			}
		}
		return false
	},
	add: func(ctx context.Context) error {
		if !plugin.HasBun() {
			fmt.Println(muted.Render("Downloading Bun " + plugin.BunInUse() + ", which plugins run on…"))
		}
		if _, err := provider.AddPlugin(ctx, provider.AgyTUIPackage); err != nil {
			return err
		}
		provider.HandOver(ctx, false)
		return nil
	},
	login: pluginLogin,
}

// addAntigravity signs in to Antigravity through agy-tui's plugin, the
// only one pica suggests for it now that the built-in and the plugin
// before are withdrawn and agy-cli isn't on npm (the owner, 12-11: 只建议
// 用 agy-tui), adding the plugin first when it isn't here (#7828: the
// account card sent a personal Google account here, and the sign-in looked
// for a plugin of the old id). agy-cli's accounts are left as they are.
func addAntigravity(ctx context.Context) error {
	if !agyTUI.installed() {
		fmt.Println(muted.Render("Adding " + provider.AgyTUIPackage + ", which Antigravity is signed in to through…"))
		if err := agyTUI.add(ctx); err != nil {
			return fmt.Errorf("adding %s: %w", provider.AgyTUIPackage, err)
		}
	}
	return agyTUI.login(ctx, provider.AgyTUIID, "")
}

// addAccount signs in to a plugin's subscription. The built-in official
// subscription sign-ins are gone, even for a plugin that reuses a retired
// built-in id; `pica plugin login` is the only sign-in path.
func addAccount(agentID string) error {
	if err := askRisk(agentID); err != nil {
		return err
	}
	if agentID == "antigravity" {
		return addAntigravity(context.Background())
	}
	if _, plug := provider.PluginOf(agentID); plug {
		return pluginLogin(context.Background(), agentID, "")
	}
	return fmt.Errorf("%q has no built-in sign-in; add the plugin and sign in with pica plugin login <provider>", agentID)
}

// importUsage is how `pica accounts import` is run.
const importUsage = "usage: pica accounts import <plugin> <file>... [--yes]"

// importAccounts brings in account files through a plugin's auth.import hook.
// Only the plugin's own importer reads the files, so no built-in vendor logic
// is restored. --yes agrees to what the plugin says it will do with them.
func importAccounts(args []string) error {
	yes := false
	var rest []string
	for _, a := range args {
		switch a {
		case "--yes", "-y":
			yes = true
		default:
			rest = append(rest, a)
		}
	}
	if len(rest) < 2 {
		return fmt.Errorf("%s", importUsage)
	}
	pp, err := pluginProvider(context.Background(), rest[0])
	if err != nil {
		return err
	}
	id := provider.PluginID(pp.ID)
	if !provider.PluginImportable(id) {
		return fmt.Errorf("%q: no plugin import for that provider; sign in with pica plugin login %s\n%s", rest[0], rest[0], importUsage)
	}
	paths := rest[1:]
	files := make([]string, len(paths))
	for i, path := range paths {
		st, err := os.Stat(path)
		if err != nil {
			return err
		}
		if st.Size() > 4<<20 {
			return fmt.Errorf("%s is too big to be an export", path)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files[i] = string(b)
	}
	if pp, ok := provider.PluginOf(id); ok && pp.ImportFrom != "" {
		fmt.Println(bold.Render("!"), pp.ImportFrom)
	}
	if !yes {
		fmt.Print("Import? [y/N] ")
		var answer string
		fmt.Scanln(&answer)
		if a := strings.ToLower(strings.TrimSpace(answer)); a != "y" && a != "yes" {
			return fmt.Errorf("import canceled")
		}
	}
	ctx, stop := interruptContext()
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	res, err := provider.ImportPluginFiles(ctx, id, files)
	if err != nil {
		if len(paths) == 1 {
			return fmt.Errorf("%s: %w", paths[0], err)
		}
		return err
	}
	took := 0
	for _, r := range res {
		who := shownAccount(id, r.User)
		if r.File > 0 && r.File <= len(paths) {
			who = paths[r.File-1]
		}
		switch r.Status {
		case "added":
			took++
			plan := ""
			if r.Plan != "" {
				plan = " · " + r.Plan
			}
			fmt.Println(green.Render("✓"), "added", who+plan)
		case "updated":
			took++
			fmt.Println(green.Render("✓"), who, muted.Render("· in pica already, now with this sign-in"))
		case "exists":
			took++
			why := "in pica already with this sign-in, left as it is"
			if r.Error != "" {
				why = r.Error
			}
			fmt.Println(muted.Render("="), who, muted.Render("· "+why))
		default:
			fmt.Println(bold.Render("✗"), who+":", termsafe.Text(r.Error))
		}
	}
	if took == 0 {
		return fmt.Errorf("nothing imported")
	}
	fmt.Println(faint.Render("  see them: pica accounts " + id))
	return nil
}

// checkinPlugins runs the check-ins declared by installed plugins and reports
// how each account stands. Settings can run them daily as well.
func checkinPlugins(asJSON bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	// what the user left out of Check in all stays out (#9907)
	rs := checkinAll(provider.ForCheckinAll(ctx))
	if rs == nil {
		rs = []provider.WorkBuddyCheckin{}
	}
	if asJSON {
		b, _ := json.MarshalIndent(rs, "", "  ")
		fmt.Println(string(b))
	}
	failed := 0
	for _, r := range rs {
		if r.Outcome == provider.CheckinFailed {
			failed++
		}
		if asJSON {
			continue
		}
		if r.Name != "" {
			r.User = r.Name + " (" + r.User + ")" // by the name the user gave it
		}
		if r.Vendor != "" {
			r.User = strings.TrimSpace(r.Vendor + " " + r.User)
		}
		// an answer that may be the vendor's day before: asked again
		// later (#3326)
		later := ""
		if r.Again {
			later = " · pica asks again later"
			if r.Outcome == provider.CheckinDone {
				fmt.Println(muted.Render("·"), r.User, muted.Render("says already checked in · its day may not have turned"+later))
				continue
			}
		}
		switch r.Outcome {
		case provider.CheckinClaimed, provider.CheckinDone:
			line := fmt.Sprint(green.Render("✓"), " ", r.User, " checked in today")
			if r.Credit > 0 {
				line += fmt.Sprintf(" +%g", r.Credit)
			}
			if r.Streak > 0 {
				line += muted.Render(fmt.Sprintf(" · a %d-day streak", r.Streak))
			}
			if r.Outcome == provider.CheckinDone || !r.Asked {
				line += muted.Render(" · already")
			}
			fmt.Println(line)
		// why, in the vendor's or plugin's words, beside the label: a bare
		// "no check-in event now" left the user guessing (plugins#304)
		case provider.CheckinIneligible:
			fmt.Println(muted.Render("·"), r.User, muted.Render("not eligible for the check-in"+checkinWhy(r.Msg)+later))
		case provider.CheckinInactive:
			fmt.Println(muted.Render("·"), r.User, muted.Render("no check-in event now"+checkinWhy(r.Msg)+later))
		case provider.CheckinCaptcha:
			fmt.Println(muted.Render("·"), r.User, muted.Render(captchaWords(r)))
		case provider.CheckinActionRequired:
			// something to claim only the user can finish on the vendor's
			// page; what and where in the plugin's words (#9960)
			fmt.Println(muted.Render("·"), r.User, muted.Render("needs your action"+checkinWhy(r.Msg)))
		case provider.CheckinOwnApp:
			name := r.Vendor
			if r.By == "" {
				name = "plugin"
			}
			fmt.Println(muted.Render("·"), r.User, muted.Render(name+" only gives check-in credits in its own app"))
		default:
			fmt.Println(muted.Render("✗"), r.User, muted.Render(termsafe.Text(r.Msg)))
		}
	}
	if !asJSON && len(rs) == 0 {
		fmt.Println(muted.Render("no plugin accounts provide a daily check-in"))
	}
	if failed > 0 {
		return fmt.Errorf("%d of %d accounts couldn't check in", failed, len(rs))
	}
	return nil
}

// checkinAll checks in every account with a plugin-provided daily check-in;
// a test's seam.
var checkinAll = func(ctx context.Context) []provider.WorkBuddyCheckin {
	return provider.CheckInPlugins(ctx)
}

// captchaWords is a captcha the vendor asks for. A plugin's message says
// where to answer it and stands for "in its own app" (plugins#2220:
// raccoon names its client, its web page and the day's deadline); a
// relay's is the site's refusal and follows the sentence.
func captchaWords(r provider.WorkBuddyCheckin) string {
	where := ": check in in its own app"
	if strings.HasPrefix(r.By, "plugin:") && checkinWhy(r.Msg) != "" {
		where = ""
	}
	return "asks for a captcha" + where + checkinWhy(r.Msg)
}

// checkinWhy is why a check-in had nothing to claim, in the vendor's or
// plugin's own words, set after its label (plugins#304); empty without.
func checkinWhy(msg string) string {
	if msg = strings.TrimSpace(termsafe.Text(msg)); msg != "" {
		return " · " + msg
	}
	return ""
}

// accountNamed is the saved account of agent that user names: its name as
// pica lists it ("a@b.com · Team"), the email alone when only one of the
// agent's accounts has it, or the name the user gave it (alias), when that
// is one account's and no other's email (provider.AccountByName).
func accountNamed(agent, user string) (string, error) {
	user = strings.TrimSpace(user)
	ls := provider.Logins(agent)
	users := make([]string, 0, len(ls))
	for _, l := range ls {
		users = append(users, l.User)
	}
	if u, err := provider.AccountByName(agent, users, user); err != nil || u != "" {
		return u, err
	}
	var names, same []string
	for _, l := range ls {
		if strings.EqualFold(l.User, user) {
			return l.User, nil
		}
		names = append(names, l.User)
		if email, _, _ := strings.Cut(l.User, " · "); strings.EqualFold(strings.TrimSpace(email), user) {
			same = append(same, l.User)
		}
	}
	switch {
	case len(same) == 1:
		return same[0], nil
	case len(same) > 1:
		return "", fmt.Errorf("%s has %d accounts of %s: %q — name one in full", agent, len(same), user, same)
	case len(names) == 0:
		return "", fmt.Errorf("no saved %s accounts · sign in through the plugin: pica plugin login %s", agent, agent)
	}
	return "", fmt.Errorf("no saved %s account %q · its accounts: %q", agent, user, names)
}

// shownAccount is the account user of id (an agent's or a provider's) as
// a message names it: by the name the user gave it, the account itself
// beside it, as a command takes either ("work (a@b.com)"); user alone
// when it has none (quentin_hsu on X).
func shownAccount(id, user string) string {
	if n := provider.AccountLabelOf(id, user); n != "" && n != user {
		return n + " (" + user + ")"
	}
	return user
}

// switchOnlyCmd is `pica accounts switch-only agy-cli [on|off]`: picking an
// Antigravity CLI account can also sign agy and the Antigravity app in to it.
// Built-in Claude and Codex account switching is gone; only the agy-cli
// plugin switch remains. With no on or off it says which it is.
func switchOnlyCmd(args []string) error {
	const usage = "usage: pica accounts switch-only agy-cli [on|off]"
	if len(args) < 1 || len(args) > 2 || strings.ToLower(args[0]) != provider.AgyCLIID {
		return fmt.Errorf("%s", usage)
	}
	if len(args) == 1 {
		if provider.SwitchOnly(provider.AgyCLIID) {
			fmt.Println("on · picking an Antigravity CLI account signs agy and the Antigravity app in to it; pica serves no requests on these accounts")
		} else {
			fmt.Println("off · pica serves requests on the Antigravity CLI accounts that are on; agy keeps the account it signed in to")
		}
		return nil
	}
	var on bool
	switch strings.ToLower(args[1]) {
	case "on":
		on = true
	case "off":
	default:
		return fmt.Errorf("%s", usage)
	}
	if err := provider.SetSwitchOnly(provider.AgyCLIID, on); err != nil {
		return err
	}
	agent.SyncCatalog()
	if on {
		fmt.Println(green.Render("✓"), "picking an Antigravity CLI account (pica accounts switch agy-cli <email>) now signs agy and the Antigravity app in to it, once both have quit; pica serves no requests on these accounts. To have pica switch when one runs low: pica accounts auto-switch agy-cli on")
	} else {
		fmt.Println(green.Render("✓"), "pica serves requests on the Antigravity CLI accounts that are on again; agy stays on the account it is signed in to")
	}
	return nil
}

// autoSwitchCmd is `pica accounts auto-switch agy-cli [on|off]`: with the
// agy-cli switch on, pica signs agy in to the next account with room when
// the one it is on runs low. It is off by default (#1908).
func autoSwitchCmd(args []string) error {
	const usage = "usage: pica accounts auto-switch agy-cli [on|off]"
	if len(args) < 1 || len(args) > 2 || strings.ToLower(args[0]) != provider.AgyCLIID {
		return fmt.Errorf("%s", usage)
	}
	if len(args) == 1 {
		p, err := provider.Find(provider.AgyCLIID)
		if err != nil {
			return err
		}
		if p.AutoSwitchOn() && p.SwitchOnly {
			fmt.Println("on · when the account agy is on runs low, pica signs agy in to the next account with room, once agy and the Antigravity app have quit")
		} else {
			fmt.Println("off · agy's account changes only when you pick one (pica accounts switch agy-cli <email>)")
		}
		return nil
	}
	var on bool
	switch strings.ToLower(args[1]) {
	case "on":
		on = true
	case "off":
	default:
		return fmt.Errorf("%s", usage)
	}
	if err := provider.SetAutoSwitch(provider.AgyCLIID, on); err != nil {
		return err
	}
	if on {
		fmt.Println(green.Render("✓"), "when the account agy is on runs low, pica signs agy in to the next Antigravity CLI account with room; while agy or the Antigravity app runs, it waits until they have quit")
	} else {
		fmt.Println(green.Render("✓"), "agy's account changes only when you pick one (pica accounts switch agy-cli <email>)")
	}
	return nil
}
