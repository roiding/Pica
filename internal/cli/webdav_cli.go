package cli

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/yetone/magpie/internal/davsync"
	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/settings"
)

// 坚果云 WebDAV sync from the terminal: what Settings › Sync does, through
// the same davsync.Configure, Now, Off and Dismiss.

const webdavUsage = `usage:
  pica webdav                           whether sync is on, where to, and how the last sync went
  pica webdav on [user=…] [agents=no] [library=no]
                                          keep providers, settings, profiles, agents' models and the library
                                          the same on every computer through 坚果云 WebDAV (a folder named
                                          magpie is made in it), and sync at once; asks for the password
                                          (with a user) and the passphrase
  pica webdav set k=v…                  change it: user, providers, settings, profiles, agents,
                                          library, skills, mcp, usage, sign-ins, agent-settings,
                                          provider-settings-here (yes|no); password= and passphrase= ask for a new one
  pica webdav now                       sync now (the gateway also syncs by itself while it runs: see auto)
  pica webdav preview                   what syncing now would change, here and on the server; nothing is changed
  pica webdav undo-sync [anyway]        put back what the last sync brought in, on this computer only
  pica webdav auto off|3|15|30|60       how often the gateway syncs by itself, in minutes; off: only when asked
  pica webdav follow on|off             on: this computer takes the server's setup on every sync and sends
                                          none of its own; a change made here is replaced, a copy kept in the
                                          sync folder. off: both ways, as before
  pica webdav restore                   make this computer's setup the server's; what is here is kept first
  pica webdav undo                      put back what the last restore replaced
  pica webdav upload                    put this computer's setup over a server file that isn't a backup
                                          (empty, cut short, another app's); the server's is kept first
  pica webdav dismiss                   clear what the last sync said it replaced
  pica webdav take <computer>           take the sign-ins another computer keeps on the server (sign-ins-park);
                                          that computer lets go of them at its next sync, so take them only from
                                          one that is gone or no longer used
  pica webdav off                       turn it off; the file on the server stays

  passphrase  the same on every computer: the file is sealed with it on this one, and the server only
              ever sees it sealed. Keep it: without it the file can't be opened. Never the password:
              the server is sent that
  password    asked for, unechoed, never given on the command line, as the passphrase isn't. The one saved
              is only sent to the server and user it was given for: change either and it is asked for
              again; user= alone for a server that asks for no sign-in. An app password where the server
              has them
  keys        accepted for older scripts; every sync carries API keys
  providers, settings, profiles, agents, library
              no: that part stays as it is on each computer, never brought in nor sent up; e.g.
              providers=no settings=no profiles=no agents=no syncs only the library
  skills, mcp no: the library's skills or MCP servers stay as they are on this computer, and the
              server's go on as they were for the others (a Linux and a Windows computer, each with
              servers of its own)
  usage       yes: this computer's usage goes up too, a file a day, sealed, and the Usage page counts
              the other computers' that share theirs, each named
  sign-ins    accepted for older scripts; sign-ins always go, sealed with the
              passphrase, so a computer that syncs is signed in without signing in again.
              Anyone with the passphrase and the server's file can use those accounts. An account
              used on two computers may be signed out on one when the other renews it
  sign-ins-except
              accepted for older scripts; sign-ins always go, so no subscription is left out
  sign-ins-park
              yes: the sign-ins that can't be copied (a plugin whose token changes each time it is
              renewed) are kept on the server for this computer alone. Another computer is offered
              them and takes them only when asked (take); this computer lets go of them at its next
              sync. Off unless set, and set on each computer
  agent-settings
              yes: the agents' own settings go too: Claude Code's settings.json, Codex's config.toml
              and Pi's settings.json, key by key. Never a key, token or account, magpie's own entries,
              the models or the Library's; each computer keeps what it has, a file copied aside before
              it is written. Off unless set, and set on each computer
  provider-settings-here
              yes: only the providers' list and their keys sync; each provider's settings (models,
              routing, limits, headers, proxy, prices, on or off) stay on this computer. A key's URLs
              go with it. A provider new here comes with the settings it was made with. Off unless
              set, and set on each computer
  first sync  on a computer that had its own setup, each part that differs becomes the server's; what
              was here is kept in the sync folder beside magpie's files, and pica webdav says so
  legacy      an old S3, Azure Blob, Google Drive, GitHub or other WebDAV setup is kept in
              sync.json but no longer syncs: set it up again with pica webdav on

  Piped in, the password (when asked) is the first line of stdin and the passphrase the next.
  e.g. pica webdav on user=me@example.com
       pica webdav set agents=no library=no
`

// syncKind is pica webdav's server.
type syncKind struct {
	name, cmd, usage string
}

var webdavKind = syncKind{"Nutstore", "webdav", webdavUsage}

func (k syncKind) turnOn() string {
	return "pica webdav on [user=…] turns it on"
}

// webdavCmd is pica webdav ….
func webdavCmd(args []string) error { return syncCmd(webdavKind, args) }

func syncCmd(k syncKind, args []string) error {
	if len(args) == 0 || args[0] == "show" {
		return syncShow(k)
	}
	switch args[0] {
	case "on":
		return syncSet(k, args[1:], true)
	case "set":
		return syncSet(k, args[1:], false)
	case "now":
		return syncNow(k)
	case "auto":
		if len(args) != 2 {
			return fmt.Errorf("magpie %s auto off|3|15|30|60", k.cmd)
		}
		m := davsync.Manual
		if args[1] != "off" {
			if _, err := fmt.Sscan(args[1], &m); err != nil {
				return fmt.Errorf("magpie %s auto off|3|15|30|60, not %q", k.cmd, args[1])
			}
		}
		if err := davsync.SetAuto(m); err != nil {
			return err
		}
		return syncShow(k)
	case "follow":
		if len(args) != 2 || args[1] != "on" && args[1] != "off" {
			return fmt.Errorf("magpie %s follow on|off", k.cmd)
		}
		if err := davsync.SetFollowServer(args[1] == "on"); err != nil {
			if errors.Is(err, davsync.ErrOff) {
				return fmt.Errorf("%s sync is off: %s", k.name, k.turnOn())
			}
			return err
		}
		return syncShow(k)
	case "restore", "undo":
		if _, ok := davsync.Load(); !ok {
			return fmt.Errorf("%s sync is off: %s", k.name, k.turnOn())
		}
		var parts []string
		var err error
		if args[0] == "restore" {
			parts, err = davsync.Restore(context.Background())
		} else {
			parts, err = davsync.Undo()
		}
		if err != nil {
			return err
		}
		if len(parts) == 0 {
			fmt.Println("nothing differed: nothing was replaced")
		} else if args[0] == "restore" {
			fmt.Printf("restored from the server: %s; what was here is kept, and magpie %s undo puts it back\n", strings.Join(parts, ", "), k.cmd)
		} else {
			fmt.Printf("put back: %s\n", strings.Join(parts, ", "))
		}
		return nil
	case "preview":
		if _, ok := davsync.Load(); !ok {
			return fmt.Errorf("%s sync is off: %s", k.name, k.turnOn())
		}
		p, err := davsync.Preview(context.Background())
		if err != nil {
			return err
		}
		printPlan(p, k)
		return nil
	case "undo-sync":
		if _, ok := davsync.Load(); !ok {
			return fmt.Errorf("%s sync is off: %s", k.name, k.turnOn())
		}
		force := len(args) == 2 && args[1] == "anyway"
		if len(args) > 2 || len(args) == 2 && !force {
			return fmt.Errorf("magpie %s undo-sync [anyway]", k.cmd)
		}
		parts, err := davsync.UndoSync(force)
		var since *davsync.ChangedSince
		if errors.As(err, &since) {
			return fmt.Errorf("%s changed here since that sync: magpie %s undo-sync anyway puts back what was there before it, a copy of now kept first", partNames(since.Parts), k.cmd)
		}
		if err != nil {
			return err
		}
		fmt.Printf("put back as before the last sync, on this computer only: %s\n", partNames(parts))
		return nil
	case "upload":
		if _, ok := davsync.Load(); !ok {
			return fmt.Errorf("%s sync is off: %s", k.name, k.turnOn())
		}
		if err := davsync.Upload(context.Background()); err != nil {
			return err
		}
		fmt.Println("this computer's setup is on the server now; what was there is kept in the sync folder")
		return nil
	case "dismiss":
		if err := davsync.Dismiss(); err != nil {
			return err
		}
		return syncShow(k)
	case "take": // the sign-ins another computer keeps on the server (plugins#2476)
		if len(args) != 2 {
			return fmt.Errorf("magpie %s take <computer>: the computer's id, or its name, as magpie %s shows", k.cmd, k.cmd)
		}
		if _, ok := davsync.Load(); !ok {
			return fmt.Errorf("%s sync is off: %s", k.name, k.turnOn())
		}
		id := args[1]
		var named []string
		for _, p := range davsync.Status().Parked {
			if p.Computer == id {
				named = []string{id}
				break
			}
			if strings.EqualFold(p.Name, id) {
				named = append(named, p.Computer)
			}
		}
		switch len(named) {
		case 0:
			return fmt.Errorf("no sign-ins are kept on the server for %q: magpie %s shows the ones that are", id, k.cmd)
		case 1:
			id = named[0]
		default:
			return fmt.Errorf("more than one computer is named %q: give its id (%s)", id, strings.Join(named, ", "))
		}
		res, err := davsync.TakeParked(context.Background(), id)
		if err != nil {
			return err
		}
		fmt.Printf("signed in here: %d added, %d renewed, %d kept as they were\n", res.Added, res.Updated, res.Kept)
		return syncShow(k)
	case "off":
		if err := davsync.Off(); err != nil {
			return err
		}
		fmt.Println("坚果云 WebDAV sync is off; the file on the server stays")
		return nil
	case "help", "-h", "--help":
		fmt.Print(k.usage)
		return nil
	}
	return fmt.Errorf("unknown %s command %q\n\n%s", k.cmd, args[0], k.usage)
}

// syncSet turns sync on (on), or changes it (set): what is not given
// stays as it was. On, with the other kind on, it moves there (to the
// server of its kind kept from before, when nothing else is given), keeping
// the passphrase and what is synced.
func syncSet(k syncKind, args []string, on bool) error {
	c, was := davsync.Load()
	if !was {
		if !on {
			return fmt.Errorf("%s sync is off: %s", k.name, k.turnOn())
		}
		c = davsync.Config{Keys: true, Agents: true}
	}
	askPass, askPhrase := false, c.Passphrase == ""
	const secretName = "password"
	c.URL = "https://dav.jianguoyun.com/dav/"
	for _, a := range args {
		key, v, _ := strings.Cut(a, "=")
		switch {
		case key == "address":
			return fmt.Errorf("the address is fixed to 坚果云 WebDAV; %q is no longer accepted", v)
		case key == "user":
			c.User = v
		case key == secretName, key == "passphrase": // not in the shell's history, nor in ps
			if v != "" {
				return fmt.Errorf("the %s is asked for, not given: %s= alone", key, key)
			}
			if key == secretName {
				askPass = true
			} else {
				askPhrase = true
			}
		case key == "keys", key == "agents", key == "library", key == "usage", key == "sign-ins", key == "sign-ins-park",
			key == "providers", key == "settings", key == "profiles", key == "", key == "provider-settings-here", key == "agent-settings",
			key == "skills", key == "mcp":
			if v != "yes" && v != "no" {
				return fmt.Errorf("%s=yes|no, not %q", key, v)
			}
			yes := v == "yes"
			switch key {
			case "keys":
				// old scripts: every sync carries keys
			case "agents":
				c.Agents = yes
			case "path-style":
				c.PathStyle = yes
			case "usage":
				c.Usage = yes
			case "sign-ins":
				// old scripts: every sync carries sign-ins
			case "sign-ins-park":
				c.SignInsPark = yes
			case "agent-settings":
				c.AgentFiles = yes
			case "provider-settings-here":
				c.ProviderSettingsHere = yes
			case "providers":
				c.Providers = &yes
			case "settings":
				c.Settings = &yes
			case "profiles":
				c.Profiles = &yes
			case "skills":
				c.Skills = &yes
			case "mcp":
				c.MCP = &yes
			default:
				c.Library = &yes
			}
		default:
			return fmt.Errorf("unknown field %q (user, password, passphrase, providers, settings, profiles, keys, agents, library, skills, mcp, usage, sign-ins, sign-ins-park, agent-settings, provider-settings-here)", key)
		}
	}
	if err := davsync.Check(c); err != nil {
		return err
	}
	// the password saved goes only to the server and user it was given
	// for: Configure keeps it there, and says when one has to be typed
	c.Password = ""
	if kept, needed := davsync.SavedPassword(c); needed || c.User != "" && !kept {
		askPass = true
	}
	var err error
	if askPass {
		prompt := "Password for " + host(c.URL) + ": "
		if c.Password, err = secret(secretName, prompt, false); err != nil {
			return err
		}
	}
	if askPhrase {
		if c.Passphrase, err = passphrase("Passphrase (the same on every computer): ", true); err != nil {
			return err
		}
	}
	if err := davsync.Configure(c); err != nil {
		return err
	}
	// and sync at once, so a wrong address or password shows now
	if err := syncNow(k); err != nil {
		fmt.Fprintln(os.Stderr, muted.Render(fmt.Sprintf("It is on: magpie %s set k=v… changes it, magpie %s off turns it off.", k.cmd, k.cmd)))
		return err
	}
	return nil
}

func syncNow(k syncKind) error {
	if _, ok := davsync.Load(); !ok {
		return fmt.Errorf("%s sync is off: %s", k.name, k.turnOn())
	}
	// no time limit: davsync ends a request that stops moving (#657)
	if err := davsync.SyncNow(context.Background()); err != nil {
		return fmt.Errorf("couldn't sync: %w", err)
	}
	return syncShow(k)
}

func host(address string) string {
	if u, err := url.Parse(address); err == nil && u.Host != "" {
		return u.Host
	}
	return address
}

// syncShow is sync as Settings shows it, whichever kind is on: never the
// secrets.
func syncShow(k syncKind) error {
	v := davsync.Status()
	if !v.On {
		fmt.Println(k.name + " sync is off")
		fmt.Println(muted.Render("pica webdav on keeps providers, settings, profiles, agents' models and the library the same on every computer through 坚果云 WebDAV (pica webdav help)"))
		return nil
	}
	cmd := v.Kind
	var who []string
	if v.User != "" {
		who = append(who, v.User)
	}
	if v.PasswordSet {
		who = append(who, "password saved")
	}
	fmt.Println(bold.Render("坚果云 WebDAV sync"), v.URL, muted.Render(strings.Join(who, " · ")))

	var what []string
	if v.Providers && v.Keys {
		what = append(what, "providers with their API keys")
	} else if v.Providers {
		what = append(what, "providers without their API keys")
	}
	if v.Settings {
		what = append(what, "settings")
	}
	if v.Profiles {
		what = append(what, "profiles")
	}
	if v.Agents {
		what = append(what, "agents' models")
	}
	if v.Library {
		switch {
		case !v.Skills && !v.MCP:
			what = append(what, "library without its skills and MCP servers")
		case !v.Skills:
			what = append(what, "library without its skills")
		case !v.MCP:
			what = append(what, "library without its MCP servers")
		default:
			what = append(what, "library")
		}
	}
	if v.Usage {
		what = append(what, "usage")
	}
	if v.SignIns {
		what = append(what, "sign-ins")
		if v.SignInsPark {
			what[len(what)-1] += ", and the ones that can't be copied kept on the server for this computer"
		}
	}
	if v.AgentFiles {
		what = append(what, "agent settings")
	}
	fmt.Println("  syncs", strings.Join(what, ", "))
	if v.Providers && v.ProviderSettingsHere {
		fmt.Println(muted.Render("  only the providers' list and keys sync; their settings stay on this computer (provider-settings-here=no syncs them)"))
	}
	if left := leftOut(v); len(left) > 0 {
		fmt.Println(muted.Render("  stays as it is on each computer: " + strings.Join(left, ", ")))
	}
	if o := v.Other; o != nil {
		fmt.Println(muted.Render("  Old " + o.Kind + " " + o.URL + " settings are kept, not synced to: reconfigure 坚果云 WebDAV to use sync again"))
	}

	switch {
	case v.Error != "":
		fmt.Println("  couldn't sync:", v.Error)
	case v.Last.IsZero():
		fmt.Println("  " + muted.Render("not synced yet"))
	default:
		fmt.Println(" ", green.Render("✓"), "synced", syncWhen(v.Last))
	}
	if v.UsageError != "" {
		fmt.Println("  couldn't share usage:", v.UsageError)
	}
	if len(v.SignIn) > 0 {
		fmt.Println("  synced settings use these, not signed in on this computer (sync carries settings, not sign-ins, unless sign-ins=yes; to use one here: pica accounts add <id>):", strings.Join(v.SignIn, ", "))
	}
	if len(v.SignInsStay) > 0 {
		fmt.Println("  sign-ins stay on the computer they came from and aren't signed in here:", strings.Join(v.SignInsStay, ", "))
	}
	for _, p := range v.Parked {
		fmt.Printf("  sign-ins kept on the server for %s, changed %s: %s (magpie %s take %s)\n", p.Name, p.At.Local().Format("2006-01-02 15:04"), strings.Join(p.Subs, ", "), k.cmd, p.Computer)
	}
	if n := v.Notice; n != nil && n.Restored {
		fmt.Println("  Restored from the server:", partNames(n.Here))
		fmt.Println(muted.Render("  This computer's setup from before is kept in " + tilde(n.Saved) + " (magpie " + cmd + " undo puts it back; magpie " + cmd + " dismiss clears this)"))
	} else if n != nil {
		if len(n.Here) > 0 && n.Followed {
			fmt.Println("  This computer follows the server, so what was changed here is replaced by the server's:", partNames(n.Here))
		} else if len(n.Here) > 0 {
			fmt.Println("  Replaced here by newer ones from another computer:", partNames(n.Here))
		}
		if len(n.There) > 0 {
			fmt.Println("  Replaced on the server by this computer's newer ones:", partNames(n.There))
		}
		dir := n.Saved
		if dir == "" {
			dir = filepath.Join(settings.Dir(), "sync")
		}
		fmt.Println(muted.Render("  The copies replaced are kept in " + tilde(dir) + " (magpie restore opens one; magpie " + cmd + " dismiss clears this)"))
	}
	if a := v.Applied; a != nil {
		fmt.Println(muted.Render("  The last sync brought in " + partNames(a.Parts) + " " + syncWhen(a.At) + " (magpie " + cmd + " undo-sync puts back what was here)"))
	}
	if v.FollowServer {
		fmt.Println("  follows the server: takes its setup, sends none of its own (magpie " + cmd + " follow off syncs both ways)")
	}
	switch {
	case v.Auto == 0:
		fmt.Println(muted.Render("  Syncs only when asked: magpie " + cmd + " now syncs once (magpie " + cmd + " auto 3 syncs by itself again)"))
	case !gateway.Running():
		fmt.Println(muted.Render(fmt.Sprintf("  No gateway runs here: nothing syncs by itself until one does (the app, pica web or pica serve), every %d minutes; magpie %s now syncs once", v.Auto, cmd)))
	default:
		fmt.Println(muted.Render(fmt.Sprintf("  Syncs by itself every %d minutes (magpie %s auto changes it)", v.Auto, cmd)))
	}
	return nil
}

func syncWhen(t time.Time) string {
	if y, m, d := time.Now().Date(); t.Year() == y && t.Month() == m && t.Day() == d {
		return t.Format("at 15:04")
	}
	return t.Format("2006-01-02 15:04")
}

// leftOut is the parts v doesn't sync, as Settings names them.
func leftOut(v davsync.View) []string {
	var out []string
	for _, p := range []struct {
		on   bool
		name string
	}{{v.Providers, "providers"}, {v.Settings, "settings"}, {v.Profiles, "profiles"}, {v.Agents, "agents' models"}, {v.Library, "library"}} {
		if !p.on {
			out = append(out, p.name)
		}
	}
	return out
}

// printPlan says what a sync would do now.
func printPlan(p davsync.Plan, k syncKind) {
	if p.Empty {
		fmt.Println("The server has no file yet: this computer's setup goes up.")
		return
	}
	do := map[string]string{"in": "comes in from the server", "up": "goes up to the server", "same": "the same on both", "off": "not synced: stays as it is here"}
	changes := 0
	for _, pp := range p.Parts {
		line := "  " + partNames([]string{pp.Part}) + ": " + do[pp.Do]
		if pp.Replaces {
			line += ", replacing a change made here (a copy is kept)"
		}
		fmt.Println(line)
		if pp.Do == "in" || pp.Do == "up" {
			changes++
		}
		for _, it := range pp.Items {
			fmt.Println(muted.Render("      " + it.Change + " " + it.Kind + " " + it.Name))
		}
	}
	if p.SignIns > 0 {
		fmt.Printf("  sign-ins: %d change here\n", p.SignIns)
		changes++
	}
	if len(p.SignInsStay) > 0 {
		fmt.Println("  sign-ins stay on the computer they came from and aren't signed in here:", strings.Join(p.SignInsStay, ", "))
	}
	if len(p.PluginsGone) > 0 {
		fmt.Println("  plugins removed here, as another computer removed them:", strings.Join(p.PluginsGone, ", "))
	}
	if changes == 0 {
		fmt.Println(muted.Render("  nothing would change"))
	} else {
		fmt.Println(muted.Render("  magpie " + k.cmd + " now syncs; magpie " + k.cmd + " undo-sync puts back what it brought in"))
	}
}

// partNames are davsync's parts, as Settings names them.
func partNames(ps []string) string {
	names := map[string]string{"agents": "agents' models", "agentfiles": "agents' settings"}
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = p
		if n, ok := names[p]; ok {
			out[i] = n
		}
	}
	return strings.Join(out, ", ")
}
