// Account discovery off (#1535, MaxHaiCom): with Settings → Privacy's
// "Subscription accounts" off or MAGPIE_NO_ACCOUNTS=1, a legacy Pica build
// reads no agent's sign-in — no
// ~/.claude/.credentials.json, ~/.codex/auth.json, Copilot, Cursor, Kiro,
// Devin or other credential file, no Keychain or Secret Service item, and
// no agent CLI asked who is signed in — and serves no subscription. API-key
// providers work as before.
//
// The gates sit at every source (the readers below Accounts, Logins,
// usage, renewal, warm-up, session identities) and every sink that would
// write a sign-in (switching, forgetting, sign-in, imports, moves onto
// plugins), so a route that skips Accounts still reads nothing. What magpie
// kept of its own (logins.json, plugin-auth.json) is left as it is, unread
// and unwritten, and comes back when discovery is turned on again.
// Middleware plugins and Pi extensions in the plugin host are not
// subscriptions and run as before, and neither is a public plugin, one
// whose every way in is keyless (publicPlugin): it holds no account of
// the user's, so it is listed, signed in and served (lileo0668).
//
// Pica no longer signs in to built-in subscription accounts. The gates
// below keep the built-in clients' saved accounts readable while retired
// subscriptions are served only by their plugins.

package provider

import (
	"errors"
	"os"
	"strings"

	"github.com/yetone/magpie/internal/settings"
)

var errAccountDiscoveryOff = errors.New("subscription accounts are off in Pica (Settings › Privacy)")

// discoveryOff is whether agents' sign-ins are left unread; see above.
func discoveryOff() bool { return settings.AccountDiscoveryOff() }

// readAccountFile is os.ReadFile for an agent's credential file,
// refused while discovery is off. It is kept for old-data readers; no
// public Pica path reads built-in subscription accounts any more.
func readAccountFile(path string) ([]byte, error) {
	if discoveryOff() {
		return nil, errAccountDiscoveryOff
	}
	return os.ReadFile(path)
}

// builtinAccountID is an official subscription id that used to have a
// built-in implementation in Pica. Gemini CLI and the native clients still
// have accounts in Pica; the rest name old built-in data when no installed
// plugin serves them. A plugin that reuses the provider id keeps its accounts
// under that id, as PluginID's rule says.
func builtinAccountID(agent string) bool {
	switch agent {
	case "claude", "codex", ChatGPTAPIID, "gemini":
		return true
	}
	return Movable(agent) || retiredBuiltins[agent]
}

// serveAccountID says whether Logins and the account actions may read or
// write the id's accounts. A plugin provider keeps its id, including a
// retired built-in id it took over. LoginStore keyed those accounts with
// plugin:<id> before, so both spellings are served here. Native clients'
// saved accounts remain readable; built-in sign-in still refuses the bare
// id in StartSignInWith.
func serveAccountID(agent string) bool {
	if agent == "" || strings.HasPrefix(agent, "plugin:") {
		return true
	}
	if _, plugin := pluginOfAgent(agent); plugin {
		return true
	}
	if agent == "antigravity" && !BuiltinRetired(agent) {
		return true
	}
	switch agent {
	case "claude", "codex", ChatGPTAPIID, "gemini":
		return true
	}
	return !builtinAccountID(agent)
}
