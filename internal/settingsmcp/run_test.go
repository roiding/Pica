package settingsmcp

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/gateway"
)

// A bridge pointed at the gateway's LAN address must use the sharing key,
// just as an agent wired to that address does. The built-in token is
// accepted only for loopback requests.
func TestBridgeUsesLANKeyForNonLoopbackGateway(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("PICA_ADDR", "192.0.2.1:4425") // the gateway pinned to that address
	if err := access.ConfigureLAN(true, false); err != nil {
		t.Fatal(err)
	}
	want := access.LANSecret()
	if want == "" {
		t.Fatal("LAN key was not created")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer "+want {
			http.Error(w, "wrong authorization: "+got, http.StatusUnauthorized)
			return
		}
		b, _ := io.ReadAll(r.Body)
		var m struct{ ID json.RawMessage }
		json.Unmarshal(b, &m)
		json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": map[string]any{}})
	}))
	defer srv.Close()
	client := &http.Client{Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		r.URL.Scheme, r.URL.Host = strings.SplitN(srv.URL, "://", 2)[0], strings.SplitN(srv.URL, "://", 2)[1]
		return http.DefaultTransport.RoundTrip(r)
	})}
	var out bytes.Buffer
	b := &bridge{base: "http://192.0.2.1:4425", path: gateway.SettingsMCPPath, title: "Magpie Settings", client: client, out: &out}
	if err := relay(strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize"}`+"\n"), b); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"id":1`) || strings.Contains(out.String(), "401") {
		t.Fatalf("bridge output: %q", out.String())
	}
}

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
