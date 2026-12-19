package gateway

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"
)

func fetchURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestFetchPageReadsAPage(t *testing.T) {
	fresh(t)
	gbk := []byte("<html><head><meta charset=\"gbk\"><title>\xd6\xd0\xce\xc4</title></head><body><p>\xc4\xe3\xba\xc3</p></body></html>") // 中文, 你好
	long := strings.Repeat("abcdefghij", 50)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/page":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Write([]byte(`<!doctype html><html><head><title> Go  1.27 notes </title><style>body{color:red}</style><script>alert("no")</script></head>
<body><nav><a href="/"><svg></svg></a></nav><h1> Release   notes</h1>
<p>Go 1.27 is <b>out</b>. See <a href="/dl/?v=1.27">the downloads</a> &amp; <a href="#top">top</a>.</p>
<ul><li> faster <code>go test</code></li><li>new <a href="https://pkg.go.dev/iter"> iter </a></li></ul>
<pre>go install golang.org/dl/go1.27@latest
go1.27 download</pre><div hidden>secret</div><noscript>enable js</noscript></body></html>`))
		case "/gbk":
			w.Header().Set("Content-Type", "text/html")
			w.Write(gbk)
		case "/long":
			w.Header().Set("Content-Type", "text/plain")
			w.Write([]byte(long))
		case "/old":
			http.Redirect(w, r, "/page", http.StatusFound)
		case "/png":
			w.Header().Set("Content-Type", "image/png")
			w.Write([]byte("\x89PNG\r\n\x1a\n"))
		default:
			w.Header().Set("Content-Type", "text/html")
			w.WriteHeader(404)
			w.Write([]byte("<h1>Not here</h1>"))
		}
	}))
	t.Cleanup(srv.Close)
	was := webFetchClient
	webFetchClient = srv.Client()
	t.Cleanup(func() { webFetchClient = was })

	title, text, final, err := fetchPage(context.Background(), fetchURL(t, srv.URL+"/old"))
	if err != nil {
		t.Fatalf("fetchPage: %v", err)
	}
	got := fetchPart(final, title, text, 0, webFetchChars)
	want := "URL: " + srv.URL + "/page\nTitle: Go 1.27 notes\n\n" +
		"# Release notes\n\n" +
		"Go 1.27 is out. See [the downloads](" + srv.URL + "/dl/?v=1.27) & top.\n\n" +
		"- faster `go test`\n- new [iter](https://pkg.go.dev/iter)\n\n" +
		"```\ngo install golang.org/dl/go1.27@latest\ngo1.27 download\n```"
	if got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}

	title, text, final, err = fetchPage(context.Background(), fetchURL(t, srv.URL+"/gbk"))
	if err != nil {
		t.Fatalf("fetchPage gbk: %v", err)
	}
	if got := fetchPart(final, title, text, 0, webFetchChars); !strings.Contains(got, "Title: 中文") || !strings.HasSuffix(got, "你好") {
		t.Fatalf("gbk: %q", got)
	}

	// in parts: 200 characters, then on from where it says
	title, text, final, err = fetchPage(context.Background(), fetchURL(t, srv.URL+"/long"))
	if err != nil {
		t.Fatalf("fetchPage long: %v", err)
	}
	got = fetchPart(final, title, text, 0, 200)
	if !strings.Contains(got, "\n\n"+long[:200]+"\n\n[300 more characters: call web_fetch with offset=200 to read on]") {
		t.Fatalf("first part: %q", got)
	}
	got = fetchPart(final, title, text, 400, 200)
	if !strings.HasSuffix(got, "\n\n"+long[400:]) {
		t.Fatalf("last part: %q", got)
	}
	got = fetchPart(final, title, text, 900, webFetchChars)
	if !strings.Contains(got, "none from offset 900") {
		t.Fatalf("past the end: %q", got)
	}

	for path, says := range map[string]string{"/png": "image/png, not a page of text", "/gone": "404 Not Found: # Not here"} {
		if _, _, _, err := fetchPage(context.Background(), fetchURL(t, srv.URL+path)); err == nil || !strings.Contains(err.Error(), says) {
			t.Fatalf("%s: %v", path, err)
		}
	}
}

// fetchPage downloads only from the public internet, as a caller's image
// is: a URL at this computer, the user's network, the cloud metadata
// address, or a name that resolves to one of them is refused before any
// connection, and so is a URL that isn't http(s).
func TestFetchPageOnlyPublic(t *testing.T) {
	fresh(t)
	hit := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hit = true; w.Write([]byte("private")) }))
	t.Cleanup(srv.Close)
	was := lookupIP
	lookupIP = func(_ context.Context, host string) ([]netip.Addr, error) {
		if host == "intranet.test" {
			return []netip.Addr{netip.MustParseAddr("10.1.2.3")}, nil
		}
		return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
	}
	t.Cleanup(func() { lookupIP = was })
	for _, u := range []string{srv.URL + "/", "http://localhost:" + strings.Split(srv.URL, ":")[2] + "/", "http://intranet.test/", "http://169.254.169.254/latest/meta-data/", "http://[::1]/", "http://192.168.1.1/"} {
		if _, _, _, err := fetchPage(context.Background(), fetchURL(t, u)); err == nil || !strings.Contains(err.Error(), "private address") {
			t.Fatalf("%s: %v", u, err)
		}
	}
	for _, u := range []string{"file:///etc/passwd", "ftp://example.com/", "gopher://x/", "example.com", ""} {
		if _, _, _, err := fetchPage(context.Background(), fetchURL(t, u)); err == nil || !strings.Contains(err.Error(), "isn't an http(s) URL") {
			t.Fatalf("%q: %v", u, err)
		}
	}
	if hit {
		t.Fatal("a private address was reached")
	}
}
