package davsync

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

// nutstoreTestTransport sends the official Nutstore address to a local
// fake WebDAV server, so tests exercise the same URL and auth contract as
// production without leaving the machine.
type nutstoreTestTransport struct {
	base   http.RoundTripper
	target *url.URL
}

func (t nutstoreTestTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Scheme != "https" || r.URL.Host != "dav.jianguoyun.com" {
		return nil, fmt.Errorf("sync test request left Nutstore: %s", r.URL)
	}
	c := r.Clone(r.Context())
	c.Host = r.URL.Host
	u := *r.URL
	u.Scheme, u.Host = t.target.Scheme, t.target.Host
	c.URL = &u
	return t.base.RoundTrip(c)
}

// useNutstoreServer routes syncClient's Nutstore requests to srv.
func useNutstoreServer(t *testing.T, srv *httptest.Server) {
	t.Helper()
	target, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	old := syncClient
	base := old.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	syncClient = &http.Client{Transport: nutstoreTestTransport{base: base, target: target}}
	t.Cleanup(func() { syncClient = old })
}

// newFakeWebDAV is a fake WebDAV server reached through the Nutstore URL.
func newFakeWebDAV(t *testing.T) (*fakeDAV, *httptest.Server, Config) {
	t.Helper()
	f := &fakeDAV{
		files:   map[string][]byte{},
		etags:   map[string]string{},
		dirs:    map[string]bool{"/dav": true},
		cond:    true,
		putETag: true,
	}
	return newFakeWebDAVFor(t, f)
}

// newFakeWebDAVFor serves f through the Nutstore URL and returns the
// standard test setup.
func newFakeWebDAVFor(t *testing.T, f *fakeDAV) (*fakeDAV, *httptest.Server, Config) {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	useNutstoreServer(t, srv)
	return f, srv, Config{
		URL:        nutstoreURL,
		User:       "me",
		Password:   "pw",
		Passphrase: "correct horse",
		Keys:       true,
		Agents:     true,
	}
}
