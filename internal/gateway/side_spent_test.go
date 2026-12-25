package gateway

import (
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// spentModel is out only when every account routing would try is: a
// spare with room keeps the model, and a pool of one model's own leaves
// the account's others in theirs.
func TestSpentModelAcrossAccounts(t *testing.T) {
	fresh(t)
	installAccountPool(t, "https://api.openai.com/v1", "me@example.com", "spare@example.com")
	used := map[string]float64{"me@example.com": 100, "spare@example.com": 20}
	capUsage(t, used)
	p, err := provider.Find("pool")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if _, spent := spentModel(*p, "gpt-6.1-sol", provider.Chat, now); spent {
		t.Fatal("a spare account has allowance")
	}
	used["spare@example.com"] = 100
	if back, spent := spentModel(*p, "gpt-6.1-sol", provider.Chat, now); !spent || back.IsZero() {
		t.Fatalf("both accounts are out: %v %v", spent, back)
	}

	claude := provider.Provider{ID: "claude", Account: &provider.Account{Agent: "claude", User: "me@example.com"}}
	if _, spent := spentModel(claude, "claude-haiku-5-5", provider.Chat, now); !spent {
		t.Fatal("Haiku kept with Claude's five hours used up")
	}
	allowances = func(string) map[string]provider.Allowance {
		return map[string]provider.Allowance{"me@example.com": {{Used: 100, Resets: now.Add(time.Hour), Model: "opus"}}}
	}
	if _, spent := spentModel(claude, "claude-haiku-5-5", provider.Chat, now); spent {
		t.Fatal("Opus's own pool left Haiku out")
	}
	if _, spent := spentModel(claude, "claude-opus-5", provider.Chat, now); !spent {
		t.Fatal("Opus kept with its own pool used up")
	}
}
