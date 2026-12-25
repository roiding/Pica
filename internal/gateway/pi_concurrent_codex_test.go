package gateway

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Two turns at once on one Codex (ChatGPT) sign-in are both out at the
// vendor at once: the second is not held in "routing" until the first has
// been answered (tmr11235 on X, v0.1.3852).
func TestTwoTurnsOnCodexAreOutTogether(t *testing.T) {
	for _, socket := range []bool{false, true} {
		t.Run(fmt.Sprint("socket=", socket), func(t *testing.T) { twoTurnsOnCodex(t, socket) })
	}
}

func twoTurnsOnCodex(t *testing.T, socket bool) {
	if socket {
		socketOn(t)
	}
	noRests() // a rest an earlier test left must not hold this account (#6717)
	t.Cleanup(noRests)

	var out, peak atomic.Int32
	release := make(chan struct{})
	var once sync.Once
	hold := func() {
		n := out.Add(1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		if n >= 2 {
			once.Do(func() { close(release) })
		}
		select { // a slow answer: held until the other one is out too
		case <-release:
		case <-time.After(5 * time.Second):
		}
		out.Add(-1)
	}
	reply := sse(
		`event: response.created`+"\n"+`data: {"type":"response.created","response":{"id":"r1","model":"gpt-6.1-sol"}}`,
		`event: response.output_text.delta`+"\n"+`data: {"type":"response.output_text.delta","delta":"pong"}`,
		`event: response.completed`+"\n"+`data: {"type":"response.completed","response":{"id":"r1","usage":{"input_tokens":7,"output_tokens":1}}}`)
	var h0 http.Handler
	if socket {
		f := &fakeSocketBackend{keep: false, frames: func(socketTurn) []string {
			hold()
			return wholeReply(socketTurn{})
		}}
		h0 = f
	} else {
		first := strings.SplitAfter(reply, "\n\n")[0]
		h0 = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			io.Copy(io.Discard, r.Body)
			w.Header()["Content-Type"] = nil
			io.WriteString(w, first)
			w.(http.Flusher).Flush()
			hold() // mid-reply: the first has begun answering
			io.WriteString(w, strings.TrimPrefix(reply, first))
		})
	}
	chatgpt(t, h0.ServeHTTP)

	const body = `{"model":"gpt-6.1-sol","stream":true,"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"ping"}]}]}`
	h := New().Handler()
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec := httptest.NewRecorder()
			req := httptest.NewRequest("POST", CodexPath+"/responses", strings.NewReader(body))
			req.Header.Set("Authorization", "Bearer chatgpt-token")
			req.Header.Set("chatgpt-account-id", "acct-1")
			req.Header.Set("Accept", "text/event-stream")
			h.ServeHTTP(rec, req)
			if rec.Code != 200 {
				t.Errorf("reply: %d %s", rec.Code, rec.Body.String())
			}
		}()
	}
	wg.Wait()
	if peak.Load() < 2 {
		t.Fatalf("at most %d turn out at the vendor at once: the second waited for the first", peak.Load())
	}
}
