package gateway

import (
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
)

// A client may ask its model to search the web: Claude Code's WebSearch,
// Codex's web_search and web.run, a Chat client's web_search_options,
// Gemini's googleSearch. Pica keeps only the search the provider runs
// itself: the request goes to an API where that provider and model search,
// or the client is told the combination cannot search. There is no gateway
// search tool, search source, or cross-model search fallback.

// searchingKey marks another magpie's own side call, which must not ask
// this one to search in its place.
type searchingKey struct{}

func searching(ctx context.Context) bool {
	v, _ := ctx.Value(searchingKey{}).(bool)
	return v
}

// searchForKey holds a side call's caller and model, for its request row.
type searchForKey struct{}

// CallFor is the request a side call was made for.
type CallFor struct {
	Agent string `json:"agent"`
	Model string `json:"model"`
}

func searchFor(ctx context.Context) *CallFor {
	f, _ := ctx.Value(searchForKey{}).(*CallFor)
	return f
}

// searchesItself says whether the provider searches the web by itself when
// asked on this API. A relay said to search, a plugin whose config says its
// upstream does, and a known native host all speak for themselves.
func searchesItself(p provider.Provider, proto provider.Protocol) bool {
	saidTo := saidToSearch(p) && (proto == provider.Anthropic || proto == provider.Responses) && p.Base(proto) != "" ||
		proto == provider.Chat && chatSearches(p)
	if p.Account != nil {
		return (p.Account.Agent == "codex" || p.Account.Agent == "copilot" || p.ID == "grok" || p.PluginProvider() == "grok") && proto == provider.Responses ||
			p.IsPlugin() && saidTo
	}
	if saidTo {
		return true
	}
	return slices.Contains(searchHosts[proto], provider.HostOf(p.Base(proto)))
}

// saidToSearch is a provider said to search by itself: by the user, or by
// the partner it was added from. A plugin's Searches is its config hook's.
func saidToSearch(p provider.Provider) bool {
	return p.Searches || provider.PresetSearches(p)
}

// chatSearches is a provider said to search whose only API is Chat, so the
// declaration names that API alone: its upstream runs a client's
// web_search_options by itself, as OpenRouter's own search does (#359, and
// a plugin's config hook says so of Cursor's, #2027). A provider with
// another API too is offered the tool that API spells (web_search,
// web_search_20250305), so its declaration isn't read as one about Chat.
func chatSearches(p provider.Provider) bool {
	return saidToSearch(p) && p.Base(provider.Chat) != "" &&
		p.Base(provider.Anthropic) == "" && p.Base(provider.Responses) == "" &&
		p.Base(provider.Gemini) == "" && p.Base(provider.CodeAssist) == ""
}

// googleAccount is a Google sign-in, Gemini CLI's or Antigravity's, which
// asks Code Assist; a plugin's is left to the plugin.
func googleAccount(p provider.Provider) bool {
	return p.Account != nil && (p.Account.Agent == "gemini" || p.Account.Agent == "antigravity") && !p.IsPlugin()
}

// codeAssistSearches is whether model, on a Google sign-in, searches with
// Google by itself: Gemini runs googleSearch on Code Assist, but not beside
// function tools.
func codeAssistSearches(p provider.Provider, proto provider.Protocol, model string) bool {
	return proto == provider.CodeAssist && (googleAccount(p) || googlePlugin(p)) && searchModel(model)
}

// googlePlugin is a plugin whose models are spoken to on Code Assist at
// Google's own host.
func googlePlugin(p provider.Provider) bool {
	if !p.IsPlugin() || p.Base(provider.CodeAssist) == "" {
		return false
	}
	h := strings.ToLower(provider.HostOf(p.PluginAPI()))
	return h == "googleapis.com" || strings.HasSuffix(h, ".googleapis.com")
}

// geminiKeySearches is a provider asked with a key at Google AI Studio's
// Gemini API, which runs googleSearch for a request that declares no
// function.
func geminiKeySearches(p provider.Provider) bool {
	return p.Account == nil && !p.IsPlugin() && !p.IsVertex() && searchesItself(p, provider.Gemini)
}

// searchModel is a model Code Assist or AI Studio runs googleSearch for:
// Gemini's, not an image model's.
func searchModel(model string) bool {
	l := strings.ToLower(model)
	return strings.Contains(l, "gemini") && !catalog.DrawsID(l)
}

// searchesFor is searchesItself for one request: Google searches by itself
// only for a request without function tools.
func searchesFor(p provider.Provider, proto provider.Protocol, model string, req *Request) bool {
	if proto == provider.Gemini && geminiKeySearches(p) {
		return searchModel(model) && (len(req.Tools) == 0 || req.ToolChoice == "none")
	}
	if searchesModel(p, proto, model) {
		return true
	}
	return codeAssistSearches(p, proto, model) && (len(req.Tools) == 0 || req.ToolChoice == "none")
}

// searchesModel is searchesItself for one model: a Remote magpie searches
// for the models its list says it does, a plugin for the models it marks,
// and some providers only on some APIs.
func searchesModel(p provider.Provider, proto provider.Protocol, model string) bool {
	return searchesItself(p, proto) || proto != provider.Gemini && remoteSearch(p, model) != "" || modelSearches(p, proto, model) ||
		provider.PluginSearchTool(p, proto, model)
}

// searchModels are the models a provider runs web_search for only for some
// of its models, by API.
var searchModels = map[string]map[provider.Protocol][]string{
	"commandcode": {
		provider.Anthropic: {"claude-sonnet-5-5", "claude-haiku-5-5"},
		provider.Responses: {"gpt-6-luna", "gpt-5.6-sol", "gpt-5.6-luna",
			"meta/muse-spark-1.2", "meta/muse-spark-1.2-contributor", "meta/muse-spark-1.3", "meta/muse-spark-1.3-contributor",
			"xai/grok-4.5", "xai/grok-4.6", "xai/grok-4.7"},
	},
}

// searchModelsHosts are searchModels' providers by host, for one added by
// hand rather than from the preset.
var searchModelsHosts = map[string]string{"api.commandcode.ai": "commandcode"}

// modelSearches is whether a provider of searchModels searches by itself
// for model on proto. A zero-data-retention header turns it off.
func modelSearches(p provider.Provider, proto provider.Protocol, model string) bool {
	if p.Account != nil || p.Base(proto) == "" {
		return false
	}
	id := p.Preset
	if _, ok := searchModels[id]; !ok {
		id = searchModelsHosts[provider.HostOf(p.Base(proto))]
	}
	for k, v := range p.Headers {
		if strings.EqualFold(k, "x-cmd-zdr") && strings.TrimSpace(v) != "" && v != "0" {
			return false
		}
	}
	return slices.Contains(searchModels[id][proto], model)
}

// modelSearchesAny is whether model of p searches by itself on one of
// p's APIs.
func modelSearchesAny(p provider.Provider, model string) bool {
	return slices.ContainsFunc(p.Speaks(), func(proto provider.Protocol) bool { return modelSearches(p, proto, model) })
}

// pluginSearches is whether p's plugin says model searches the web by
// itself when asked in plain words (m.searches, WebSearch "native").
func pluginSearches(p provider.Provider, model string) bool {
	if !p.IsPlugin() {
		return false
	}
	i := slices.IndexFunc(p.Available(), func(m catalog.Model) bool { return m.ID == model })
	return i >= 0 && p.Available()[i].WebSearch == searchNative
}

// searchesAlone is whether model of p searches by itself where the rest
// of p's models don't.
func searchesAlone(p provider.Provider, model string) bool {
	return modelSearchesAny(p, model) || pluginSearches(p, model)
}

// searchHosts are the APIs that search by themselves.
var searchHosts = map[provider.Protocol][]string{
	provider.Responses: {"api.openai.com", "api.x.ai", "api.deepseek.com", "open.bigmodel.cn", "api.z.ai", arkHost},
	provider.Anthropic: {"api.anthropic.com", "api.deepseek.com"},
	provider.Chat:      {"openrouter.ai"},
	provider.Gemini:    {"generativelanguage.googleapis.com"},
}

// searchAsked is whether a body offers the model web search, looked for
// cheaply before it is parsed.
func searchAsked(proto provider.Protocol, body []byte) bool {
	if !bodyHas(body, "web_search") && !bodyHas(body, "oogle_search") && !bodyHas(body, "googleSearch") {
		return false
	}
	f := parsedOf(proto, body, false, false)
	return f.ok && f.search
}

// searchInCompaction is whether r is a compaction, whose answer is a
// summary and never a search: the search tool the agent offers every turn
// with (Codex's web_search) isn't a request to search there, and a
// compaction isn't refused for it. Nothing is searched in its place, and a
// summary that needs a page says so itself.
func searchInCompaction(ctx context.Context, proto provider.Protocol, body []byte) bool {
	return inCompaction(ctx) || proto == provider.Responses && compactionTriggerIn(body)
}

// errSearchUnsupported is returned when a client asks for web search but
// the selected provider/model has no native search on the request's API.
var errSearchUnsupported = errors.New("does not support web search")

func (s *Server) askTranslated(p provider.Provider, to provider.Protocol, model string, in http.Header, reply http.Header) round {
	first := true
	return func(ctx context.Context, req *Request) (<-chan Event, int, string) {
		q := *req
		q.Stream = true
		res, actual, err := s.forwardTranslated(ctx, p, to, &q, model, in)
		if err != nil {
			return nil, 502, nameOnce(p, err.Error())
		}
		if res.StatusCode >= 400 {
			b, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
			res.Body.Close()
			if first {
				keepRetry(reply, res.Header, b)
			}
			return nil, res.StatusCode, providerError(p, res.Status, b)
		}
		first = false
		to = actual
		rd, sse := eventStream(res)
		if !sse {
			b, _ := io.ReadAll(io.LimitReader(rd, 1<<20))
			res.Body.Close()
			return nil, 502, p.Name + " " + didNotStream + ": " + provider.APIError(b, "unexpected reply")
		}
		events := make(chan Event, 16)
		every, gap := keepaliveEvery, keepaliveGap
		go func() {
			defer close(events)
			defer res.Body.Close()
			dec := decoderFor(p, actual, q.Tools)
			send := func(ev Event) error {
				select {
				case events <- ev:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			var failed error
			told := time.Now()
			var mu sync.Mutex
			heard, stopKeep := keepThroughSilence(every, &mu, func() {
				if failed == nil && time.Since(told) >= every/2 {
					failed = send(Event{Kind: KAlive})
					told = time.Now()
				}
			})
			err := readSSEAlive(rd, func(_, data string) error {
				mu.Lock()
				defer mu.Unlock()
				heard()
				if err := dec(data, func(ev Event) {
					if failed == nil {
						failed = send(ev)
						told = time.Now()
					}
				}); err != nil {
					return err
				}
				return failed
			}, func() {
				mu.Lock()
				defer mu.Unlock()
				heard()
				if failed == nil && time.Since(told) >= gap {
					failed = send(Event{Kind: KAlive})
					told = time.Now()
				}
			})
			stopKeep()
			if err != nil && failed == nil && ctx.Err() == nil {
				send(Event{Kind: KError, Text: nameOnce(p, err.Error())})
			}
		}()
		return events, 0, ""
	}
}
