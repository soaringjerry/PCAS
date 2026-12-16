package graphintel

import "testing"

func TestParseWeaveOutputResolvesRetypeAndMergeTargets(t *testing.T) {
	payload := WeaveClusterPayload{Entities: []WeaveEntityInput{
		{Alias: "E1", EntityID: "company", Kind: "project"},
		{Alias: "E2", EntityID: "alias", Kind: "person"},
		{Alias: "E3", EntityID: "person", Kind: "person"},
	}}
	raw := `{"relations":[],"curations":[
		{"action":"retype","source":"E1","target":"","newType":"organization","confidence":0.92,"reason":"Registered company"},
		{"action":"merge","source":"E2","target":"E3","newType":"","confidence":0.96,"reason":"Same email address"}
	]}`
	_, got, ok := ParseWeaveOutput(raw, payload)
	if !ok || len(got) != 2 {
		t.Fatalf("expected two curations, got %+v (ok=%v)", got, ok)
	}
	if c := got[0]; c.Action != "retype" || c.SourceEntityID != "company" || c.NewType != "organization" || c.TargetEntityID != "" {
		t.Errorf("unexpected retype: %+v", c)
	}
	if c := got[1]; c.Action != "merge" || c.SourceEntityID != "alias" || c.TargetEntityID != "person" || c.NewType != "" {
		t.Errorf("unexpected merge: %+v", c)
	}
}
