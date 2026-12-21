package agent

// Pica detects the agents the user installed itself and reads their
// versions; it never installs, updates or removes one. The user's package
// manager or the vendor's installer owns that.

// cliShared are the agents whose folder an app or an editor's extension
// of theirs keeps too, with a CLI of its own inside or none: ~/.codex (the
// Codex app), ~/.claude (Claude Desktop's Code, the editors' extensions),
// ~/.gemini (Antigravity, Gemini Code Assist), OpenCode's (its desktop
// app), ~/.cline (Cline's extensions), Goose's (Goose Desktop). Their
// folder without the CLI is no sign it was uninstalled while one of those
// is here (cliHeld).
var cliShared = map[string]bool{"codex": true, "claude": true, "gemini": true, "opencode": true, "cline": true, "goose": true}

// CLIMissing reports an agent that is here by its settings alone: its
// folder or config is, its command-line program isn't — not on PATH nor
// where users' tools go (proc.FindTool) nor where its own installer puts
// it — and nothing else that reads the folder is either (cliHeld): no
// desktop app of its (DeepSeek Harness Desktop, star on Discord), no
// editor extension, no IDE. That is an uninstall that left ~/.dsh (#843),
// ~/.claude (#2177) or ~/.hermes/config.yaml (#2173) behind. The Agents
// page shows it as gone, with none of its settings. Only for an agent that
// is its CLI: one of the six Pica offers, or cliOnly; never one detected
// its own way (detect), but for Goose, whose is its folder or its program.
func (a *Agent) CLIMissing() bool {
	if a.WSL != "" || a.Plugin != "" || a.Bin == "" || a.detect != nil && a.ID != "goose" {
		return false
	}
	if !SupportedIDs[a.ID] && !cliOnly[a.ID] {
		return false
	}
	if !a.Detected() {
		return false
	}
	held, known := a.cliHeld()
	return known && !held
}
