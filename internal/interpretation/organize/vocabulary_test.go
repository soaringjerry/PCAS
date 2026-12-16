package organize

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestVocabularyPreservesDescribedOfficialAndDistinctGroups(t *testing.T) {
	keep := []Group{
		{Type: "project", Name: "NEXA", Official: true},
		{Type: "project", Name: "NEXU", Description: "Separate release"},
		{Type: "project", Name: "NEXI", Official: true},
		{Type: "topic", Name: "NEXO"},
		{Type: "topic", Name: "Lumora", Mentions: 20},
		{Type: "topic", Name: "Lumira", Mentions: 5},
		{Type: "area", Name: "Lumura"},
	}
	groups := append(slices.Clone(keep),
		Group{Type: "project", Name: "NEXO", Mentions: 1},
		Group{Type: "topic", Name: "Lumura", Mentions: 4})
	if got := FilterVocabulary(groups); !slices.Equal(got, keep) {
		t.Fatalf("surviving groups = %+v", got)
	}
}

func TestGroupEvidenceIsOptionalAndCannotBeDeclaredByModel(t *testing.T) {
	const old = `{"type":"project","name":"NEXA","desc":""}`
	var group Group
	if err := json.Unmarshal([]byte(old), &group); err != nil {
		t.Fatal(err)
	}
	if data, err := json.Marshal(group); err != nil || string(data) != old {
		t.Fatalf("old group changed: %s %v", data, err)
	}
	_, declared := ParseOutput(`{"new":[{"type":"project","name":"NEXA","desc":"","official":true,"mentions":12}]}`, 0)
	if len(declared) != 1 || declared[0] != group {
		t.Fatalf("unexpected declaration: %+v", declared)
	}
}
