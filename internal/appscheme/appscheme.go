// Package appscheme holds the URL scheme Pica registers and the legacy
// Magpie scheme it still accepts when links are handed to it.
package appscheme

import "strings"

const (
	// Scheme is the URL scheme Pica registers with the system.
	Scheme = "pica"
	// LegacyScheme is Magpie's URL scheme, still accepted for compatibility.
	LegacyScheme = "magpie"
)

// Is reports whether scheme is Pica's URL scheme or the legacy Magpie one.
func Is(scheme string) bool {
	return strings.EqualFold(scheme, Scheme) || strings.EqualFold(scheme, LegacyScheme)
}

// HasPrefix reports whether link begins with Pica's or the legacy Magpie
// URL scheme followed by a colon.
func HasPrefix(link string) bool {
	for _, scheme := range []string{Scheme, LegacyScheme} {
		if len(link) > len(scheme) && strings.EqualFold(link[:len(scheme)+1], scheme+":") {
			return true
		}
	}
	return false
}
