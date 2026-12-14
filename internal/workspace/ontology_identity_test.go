package workspace

import (
	"fmt"
	"testing"
)

func TestUnknownTwinsResolveOnlyUniqueActiveNamesAndAliases(t *testing.T) {
	main := OntologyIdentity{ID: "main", Kind: "organization", Name: "GoDaddy", Aliases: []string{"Go Daddy Pty Ltd."}}
	for _, name := range []string{" godaddy INC. ", "GO DADDY, Corp.", "GoDaddy"} {
		unknown := OntologyIdentity{ID: "other", Kind: "unknown", Name: name, Claims: 99}
		got := UnknownIdentityProposals([]OntologyIdentity{unknown, main})
		if len(got) != 1 || got[0].Action != "merge" || got[0].TargetEntityID != "main" || got[0].SourceEntityID != "other" {
			t.Errorf("%q: %+v", name, got)
		}
		rival := OntologyIdentity{ID: "rival", Kind: "organization", Name: "Other", Aliases: []string{name}}
		if got := UnknownIdentityProposals([]OntologyIdentity{main, unknown, rival}); len(got) != 0 {
			t.Errorf("ambiguous alias: %+v", got)
		}
	}
	for _, name := range []string{"我", "用户", "发件人", "对方", "这位先生", "user", "unknown", "Sender"} {
		if got := UnknownIdentityProposals([]OntologyIdentity{{Name: name, Kind: "unknown", ID: "x", Aliases: []string{"GoDaddy"}}, main}); len(got) != 0 {
			t.Errorf("placeholder %q: %+v", name, got)
		}
	}
}

func TestUnknownGroupsRequireConsistentEvidenceAndChooseOneKeeper(t *testing.T) {
	nodes := make([]OntologyIdentity, 457)
	for i := range nodes {
		nodes[i] = OntologyIdentity{ID: fmt.Sprint(i), Name: "Speechmatics", Kind: "unknown", Claims: 1}
	}
	if got := UnknownIdentityProposals(nodes); len(got) != 0 {
		t.Fatal("repetition alone cannot determine type")
	}
	nodes[0].Selectors = []string{"billing@mail.speechmatics.com"}
	nodes[12].Claims = 5
	got := UnknownIdentityProposals(nodes)
	if len(got) != len(nodes) || got[0].Action != "retype" || got[0].SourceEntityID != "12" || got[0].Payload.NewType != "organization" {
		t.Fatal("missing keeper retype")
	}
	for _, p := range got[1:] {
		if p.Action != "merge" || p.TargetEntityID != "12" || p.SourceEntityID == "12" || p.Confidence < 0.88 {
			t.Fatal(p)
		}
	}
	nodes[1].Roles = []string{"person"}
	if got := UnknownIdentityProposals(nodes); len(got) != 0 {
		t.Fatal("conflicting roles must be reviewed")
	}
}

func TestUnknownTypeSignalsAndSemanticValidation(t *testing.T) {
	for _, name := range []string{"Example Inc", "Example Pty Ltd", "Example University", "Example Bank", "Example Lab", "Example Studio", "example.io", "example.ai", "example.com", "示例有限公司"} {
		got := UnknownIdentityProposals([]OntologyIdentity{{ID: "u", Kind: "unknown", Name: name}})
		if len(got) != 1 || got[0].Payload.NewType != "organization" {
			t.Errorf("%s: %+v", name, got)
		}
	}
	for _, kind := range []string{"person", "place", "topic"} {
		got := UnknownIdentityProposals([]OntologyIdentity{{ID: "u", Kind: "unknown", Name: "Example", Roles: []string{"thing", kind}}})
		if len(got) != 1 || got[0].Payload.NewType != kind {
			t.Errorf("%s: %+v", kind, got)
		}
	}
	got := ParseOntologyAIOutput(`{"proposals":[
	{"action":"retype","source":1,"newType":"organization","confidence":0.96,"reason":"brand"},
	{"action":"merge","source":2,"target":1,"confidence":0.95,"reason":"wrong direction"},
	{"action":"retype","source":2,"newType":"unknown","confidence":0.96,"reason":"invalid"}]}`,
		[]OntologyDigestEntity{{N: 1, Kind: "unknown", EntityID: "u"}, {N: 2, Kind: "organization", EntityID: "t"}})
	if len(got) != 1 || got[0].NewType != "organization" {
		t.Fatal(got)
	}
}

func TestSemanticSuggestionsCannotReversePendingTwinMerges(t *testing.T) {
	pending := []OntologyProposal{
		{Action: "merge", SourceEntityID: "a", TargetEntityID: "b"},
		{Action: "retype", SourceEntityID: "b", Payload: OntologyProposalPayload{NewType: "organization"}},
	}
	items := []OntologyLLMProposalInput{
		{Action: "merge", SourceEntityID: "b", TargetEntityID: "a"},
		{Action: "retype", SourceEntityID: "b", NewType: "topic"},
		{Action: "merge", SourceEntityID: "c", TargetEntityID: "b"},
		{Action: "merge", SourceEntityID: "d", TargetEntityID: "c"},
	}
	got := complementaryIdentityProposals(items, pending)
	if len(got) != 1 || got[0].SourceEntityID != "c" {
		t.Fatal(got)
	}
}
