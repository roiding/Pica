package claudecode

// ForRuns is the Claude Code the Claude subscription's runs start: the
// user's installed Claude Code, or "" when there is none.
func ForRuns() string {
	return Find()
}
