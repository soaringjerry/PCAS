package harvest

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/contextbuilder"
)

func TestRecordedExtractionMatchesEvidenceAndRejectsUnresolvedHistory(t *testing.T) {
	tr := reviewed()
	tr.Function = "extraction"
	tr.Prompt.Raw = `{"source":"Ada visited Rome.","adjacent_messages":[{"id":"m","role":"user"}]}`
	tr.Output = `{"signals":[],"items":[{"kind":"memory","subject":"Ada","text":"Ada visited Rome","nature":"fact","quote":"visited Rome","confidence":0.95}]}`
	claim := RecordedClaim{Claim: Claim{SubjectType: "person", Compared: true}, ID: "a", Text: "Ada visited Rome", Quote: "visited Rome"}
	tr.MatchClaims([]RecordedClaim{{ID: "b"}, claim})
	if !tr.HasAdjacentLineage() || len(Filter(tr, Tracks, nil)) != 1 {
		t.Fatal(tr)
	}
	tr.Lineage = tr.Lineage[1:]
	if tr.HasAdjacentLineage() {
		t.Fatal("missing history accepted")
	}
	claim.Quote = "other quote"
	tr.MatchClaims([]RecordedClaim{claim})
	if len(tr.Claims) != 0 {
		t.Fatal("wrong evidence accepted")
	}
}

func TestMixedSourcesShareFilteringDeduplicationAndManifest(t *testing.T) {
	dir := t.TempDir()
	row := reviewed()
	row.Prompt.JEV.Shadow = &contextbuilder.JEVShadowComparison{Provider: "local", Model: "adapter", KeepOverlapPct: 75, OpenMatch: true}
	if err := os.WriteFile(dir+"/in", []byte(encoded(row)), 0600); err != nil {
		t.Fatal(err)
	}
	db := func(emit func(Trace)) error {
		emit(row)
		deputy := reviewed()
		deputy.Function = "deputy"
		deputy.Tools = []ai.ToolTrace{{Round: 1, Tool: "lookup", Reason: "verify", Count: 1}}
		emit(deputy)
		deputy.Prompt.Raw = "excluded"
		deputy.Lineage[1].Connector = "X_Twitter"
		emit(deputy)
		return nil
	}
	for _, tc := range []struct {
		mode, path string
		source     Source
		selected   int
	}{
		{"jsonl", dir + "/in", nil, 1}, {"database_readonly", "", db, 2}, {"database_readonly+jsonl", dir + "/in", db, 2},
	} {
		out := dir + "/" + tc.mode
		if err := ExportSources(tc.path, tc.source, "", out, Tracks, 1, 20); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(out + "_manifest.json")
		if err != nil {
			t.Fatal(err)
		}
		var m struct {
			Shadow   map[string]map[string]agreement `json:"jev_shadow"`
			Mode     string                          `json:"source_mode"`
			Selected int
			Tracks   map[string]stats
		}
		if err = json.Unmarshal(b, &m); err != nil || m.Shadow["local"]["adapter"].MeanKeepOverlap != 75 || m.Mode != tc.mode || m.Selected != tc.selected || m.Tracks[JEV].Train != 1 {
			t.Fatal(err, m)
		}
	}
}
