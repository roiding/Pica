package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// Kumo31 on Discord: dsh's chat-completions and messages routes send no
// session id, so the gateway keys each request by its first prompt's hash
// (conversationID). The requests here are the ones real dsh 0.2.0-rc.2
// sent for two sessions, a turn and its title call on each route, headers
// and body as they came.
const dshFixture = "../sessions/testdata/dsh-gateway"

const dshChat, dshMsgs = "session-508e7b0a-37c0-41f7-ac62-e48ab3146111", "session-8d93476d-ca34-461c-9e8e-7031c1dedfff"

// dshRequests are the captured requests, by the session each was sent in.
var dshRequests = map[string]string{
	"completions-turn.json":  dshChat,
	"completions-title.json": dshChat,
	"messages-turn.json":     dshMsgs,
	"messages-title.json":    dshMsgs,
}

// dshRequest is a captured request's path, headers and body as dsh sent them.
func dshRequest(t *testing.T, name string) (string, http.Header, []byte) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(filepath.FromSlash(dshFixture), "requests", name))
	if err != nil {
		t.Fatal(err)
	}
	head, body, _ := bytes.Cut(b, []byte("\n"))
	var captured struct {
		Path    string            `json:"path"`
		Headers map[string]string `json:"headers"`
	}
	if err := json.Unmarshal(head, &captured); err != nil {
		t.Fatal(err)
	}
	h := http.Header{}
	for k, v := range captured.Headers {
		h.Set(k, v)
	}
	return captured.Path, h, body
}

func TestDshSessionConvsAreTheGatewayIDs(t *testing.T) {
	fresh(t)
	turns := map[string]string{}
	for name, id := range dshRequests {
		_, h, body := dshRequest(t, name)
		conv := conversationID(h, body)
		if !strings.HasPrefix(conv, "magpie-") {
			t.Fatalf("%s: dsh sent a session id now (%s); the join isn't needed for it", name, conv)
		}
		if again := conversationID(h, body); again != conv {
			t.Fatalf("%s: conversation id changed between calls: %s -> %s", name, conv, again)
		}
		if strings.HasSuffix(name, "-turn.json") {
			turns[id] = conv
		}
		t.Logf("%s %s", name, conv)
	}
	if len(turns) != 2 {
		t.Fatalf("turns for %d sessions, want 2", len(turns))
	}
	seen := map[string]string{}
	for id, conv := range turns {
		if other, ok := seen[conv]; ok {
			t.Errorf("%s: %s is also %s's turn conversation", id, conv, other)
		}
		seen[conv] = id
	}
}

// The same requests sent through the gateway are traced under those ids:
// what reaches conversationID is the body dsh sent, not one rewritten on
// the way in.
func TestDshRoutesCarryTheSessionConvs(t *testing.T) {
	fresh(t)
	turns := map[string][]string{}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/messages") {
			io.WriteString(w, `{"id":"msg_1","type":"message","role":"assistant","model":"m1","content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{"input_tokens":9,"output_tokens":1}}`)
			return
		}
		io.WriteString(w, `{"id":"c1","object":"chat.completion","model":"m1","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":9,"completion_tokens":1}}`)
	}))
	t.Cleanup(up.Close)
	if err := provider.Save(provider.Provider{ID: "fake", Name: "FAKE", Key: "k", Models: []string{"m1"}, Chat: up.URL + "/v1", Anthropic: up.URL}); err != nil {
		t.Fatal(err)
	}
	s := New()
	for name, id := range dshRequests {
		path, h, body := dshRequest(t, name)
		// only the model is changed, to one this gateway has
		body = bytes.Replace(body, []byte(`"model":"group/flash"`), []byte(`"model":"fake/m1"`), 1)
		body = bytes.Replace(body, []byte(`"stream":true`), []byte(`"stream":false`), 1)
		r := httptest.NewRequest("POST", path, bytes.NewReader(body))
		r.Header = h.Clone()
		r.Header.Del("Content-Length")
		r.Header.Del("Accept-Encoding")
		if strings.HasSuffix(name, "-turn.json") {
			// package agent names dsh by its User-Agent, which this
			// package's tests don't register: its token says the same
			r.Header.Set("Authorization", "Bearer "+TokenFor("dsh"))
		}
		wantConv := conversationID(r.Header, body)
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", name, w.Code, w.Body)
		}
		rs := s.Trace(context.Background(), 0, 0).Routes
		var last Route
		for _, x := range rs {
			if x.ID > last.ID {
				last = x
			}
		}
		// (its agent is package agent's to name: "dsh" by its User-Agent,
		// which gui's TestContextDshSessionTitles checks)
		if last.Session != "" || last.Conv != wantConv {
			t.Errorf("%s: route session %q conv %q, want no session and %q", name, last.Session, last.Conv, wantConv)
		}
		if !strings.HasSuffix(name, "-turn.json") {
			continue
		}
		// the messages of its turn identify it while the request is still
		// answering (gui's ownerLast): the one typed is that session's
		// alone, the runtime context dsh sends after it both sessions' of
		// the folder
		wantLast := dshLastConvs("dsh", body)
		if len(wantLast) != 2 {
			t.Fatalf("%s: fixture turn has %d messages, want 2", name, len(wantLast))
		}
		if !slices.Equal(last.LastConvs, wantLast) {
			t.Errorf("%s: route turn messages %v, want %v", name, last.LastConvs, wantLast)
		}
		turns[id] = wantLast
	}
	if len(turns) != 2 {
		t.Fatalf("turns for %d sessions, want 2", len(turns))
	}
	runtime := ""
	typed := map[string]string{}
	for id, convs := range turns {
		if runtime == "" {
			runtime = convs[0]
		} else if convs[0] != runtime {
			t.Errorf("%s: runtime context is %s, want %s", id, convs[0], runtime)
		}
		if other, ok := typed[convs[1]]; ok {
			t.Errorf("%s: typed message %s is also %s's", id, convs[1], other)
		}
		typed[convs[1]] = id
	}
}
