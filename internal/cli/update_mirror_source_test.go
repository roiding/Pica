package cli

import (
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/settings"
)

// pica update mirror always describes Pica's GitHub Releases, with an
// optional download mirror.
func TestUpdateMirrorSaysPicaGitHubReleases(t *testing.T) {
	groupsHome(t)
	for _, c := range []struct {
		mirror string
		want   string
	}{
		{"", "Pica's GitHub releases", "https://mirror.example"},
		{"https://mirror.example/", "through https://mirror.example/", "Pica's GitHub releases"},
	} {
		s := settings.Load()
		s.UpdateMirror = c.mirror
		if err := settings.Save(s); err != nil {
			t.Fatal(err)
		}
		out, err := stdoutOf(t, func() error { return updateCmd([]string{"update", "mirror"}) })
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out, c.want) || strings.Contains(out, c.never) {
			t.Errorf("mirror %q: %q", c.mirror, out)
		}
	}
}
