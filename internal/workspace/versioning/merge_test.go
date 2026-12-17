package versioning

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/soaringjerry/PCAS/internal/workspace"
)

func TestTextMergesEditsRelativeToCommonAncestor(t *testing.T) {
	for _, tc := range []struct {
		base, left, right, want string
		conflict                bool
	}{
		{"first\n\nlast", "FIRST\n\nlast", "first\n\nLAST", "FIRST\n\nLAST", false},
		{"one\ntwo", "one\ninsert\ntwo", "one\nTWO", "one\ninsert\nTWO", false},
		{"one\ntwo\nthree", "two\nthree", "one\ntwo\nTHREE", "two\nTHREE", false},
		{"First. Second.", "Updated. Second.", "First. Last.", "Updated. Last.", false},
		{"甲。乙。", "一。乙。", "甲。二。", "一。二。", false},
		{"old", "new", "new", "new", false},
		{"old", "A", "B", "A", true},
		{"old", "", "B", "", true},
		{"", "left", "right", "left", true},
		{"A\nB", "X\nB", "Y\nZ", "X\nZ", true},
		{"A\nB", "A\nX\nB", "A\nY\nB", "A\nX\nB", true},
	} {
		r := MergeText3Way(tc.base, tc.left, tc.right)
		if r.MergedText != tc.want || r.HasConflicts != tc.conflict || r.HasConflicts != (len(r.Conflicts) > 0) {
			t.Errorf("%+v -> %+v", tc, r)
		}
		if !tc.conflict && MergeText3Way(tc.base, tc.right, tc.left).MergedText != tc.want {
			t.Errorf("asymmetric: %+v", tc)
		}
	}
}

func TestHandoverKeepsRepeatedLinesInTheirSections(t *testing.T) {
	base := "## A\nnone\n\n## B\nnone"
	r := MergeHandover3Way(base, "## A\nfirst\n\n## B\nnone", "## A\nnone\n\n## B\nsecond")
	if r.HasConflicts || r.MergedText != "## A\nfirst\n\n## B\nsecond" {
		t.Fatal(r)
	}
	r = MergeHandover3Way(base, "## A\nleft\n\n## B\nnone", "## A\nright\n\n## B\nsecond")
	if !r.HasConflicts || !strings.Contains(r.Conflicts[0].FieldPath, "sections[1]") {
		t.Fatal(r)
	}
}

func TestItemCombinesFieldsAndChecklistIDs(t *testing.T) {
	b := workspace.Item{Title: "base", Notes: "one\ntwo", Checklist: []workspace.Check{{ID: "a"}, {ID: "b"}}}
	x, y := b, b
	x.Title = "local"
	x.Notes = "1\ntwo"
	x.Checklist = []workspace.Check{{ID: "a", Done: true}, {ID: "b"}}
	y.Status = "doing"
	y.Notes = "one\n2"
	y.Checklist = []workspace.Check{{ID: "a"}, {ID: "c"}}
	m, cs := MergeWorkItem3Way(b, x, y)
	if len(cs) != 0 || m.Title != "local" || m.Status != "doing" || m.Notes != "1\n2" || !reflect.DeepEqual(m.Checklist, []workspace.Check{{ID: "a", Done: true}, {ID: "c"}}) {
		t.Fatal(m, cs)
	}
}

func TestConflictResolutionPreservesOtherEdits(t *testing.T) {
	b := workspace.Item{Notes: "a\nb\nc"}
	x, y := b, b
	x.Notes = "left\nb\nC"
	y.Notes = "right\nB\nc"
	m, cs := MergeWorkItem3Way(b, x, y)
	if len(cs) != 1 || cs[0].FieldPath != "notes" || m.Notes != "left\nB\nC" {
		t.Fatal(m, cs)
	}
	c := ConflictRecord{FieldPath: "notes", CurrentCandidate: ConflictCandidate{Text: cs[0].CurrentText}, IncomingCandidate: ConflictCandidate{Text: cs[0].IncomingText}}
	m.Status = "done"
	if err := ResolveItem(&m, c, "incoming", ""); err != nil || m.Notes != "right\nB\nC" || m.Status != "done" {
		t.Fatal(m, err)
	}
	if ResolveItem(&m, c, "custom", "overwrite") == nil {
		t.Fatal("overwrote later change")
	}
}

func TestDiffAlignsInsertionsAndRendersReadableSnapshots(t *testing.T) {
	d := DiffText("a\nb\nc", "a\nx\nb\nd")
	if len(d) != 4 || d[0].Kind != "equal" || d[1].Kind != "add" || d[2].Kind != "equal" || d[3].Kind != "change" || d[3].Before != "c" {
		t.Fatal(d)
	}
	if DiffText("a", "")[0].Kind != "delete" {
		t.Fatal("missing deletion")
	}
	for k, s := range map[ObjectKind]string{WorkItem: `{"title":"example","recordVersion":1}`, Entity: `{"name":"example"}`, Claim: `{"value":"example"}`, GlobalHandover: `{"body":"example"}`, ProjectHandover: `{"body":{"conclusion":[{"text":"example"}]}}`} {
		if got := RenderSnapshot(k, json.RawMessage(s)); !strings.Contains(got, "example") || strings.Contains(got, "recordVersion") {
			t.Fatal(k, got)
		}
	}
}

func TestProjectMergeKeepsEvidenceWithTheChosenSentence(t *testing.T) {
	sentence := func(text string) []workspace.ProjectSentence {
		return []workspace.ProjectSentence{{Text: text, Evidence: []workspace.ProjectEvidence{{Kind: "item", ID: text, Version: 1}}}}
	}
	b := workspace.ProjectHandover{ProjectID: "test", Conclusion: sentence("original"), Blockers: sentence("blocked")}
	x, y := b, b
	x.Conclusion = sentence("current")
	y.Blockers = sentence("unblocked")
	a, _, conflict := MergeProjectHandover(b, x, y)
	if conflict || !reflect.DeepEqual(a.Conclusion, x.Conclusion) || !reflect.DeepEqual(a.Blockers, y.Blockers) {
		t.Fatal(a, conflict)
	}
	y.Conclusion = sentence("incoming")
	a, z, conflict := MergeProjectHandover(b, x, y)
	if !conflict || !reflect.DeepEqual(z.Conclusion, y.Conclusion) || !reflect.DeepEqual(z.Blockers, a.Blockers) {
		t.Fatal(a, z)
	}
	c := ConflictRecord{FieldPath: "body", CurrentCandidate: ProjectCandidate(VersionMeta{}, a), IncomingCandidate: ProjectCandidate(VersionMeta{}, z)}
	raw, _ := json.Marshal(map[string]any{"body": a})
	result, err := ResolveSnapshot(VersionEntry{ObjectKind: ProjectHandover, Snapshot: raw}, c, "incoming", "")
	var got struct{ Body workspace.ProjectHandover }
	if err != nil || json.Unmarshal(result, &got) != nil || !reflect.DeepEqual(got.Body, z) {
		t.Fatal(err, string(result))
	}
}

func TestItemConflictsKeepIndependentPropertiesAndRejectProtectedFields(t *testing.T) {
	hours := 4.0
	b := workspace.Item{Title: "before", Scheduled: "2030-01-01T01:00:00+00:00", Checklist: []workspace.Check{{ID: "a", Text: "one"}}}
	x, y := b, b
	x.Title = "A"
	x.Scheduled = "2030-01-01T01:00:00Z"
	x.Checklist = []workspace.Check{{ID: "a", Text: "one", Done: true}}
	y.Title = "B"
	y.Scheduled = "2030-01-02T01:00:00Z"
	y.Checklist = nil
	y.EstimatedHours = &hours
	y.Urgent = true
	m, cs := MergeWorkItem3Way(b, x, y)
	if m.Title != "A" || m.Scheduled != y.Scheduled || !m.Urgent || *m.EstimatedHours != 4 || len(cs) != 2 || cs[1].FieldPath != "checklist.a" {
		t.Fatal(m, cs)
	}
	for _, f := range cs {
		c := ConflictRecord{FieldPath: f.FieldPath, CurrentCandidate: ConflictCandidate{Text: f.CurrentText}, IncomingCandidate: ConflictCandidate{Text: f.IncomingText}}
		if err := ResolveItem(&m, c, "incoming", ""); err != nil {
			t.Fatal(err)
		}
	}
	if len(m.Checklist) != 0 || m.Title != "B" {
		t.Fatal(m)
	}
	if ResolveItem(&m, ConflictRecord{FieldPath: "id"}, "custom", "new") == nil {
		t.Fatal("identity is immutable")
	}
}

func TestConcurrentRecordEditsPreserveUnrelatedChangesAndBothCandidates(t *testing.T) {
	base := VersionEntry{Version: 1, ObjectKind: Claim, Snapshot: json.RawMessage(`{"value":"one\ntwo\nthree"}`)}
	head := VersionEntry{Version: 2, ObjectKind: Claim, Snapshot: json.RawMessage(`{"value":"ONE\ntwo\nTHREE"}`)}
	edit, err := MergeRecordField(base, head, "other\nTWO\nthree")
	if err != nil || !edit.Write || edit.Text != "ONE\nTWO\nTHREE" || edit.Conflict == nil || edit.Conflict.IncomingText != "other\nTWO\nTHREE" {
		t.Fatal(edit, err)
	}
	head.Version++
	head.Snapshot = json.RawMessage(`{"value":"ONE\nTWO\nTHREE","category":"demo"}`)
	c := ConflictRecord{FieldPath: "value", CurrentCandidate: ConflictCandidate{Text: edit.Text}, IncomingCandidate: ConflictCandidate{Text: edit.Conflict.IncomingText}}
	got, err := ResolveSnapshot(head, c, "incoming", "")
	if err != nil || string(got) != `{"category":"demo","value":"other\nTWO\nTHREE"}` {
		t.Fatal(string(got), err)
	}
	base = VersionEntry{Version: 1, ObjectKind: Entity, Snapshot: json.RawMessage(`{"entityType":"topic"}`)}
	head = VersionEntry{Version: 2, ObjectKind: Entity, Snapshot: json.RawMessage(`{"entityType":"place","name":"Example"}`)}
	edit, err = MergeRecordField(base, head, "organization")
	if err != nil || edit.Write || edit.Conflict == nil || edit.Conflict.CurrentText != "place" || edit.Conflict.IncomingText != "organization" {
		t.Fatal(edit, err)
	}
	c = ConflictRecord{FieldPath: "entityType", CurrentCandidate: ConflictCandidate{Text: "place"}, IncomingCandidate: ConflictCandidate{Text: "organization"}}
	if _, err := ResolveSnapshot(head, c, "custom", "invalid"); err == nil {
		t.Fatal("accepted invalid type")
	}
	got, err = ResolveSnapshot(head, c, "incoming", "")
	if err != nil || string(got) != `{"entityType":"organization","name":"Example"}` {
		t.Fatal(string(got), err)
	}
}
