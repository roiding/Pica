package gui

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// #5781: a provider's Socket, set with `magpie provider set <id>
// socket=on`, opens in the editor as set, a Save that leaves it out keeps
// it, and the editor's tick saves it either way.
func TestProviderSaveSocket(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	mux := http.NewServeMux()
	providerRoutes(mux, nil)
	post := func(body string) {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("POST", "/api/provider/save", strings.NewReader(body)))
		if w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
	}
	info := func(id string) providerJSON {
		t.Helper()
		p, err := provider.Find(id)
		if err != nil {
			t.Fatal(err)
		}
		in := providerInfo(*p, nil)
		if in.Socket != p.Socket {
			t.Fatalf("%s: the editor is shown %q, saved %q", id, in.Socket, p.Socket)
		}
		return in
	}
	if err := provider.Save(provider.Provider{ID: "relay", Name: "Relay", Key: "sk-r", Responses: "https://relay.example/v1", Socket: provider.SocketOn}); err != nil {
		t.Fatal(err)
	}
	if got := info("relay"); !got.TakesSocket || got.Socket != "on" {
		t.Fatalf("set on from the CLI: takes %v, shown %q", got.TakesSocket, got.Socket)
	}
	edit := `{"id":"relay","from":"relay","name":"Relay","key":"","responses":"https://relay.example/v1","models":[],"headers":{}`
	post(edit + `}`)
	if info("relay").Socket != "on" {
		t.Fatal("a Save that left it out dropped the CLI's on")
	}
	post(edit + `,"socket":""}`)
	if info("relay").Socket != "" {
		t.Fatal("unticked in the editor, still saved")
	}
	post(edit + `,"socket":"auto"}`)
	if info("relay").Socket != "auto" {
		t.Fatal("ticked in the editor, not saved auto")
	}
	// KawaiiZapic on X: OpenAI's own API goes over the socket unset, so
	// unticked there it is saved off, and ticked again unset
	if err := provider.Save(provider.Provider{ID: "oai", Name: "OpenAI", Key: "sk-o", Responses: "https://api.openai.com/v1"}); err != nil {
		t.Fatal(err)
	}
	oai := `{"id":"oai","from":"oai","name":"OpenAI","key":"","responses":"https://api.openai.com/v1","models":[],"headers":{}`
	post(oai + `,"socket":"off"}`)
	if info("oai").Socket != provider.SocketOff {
		t.Fatal("unticked on OpenAI's API, not saved off")
	}
	post(oai + `,"socket":""}`)
	if info("oai").Socket != "" {
		t.Fatal("ticked again on OpenAI's API, not saved unset")
	}
	post(`{"id":"chat","name":"Chat","key":"sk-c","chat":"https://chat.example/v1","icon":"generic","new":true}`)
	if info("chat").TakesSocket {
		t.Error("a provider without a Responses URL is offered the socket")
	}
}

func TestProviderSaveResponsesSocketEntry(t *testing.T) {
	sandboxHome(t)
	if err := provider.Save(provider.Provider{ID: "socket-test", Name: "Socket", Responses: "https://relay.example/v1", Key: "k"}); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	providerRoutes(mux, nil)
	for _, c := range []struct{ value, want string }{{`"off"`, "off"}, {`null`, "off"}, {`"auto"`, "auto"}, {`"on"`, "on"}, {`"default"`, ""}} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("POST", "/api/provider/save", strings.NewReader(`{"id":"socket-test","from":"socket-test","name":"Socket","responses":"https://relay.example/v1","socket":`+c.value+`}`)))
		if w.Code != 200 {
			t.Errorf("socket=%s: %d %s", c.value, w.Code, w.Body.String())
			continue
		}
		p, err := provider.Find("socket-test")
		if err != nil {
			t.Fatal(err)
		}
		if in := providerInfo(*p, nil); in.Socket != c.want || !in.TakesSocket {
			t.Errorf("socket=%s after save: socket %q, takes %v", c.value, in.Socket, in.TakesSocket)
		}
	}
	for _, body := range []string{
		`{"id":"socket-test","from":"socket-test","name":"Socket","responses":"https://relay.example/v1","socket":"sometimes"}`,
	} {
		before, err := os.ReadFile(provider.Path())
		if err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("POST", "/api/provider/save", strings.NewReader(body)))
		if w.Code < 400 {
			t.Errorf("unsupported socket accepted: %d %s", w.Code, w.Body.String())
		}
		after, err := os.ReadFile(provider.Path())
		if err != nil || string(before) != string(after) {
			t.Errorf("a rejected socket changed providers.json: %v", err)
		}
	}
}
