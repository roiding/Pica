package gui

import (
	"fmt"
	"os"
	"testing"

	"golang.org/x/sys/windows/registry"
)

// Registering pica:// writes Pica's own key and leaves Magpie's untouched.
func TestRegisterSchemeLeavesMagpieAlone(t *testing.T) {
	if schemeKey != `Software\Classes\pica` {
		t.Fatalf("schemeKey = %q, want Pica's own", schemeKey)
	}
	root := fmt.Sprintf(`Software\pica-scheme-test-%d`, os.Getpid())
	magpieKey := root + `\magpie`
	was := schemeKey
	schemeKey = root + `\pica`
	t.Cleanup(func() {
		for _, k := range []string{
			root + `\magpie\shell\open\command`, root + `\magpie\shell\open`, root + `\magpie\shell`,
			root + `\magpie\DefaultIcon`, root + `\magpie`,
			root + `\pica\shell\open\command`, root + `\pica\shell\open`, root + `\pica\shell`,
			root + `\pica\DefaultIcon`, root + `\pica`,
			root,
		} {
			_ = registry.DeleteKey(registry.CURRENT_USER, k)
		}
		schemeKey = was
	})

	set := func(key string, values map[string]string) {
		t.Helper()
		k, _, err := registry.CreateKey(registry.CURRENT_USER, key, registry.SET_VALUE)
		if err != nil {
			t.Fatal(err)
		}
		defer k.Close()
		for n, v := range values {
			if err := k.SetStringValue(n, v); err != nil {
				t.Fatal(err)
			}
		}
	}
	get := func(key, name string) string {
		t.Helper()
		k, err := registry.OpenKey(registry.CURRENT_USER, key, registry.QUERY_VALUE)
		if err != nil {
			return ""
		}
		defer k.Close()
		v, _, _ := k.GetStringValue(name)
		return v
	}
	magpieValues := map[string]string{"": "URL:magpie", "URL Protocol": ""}
	set(magpieKey, magpieValues)
	set(magpieKey+`\shell\open\command`, map[string]string{"": `"C:\Magpie\magpie.exe" "%1"`})

	if err := registerScheme(); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if got := get(schemeKey, ""); got != "URL:pica" {
		t.Fatalf("pica scheme value = %q", got)
	}
	if got := get(schemeKey+`\DefaultIcon`, ""); got != `"`+exe+`",0` {
		t.Fatalf("pica DefaultIcon = %q", got)
	}
	if got := get(schemeKey+`\shell\open\command`, ""); got != `"`+exe+`" "%1"` {
		t.Fatalf("pica open command = %q", got)
	}
	for name, want := range magpieValues {
		if got := get(magpieKey, name); got != want {
			t.Fatalf("Magpie's scheme value %q changed to %q", name, got)
		}
	}
	if got := get(magpieKey+`\shell\open\command`, ""); got != `"C:\Magpie\magpie.exe" "%1"` {
		t.Fatalf("Magpie's open command changed to %q", got)
	}
}
