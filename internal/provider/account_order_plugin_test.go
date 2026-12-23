package provider

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/testenv"
)

// A plugin provider's accounts are arranged like a built-in's: the page
// names them by the provider's id, magpie keeps them as plugin:<id>, and
// the gateway tries them in the order dragged.
func TestAccountOrderPluginAccounts(t *testing.T) {
	bun := testenv.Bun(t)
	claudeHome(t)
	t.Setenv("MAGPIE_BUN", bun)
	t.Cleanup(plugin.Settle)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	abs, _ := filepath.Abs("../plugin/testdata/fake/index.js")
	if _, err := plugin.Add(ctx, abs); err != nil {
		t.Fatal(err)
	}
	var rows []savedLogin
	users := []string{"a@fake", "b@fake", "c@fake"}
	for _, user := range users {
		k, err := plugin.Import(ctx, "fakeco", map[string]any{"type": "oauth", "refresh": "r-" + user, "access": "a", "expires": 9e15, "accountId": user})
		if err != nil {
			t.Fatal(err)
		}
		rows = append(rows, savedLogin{Agent: "plugin:fakeco", User: user, Home: k, On: true})
	}
	saveLogins(t, rows...)
	if _, err := plugin.Providers(ctx); err != nil {
		t.Fatal(err)
	}
	id := PluginID("fakeco")
	order := []string{"c@fake", "a@fake", "b@fake"}
	for _, mode := range []string{"", Ordered, Rotate, LeastUsed} {
		if err := SetRouting(id, mode); err != nil {
			t.Fatal(err)
		}
		if err := SetAccountOrder(id, order); err != nil {
			t.Fatal(err)
		}
		p, err := Find(id)
		if err != nil || p.Routing != mode || !reflect.DeepEqual(loginRoutingUsers(p), order) {
			t.Fatalf("routing mode %q: %+v, %v", mode, p, err)
		}
	}
	shown, first := loginUsers(Logins(id))
	p, err := Find(id)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(shown, order) || first != order[0] || !reflect.DeepEqual(loginRoutingUsers(p), order) {
		t.Fatalf("display=%v first=%s routing=%v", shown, first, loginRoutingUsers(p))
	}

	// An account ticked off keeps its place in the list and its credentials,
	// but the gateway never routes to it: dragging it first is refused
	// rather than silently enabling it.
	const off = "b@fake"
	if err := SetLoginOn(id, off, false); err != nil {
		t.Fatal(err)
	}
	shown, _ = loginUsers(Logins(id))
	p, _ = Find(id)
	if !reflect.DeepEqual(shown, order) || !reflect.DeepEqual(loginRoutingUsers(p), []string{"c@fake", "a@fake"}) {
		t.Fatalf("off account: display=%v routing=%v", shown, loginRoutingUsers(p))
	}
	before, err := os.ReadFile(loginsPath())
	if err != nil {
		t.Fatal(err)
	}
	auths := map[string]string{}
	for _, l := range readLogins() {
		auths[l.User] = string(l.Auth)
	}
	if err := SetAccountOrder(id, []string{off, "c@fake", "a@fake"}); err == nil {
		t.Fatal("dragged a disabled account first")
	}
	after, err := os.ReadFile(loginsPath())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("a rejected drag changed logins")
	}
	for _, l := range readLogins() {
		if string(l.Auth) != auths[l.User] {
			t.Fatal("a rejected drag changed credentials")
		}
		if l.User == off && l.On {
			t.Fatal("a rejected drag enabled the off account")
		}
	}

	// Make first updates both the display and the gateway's routing order,
	// leaving the other accounts in their dragged ranks.
	if err := SwitchLogin(id, "a@fake"); err != nil {
		t.Fatal(err)
	}
	p, _ = Find(id)
	shown, _ = loginUsers(Logins(id))
	if !reflect.DeepEqual(shown, []string{"a@fake", "c@fake", off}) || !reflect.DeepEqual(loginRoutingUsers(p), []string{"a@fake", "c@fake"}) {
		t.Fatalf("after make first: display=%v routing=%v", shown, loginRoutingUsers(p))
	}
	for _, l := range readLogins() {
		if l.Agent == "plugin:fakeco" && l.User == off && l.On {
			t.Fatal("make first enabled the off account")
		}
	}

	// A switch that cannot find the account leaves the ranks as they were;
	// the restore path is metadata-only, never a stale copy of credentials
	// a plugin may have refreshed in the meantime.
	beforeBytes, err := os.ReadFile(loginsPath())
	if err != nil {
		t.Fatal(err)
	}
	authBytes, err := os.ReadFile(plugin.AuthPath())
	if err != nil {
		t.Fatal(err)
	}
	if err := arrangeLoginsAs(id, "plugin:fakeco", []string{"c@fake", "a@fake", "gone@fake"}); err == nil {
		t.Fatal("expected the switch to fail")
	}
	afterBytes, err := os.ReadFile(loginsPath())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(beforeBytes, afterBytes) {
		t.Fatalf("the failed switch changed the saved logins:\n%s\n%s", beforeBytes, afterBytes)
	}
	if got, err := os.ReadFile(plugin.AuthPath()); err != nil || !bytes.Equal(got, authBytes) {
		t.Fatalf("the failed switch changed credentials: %v", err)
	}
}

// A drag saves the new ranks before asking the account to switch. The
// unsupported native switch refuses that second step, and only the ranks
// are restored: the sign-ins stay as they were.
func TestAccountOrderRestoredWhenSwitchFailsAfterRanksSaved(t *testing.T) {
	const id = "staticco"
	accountFixture(t, id, "Static Co", "one@fake")
	plugin.UseCached([]plugin.Provider{{
		ID: id, Name: "Static Co", Spec: "@magpie-community/opencode-" + id + "-auth",
		Usage: true, SignedIn: true,
		Accounts: []plugin.Account{
			{Key: "one", Type: "oauth", AccountID: "one@fake"},
			{Key: "two", Type: "oauth", AccountID: "two@fake"},
		},
	}})
	writePluginAuth(t, map[string]any{
		"one": map[string]any{"type": "oauth", "refresh": "r-one"},
		"two": map[string]any{"type": "oauth", "refresh": "r-two"},
	})
	saveLogins(t,
		savedLogin{Agent: "plugin:" + id, User: "one@fake", On: true, Auth: []byte(`{"refresh":"r-one"}`)},
		savedLogin{Agent: "plugin:" + id, User: "two@fake", On: true, Auth: []byte(`{"refresh":"r-two"}`)},
	)
	before, err := os.ReadFile(loginsPath())
	if err != nil {
		t.Fatal(err)
	}

	if err := SetAccountOrder(id, []string{"two@fake", "one@fake"}); err == nil {
		t.Fatal("expected the switch to fail")
	}
	after, err := os.ReadFile(loginsPath())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatalf("the failed switch changed the saved logins:\n%s\n%s", before, after)
	}
}
