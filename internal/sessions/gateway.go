package sessions

import (
	"crypto/sha256"
	"encoding/hex"
)

// Pica does not record full gateway conversations. Gateway identities and
// usage attribution remain: these helpers hash stable agent/session ids for
// names and caches that no longer have recording behind them.

func gatewayIdentity(agent, id string) string {
	b := append(append([]byte(agent), 0), id...)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
