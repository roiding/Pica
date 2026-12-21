package provider

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// Text shared from one magpie never carries the ids the group had there
// before a rename: here, a request asking one would mean another group.
func TestSharedGroupDropsFormerIDs(t *testing.T) {
	shareHome(t, Provider{ID: "a", Name: "A", Key: "k", Chat: "http://127.0.0.1:1/v1", Models: []string{"x"}})
	if err := SaveGroup(Group{Name: "Mine", Members: []string{"a/x"}, Former: []string{"was-mine"}, RoutedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	text, err := ShareGroup("mine")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(text, "was-mine") || strings.Contains(text, "routedAt") {
		t.Fatalf("shared text names the group's former id or when it was routed: %s", text)
	}
	s, _ := ReadShared(text)
	s.Group.Former = []string{"sneaked-in"}
	s.Group.ID = "other"
	res, err := ImportShared(s, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if g := sharedAt(t, res.ID); len(g.Former) != 0 {
		t.Errorf("an imported group answers to the sender's old ids %v", g.Former)
	}
}

// Before importing, the preview says each member as it would be here and
// saves nothing; the user may send a member to another provider's same
// model, or leave it out, and the import does what the preview showed.
func TestPlanImportThenUse(t *testing.T) {
	shareHome(t,
		Provider{ID: "a", Name: "A", Key: "k", Chat: "http://127.0.0.1:1/v1", Models: []string{"x", "y"}},
		Provider{ID: "b", Name: "B", Key: "k", Chat: "http://127.0.0.1:1/v1", Models: []string{"x"}},
	)
	s := SharedGroup{Magpie: ShareMark, Version: ShareVersion, Group: Group{ID: "shared", Name: "Shared", Routing: Ordered,
		Members: []string{"a/x", "custom/y", "zz/none"},
		Rules:   []Rule{{Use: "zz/none", Tokens: 1000}, {Use: "a/x", Images: true}}}}
	before := len(Groups())
	plan := PlanImport(s, nil, false)
	if len(Groups()) != before {
		t.Fatal("PlanImport saved a group")
	}
	if plan.Name != "Shared" || len(plan.Members) != 3 || plan.Rules != 2 || plan.Dropped != 1 || plan.Empty {
		t.Fatalf("plan %+v", plan)
	}
	m := plan.Members
	if m[0].Here != "a/x" || !slices.Contains(m[0].Same, "b/x") {
		t.Errorf("a/x is here, with b/x the same model: %+v", m[0])
	}
	if m[1].Here != "a/y" {
		t.Errorf("custom/y is a/y here, the one provider serving y: %+v", m[1])
	}
	if m[2].Here != "" {
		t.Errorf("zz/none is nowhere here: %+v", m[2])
	}

	use := map[string]string{"a/x": "b/x", "custom/y": ""}
	plan = PlanImport(s, use, false)
	if plan.Members[0].Here != "b/x" || plan.Members[1].Here != "" {
		t.Fatalf("the plan doesn't follow the user's picks: %+v", plan.Members)
	}
	res, err := ImportShared(s, use, false)
	if err != nil {
		t.Fatal(err)
	}
	g := sharedAt(t, res.ID)
	if !slices.Equal(g.Members, []string{"b/x"}) {
		t.Errorf("imported members %v, want [b/x]", g.Members)
	}
	if len(g.Rules) != 1 || g.Rules[0].Use != "b/x" {
		t.Errorf("the rule sending to a/x follows it to b/x: %+v", g.Rules)
	}
	// a pick that isn't here is no pick: the member is left out
	plan = PlanImport(s, map[string]string{"a/x": "q/nothing"}, false)
	if plan.Members[0].Here != "" {
		t.Errorf("a pick this magpie hasn't is %q, want left out", plan.Members[0].Here)
	}
	if MembersHere([]string{"a/x", "custom/y", "zz/none"}) != 2 {
		t.Errorf("MembersHere = %d, want 2", MembersHere([]string{"a/x", "custom/y", "zz/none"}))
	}
}

// Importing a newer version over the group it came from replaces that
// group: same id, nothing added beside it.
func TestImportSharedOverReplaces(t *testing.T) {
	shareHome(t, Provider{ID: "a", Name: "A", Key: "k", Chat: "http://127.0.0.1:1/v1", Models: []string{"x", "y"}})
	s := SharedGroup{Magpie: ShareMark, Version: ShareVersion, Group: Group{Name: "Theirs", Members: []string{"a/x"}}}
	res, err := ImportShared(s, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	n := len(Groups())
	s.Group.Members = []string{"a/x", "a/y"}
	s.Group.ID = res.ID
	if plan := PlanImport(s, nil, true); plan.Replaces != res.ID {
		t.Errorf("the plan doesn't say it replaces %s: %+v", res.ID, plan)
	}
	again, err := ImportShared(s, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if again.ID != res.ID || !again.Replaced || len(Groups()) != n {
		t.Fatalf("over: %+v, groups %d → %d", again, n, len(Groups()))
	}
	if g := sharedAt(t, res.ID); !slices.Equal(g.Members, []string{"a/x", "a/y"}) {
		t.Errorf("members %v", g.Members)
	}
}
