package provider

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/catalog"
)

func mustJSONRaw(t *testing.T, value any) json.RawMessage {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func modelIDs(models []catalog.Model) []string {
	var ids []string
	for _, model := range models {
		ids = append(ids, model.ID)
	}
	return ids
}

func waitPast(t *testing.T, id, state string) SignInState {
	t.Helper()
	for end := time.Now().Add(signInDeadline); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if signIn, _ := SignInStatus(id); signIn.State != state {
			return signIn
		}
	}
	t.Fatalf("still %s after %s", state, signInDeadline)
	return SignInState{}
}
