package update

import (
	"testing"
)

func TestImageIsThePicasReleasePage(t *testing.T) {
	for in, want := range map[string]string{
		"0.1.4479":  "https://github.com/roiding/Pica/releases/tag/v0.1.4479",
		"v0.1.4479": "https://github.com/roiding/Pica/releases/tag/v0.1.4479",
	} {
		if got := Image(in); got != want {
			t.Errorf("Image(%q) = %q, want %q", in, got, want)
		}
	}
}
