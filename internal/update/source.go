package update

// Source is Pica's only update source: its GitHub Releases. A configured
// test feed is tried first and falls back to GitHub. Every release goes
// through Release.verify.
func Source() string {
	return "github"
}
