package provider

import "testing"

func TestSIWCNameKeptBefore(t *testing.T) {
	auth := func(client string) []byte {
		return []byte(`{"clientId":"` + client + `","hostId":"h","access":"a","refresh":"r"}`)
	}
	ls := []savedLogin{
		{Agent: ChatGPTAPIID, User: "me@example.com", Auth: auth("oaiapp_old")},
		{Agent: "codex", User: "me@example.com · 2"},
	}
	for _, tt := range []struct {
		client, want string
	}{
		{"oaiapp_old", "me@example.com"},
		{"oaiapp_new", "me@example.com · 2"},
	} {
		if got := siwcName(ls, savedLogin{Agent: ChatGPTAPIID, User: "me@example.com", Auth: auth(tt.client)}); got != tt.want {
			t.Errorf("%s: %q, want %q", tt.client, got, tt.want)
		}
	}
	broken := []savedLogin{{Agent: ChatGPTAPIID, User: "me@example.com", Auth: []byte(`{}`)}}
	if got := siwcName(broken, savedLogin{Agent: ChatGPTAPIID, User: "me@example.com", Auth: auth("oaiapp_new")}); got != "me@example.com" {
		t.Errorf("over an unreadable record: %q", got)
	}
	// other agents' names are theirs
	if got := siwcName(ls, savedLogin{Agent: "grok", User: "me@example.com", Auth: auth("oaiapp_new")}); got != "me@example.com" {
		t.Errorf("grok: %q", got)
	}
}
