package provider

// A backup carries providers.json's entries as they are stored, and puts
// them back on another machine (see internal/backup).

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/yetone/magpie/internal/plugin"
)

// handOver is HandOver: a var so a test can see it asked.
var handOver = HandOver

// Stored is the providers as providers.json keeps them: keys included,
// signed-in accounts only as the model picks the user made for them. A
// file that can't be read is an error, never none: a backup or a sync
// carrying none would take every provider away where it is put back.
func Stored() ([]Provider, error) {
	f, err := read()
	return f.Providers, err
}

// Restore puts providers from a backup in. Each replaces the one here with
// its id; one that came without keys keeps the keys already here, and
// one without an access key or balance token keeps those (KeepSecrets). It
// returns how many were new and how many replaced one here.
func Restore(ps []Provider) (added, replaced int, err error) {
	f, err := read()
	if err != nil {
		return 0, 0, err
	}
	for _, p := range ps {
		p.IconURL = ""
		if p.ID == "" || p.ID != Slug(p.ID) || p.ID == "magpie" {
			continue
		}
		i := -1
		for j := range f.Providers {
			if f.Providers[j].ID == p.ID {
				i = j
				break
			}
		}
		if i < 0 {
			p.KeepSelf = false
			f.Providers = append(f.Providers, p)
			added++
			continue
		}
		keepSelf := f.Providers[i].KeepSelf // this computer's own (Mirror)
		keepThis := f.Providers[i].ThisDevice
		f.Providers[i] = KeepSecrets(p, f.Providers[i], p.Key == "" && len(p.Keys) == 0)
		f.Providers[i].KeepSelf = keepSelf
		f.Providers[i].ThisDevice = f.Providers[i].ThisDevice || keepThis // a restore doesn't send it away
		replaced++
	}
	if added+replaced == 0 {
		return 0, 0, nil
	}
	return added, replaced, store(f)
}

// StoredGroups is the groups as saved: the user's own, and the found ones
// the user removed. As with Stored, a file that can't be read is an error.
func StoredGroups() ([]Group, error) {
	f, err := read()
	return f.Groups, err
}

// RestoreGroups puts groups from a backup in, each replacing the one here
// with its id.
func RestoreGroups(gs []Group) error {
	if len(gs) == 0 {
		return nil
	}
	f, err := read()
	if err != nil {
		return err
	}
	for _, g := range gs {
		if g.ID == "" || g.ID != GroupSlug(g.ID) {
			continue
		}
		g.Auto = false
		if i := slices.IndexFunc(f.Groups, func(x Group) bool { return x.ID == g.ID }); i >= 0 {
			f.Groups[i] = g
		} else {
			f.Groups = append(f.Groups, g)
		}
	}
	return store(f)
}

// Mirror makes the providers and groups exactly these, as sync brings them
// from another computer: one not among them goes, one that came without
// keys keeps the keys it has here, and an access key or balance token it
// came without is kept too (KeepSecrets). Which account an agent is kept
// signed in to (KeepLogin, KeepLoginAs, SwitchOnly, AutoSwitch, Isolated), whether its app is
// restarted to follow (RestartApp), and whether a Remote magpie that is
// this magpie is used anyway (KeepSelf), is this computer's own:
// one person signs in to a personal account at home and a work account at
// the office, and sync set each computer to the other's every day. A
// provider kept on this computer (OnThisDevice) is neither replaced nor
// removed by them.
func Mirror(ps []Provider, gs []Group) error { return mirror(ps, gs, false) }

// MirrorKeepingSettings is Mirror with each provider here keeping its own
// settings (WithSettingsOf), as a computer whose provider settings stay
// on it (davsync's Config.ProviderSettingsHere) takes another's list and
// keys: a provider new here takes the settings it came with, which it
// needs some of.
func MirrorKeepingSettings(ps []Provider, gs []Group) error { return mirror(ps, gs, true) }

func mirror(ps []Provider, gs []Group, settingsHere bool) error {
	f, err := read()
	if err != nil {
		return err
	}
	here := map[string]Provider{}
	for _, p := range f.Providers {
		here[p.ID] = p
	}
	out := []Provider{}
	for _, p := range ps {
		p.IconURL = ""
		if p.ID == "" || p.ID != Slug(p.ID) || p.ID == "magpie" {
			continue
		}
		// a provider kept on this computer isn't replaced by another
		// computer's copy of its id, and one another computer keeps (one
		// on its loopback, from a magpie that still sent it) is not here
		// to be taken in
		if p.OnThisDevice() || here[p.ID].OnThisDevice() {
			continue
		}
		if h, ok := here[p.ID]; ok {
			p = KeepSecrets(p, h, p.Key == "" && len(p.Keys) == 0)
			p.KeepLogin, p.KeepLoginAs, p.SwitchOnly, p.RestartApp = h.KeepLogin, h.KeepLoginAs, h.SwitchOnly, h.RestartApp
			p.KeepSelf, p.AutoSwitch, p.AutoSwitchSet = h.KeepSelf, h.AutoSwitch, h.AutoSwitchSet
			p.Isolated = h.Isolated
			if settingsHere {
				p = WithSettingsOf(p, h)
			}
		} else {
			p.KeepLoginAs = "" // an account signed in on the other computer
			p.Isolated = false // the other computer's Claude Code, not this one's
			p.KeepSelf = false // kept on the other computer, of a magpie that isn't this one
			// automatic switching is turned on here only by a word given here
			p.AutoSwitch, p.AutoSwitchSet = false, false
		}
		out = append(out, p)
	}
	for _, h := range f.Providers { // and those kept here stay, whatever the others have
		if h.OnThisDevice() {
			out = append(out, h)
		}
	}
	f.Providers = out
	f.Groups = slices.DeleteFunc(slices.Clone(gs), func(g Group) bool { return g.ID == "" || g.ID != GroupSlug(g.ID) })
	// each as edited on the computer it came from, not here now
	f.stamps = stampGiven
	if err := store(f); err != nil {
		return err
	}
	return nil
}

// Carried is the plugins.json a backup or a sync carries: each entry on or
// off as the user left it, with its options, the source a path plugin's
// package.json names, the config the plugins are handed and the provider
// bindings the user picked; without keys, the option and config values
// whose names look like a key are left out, as a provider's secret headers
// are. A path with no known package or Git source keeps its name and
// options so it is listed as needing to be relinked, never silently
// dropped. A plugin's sign-ins (plugin-auth.json) stay here, as a
// subscription's do. A list that can't be read is an error: carried as
// none, a sync takes every plugin away on the other side, and a backup put
// back has none to install.
func Carried(keys bool) (plugin.State, error) {
	l, err := plugin.LoadNow()
	if err != nil {
		return plugin.State{}, err
	}
	if l.Plugins == nil {
		l.Plugins = []plugin.Entry{}
	}
	return plugin.WithState(plugin.State{Plugins: l.Plugins, Config: l.Config, Prefer: l.Prefer}, keys), nil
}

// AddPlugins installs the plugin entries another computer has. It is the
// entry-only form kept for callers and tests made before plugins.json's
// config and provider bindings travelled; AddPluginState is the whole
// list. A removal is davsync's, which tracks the plugins both sides had at
// the last sync.
func AddPlugins(ctx context.Context, es []plugin.Entry) (added []string, failed map[string]error) {
	return addPluginState(ctx, plugin.State{Plugins: es}, false)
}

// AddPluginState installs the plugins.json another computer has (Carried)
// that aren't here, the way the Plugins page adds one, and hands each a
// deprecated built-in it serves (HandOver). A path plugin is installed
// from the exact npm package and version its package.json named, else its
// Git repository; one with neither is reported, not skipped. A plugin
// already here keeps its files but takes the backed-up on/off, options and
// update choice. Its config and provider bindings go in after the entries.
// It returns the specs added and why the others couldn't be.
func AddPluginState(ctx context.Context, s plugin.State) (added []string, failed map[string]error) {
	return addPluginState(ctx, s, true)
}

func addPluginState(ctx context.Context, s plugin.State, exact bool) (added []string, failed map[string]error) {
	es := s.Plugins
	here := plugin.Load().Plugins
	for _, e := range es {
		if e.Spec == "" {
			continue
		}

		// A path names this computer's folder. Where that folder is gone, the
		// package.json it carried is all that can put the plugin back: the
		// exact npm version or the Git repository. Without either, the entry
		// needs relinking by hand, and saying so is the only honest outcome.
		name := plugin.Name(e.Spec)
		got, kept := plugin.Entry{}, false
		// An exact spec is the entry that spec, even when another install
		// has the same package name (a path checkout beside its npm one).
		if plugin.IsPath(e.Spec) {
			for _, h := range here {
				if h.Spec == e.Spec {
					got, kept = h, true
					break
				}
			}
		}
		for _, h := range here {
			if kept {
				break
			}
			if h.Spec == e.Spec || plugin.Name(h.Spec) == name || plugin.Match(e, h) {
				got, kept = h, true
				break
			}
		}
		if kept && !exact {
			continue
		}
		var err error
		if !kept {
			sources := plugin.InstallSources(e)
			if len(sources) == 0 {
				if failed == nil {
					failed = map[string]error{}
				}
				failed[plugin.WithoutUser(e.Spec)] = errors.New("its package or Git repository can't be found, so relink it by hand")
				continue
			}
			// the package that computer installed, as it has it: never
			// taken for a community plugin's name, or held while the
			// community's list can't be read. A path's npm package comes
			// first, its Git repository after it if npm can't serve it.
			var errs []error
			for _, source := range sources {
				got, err = addPluginWith(ctx, source, addPluginExact)
				if err == nil {
					break
				}
				errs = append(errs, fmt.Errorf("%s: %w", source, err))
			}
			if err == nil {
				here = append(here, got)
			} else {
				err = errors.Join(errs...)
			}
		}
		if err == nil && (exact || e.Off) {
			err = plugin.SetOff(got.Spec, e.Off)
		}
		if err == nil && (exact || len(e.Options) > 0) {
			err = plugin.SetOptions(got.Spec, e.Options)
		}
		// whether it updates by itself, as the user set it there. An empty
		// value is magpie's default, written back over a different local
		// choice; an installed version is not the user's pin, so it does
		// not stand in the way of the choice that came with the backup.
		if err == nil && exact && !plugin.IsPath(got.Spec) && !plugin.IsGit(got.Spec) {
			err = plugin.SetAutoUpdate(got.Spec, e.AutoUpdate)
		}
		if err != nil {
			if failed == nil {
				failed = map[string]error{}
			}
			failed[plugin.WithoutUser(e.Spec)] = err
			continue
		}
		if !kept {
			added = append(added, got.Spec)
		}
	}
	if exact {
		if err := plugin.PutState(s); err != nil {
			if failed == nil {
				failed = map[string]error{}
			}
			failed["plugins.json"] = err
		}
	}
	if len(added) > 0 {
		handOver(ctx, false)
	}
	return added, failed
}

// NotSignedIn is the subscriptions among ps (as a backup or a sync brings
// them: their model picks and settings alone) that no account here is
// signed in to: they are listed once one is, and are to be signed in to on
// this computer. A subscription the user removed from magpie is not one.
func NotSignedIn(ps []Provider) []string {
	have := map[string]bool{}
	for _, p := range All() {
		have[p.ID] = true
	}
	return notSignedIn(ps, have)
}

// notSignedIn is NotSignedIn with the ids of the providers here given.
func notSignedIn(ps []Provider, have map[string]bool) []string {
	var out []string
	for _, p := range ps {
		// the same subscription signed in here under its other id (a
		// built-in moved onto its plugin on one computer and not on the
		// other, #1940) is signed in
		if p.ID == "" || !OnlyPicks(p) || p.Hidden || have[p.ID] || have[samePlace(p.ID)] || slices.Contains(out, p.ID) {
			continue
		}
		out = append(out, p.ID)
	}
	return out
}

// OnlyPicks is whether p, as providers.json keeps it, is a subscription's
// model picks and settings alone, with no endpoint or key of its own: it
// is signed in to, never given a key.
func OnlyPicks(p Provider) bool { return !hasEndpoint(normalize(p)) }

// SetThisDevice keeps a provider on this computer, out of sync, or lets it
// sync again (Provider.ThisDevice); one on loopback, kept here without the
// mark, syncs then all the same (SyncLocal).
func SetThisDevice(id string, only bool) error {
	p, err := Find(id)
	if err != nil {
		return err
	}
	p.ThisDevice = only
	p.SyncLocal = !only && p.OnLoopback()
	return Save(*p)
}

// SyncedOnly is the providers and their order without those kept on this
// computer (OnThisDevice): what sync sends out.
func SyncedOnly(ps []Provider, order []string) ([]Provider, []string) {
	here := map[string]bool{}
	out := slices.DeleteFunc(slices.Clone(ps), func(p Provider) bool {
		if p.OnThisDevice() {
			here[p.ID] = true
		}
		return here[p.ID]
	})
	return out, slices.DeleteFunc(slices.Clone(order), func(id string) bool { return here[id] })
}
