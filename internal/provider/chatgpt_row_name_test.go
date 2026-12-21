package provider

import (
	"testing"
)

// A remote magpie from before still names its plan's card "Codex": without
// a local codex face, this magpie keeps the name it was told.
func TestRemoteChatGPTPlanCardNamedHere(t *testing.T) {
	cards := namedRemoteCards(Provider{ID: "office", Name: "Office"}, []SubscriptionQuota{
		{Provider: "codex", Name: "Codex", User: "a@x.com", Kind: "subscription"},
		{Provider: "claude", Name: "Claude Code", User: "a@x.com", Kind: "subscription"},
	})
	if len(cards) != 2 || cards[0].Name != "Codex · Office" || cards[1].Name != "Claude Code · Office" {
		t.Fatalf("remote cards named %+v", cards)
	}
}
