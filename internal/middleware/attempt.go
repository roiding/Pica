package middleware

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/MoeForge/moejs"

	"github.com/yetone/magpie/internal/gwmw"
)

var _ gwmw.Attempts = (*Run)(nil)

func (r *Run) Attempt(body []byte, to gwmw.To, attempt gwmw.Attempt, target gwmw.Target) gwmw.Repair {
	if r == nil {
		return gwmw.Repair{}
	}
	defer r.letGo()
	b, _ := json.Marshal(to)
	a, _ := json.Marshal(struct {
		Status   int    `json:"status"`
		Response []byte `json:"response,omitempty"`
		Error    []byte `json:"error,omitempty"`
	}{Status: attempt.Status, Response: attempt.Body, Error: attempt.Error})
	tb, _ := json.Marshal(target)
	for i, m := range r.set.list {
		if !m.hasAttempt || r.out[i] {
			continue
		}
		if !m.scope.watch(target) {
			continue
		}
		in, ctx, err := r.acquire(i)
		if err == nil {
			realm := in.rt.Realm()
			providerV, err := in.rt.ParseJSON(b)
			if err == nil {
				err = realm.SetV(ctx, realm.KeyFromGoString("provider"), providerV)
			}
			if err == nil {
				attemptV, err := in.rt.ParseJSON(a)
				if err == nil {
					err = realm.SetV(ctx, realm.KeyFromGoString("attempt"), attemptV)
				}
			}
			if err == nil {
				targetV, err := in.rt.ParseJSON(tb)
				if err == nil {
					err = realm.SetV(ctx, realm.KeyFromGoString("target"), targetV)
				}
			}
		}
		if err != nil {
			m.fail("onAttempt", err)
			continue
		}
		out, err := r.apply(i, m.onAttempt, attemptLimit, body, &attempt.Status)
		if errors.Is(err, errDropped) {
			m.fail("onAttempt", errors.New("returned null; a request can't be dropped"))
			continue
		}
		if err != nil {
			m.fail("onAttempt", err)
			continue
		}
		if out == nil {
			continue
		}
		var said struct {
			Retry   bool            `json:"retry"`
			Body    json.RawMessage `json:"body"`
			Request json.RawMessage `json:"request"`
		}
		var wrapper map[string]json.RawMessage
		if json.Unmarshal(out, &wrapper) != nil {
			m.fail("onAttempt", errors.New("returned neither an object, null nor undefined"))
			continue
		}
		// A plugin may return the body as a plain object, which can
		// itself have a "body" field. A repair wrapper has only the
		// wrapper's own keys, and its body/request is an object or an
		// array in the agent's API; anything else is the new body.
		_, hasRetry := wrapper["retry"]
		bodyValue, hasBody := wrapper["body"]
		requestValue, hasRequest := wrapper["request"]
		object := func(value json.RawMessage) bool {
			trimmed := strings.TrimSpace(string(value))
			return strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[")
		}
		wrapped := (hasRetry || hasBody && object(bodyValue) || hasRequest && object(requestValue)) &&
			len(wrapper) == boolInt(hasRetry)+boolInt(hasBody)+boolInt(hasRequest)
		if !wrapped {
			body = out
			continue
		}
		if json.Unmarshal(out, &said) != nil {
			m.fail("onAttempt", errors.New("returned neither an object, null nor undefined"))
			continue
		}
		replacement := said.Body
		if len(replacement) == 0 {
			replacement = said.Request
		}
		if len(replacement) > 0 {
			body = replacement
		}
		if said.Retry {
			return gwmw.Repair{Body: body, Retry: true}
		}
	}
	return gwmw.Repair{Body: body}
}

func boolInt(ok bool) int {
	if ok {
		return 1
	}
	return 0
}
