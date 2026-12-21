package update

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

// A feed may carry a legacy signed SHA256SUMS list; Pica releases use the
// SHA-256 digest GitHub computes for each asset and serves over the API's
// TLS connection. Release.verify supports both: a release with Signed is
// checked against the embedded key and the signed list wins; an unsigned
// release must carry a valid digest for every installable asset.
// MAGPIE_UPDATE_FEED is an explicitly configured custom feed, whose
// unsigned releases still need those digests.
//
// signingKey is the public half (base64, raw 32 bytes) of the release
// signing key. A var for tests.
var signingKey = "3XuYQEohIRDF+zxGQry1iXGZ1cfKYFX3vsST6GSSbYQ="

// firstAttested is the first signed release whose files carry a GitHub
// build attestation. Unsigned Pica releases are verified by GitHub's
// asset digest alone and carry none.
const firstAttested = "0.1.3891"

// Signed is a release's SHA256SUMS as published and its ed25519 signature
// (base64).
type Signed struct {
	Sums string `json:"sums"`
	Sig  string `json:"sig"`
}

// verify checks rel against the embedded key and, when it is signed, sets
// each asset's SHA256 to the signed list's and drops the files that list
// doesn't name. A release that must be signed and isn't, whose signature
// fails, or whose feed hash differs from the signed one is an error. An
// unsigned release must name at least one asset, each with a SHA-256;
// its trust root is GitHub's API digest, not Magpie's signing key.
func (rel *Release) verify() error {
	if len(rel.Assets) == 0 {
		return errors.New("release names no installable asset")
	}
	if rel.Signed == nil {
		for name, a := range rel.Assets {
			if len(a.SHA256) != 64 {
				return fmt.Errorf("release %s: %s has no SHA-256 digest from GitHub; not installed", rel.Version, name)
			}
			if _, err := hex.DecodeString(a.SHA256); err != nil {
				return fmt.Errorf("release %s: %s has an invalid SHA-256 digest; not installed", rel.Version, name)
			}
		}
		return nil
	}
	pub, err := base64.StdEncoding.DecodeString(signingKey)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return errors.New("update signing key is not valid")
	}
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(rel.Signed.Sig))
	if err != nil || len(sig) != ed25519.SignatureSize {
		return fmt.Errorf("release %s: the signature is not valid; not installed", rel.Version)
	}
	msg := "magpie release " + rel.Version + "\n" + rel.Signed.Sums
	if !ed25519.Verify(pub, []byte(msg), sig) {
		return fmt.Errorf("release %s: the signature does not match; not installed", rel.Version)
	}
	sums := map[string]string{}
	for _, line := range strings.Split(rel.Signed.Sums, "\n") {
		f := strings.Fields(line)
		if len(f) != 2 {
			continue
		}
		if b, err := hex.DecodeString(f[0]); err != nil || len(b) != 32 {
			continue
		}
		sums[strings.TrimPrefix(f[1], "*")] = strings.ToLower(f[0])
	}
	for name, a := range rel.Assets {
		want, ok := sums[name]
		if !ok {
			delete(rel.Assets, name)
			continue
		}
		if a.SHA256 != "" && !strings.EqualFold(a.SHA256, want) {
			return fmt.Errorf("release %s: the feed's checksum for %s is not the signed one; not installed", rel.Version, name)
		}
		a.SHA256 = want
		a.attest = !Newer(firstAttested, rel.Version)
		rel.Assets[name] = a
	}
	return nil
}
