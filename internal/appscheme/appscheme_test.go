package appscheme

import "testing"

func TestIs(t *testing.T) {
	for _, s := range []string{"pica", "PICA", "magpie", "Magpie"} {
		if !Is(s) {
			t.Errorf("Is(%q) = false", s)
		}
	}
	for _, s := range []string{"", "https", "pica2", "magpie2", "ccswitch"} {
		if Is(s) {
			t.Errorf("Is(%q) = true", s)
		}
	}
}

func TestHasPrefix(t *testing.T) {
	for _, link := range []string{"pica://import?x", "PICA:import?x", "magpie://import?x", "Magpie:import?x"} {
		if !HasPrefix(link) {
			t.Errorf("HasPrefix(%q) = false", link)
		}
	}
	for _, link := range []string{"", "https://pica", "pica", "pica2://x", "magpie", "ccswitch://x"} {
		if HasPrefix(link) {
			t.Errorf("HasPrefix(%q) = true", link)
		}
	}
}
