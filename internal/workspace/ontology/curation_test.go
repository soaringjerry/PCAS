package ontology

import (
	"fmt"
	"reflect"
	"slices"
	"testing"

	"github.com/soaringjerry/PCAS/internal/workspace"
)

func TestMergePrefersClaimDominanceUnlessProjectHasLinkedWork(t *testing.T) {
	for _, tc := range []struct {
		linked bool
		key    string
	}{
		{false, "merge:project->topic"},
		{true, "merge:topic->project"},
	} {
		g := NewSnapshot()
		g.AddEntity(Entity{ID: "project", Kind: "project", Name: " Atlas ", HasWorkItem: tc.linked})
		g.AddEntity(Entity{ID: "topic", Kind: "topic", Name: "ATLAS"})
		g.LinkClaim("only", "", "project", "", "", "")
		for i := range 10 {
			g.LinkClaim(fmt.Sprint(i), "", "topic", "", "", "")
		}
		metrics, found := g.Audit(true)
		if len(found) != 1 || found[0].Key != tc.key {
			t.Fatalf("linked=%t: %+v", tc.linked, found)
		}
		preview, none := g.Audit(false)
		if preview != metrics || len(none) != 0 {
			t.Fatalf("preview changed the audit: %+v %+v", preview, none)
		}
	}
}

func TestSplitUsesSourceTitleTextMentionAndConversation(t *testing.T) {
	g := NewSnapshot()
	for id, name := range map[string]string{"work": "A1", "cs": "CS101", "math": "MATH250"} {
		g.AddEntity(Entity{ID: id, Kind: "project", Name: name})
	}
	g.LinkClaim("cs1", "", "cs", "shared", "", "")
	g.LinkClaim("cs2", "", "cs", "", "", "")
	g.LinkClaim("math1", "", "math", "", "", "")
	g.LinkClaim("mention", "", "math", "", "", "")
	g.LinkClaim("title", "", "work", "", "cs 101 syllabus", "")
	g.LinkClaim("text", "MATH250 homework", "work", "", "", "")
	g.LinkClaim("mention", "", "work", "", "", "")
	g.LinkClaim("thread", "", "work", "shared", "", "")
	g.LinkClaim("unknown", "", "work", "", "", "")
	plan, err := g.PlanSplit("work")
	if err != nil {
		t.Fatal(err)
	}
	if plan.UnmatchedCount != 1 || len(plan.SplitTargets) != 2 {
		t.Fatal(plan)
	}
	a, b := plan.SplitTargets[0], plan.SplitTargets[1]
	if a.TargetEntityID != "cs" || !slices.Equal(a.ClaimIDs, []string{"thread", "title"}) ||
		b.TargetEntityID != "math" || !slices.Equal(b.ClaimIDs, []string{"mention", "text"}) {
		t.Fatal(plan)
	}
	_, found := g.Audit(true)
	if len(found) != 1 || found[0].Key != "split:work" || found[0].Confidence != 0.93 || !reflect.DeepEqual(found[0].Payload, plan) {
		t.Fatal(found)
	}
}

func TestHierarchyCountsDistinctConversationsAndRespectsExistingParent(t *testing.T) {
	g := NewSnapshot()
	g.AddEntity(Entity{ID: "course", Name: "CS101", Kind: "project"})
	g.AddEntity(Entity{ID: "teacher", Name: "Professor Lin", Kind: "person"})
	for _, conv := range []string{"one", "two"} {
		g.LinkClaim("course"+conv, "", "course", conv, "", "")
		g.LinkClaim("teacher"+conv, "", "teacher", conv, "", "")
		g.LinkClaim("teacher"+conv, "", "teacher", conv, "", "person")
	}
	_, found := g.Audit(true)
	if g.ClaimCount("teacher") != 2 || len(found) != 1 || found[0].Key != "reparent:teacher->course" || found[0].Payload.SharedConvs != 2 {
		t.Fatal(found)
	}
	g.AddParent("teacher", "course")
	if _, more := g.Audit(true); len(more) != 0 {
		t.Fatal(more)
	}
}

func TestOnlyIsolatedVisibleTopicsAreOfferedForHiding(t *testing.T) {
	g := NewSnapshot()
	for _, id := range []string{"alone", "hidden", "linked", "parent"} {
		g.AddEntity(Entity{ID: id, Kind: "topic", Name: id, Hidden: id == "hidden"})
		g.LinkClaim(id, "", id, "", "", "")
	}
	g.AddParent("linked", "parent")
	_, found := g.Audit(true)
	if len(found) != 1 || found[0].Key != "hide:alone" || found[0].Payload.Hidden == nil || !*found[0].Payload.Hidden {
		t.Fatal(found)
	}
}

func TestModelCandidateKeepsExpectedKindsAndNormalizesTargets(t *testing.T) {
	in := workspace.OntologyLLMProposalInput{Action: "reparent", SourceEntityID: "a", TargetEntityID: "b", ExpectedSourceKind: "topic", RelationType: "invalid"}
	p, ok := ModelCandidate(in)
	if !ok || p.Key != "reparent:a->b" || p.Payload.RelationType != "belongs_to" || p.Payload.ExpectedSourceKind != "topic" {
		t.Fatal(p)
	}
	in.Action, in.NewType = "retype", "person"
	p, ok = ModelCandidate(in)
	if !ok || p.Key != "retype:a->person" || p.TargetEntityID != "" || p.Payload.NewType != "person" {
		t.Fatal(p)
	}
	in.Action, in.TargetEntityID = "merge", "a"
	if _, ok := ModelCandidate(in); ok {
		t.Fatal("self merge accepted")
	}
}
