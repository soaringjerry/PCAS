package harvest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/contextbuilder"
	"github.com/soaringjerry/PCAS/internal/prompts"
)

const privateID = "b2a9bb6a-cd28-4235-b00b-ec9339fcff23"

func reviewed() Trace {
	t := Trace{Function: "secretary", Stage: "answer", Application: "applied", Outcome: "returned", Turn: "turn", Conversation: "a", Session: "s", Cost: 0.003, Complete: true, Exclusions: []string{}, Lineage: []Reference{{ID: "m"}, {ID: "s", Connector: "capture"}}}
	t.Prompt.Raw = "where " + privateID
	t.Prompt.JEV = &contextbuilder.JEVTrace{Query: "where " + privateID, Candidates: []contextbuilder.JEVCandidate{{ID: "M1", Line: "M1 | date | high | test"}, {ID: "S1", Line: "S1 | date | mail | " + privateID}}, Keep: []string{"M1"}, Open: []string{"M1"}, Dropped: []string{"S1"}, Reason: "verify " + privateID}
	return t
}

func TestSieveKeepsExactDigestAndDisjointContrastLabels(t *testing.T) {
	tr := reviewed()
	samples := Filter(tr, Tracks, map[string]bool{"turn": true})
	if len(samples) != 1 {
		t.Fatal(samples)
	}
	s := samples[0]
	if s.Messages[0].Content != prompts.Must("jev-sieve").Text() || s.Messages[1].Content != contextbuilder.HideIdentifiers(tr.Prompt.JEV.Prompt()) || strings.Contains(encoded(s), privateID) {
		t.Fatal(s)
	}
	if !slices.Equal(s.Metadata.Positive, []string{"M1"}) || !slices.Equal(s.Metadata.Negative, []string{"S1"}) || s.Metadata.Reason == "" || s.Metadata.Cost != .003 {
		t.Fatal(s.Metadata)
	}
	if s.Messages[2].Content != `{"keep":["M1"],"open":["M1"],"reason":"verify （标识已隐藏）"}` {
		t.Fatal(s.Messages)
	}
	if len(Filter(tr, Tracks, map[string]bool{"turn": false})) != 0 {
		t.Fatal("accepted failed judge")
	}
	for _, change := range []func(*contextbuilder.JEVTrace){
		func(v *contextbuilder.JEVTrace) { v.Open = []string{"S1"} },
		func(v *contextbuilder.JEVTrace) { v.Dropped = v.Keep },
		func(v *contextbuilder.JEVTrace) { v.Keep = []string{"M2"} },
		func(v *contextbuilder.JEVTrace) { v.Reason = " " },
		func(v *contextbuilder.JEVTrace) { v.Fallback = "timeout" },
	} {
		row := reviewed()
		change(row.Prompt.JEV)
		if len(Filter(row, Tracks, nil)) != 0 {
			t.Fatal("accepted invalid labels")
		}
	}
}

func TestPrivacyRequiresClearLineageForEveryTrack(t *testing.T) {
	for _, change := range []func(*Trace){
		func(v *Trace) { v.Lineage[1].Connector = "X" },
		func(v *Trace) { v.Lineage[1].Role = "x_reference" },
		func(v *Trace) { v.Exclusions = []string{"m"} },
		func(v *Trace) { v.Exclusions = []string{"s"} },
		func(v *Trace) { v.Exclusions = nil },
		func(v *Trace) { v.Lineage[0].Stale = true },
		func(v *Trace) { v.Turn = "desk_smoke_42" },
		func(v *Trace) { v.Smoke = "id" },
		func(v *Trace) { v.Complete = false },
		func(v *Trace) { v.Outcome = "failed" },
		func(v *Trace) { v.Application = "pending" },
		func(v *Trace) { v.Tools = []ai.ToolTrace{{Tool: "scout_check_x"}} },
	} {
		row := reviewed()
		change(&row)
		if len(Filter(row, Tracks, nil)) != 0 {
			t.Fatal("privacy violation")
		}
	}
}

func TestToolRoutesRejectFailedAndSpinningCalls(t *testing.T) {
	row := reviewed()
	row.Tools = []ai.ToolTrace{{Round: 1, Tool: "archivist_read_evidence", Count: 1, Query: privateID, Reason: "lookup " + privateID}}
	good := Filter(row, Tracks, nil)
	if len(good) != 2 || strings.Contains(encoded(good), privateID) {
		t.Fatal(good)
	}
	empty := ai.ToolTrace{Round: 2, Tool: "search", Reason: "lookup"}
	row.Tools = append(row.Tools, empty, empty, empty)
	if len(Filter(row, []string{Tools}, nil)) != 0 {
		t.Fatal("spin")
	}
	row.Tools = row.Tools[:1]
	row.Tools[0].Error = "read_failed"
	if len(Filter(row, Tracks, nil)) != 0 {
		t.Fatal("failed read")
	}
}

func TestExtractionRequiresTypedComparedGroundedClaims(t *testing.T) {
	tr := reviewed()
	tr.Function = "extraction"
	tr.Stage = "source.extract"
	tr.Prompt.Raw = `{"source":"Ada visited Rome."}`
	tr.Output = `{"signals":[],"items":[{"kind":"memory","subject":"Ada","text":"Ada visited Rome","nature":"fact","quote":"visited Rome","confidence":0.95}]}`
	tr.Claims = []Claim{{SubjectType: "person", Compared: true}}
	if s := Filter(tr, Tracks, nil); len(s) != 1 || s[0].Metadata.Quality != .95 {
		t.Fatal(s)
	}
	for _, claim := range []Claim{{SubjectType: "unknown", Compared: true}, {SubjectType: "person"}, {SubjectType: "person", Compared: true, Retired: "superseded"}} {
		tr.Claims[0] = claim
		if len(Filter(tr, Tracks, nil)) != 0 {
			t.Fatal(claim)
		}
	}
	tr.Claims[0] = Claim{SubjectType: "person", Compared: true}
	tr.Prompt.Raw = `{"source":"nothing"}`
	if len(Filter(tr, Tracks, nil)) != 0 {
		t.Fatal("ungrounded")
	}
}

func TestExportDeduplicatesAndKeepsSessionsDisjointAcrossTracks(t *testing.T) {
	out := t.TempDir() + "/gold"
	var buf bytes.Buffer
	for i := range 300 {
		tr := reviewed()
		tr.Conversation = fmt.Sprint(i / 3)
		tr.Session = fmt.Sprint(i)
		tr.Prompt.JEV.Query = fmt.Sprintf("where %d", i)
		tr.Prompt.Raw = fmt.Sprintf("question %d", i)
		tr.Tools = []ai.ToolTrace{{Round: 1, Tool: "search", Reason: "lookup", Count: 2}}
		fmt.Fprintln(&buf, encoded(tr))
		tr.Prompt.Raw = strings.ToUpper(tr.Prompt.Raw) + "    "
		fmt.Fprintln(&buf, encoded(tr))
	}
	if err := os.WriteFile(out, buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Export(out, "", out, Tracks, 500, 600); err != nil {
		t.Fatal(err)
	}
	groups := map[string]string{}
	hashes := map[string]bool{}
	for name, want := range map[string]int{"train": 540, "val": 60} {
		data, err := os.ReadFile(out + "_" + name + ".jsonl")
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(data, []byte(privateID)) {
			t.Fatal("private identifier escaped")
		}
		lines := bytes.Split(bytes.TrimSpace(data), []byte("\n"))
		if len(lines) != want {
			t.Fatal(name, len(lines))
		}
		for _, line := range lines {
			var s Sample
			if err := json.Unmarshal(line, &s); err != nil {
				t.Fatal(err)
			}
			m := s.Metadata
			if prev := groups[m.Group]; prev != "" && prev != name {
				t.Fatal("leakage")
			}
			if hashes[m.Hash] {
				t.Fatal("duplicate")
			}
			hashes[m.Hash] = true
			groups[m.Group] = name
		}
	}
	if len(groups) != 100 {
		t.Fatal(len(groups))
	}
	var manifest struct {
		Tracks map[string]stats
		Config map[string]string `json:"axolotl_yaml"`
	}
	b, err := os.ReadFile(out + "_manifest.json")
	if err != nil || json.Unmarshal(b, &manifest) != nil || manifest.Tracks[JEV].PositiveRatio != .5 || manifest.Tracks[Tools].Val != 30 || len(manifest.Config) != 2 {
		t.Fatal(err, string(b))
	}
	if err := Export(out, "", out+"-short", Tracks, 601, 1000); err == nil {
		t.Fatal("minimum ignored")
	}
}

func TestHarvestUsesReaderBillingForDecisionLabels(t *testing.T) {
	for _, cost := range []float64{0.000020706, 0} {
		tr := reviewed()
		tr.Prompt.JEV = &contextbuilder.JEVTrace{Query: tr.Prompt.JEV.Query, Candidates: tr.Prompt.JEV.Candidates}
		tr.Prompt.JEV.DecideResult(ai.Result{Text: `{"keep":["M1"],"open":["M1"],"_reason":"expand"}`, InputTokens: 493, OutputTokens: 75, Cost: cost}, false)
		samples := Filter(tr, []string{JEV}, nil)
		if len(samples) != 1 {
			t.Fatal(samples)
		}
		s := samples[0]
		usage := s.Metadata.ReaderUsage
		if usage == nil || usage.InputTokens != 493 || usage.OutputTokens != 75 || usage.Estimated || s.Metadata.Cost != cost || strings.Contains(s.Messages[1].Content, "input_tokens") {
			t.Fatal(s)
		}
	}
}
