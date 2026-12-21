package gateway

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"slices"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/gwmw"
	"github.com/yetone/magpie/internal/middleware"
	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/usage"
)

// serveAgent is serve for a request an agent sent: the agent middleware
// of the gateway's middleware point (gwmw.Agents: the JS gateway middleware
// plugins, internal/middleware, while plugins/middleware is on) see its
// body first, and its reply on the way back, in the agent's own API.
// magpie's own requests through serve (titles, the router's classifier,
// search and vision stand-ins) go without them, as their replies are
// magpie's to read.
func (s *Server) serveAgent(w http.ResponseWriter, r *http.Request, from provider.Protocol, body []byte) {
	r = agentTurn(r)
	withGatewaySession(w, r)
	// what came in, for the agent's request kept as it came: changed
	// below (a hook, a middleware, a held conversation), it goes as
	// changed (plugin_as_sent.go)
	entering := body
	// a Responses request naming the response it follows is given the
	// conversation whole before anything reads it (prev_response.go)
	w, r, body, kept := previousResponse(w, r, from, body)
	defer kept()
	if id := keptTurnLost(r); id != "" {
		// another magpie's delta after a turn this one doesn't hold:
		// it sends the conversation whole (remote_delta.go)
		writePrevNotFound(w, id)
		return
	}
	// a conversation going round one tool call has the model told so, and
	// is answered here when it goes on after that, before anything of it
	// is asked of a hook, a middleware or a provider
	body, stopped := s.toolLoopGuard(w, r, from, body)
	if stopped {
		return
	}
	w, body, hooked := gatewayHooks(w, r, from, body)
	defer hooked()
	agents := gwmw.AgentsWanted(middlewareWanted)
	if len(agents) == 0 {
		if !bytes.Equal(body, entering) {
			r = dropAsSent(r)
		}
		s.serve(w, r, from, body)
		return
	}
	info := gwmw.Info{Protocol: string(from), Model: modelOf(body), Stream: streamOf(body), Path: r.URL.Path, Agent: agentOf(r), Caller: pluginCaller(r.Context()), Key: access.Caller(r.Context()).KeyID}
	var runs mwRuns
	for _, a := range agents {
		// the user's middleware runs before a route is begun: a wait
		// magpie knows of (unrouted.go)
		waited := noteWait(r.Context(), "JS middleware")
		run := a.Begin(info)
		if run == nil {
			waited()
			continue
		}
		defer run.End()
		if t, ok := run.(gwmw.Tried); ok {
			runs.tried = append(runs.tried, t)
		}
		if t, ok := run.(gwmw.Accounts); ok {
			runs.accounts = append(runs.accounts, t)
		}
		if t, ok := run.(gwmw.Attempts); ok {
			runs.attempts = append(runs.attempts, t)
		}
		if t, ok := run.(gwmw.CandidateRunner); ok {
			runs.candidates = append(runs.candidates, t)
		}
		if t, ok := run.(gwmw.Binder); ok {
			runs.binders = append(runs.binders, t)
		}
		var turned *gwmw.Reject
		body, turned = run.Request(body)
		waited()
		if turned != nil {
			writeError(w, from, turned.Status, turned.Message)
			return
		}
		var done func()
		w, done = run.Wrap(w)
		defer done()
	}
	if len(runs.tried) > 0 || len(runs.accounts) > 0 || len(runs.attempts) > 0 || len(runs.candidates) > 0 || len(runs.binders) > 0 {
		r = r.WithContext(context.WithValue(r.Context(), triedKey{}, runs))
	}
	if len(runs.tried) > 0 || !bytes.Equal(body, entering) {
		// a middleware changes it on each try too (onProvider)
		r = dropAsSent(r)
	}
	s.serve(w, r, from, body)
}

type triedKey struct{}

type routeTargetKey struct{}

func routeTargetOf(ctx context.Context) gwmw.Target {
	target, _ := ctx.Value(routeTargetKey{}).(gwmw.Target)
	return target
}

// mwRuns are the middleware of an agent's request that are asked again on
// each try: tried change its body (onProvider), accounts may pass its
// account over (onAccount), attempts repair a failed try before failover
// (onAttempt).
type mwRuns struct {
	tried      []gwmw.Tried
	accounts   []gwmw.Accounts
	attempts   []gwmw.Attempts
	candidates []gwmw.CandidateRunner
	binders    []gwmw.Binder
}

// candidateTarget is the complete target for one try: the gateway's route
// target already carries the agent, key, protocol and group, and the
// gateway adds the provider, the model it asks there and the strategy's
// extra routing fields.
func candidateTarget(ctx context.Context, p provider.Provider, model string, extra map[string]any) gwmw.Target {
	t := routeTargetOf(ctx)
	t.Provider, t.Model, t.Extra = p.ID, model, extra
	return t
}

// candidateOn runs the scoped onRequest hooks for one candidate, starting
// from body as the pre-routing Request left it. A reject ends this whole
// request: there is nowhere to route it once a hook has turned it away.
func candidateOn(ctx context.Context, p provider.Provider, model string, body []byte, extra map[string]any) ([]byte, *gwmw.Reject) {
	runs, _ := ctx.Value(triedKey{}).(mwRuns)
	if len(runs.candidates) == 0 {
		return body, nil
	}
	to := toFor(ctx, p, model)
	target := candidateTarget(ctx, p, model, extra)
	for _, c := range runs.candidates {
		if b, ok := c.(gwmw.Binder); ok {
			b.Bind(target)
		}
		var turned *gwmw.Reject
		body, turned = c.Candidate(body, to, target)
		if turned != nil {
			return body, turned
		}
	}
	return body, nil
}

// bindCandidate tells the reply hooks which candidate they are seeing.
func bindCandidate(ctx context.Context, target gwmw.Target) {
	runs, _ := ctx.Value(triedKey{}).(mwRuns)
	for _, b := range runs.binders {
		b.Bind(target)
	}
}

// toFor is the provider as a middleware is told it on this try.
func toFor(ctx context.Context, p provider.Provider, model string) gwmw.To {
	to := gwmw.To{ID: p.ID, Name: p.Name, Account: accountAgent(p), Model: model, Origin: p.UpstreamOrigin()}
	to.Group = routeTargetOf(ctx).Group
	return to
}

// triedOn is body as it goes to model on p, in the agent's API: what each
// middleware of the request that is also gwmw.Tried (the JS chain's
// onProvider) made of it for that provider. Each try starts from the body
// it is given, so a change for one provider never reaches another's.
func triedOn(ctx context.Context, p provider.Provider, model string, body []byte) []byte {
	runs, _ := ctx.Value(triedKey{}).(mwRuns)
	if len(runs.tried) == 0 {
		return body
	}
	to := toFor(ctx, p, model)
	target := candidateTarget(ctx, p, model, routeTargetOf(ctx).Extra)
	for _, t := range runs.tried {
		if b, ok := t.(gwmw.Binder); ok {
			b.Bind(target)
		}
		body = t.Tried(body, to, target)
	}
	return body
}

// accountSkipped asks the request's middleware with onAccount whether the
// account p is may be used for this try of model, before anything of the
// try is done: by is the middleware that passed it over, "" when none did.
// A try on a key asks none, and tells them it is no account's.
func accountSkipped(ctx context.Context, p provider.Provider, model string, extra map[string]any) (by string) {
	runs, _ := ctx.Value(triedKey{}).(mwRuns)
	if len(runs.accounts) == 0 {
		return ""
	}
	a := gwmw.Account{ID: p.ID, Name: p.Name, Model: model}
	if p.Account != nil {
		a.Agent, a.User, a.Plan = p.Account.Agent, p.Account.User, p.Account.Plan
	}
	target := candidateTarget(ctx, p, model, extra)
	for _, t := range runs.accounts {
		if b, ok := t.(gwmw.Binder); ok {
			b.Bind(target)
		}
		if skip, who := t.Account(a, target); skip {
			return who
		}
	}
	return ""
}

// ownAsk is ctx for a request magpie asks of its own gateway while it
// serves an agent's (a web search, an image's description): the agent's
// middleware isn't run on it, as on magpie's other own requests. Its
// runtimes are the agent request's, which one goroutine may use at a time
// (moejs), and Run has no lock to hold callers to it, while these asks go
// beside the request and each other: images described at once ran
// onProvider on one runtime, and the gateway died of "concurrent map read
// and map write" (#3695). Nor does the hooks' ctx describe them: a
// description's body is Chat and a search's Anthropic, whatever
// ctx.protocol names, and ctx.model and ctx.stream are the agent's. It is
// masked as magpie's own asks are.
func ownAsk(ctx context.Context) context.Context {
	return context.WithValue(context.WithValue(ctx, triedKey{}, mwRuns{}), agentTurnKey{}, false)
}

// repairedOnAttempt asks this request's middleware to repair one try that
// returned before anything of it reached the agent. A plugin that asks
// for a retry of the same candidate wins over the gateway's failover of
// it; one that only rewrites the body changes this try's next ask.
func repairedOnAttempt(ctx context.Context, p provider.Provider, model string, t gwmw.Target, body []byte, attempt gwmw.Attempt) ([]byte, bool, []byte) {
	runs, _ := ctx.Value(triedKey{}).(mwRuns)
	if len(runs.attempts) == 0 {
		return body, false, nil
	}
	to := toFor(ctx, p, model)
	for _, a := range runs.attempts {
		repair := a.Attempt(body, to, attempt, t)
		if repair.Retry {
			return body, true, repair.Body
		}
		if len(repair.Body) > 0 {
			body = repair.Body
		}
	}
	return body, false, nil
}

// middlewareWanted: plugins.json has a JS middleware on, so plugins/middleware
// is in use.
func middlewareWanted() bool { return middleware.On() > 0 }

// gatewayHooks runs the asynchronous request hooks (OpenCode plugins'
// gateway entries, in the plugin host) on an agent's request: the body they
// leave is the one served, and they see the reply the agent got once it is
// whole. Its writer wraps the middleware's, so what they see is what the
// agent was given. With no hook it is the request as it came.
func gatewayHooks(w http.ResponseWriter, r *http.Request, from provider.Protocol, body []byte) (http.ResponseWriter, []byte, func()) {
	if !plugin.HasGateway() {
		return w, body, func() {}
	}
	info := plugin.GatewayContext{Origin: gatewayOrigin(r), Protocol: string(from), Model: modelOf(body), Stream: streamOf(body), Path: r.URL.Path, Agent: agentOf(r), Session: sessionOf(r.Header), Kind: hookKind(r, agentOf(r)), Caller: pluginCaller(r.Context()), Key: hookKey(r)}
	if f := parsedOf(from, body, true, false); f.ok {
		info.Cwd, info.Query = f.cwd, f.query
	}
	// the plugin host, started for it if need be: a wait magpie knows of
	// before a route is begun (unrouted.go)
	waited := noteWait(r.Context(), "plugin hooks")
	run := plugin.GatewayBegin(r.Context(), body, info)
	waited()
	if run == nil {
		return w, body, func() {}
	}
	if run.Quiet {
		// no hook reads the reply: it is neither kept nor decoded, and the
		// run is closed when the request ends
		return w, run.Body, func() { run.Finish(r.Context(), nil, false) }
	}
	w, done := gatewayResponse(w, r, from, run.Body, run)
	return w, run.Body, func() { done(); run.Close() }
}

// gatewayQuery uses the same user-authored words as routing, excluding
// agent context, tool results and images. Tool-only increments have none.
func gatewayQuery(req *Request) string {
	for i := len(req.Messages) - 1; i >= 0; i-- {
		m := req.Messages[i]
		if m.Role != "user" {
			continue
		}
		if query := userSaid(m); query != "" {
			return query
		}
	}
	return ""
}

// hookKey names the gateway key r authenticated with to the hooks: id and
// name only, never the secret; nil when no key did.
func hookKey(r *http.Request) *plugin.GatewayKey {
	who := access.Caller(r.Context())
	if who.KeyID == "" {
		return nil
	}
	return &plugin.GatewayKey{ID: who.KeyID, Name: who.KeyName}
}

// gatewayOrigin exposes provenance, never credentials or peer addresses.
// Forwarded traffic remains remote even when the administrator trusts its
// proxy for authentication: that trust does not establish conversation ownership.
//
// The sharing key magpie made itself is "magpie-key" only when it comes
// from this computer (ownComputer): that is where magpie writes it into
// the owner's own agents. The same key is listed under Gateway keys with
// a Copy button and offered to connect other computers, so it can be in a
// friend's hands too, and from anywhere else it stays "gateway-key", as
// every other gateway key does — one the owner made for someone else, a
// value a user brought, or one that didn't authenticate. A plugin can then
// serve the owner's own agents without serving a friend's key
// (plugins#526). Plugins that trust only "local" see both as not local.
func gatewayOrigin(r *http.Request) string {
	if who := access.Caller(r.Context()); who.KeyID != "" && who.Default && ownComputer(r) {
		return "magpie-key"
	} else if who.KeyID != "" || managedKey(r) {
		return "gateway-key"
	}
	if local(r) && !forwarded(r) {
		return "local"
	}
	return "remote"
}

func forwarded(r *http.Request) bool {
	return slices.ContainsFunc(forwardHeaders, func(h string) bool { return r.Header.Get(h) != "" })
}

// ownComputer: r's connection was made on this computer, where magpie
// writes the sharing key into agents (agent.keyAt): loopback (a WSL
// distro on the WSL network is mapped to it by lanGuard), one of this
// computer's own addresses (an agent calling PICA_ADDR beyond loopback),
// or a WSL distro's address under NAT calling this computer's network
// address. Never a request with forwarding headers, a trusted proxy's
// included, nor one through magpie web's page port.
func ownComputer(r *http.Request) bool {
	if forwarded(r) || viaPagePort(r) {
		return false
	}
	if local(r) {
		return true
	}
	a, ok := peerAddr(r)
	if !ok {
		return false
	}
	if ownAddr(a) {
		return true
	}
	ip := net.IP(a.AsSlice())
	return slices.ContainsFunc(WSLNets(), func(n *net.IPNet) bool { return n.Contains(ip) })
}

// hookKind is the kind a request tells an async hook: "subagent" when the
// client names one (Claude Code's x-claude-code-agent-id; Codex's
// collab_spawn in x-openai-subagent), else "". Only what the client sends
// counts, never the prompt or a tool call in the history, so the main
// conversation after a subagent is not marked.
func hookKind(r *http.Request, agent string) string {
	if subOf(r.Header) != "" {
		return "subagent"
	}
	if (agent == "codex" || fromCodex(r.Header)) && usage.PurposeOf(callKind(r.Header)) == "kind:collab_spawn" {
		return "subagent"
	}
	return ""
}
