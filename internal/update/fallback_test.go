package update

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yetone/magpie/internal/settings"
)

// fallbackWorld is a fake GitHub with a signed release and a feed host
// that refuses every connection, the way a company allow list that lets
// only github.com through does (ssharpcc on X).
type fallbackWorld struct {
	srv        *httptest.Server
	body       []byte
	asset      string
	limited    bool // the API answers 403, as when anonymous asks run out
	digestOnly bool // the release lists only GitHub's asset digest, no legacy SHA256SUMS
	sums, sig  string
	feedHits   atomic.Int32
	apiHits    atomic.Int32
	dlHits     atomic.Int32
	// latestHits counts asks of the release API's /releases/latest
	latestHits atomic.Int32
	listHits   atomic.Int32
	// notes are the release list's pages (GitHub's API), newest first
	notes [][]ghRelease
}

func newFallbackWorld(t *testing.T, version string) *fallbackWorld {
	t.Helper()
	w := &fallbackWorld{body: []byte("the new pica"), asset: BinaryAsset()}
	h := sha256.Sum256(w.body)
	w.sums = hex.EncodeToString(h[:]) + "  " + w.asset + "\n" + strings.Repeat("ab", 32) + "  other-file\n"
	pub, priv, _ := ed25519.GenerateKey(nil)
	old := signingKey
	signingKey = base64.StdEncoding.EncodeToString(pub)
	t.Cleanup(func() { signingKey = old })
	w.sig = base64.StdEncoding.EncodeToString(ed25519.Sign(priv, []byte("magpie release "+version+"\n"+w.sums)))

	tag := "v" + version
	dl := "/" + releaseRepo + "/releases/download/" + tag + "/"
	w.srv = httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/" + releaseRepo + "/releases":
			w.listHits.Add(1)
			if w.limited {
				http.Error(rw, "rate limit exceeded", 403)
				return
			}
			page, _ := strconv.Atoi(r.URL.Query().Get("page"))
			if page < 1 || page > len(w.notes) {
				rw.Write([]byte("[]"))
				return
			}
			json.NewEncoder(rw).Encode(w.notes[page-1])
		case "/repos/" + releaseRepo + "/releases/latest", "/repos/" + releaseRepo + "/releases/tags/" + tag:
			w.apiHits.Add(1)
			if strings.HasSuffix(r.URL.Path, "/latest") {
				w.latestHits.Add(1)
			}
			if w.limited {
				http.Error(rw, "rate limit exceeded", 403)
				return
			}
			type ghAsset struct {
				Name    string `json:"name"`
				URL     string `json:"url"`
				Browser string `json:"browser_download_url"`
				Size    int64  `json:"size"`
				Digest  string `json:"digest"`
			}
			assets := []ghAsset{{
				Name:    w.asset,
				URL:     w.srv.URL + "/repos/" + releaseRepo + "/releases/assets/1",
				Browser: w.srv.URL + dl + w.asset,
				Size:    int64(len(w.body)),
				Digest:  "sha256:" + hex.EncodeToString(h[:]),
			}}
			if !w.digestOnly {
				assets = append(assets, ghAsset{
					Name:    "SHA256SUMS",
					URL:     w.srv.URL + "/repos/" + releaseRepo + "/releases/assets/2",
					Browser: w.srv.URL + dl + "SHA256SUMS",
					Size:    int64(len(w.sums)),
				}, ghAsset{
					Name:    "SHA256SUMS.sig",
					URL:     w.srv.URL + "/repos/" + releaseRepo + "/releases/assets/3",
					Browser: w.srv.URL + dl + "SHA256SUMS.sig",
					Size:    int64(len(w.sig) + 1),
				})
			}
			json.NewEncoder(rw).Encode(map[string]any{
				"tag_name": tag,
				"body":     "notes here",
				"html_url": w.srv.URL + "/" + releaseRepo + "/releases/tag/" + tag,
				"assets":   assets,
			})
		case "/" + releaseRepo + "/releases/latest":
			w.latestHits.Add(1)
			http.Redirect(rw, r, "/"+releaseRepo+"/releases/tag/"+tag, http.StatusFound)
		case dl + "SHA256SUMS":
			if w.digestOnly {
				http.NotFound(rw, r)
				return
			}
			rw.Write([]byte(w.sums))
		case dl + "SHA256SUMS.sig":
			if w.digestOnly {
				http.NotFound(rw, r)
				return
			}
			rw.Write([]byte(w.sig + "\n"))
		case dl + w.asset:
			w.dlHits.Add(1)
			rw.Write(w.body)
		default:
			http.NotFound(rw, r)
		}
	}))
	t.Cleanup(w.srv.Close)

	oldWeb, oldAPI, oldFeed := githubWeb, githubAPI, siteFeed
	githubWeb, githubAPI = w.srv.URL, w.srv.URL
	// the site's feed: a port nobody listens on
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	siteFeed = "http://" + l.Addr().String() + "/api/latest"
	l.Close()
	t.Cleanup(func() { githubWeb, githubAPI, siteFeed = oldWeb, oldAPI, oldFeed })
	t.Setenv("MAGPIE_UPDATE_FEED", "")
	stableFor(t, "")
	quickRetries(t)
	return w
}

// The feed host refuses connections: the release is read from GitHub,
// checked against the embedded key when it carries one, and its file
// downloaded from GitHub and installed by hash.
func TestUpdateWorksFromGitHubWhenTheFeedIsUnreachable(t *testing.T) {
	w := newFallbackWorld(t, "0.1.4000")
	rel, err := Latest(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if rel.Version != "0.1.4000" || rel.Signed == nil {
		t.Fatalf("release %+v", rel)
	}
	if rel.Notes != "notes here" {
		t.Fatalf("notes %q", rel.Notes)
	}
	exe := filepath.Join(t.TempDir(), "pica")
	staged, err := stageBinaryFor(context.Background(), rel.Assets[w.asset], exe)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(staged); string(b) != string(w.body) {
		t.Fatalf("staged %q", b)
	}
	if w.dlHits.Load() != 1 {
		t.Fatalf("file asked %d times", w.dlHits.Load())
	}
}

// A rate-limited API gives no asset list or GitHub SHA-256 digest, so no
// release can be verified from the redirect's bare tag.
func TestGitHubRateLimitedGivesNoInstallableRelease(t *testing.T) {
	w := newFallbackWorld(t, "0.1.4000")
	w.limited = true
	if rel, err := Latest(context.Background()); err == nil {
		t.Fatalf("got %+v", rel)
	}
	if w.dlHits.Load() != 0 {
		t.Fatal("a file was downloaded")
	}
}

// A legacy signed release GitHub lists with a signature that isn't the
// key's is refused.
func TestGitHubFallbackRefusesABadSignature(t *testing.T) {
	for _, bad := range []string{"wrong key", "other sums", "no sig", "junk"} {
		t.Run(bad, func(t *testing.T) {
			w := newFallbackWorld(t, "0.1.4000")
			switch bad {
			case "wrong key":
				_, priv, _ := ed25519.GenerateKey(nil)
				w.sig = base64.StdEncoding.EncodeToString(ed25519.Sign(priv, []byte("magpie release 0.1.4000\n"+w.sums)))
			case "other sums": // a swapped file with a hash that matches it
				h := sha256.Sum256([]byte("evil"))
				w.sums = hex.EncodeToString(h[:]) + "  " + w.asset + "\n"
			case "no sig":
				w.sig = ""
			case "junk":
				w.sig = "not base64!!"
			}
			if rel, err := Latest(context.Background()); err == nil {
				t.Fatalf("accepted %+v", rel)
			}
			if w.dlHits.Load() != 0 {
				t.Fatal("a file was downloaded")
			}
		})
	}
}

// A release signed for another version can't be passed off as the tag's.
func TestGitHubFallbackBindsTheVersion(t *testing.T) {
	w := newFallbackWorld(t, "0.1.4000")
	pub, priv, _ := ed25519.GenerateKey(nil)
	signingKey = base64.StdEncoding.EncodeToString(pub)
	w.sig = base64.StdEncoding.EncodeToString(ed25519.Sign(priv, []byte("magpie release 0.1.3999\n"+w.sums)))
	if _, err := Latest(context.Background()); err == nil {
		t.Fatal("accepted a signature for another version")
	}
}

// A Pica release is unsigned and verified by the SHA-256 digest GitHub's
// API gives for each asset.
func TestGitHubFallbackUsesGitHubDigest(t *testing.T) {
	w := newFallbackWorld(t, "0.1.4000")
	w.digestOnly = true
	rel, err := Latest(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if rel.Version != "0.1.4000" || rel.Signed != nil {
		t.Fatalf("release %+v", rel)
	}
	h := sha256.Sum256(w.body)
	if got, want := rel.Assets[w.asset].SHA256, hex.EncodeToString(h[:]); got != want {
		t.Fatalf("asset digest %q, want %q", got, want)
	}
	staged, err := stageBinaryFor(context.Background(), rel.Assets[w.asset], filepath.Join(t.TempDir(), "pica"))
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(staged); string(b) != string(w.body) || w.dlHits.Load() != 1 {
		t.Fatalf("staged %q, GitHub asked %d", b, w.dlHits.Load())
	}
}

// A failed custom feed falls back to Pica's GitHub release.
func TestCustomFeedFallsBackToGitHub(t *testing.T) {
	w := newFallbackWorld(t, "0.1.4000")
	t.Setenv("MAGPIE_UPDATE_FEED", "http://127.0.0.1:1/api/latest")
	rel, err := Latest(context.Background())
	if err != nil || rel.Version != "0.1.4000" || w.apiHits.Load() == 0 {
		t.Fatalf("automatic: err %v, release %+v, GitHub API %d", err, rel, w.apiHits.Load())
	}
}

// A feed that names its files on the site gets their github.com address
// too, so a network without the site downloads them from GitHub.
func TestFeedFilesGetTheirGitHubAddress(t *testing.T) {
	rel := &Release{Version: "0.1.4000", Assets: map[string]Asset{
		"a": {URL: Site + "/dl/v0.1.4000/a"},
		"b": {URL: "https://github.com/x/y/releases/download/v1/b"},
		"c": {URL: Site + "/dl/v0.1.4000/c", GitHub: "https://github.com/keep"},
	}}
	rel.githubAddresses()
	if got := rel.Assets["a"].GitHub; got != githubWeb+"/"+releaseRepo+"/releases/download/v0.1.4000/a" {
		t.Fatalf("a: %q", got)
	}
	if rel.Assets["b"].GitHub != "" || rel.Assets["c"].GitHub != "https://github.com/keep" {
		t.Fatalf("b, c: %+v %+v", rel.Assets["b"], rel.Assets["c"])
	}
}
