package gateway

// SendStart is how an agent is started on magpie's gateway, as `magpie
// <agent> run` starts it: variables to add to its environment and
// arguments to go first (agy's GEMINI_API_KEY, GOOGLE_GEMINI_BASE_URL,
// --settings and --model). internal/agent sets it; nothing for an agent
// that reads magpie's wiring from its own files.
var SendStart func(agent string) (env, args []string)
