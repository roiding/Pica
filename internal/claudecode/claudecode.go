// Package claudecode finds the user's installed Claude Code for Pica's
// Claude subscription bridge. Pica does not install, update, or remove it.
package claudecode

import (
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/yetone/magpie/internal/appdir"
	"github.com/yetone/magpie/internal/lazyre"
)

// Root is the legacy cache folder earlier Pica releases used for a
// downloaded Claude Code. It is kept only so uninstall can clean it up.
func Root() string { return filepath.Join(appdir.Cache(), "claude-code") }

var versionRe = lazyre.New(`^\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?$`)

// newer is whether version a is after b (numbers compared one by one).
func newer(a, b string) bool {
	pa, pb := strings.SplitN(strings.SplitN(a, "-", 2)[0], ".", 3), strings.SplitN(strings.SplitN(b, "-", 2)[0], ".", 3)
	for i := range 3 {
		x, _ := strconv.Atoi(pa[i])
		y, _ := strconv.Atoi(pb[i])
		if x != y {
			return x > y
		}
	}
	return a > b
}

// Find is the user's installed Claude Code on this machine, or "".
func Find() string {
	return Own()
}

// InstallCommand is Anthropic's own one-line installer for this system,
// as Claude Code's docs give it: PowerShell's on Windows, the shell's
// elsewhere.
func InstallCommand() string {
	if runtime.GOOS == "windows" {
		return "irm https://claude.ai/install.ps1 | iex"
	}
	return "curl -fsSL https://claude.ai/install.sh | bash"
}

// Hint is what an error about a missing Claude Code ends with.
func Hint() string {
	return "install it with `" + InstallCommand() + "`"
}
