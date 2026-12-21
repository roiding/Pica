package plugin

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// A path plugin installed from source keeps a source another computer can
// install: the exact npm package and version first, then the Git repository
// its package.json names, including a git+ssh address whose scheme must not
// be stripped.
func TestInstallSourcesPrefersExactNPMThenGit(t *testing.T) {
	for _, tc := range []struct {
		name string
		e    Entry
		want []string
	}{
		{
			name: "a package and repository",
			e: Entry{Spec: "/Users/me/plugin", Package: "@me/plugin", Version: "2.3.4",
				Repository: "git+ssh://git@github.com/me/plugin.git"},
			want: []string{"@me/plugin@2.3.4", "git+ssh://git@github.com/me/plugin.git"},
		},
		{
			name: "a GitHub address is its shorthand",
			e: Entry{Spec: "/Users/me/plugin", Package: "@me/plugin", Version: "2.3.4",
				Repository: "https://github.com/me/plugin"},
			want: []string{"@me/plugin@2.3.4", "github:me/plugin"},
		},
		{
			name: "a version that is not exact is not guessed at",
			e: Entry{Spec: "/Users/me/plugin", Package: "@me/plugin", Version: "latest",
				Repository: "https://github.com/me/plugin"},
			want: []string{"github:me/plugin"},
		},
		{
			name: "a Git entry keeps its own spec",
			e:    Entry{Spec: "github:me/plugin#main", Version: "2.3.4"},
			want: []string{"github:me/plugin#main"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := InstallSources(tc.e); !slices.Equal(got, tc.want) {
				t.Fatalf("InstallSources(%+v) = %v, want %v", tc.e, got, tc.want)
			}
		})
	}
}

func TestInstallSourcesExactVersionRules(t *testing.T) {
	for _, tc := range []struct {
		name string
		e    Entry
		want []string
	}{
		{
			name: "a tag spec uses the backed-up exact version",
			e:    Entry{Spec: "@me/plugin@latest", Version: "2.3.4"},
			want: []string{"@me/plugin@2.3.4"},
		},
		{
			name: "a tag spec uses a backed-up exact pin",
			e:    Entry{Spec: "@me/plugin@next", Version: "2.3.4"},
			want: []string{"@me/plugin@2.3.4"},
		},
		{
			name: "a user's exact pin wins over a tag backup",
			e:    Entry{Spec: "@me/plugin@2.3.4", Version: "latest"},
			want: []string{"@me/plugin@2.3.4"},
		},
		{
			name: "a user's exact pin wins over a conflicting backup",
			e:    Entry{Spec: "@me/plugin@2.3.4", Version: "2.3.5"},
			want: []string{"@me/plugin@2.3.4"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := InstallSources(tc.e); !slices.Equal(got, tc.want) {
				t.Fatalf("InstallSources(%+v) = %v, want %v", tc.e, got, tc.want)
			}
		})
	}
}

// A binding to a path stays with that path when it is here, even beside the
// same package installed from npm; config and bindings the state doesn't
// carry are cleared, never left from before.
func TestPutStateKeepsExactPathPreference(t *testing.T) {
	storeSandbox(t)
	local := filepath.Join(t.TempDir(), "plugin")
	if err := os.MkdirAll(local, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(local, "package.json"), []byte(`{"name":"@me/plugin","version":"2.3.4"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	l := List{
		Plugins: []Entry{{Spec: local}, {Spec: "@me/plugin@2.3.4"}},
		Config:  map[string]any{"provider": map[string]any{"old": true}},
		Prefer:  map[string]string{"old": "@me/plugin@2.3.4"},
	}
	b, err := json.Marshal(l)
	if err != nil {
		t.Fatal(err)
	}
	writeList(t, string(b))
	state := State{
		Plugins: []Entry{{Spec: local, Package: "@me/plugin", Version: "2.3.4"}},
		Prefer:  map[string]string{"google": local},
	}
	if err := PutState(state); err != nil {
		t.Fatal(err)
	}
	got := Load()
	if got.Config != nil {
		t.Fatalf("config = %+v, want the state's none", got.Config)
	}
	if got.Prefer["google"] != local || len(got.Prefer) != 1 {
		t.Fatalf("prefer = %+v, want google at the path %q", got.Prefer, local)
	}
}
