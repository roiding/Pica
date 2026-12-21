package update

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// signedRelease is a release of version v whose files are signed by a key
// made for the test, which becomes the embedded one.
func signedRelease(t *testing.T, v string, files map[string]string) *Release {
	t.Helper()
	pub, priv, _ := ed25519.GenerateKey(nil)
	old := signingKey
	signingKey = base64.StdEncoding.EncodeToString(pub)
	t.Cleanup(func() { signingKey = old })
	t.Setenv("MAGPIE_UPDATE_FEED", "")
	var sums strings.Builder
	rel := &Release{Version: v, Assets: map[string]Asset{}}
	for name, body := range files {
		h := sha256.Sum256([]byte(body))
		sums.WriteString(hex.EncodeToString(h[:]) + "  " + name + "\n")
		rel.Assets[name] = Asset{URL: "https://x/" + name, SHA256: hex.EncodeToString(h[:])}
	}
	sig := ed25519.Sign(priv, []byte("magpie release "+v+"\n"+sums.String()))
	rel.Signed = &Signed{Sums: sums.String(), Sig: base64.StdEncoding.EncodeToString(sig)}
	return rel
}

func TestSignedReleaseAccepted(t *testing.T) {
	rel := signedRelease(t, "0.1.4000", map[string]string{"pica-linux-amd64": "bin", "pica-darwin-arm64.zip": "zip"})
	if err := rel.verify(); err != nil {
		t.Fatal(err)
	}
	if len(rel.Assets) != 2 {
		t.Fatalf("assets %v", rel.Assets)
	}
}

// A hash the feed gives for itself is replaced by the signed one, and a
// file the signed list doesn't name is dropped.
func TestSignedListGivesTheHash(t *testing.T) {
	rel := signedRelease(t, "0.1.4000", map[string]string{"a": "1"})
	a := rel.Assets["a"]
	a.SHA256 = ""
	rel.Assets["a"] = a
	rel.Assets["extra"] = Asset{URL: "https://evil/extra", SHA256: "00"}
	if err := rel.verify(); err != nil {
		t.Fatal(err)
	}
	h := sha256.Sum256([]byte("1"))
	if rel.Assets["a"].SHA256 != hex.EncodeToString(h[:]) {
		t.Fatalf("hash %q", rel.Assets["a"].SHA256)
	}
	if _, ok := rel.Assets["extra"]; ok {
		t.Fatal("an unsigned file stayed")
	}
}

func TestTamperedReleaseRefused(t *testing.T) {
	cases := map[string]func(*Release){
		"feed hash swapped": func(r *Release) {
			a := r.Assets["a"]
			a.SHA256 = strings.Repeat("ab", 32)
			r.Assets["a"] = a
		},
		"signed list swapped": func(r *Release) {
			r.Signed.Sums = strings.Repeat("ab", 32) + "  a\n"
		},
		"signature flipped": func(r *Release) {
			b, _ := base64.StdEncoding.DecodeString(r.Signed.Sig)
			b[0] ^= 1
			r.Signed.Sig = base64.StdEncoding.EncodeToString(b)
		},
		"signature garbage": func(r *Release) { r.Signed.Sig = "zz" },
		"other version":     func(r *Release) { r.Version = "0.1.4001" },
	}
	for name, tamper := range cases {
		t.Run(name, func(t *testing.T) {
			rel := signedRelease(t, "0.1.4000", map[string]string{"a": "1"})
			tamper(rel)
			if err := rel.verify(); err == nil {
				t.Fatal("accepted")
			}
		})
	}
}

// Another key's signature is no signature.
func TestSignedByOtherKeyRefused(t *testing.T) {
	rel := signedRelease(t, "0.1.4000", map[string]string{"a": "1"})
	pub, _, _ := ed25519.GenerateKey(nil)
	signingKey = base64.StdEncoding.EncodeToString(pub)
	if rel.verify() == nil {
		t.Fatal("accepted")
	}
}

// A Pica release is unsigned and every installable asset must carry the
// SHA-256 digest GitHub's API gives. A legacy signed list marks files
// after firstAttested for the build-attestation check.
func TestUnsignedReleaseNeedsGitHubDigests(t *testing.T) {
	digest := strings.Repeat("ab", 32)
	rel := &Release{Version: "0.1.4000", Assets: map[string]Asset{
		"pica-linux-amd64": {SHA256: digest},
	}}
	if err := rel.verify(); err != nil {
		t.Fatal(err)
	}
	if rel.Assets["pica-linux-amd64"].SHA256 != digest {
		t.Fatal("valid digest changed")
	}
	for name, bad := range map[string]*Release{
		"no assets":    {Version: "0.1.4000"},
		"no digest":    {Version: "0.1.4000", Assets: map[string]Asset{"a": {}}},
		"short digest": {Version: "0.1.4000", Assets: map[string]Asset{"a": {SHA256: "ab"}}},
		"bad hex":      {Version: "0.1.4000", Assets: map[string]Asset{"a": {SHA256: strings.Repeat("zz", 32)}}},
	} {
		t.Run(name, func(t *testing.T) {
			if err := bad.verify(); err == nil {
				t.Fatal("accepted a release without valid GitHub digests")
			}
		})
	}
}

// Release.verify marks the files of signed releases that carry
// attestations; Pica's digest-verified releases carry none.
func TestVerifyMarksAttestedReleases(t *testing.T) {
	rel := signedRelease(t, firstAttested, map[string]string{"a": "1"})
	if err := rel.verify(); err != nil || !rel.Assets["a"].attest {
		t.Fatalf("%v %+v", err, rel.Assets["a"])
	}
	rel = signedRelease(t, "0.1.3890", map[string]string{"a": "1"})
	if err := rel.verify(); err != nil || rel.Assets["a"].attest {
		t.Fatalf("%v %+v", err, rel.Assets["a"])
	}
	rel = &Release{Version: "0.1.4000", Assets: map[string]Asset{
		"a": {SHA256: strings.Repeat("ab", 32)},
	}}
	if err := rel.verify(); err != nil {
		t.Fatal(err)
	}
	if rel.Assets["a"].attest {
		t.Fatal("Pica's digest-verified asset was marked for legacy attestation")
	}
}

// Dropping a legacy signature leaves the release to GitHub's per-asset
// digests: the signedRelease helper already carries valid ones, while
// removing one is refused.
func TestDroppedLegacySignatureFallsBackToGitHubDigests(t *testing.T) {
	rel := signedRelease(t, "0.1.4000", map[string]string{"a": "1"})
	rel.Signed = nil
	if err := rel.verify(); err != nil {
		t.Fatalf("unsigned digest-valid release: %v", err)
	}
	a := rel.Assets["a"]
	a.SHA256 = ""
	rel.Assets["a"] = a
	if err := rel.verify(); err == nil {
		t.Fatal("accepted an unsigned release without a digest")
	}
}

// The embedded key is the one release CI signs with: a sample signed by
// the private key (UPDATE_SIGNING_KEY) with openssl, as the workflow does.
func TestEmbeddedKeyVerifiesCIsSignature(t *testing.T) {
	pub, _ := base64.StdEncoding.DecodeString(signingKey)
	msg, err := os.ReadFile("testdata/signed-sample.msg")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile("testdata/signed-sample.sig")
	sig, _ := base64.StdEncoding.DecodeString(strings.TrimSpace(string(b)))
	if !ed25519.Verify(pub, msg, sig) {
		t.Fatal("the embedded key does not verify CI's signature")
	}
}

// The feed path end to end: a tampered answer is an error, a signed one a release.
func TestLatestVerifiesTheFeed(t *testing.T) {
	rel := signedRelease(t, "0.1.4000", map[string]string{"a": "1"})
	serve := func(r *Release) string {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { json.NewEncoder(w).Encode(r) }))
		t.Cleanup(s.Close)
		return s.URL
	}
	feed := serve(rel)
	t.Setenv("MAGPIE_UPDATE_FEED", feed)
	if _, err := latestAt(context.Background(), feed, "", ""); err != nil {
		t.Fatal(err)
	}
	bad := *rel
	bad.Assets = map[string]Asset{"a": {URL: "https://evil/a", SHA256: strings.Repeat("cd", 32)}}
	badFeed := serve(&bad)
	t.Setenv("MAGPIE_UPDATE_FEED", badFeed)
	if _, err := latestAt(context.Background(), badFeed, "", ""); err == nil {
		t.Fatal("a swapped hash was taken")
	}
}
