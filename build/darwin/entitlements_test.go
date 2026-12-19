package darwin

import (
	"encoding/xml"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
)

// plistDict reads a plist file's top-level dict: each key and its value,
// a bool as "true"/"false" and anything else as its text.
func plistDict(t *testing.T, name string) map[string]string {
	t.Helper()
	f, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	d := xml.NewDecoder(f)
	d.Strict = false
	out := map[string]string{}
	depth, key := 0, ""
	for {
		tok, err := d.Token()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		switch e := tok.(type) {
		case xml.StartElement:
			depth++
			// plist > dict > key or value
			if depth != 3 {
				continue
			}
			switch e.Name.Local {
			case "true", "false":
				out[key] = e.Name.Local
				continue
			}
			var s string
			if err := d.DecodeElement(&s, &e); err != nil && e.Name.Local == "key" {
				t.Fatalf("%s: %v", name, err)
			}
			depth--
			if e.Name.Local == "key" {
				key = s
			} else {
				out[key] = s
			}
		case xml.EndElement:
			depth--
		}
	}
}

// An MCP server, agent or tool Pica starts is Pica's child, so macOS
// asks about its Apple Events on Pica's behalf. Under the hardened
// runtime a signed app sends them only with the apple-events entitlement
// and an NSAppleEventsUsageDescription; without either, every event fails
// with -1743 (errAEEventNotPermitted) and no prompt is shown. Pica's
// release build signs Pica.app with pica.entitlements.
func TestAppSendsAppleEvents(t *testing.T) {
	ent := plistDict(t, "pica.entitlements")
	if ent["com.apple.security.automation.apple-events"] != "true" {
		t.Errorf("pica.entitlements: com.apple.security.automation.apple-events = %q, want true (%v)", ent["com.apple.security.automation.apple-events"], ent)
	}
	info := plistDict(t, "Info.plist")
	if info["CFBundleIdentifier"] != "com.roiding.pica" {
		t.Fatalf("Info.plist read wrong: CFBundleIdentifier = %q (%v)", info["CFBundleIdentifier"], info)
	}
	if strings.TrimSpace(info["NSAppleEventsUsageDescription"]) == "" {
		t.Errorf("Info.plist has no NSAppleEventsUsageDescription (%v)", info)
	}
}

// macOS asks to let Pica find devices on the local network when it, or
// a program it starts, first reaches one: a Remote magpie, a model served
// on the network. The ask says why only with an
// NSLocalNetworkUsageDescription (Apple's TN3179), which Pica must have.
func TestAppSaysWhyItUsesTheLocalNetwork(t *testing.T) {
	info := plistDict(t, "Info.plist")
	if info["CFBundleIdentifier"] != "com.roiding.pica" {
		t.Fatalf("Info.plist read wrong: CFBundleIdentifier = %q (%v)", info["CFBundleIdentifier"], info)
	}
	if strings.TrimSpace(info["NSLocalNetworkUsageDescription"]) == "" {
		t.Errorf("Info.plist has no NSLocalNetworkUsageDescription (%v)", info)
	}
}

// Pica's bundle is its own: Magpie's installed app keeps its bundle id and
// URL scheme, and Pica registers only pica://.
func TestAppIdentityIsPica(t *testing.T) {
	info := plistDict(t, "Info.plist")
	for key, want := range map[string]string{
		"CFBundleName":        "Pica",
		"CFBundleDisplayName": "Pica",
		"CFBundleIdentifier":  "com.roiding.pica",
		"CFBundleExecutable":  "pica",
		"CFBundleIconFile":    "pica",
		"CFBundleIconName":    "AppIcon",
	} {
		if got := info[key]; got != want {
			t.Errorf("Info.plist %s = %q, want %q", key, got, want)
		}
	}
	b, err := os.ReadFile("Info.plist")
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	if !strings.Contains(text, "<key>CFBundleURLName</key><string>com.roiding.pica.import</string>") {
		t.Errorf("Info.plist doesn't name Pica's import URL:\n%s", text)
	}
	if !strings.Contains(text, "<key>CFBundleURLSchemes</key><array><string>pica</string></array>") {
		t.Errorf("Info.plist doesn't register only pica://:\n%s", text)
	}
}

// Each entitlement was added on purpose: a new key changes what macOS
// lets Pica, and everything it starts, do.
func TestEntitlementsKnown(t *testing.T) {
	known := map[string]bool{
		"com.apple.security.automation.apple-events": true,
	}
	for k := range plistDict(t, "pica.entitlements") {
		if !known[k] {
			t.Errorf("pica.entitlements has %s: add it to known here, with why", k)
		}
	}
}
