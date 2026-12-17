package activity

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestReplayPrivacyAndDiaryStopAtTerminalEdges(t *testing.T) {
	c, b := cacheSample("model_calls secret-new"), cacheSample("model_usage secret-old")
	report := BuildCacheXRay(CacheXRayInput{Current: c, Baseline: &b})
	in := ReplayInput{ID: "model_usage:123", At: time.Unix(123, 0), Query: "secret in query", CacheXRay: &report,
		References:  []ReplayReference{{Kind: "entity"}, {Origin: "system_self"}, {Privacy: "private"}},
		RequestMeta: []byte(`{"privacyBlocks":[{"drawer":"vault","title":"secret title","count":3},{"reason":"vault","content":"secret content","count":2},{"drawer":"private","reason":"secret reason","count":1}],"toolTraces":[{"tool":"self_read_diary","round":2,"count":4,"summary":"secret","query":"secret"}]}`),
		PromptJSON:  []byte(`{"jev":{"candidates":[{"id":"M1","line":"secret title"}],"keep":["M1"]}}`)}
	bundle := BuildReplayBundle(in)
	if len(bundle.PrivacyBlocks) != 2 || bundle.PrivacyBlocks[0].Count != 5 || bundle.PrivacyBlocks[1].Count != 2 || !bundle.Query.Redacted {
		t.Fatal(bundle.PrivacyBlocks)
	}
	if len(bundle.SelfNotes) != 2 || bundle.SelfNotes[0].Hits != 4 || bundle.SelfNotes[0].Round != 2 {
		t.Fatal(bundle.SelfNotes)
	}
	raw, err := json.Marshal(bundle)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"secret", "model_calls", "model_call_payloads", "model_usage", "desk_turns", "execution_timings", "action_log"} {
		if bytes.Contains(raw, []byte(s)) {
			t.Fatalf("leaked %q", s)
		}
	}
	if len(report.Divergence.Window.Curr) == 0 {
		t.Fatal("mutated standalone comparison")
	}
	nodes := map[string]ReplayNode{}
	for _, n := range bundle.Nodes {
		nodes[n.ID] = n
	}
	barriers := map[string]int{}
	for _, e := range bundle.Edges {
		if nodes[e.From].ID == "" || nodes[e.To].ID == "" || nodes[e.From].Lane == "self" {
			t.Fatal(e)
		}
		if e.Blocked == nil {
			continue
		}
		barriers[e.Blocked.Reason]++
		if e.Blocked.Reason == "self_terminal" && nodes[e.To].Lane != "self" {
			t.Fatal(e)
		}
	}
	for _, n := range bundle.SelfNotes {
		if nodes[n.ID].Lane != "self" {
			t.Fatal(n)
		}
	}
	if barriers["self_terminal"] != 2 || barriers["private"] != 1 || barriers["vault"] != 1 {
		t.Fatal(barriers)
	}
}

func TestReplaySieveLeadsToAssemblyWithoutDroppedEvidence(t *testing.T) {
	c := cacheSample("补充记忆：\n[M1]\n相关原话\n[S1]")
	report := BuildCacheXRay(CacheXRayInput{Current: c, Baseline: &c})
	in := ReplayInput{ID: "sample", At: c.Ref.At, Summary: ReplaySummary{Kind: "secretary", DurationMS: 400, CostUSD: .01},
		CacheXRay: &report, ExecutionTiming: []byte(`{"totalMs":600,"prepareMs":200}`),
		PromptJSON: []byte(`{"jev":{"query":"example","keep":["M1","S1"],"open":["S1"],"dropped":["M2"],"duration_ms":70}}`)}
	b := BuildReplayBundle(in)
	if b.Schema != "coyume.replay/v1" || b.Query.Text != "example" || b.Summary.Currency != "USD" || b.Coverage.Partial || b.CacheXRay == nil || b.CacheXRay.Schema != "pcas.cache-xray/v1" {
		t.Fatal(b)
	}
	if b.Assembly.TotalBytes != len(c.ModelInput)+len(c.Instructions) || !reflect.DeepEqual(b.Assembly.Segments, report.Segments.Current) {
		t.Fatal(b.Assembly)
	}
	if len(b.Stages) != 5 || b.Stages[3].ID != "sieve" || b.Stages[3].DurationMS != 70 || b.Stages[4].StartMS != 200 || b.Stages[4].EndMS != 600 {
		t.Fatal(b.Stages)
	}
	if len(b.JEVDecisions) != 3 {
		t.Fatal(b.JEVDecisions)
	}
	var last int64
	sieve, packets := map[string]string{}, map[string]string{}
	for _, e := range b.Events {
		if e.T < last {
			t.Fatal(e)
		}
		last = e.T
		if e.Kind == "sieve" {
			if e.T < 130 || e.T >= 200 {
				t.Fatal(e)
			}
			sieve[e.NodeID] = e.Verdict
		}
		if e.Kind == "assemble" {
			if e.T < 200 {
				t.Fatal(e)
			}
			packets[e.NodeID] = e.SegmentID
		}
	}
	if !reflect.DeepEqual(sieve, map[string]string{"M1": "keep", "S1": "open", "M2": "dropped"}) || packets["M1"] != "vector-0" || packets["S1"] != "sources-1" {
		t.Fatal(sieve, packets)
	}
	if _, ok := packets["M2"]; ok {
		t.Fatal("dropped evidence reached assembly")
	}
}

func TestReplayNodeLimitIsDeterministicAndReportsMissingEvidence(t *testing.T) {
	in := ReplayInput{ID: "usage", Query: "action_log", References: make([]ReplayReference, 90)}
	b := BuildReplayBundle(in)
	if len(b.Nodes) != 50 || b.Nodes[0].Attrs["overflow"] != 41 || !b.Coverage.Partial || b.Coverage.Omitted["nodes"] != 41 || !b.Query.Redacted || b.CacheXRay != nil {
		t.Fatal(b.Coverage)
	}
	nodes, edges := map[string]bool{}, map[string]bool{}
	for _, n := range b.Nodes {
		nodes[n.ID] = true
	}
	for _, e := range b.Edges {
		if !nodes[e.From] || !nodes[e.To] {
			t.Fatal(e)
		}
		edges[e.ID] = true
	}
	for _, e := range b.Events {
		if e.NodeID != "" && !nodes[e.NodeID] || e.EdgeID != "" && !edges[e.EdgeID] {
			t.Fatal(e)
		}
	}
	a, _ := json.Marshal(b)
	again, _ := json.Marshal(BuildReplayBundle(in))
	if !bytes.Equal(a, again) || strings.Contains(string(a), "action_log") {
		t.Fatal("unstable or storage-specific bundle")
	}
}
