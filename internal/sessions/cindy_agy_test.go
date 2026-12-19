package sessions

import (
	"strings"
	"testing"
)

func agyConversationIDIs(got, id string) bool {
	return got == id || strings.HasSuffix(got, "-"+id)
}

func findAgyConversation(t *testing.T, ss []Session, id string) Session {
	t.Helper()
	var found []Session
	for _, s := range ss {
		if s.Agent == "agy" && agyConversationIDIs(s.ID, id) {
			found = append(found, s)
		}
	}
	if len(found) != 1 {
		t.Fatalf("want one agy session ending in %s, got %+v", id, found)
	}
	return found[0]
}
