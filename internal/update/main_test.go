package update

import (
	"testing"

	"github.com/yetone/magpie/internal/testenv"
)

// The tests run in a home of their own, never the user's real files, and
// the attestation API and any legacy bundle host are addresses nothing
// listens on: a test that signs a release must not reach GitHub or a
// first-party site (attest_test.go serves its own).
func TestMain(m *testing.M) {
	attestAPI = "http://127.0.0.1:1"
	attestSite = "http://127.0.0.1:1"
	testenv.Main(m)
}
