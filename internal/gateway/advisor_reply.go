package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"

	"github.com/yetone/magpie/internal/provider"
)

type round func(ctx context.Context, req *Request) (<-chan Event, int, string)

type fetchRoundFunc func(ctx context.Context, a fetchArgs) (string, error)

// textCallRound turns written calls into the calls their client expects,
// for advisor and native DeepSeek fetch rounds.
func textCallRound(ask round) round {
	return func(ctx context.Context, req *Request) (<-chan Event, int, string) {
		names := textCallNames(req.Tools)
		in, status, msg := ask(ctx, req)
		if in == nil || names == nil {
			return in, status, msg
		}
		out := make(chan Event, 16)
		t := &textCallSee{names: names, see: func(ev Event) {
			select {
			case out <- ev:
			case <-ctx.Done():
			}
		}}
		go func() {
			defer close(out)
			for ev := range in {
				select {
				case <-ctx.Done():
				default:
					t.event(ev)
				}
			}
			t.release()
		}()
		return out, status, msg
	}
}

// advisorReply serves advisor calls and a native fetch tool through one
// stream. The client sees only its own reply; magpie's side calls do not
// become client tools.
func (s *Server) advisorReply(w http.ResponseWriter, r *http.Request, from provider.Protocol, p provider.Provider, req *Request, usage *Usage, ask round, fetchFn fetchRoundFunc) (int, string) {
	ctx, cancel := context.WithCancel(context.WithValue(r.Context(), searchForKey{}, &CallFor{Agent: callerOf(r).agent, Model: unprefixed(req.Model)}))
	defer cancel()
	ctx = withAdviseFor(ctx, r.Header)
	q := *req
	q.Tools = slices.Clone(q.Tools)
	var fetchT Tool
	if fetchFn != nil {
		fetchT = bridgeFetchTool(q.Tools)
		q.Tools = append(q.Tools, fetchT)
	}
	if q.Advisor != "" {
		withAdvisorTool(&q)
	}
	q.Messages = slices.Clone(q.Messages)
	ask = textCallRound(ask)
	first, status, msg := ask(ctx, &q)
	if first == nil {
		return writeError(w, from, status, msg), msg
	}
	events := make(chan Event, 16)
	go func() {
		defer close(events)
		s.advisorRounds(ctx, &q, fetchT.Name, fetchFn, first, ask, events)
	}()
	return relay(w, r, from, p.Name, req, events, usage, cancel, nil, func(string, string, bool) {})
}

func (s *Server) advisorRounds(ctx context.Context, q *Request, fetchName string, fetchFn fetchRoundFunc, in <-chan Event, ask round, out chan<- Event) {
	send := func(ev Event) bool {
		select {
		case out <- ev:
			return true
		case <-ctx.Done():
			return false
		}
	}
	ours := func(name string) bool {
		return name != "" && name == fetchName || q.Advisor != "" && name == advisorTool
	}
	advised := 0
	for n := 1; ; n++ {
		var col collector
		var stop string
		hideTool := false
		for ev := range in {
			if ev.Kind == KAlive || ev.Kind == KServerBlock {
				continue
			}
			col.add(ev)
			switch ev.Kind {
			case KStart:
				hideTool = false
			case KUsage:
			case KStop:
				hideTool = false
				stop = ev.Stop
				continue
			case KError:
				send(ev)
				return
			case KToolStart:
				hideTool = ours(ev.Name)
				if hideTool {
					continue
				}
			case KToolArgs:
				if hideTool {
					continue
				}
			default:
				hideTool = false
			}
			if !send(ev) {
				return
			}
		}
		res := col.finish()
		var calls []Part
		for i, p := range res.Parts {
			if p.Kind == ToolCall && ours(p.Name) {
				if p.ID == "" {
					kind := "fetch"
					if p.Name == advisorTool {
						kind = advisorTool
					}
					p.ID = fmt.Sprintf("call_%s_%d_%d", kind, n, i)
				}
				calls = append(calls, p)
			}
		}
		if len(calls) == 0 || n > 4 {
			if stop == "" {
				stop = "stop"
			}
			send(Event{Kind: KStop, Stop: stop})
			return
		}
		results := make([]Part, len(calls))
		events := make([]Event, len(calls))
		for i, c := range calls {
			if c.Name == advisorTool {
				advised++
				results[i], events[i] = s.adviceRound(ctx, q, res.Parts[:i], c, advised)
				continue
			}
			var a fetchArgs
			if err := json.Unmarshal(c.Args, &a); err != nil {
				results[i] = Part{Kind: ToolResult, CallID: c.ID, Text: "web_fetch: invalid arguments", IsError: true}
				continue
			}
			got, err := fetchFn(ctx, a)
			if err != nil {
				results[i] = Part{Kind: ToolResult, CallID: c.ID, Text: err.Error(), IsError: true}
				continue
			}
			results[i] = Part{Kind: ToolResult, CallID: c.ID, Text: got}
			events[i] = fetchCardEvent(a, got, nil)
		}
		if ctx.Err() != nil {
			return
		}
		for _, ev := range events {
			if ev.Kind != 0 && !send(ev) {
				return
			}
		}
		q.Messages = append(q.Messages, Message{Role: "assistant", Parts: res.Parts})
		q.Messages = append(q.Messages, Message{Role: "user", Parts: results})
		q.Tools = nil
		q.ToolChoice = ""
		in, _, _ = ask(ctx, q)
		if in == nil {
			return
		}
	}
}
