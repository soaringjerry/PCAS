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
	if len(b.Nodes) != 17 || b.Nodes[0].Attrs["overflow"] != 80 || !b.Coverage.Partial || b.Coverage.Omitted["nodes"] != 80 || !b.Query.Redacted || b.CacheXRay != nil {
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

func TestReplayLabelsAndEdgesFollowEvidenceThroughFiveStages(t *testing.T) {
	c := cacheSample("abcdefghi")
	c.RequestMeta = []byte(`{"staticCachePrefixBytes":3,"historyPrefixBytes":6}`)
	report := BuildCacheXRay(CacheXRayInput{Current: c, Baseline: &c})
	in := ReplayInput{Query: "评审时间？", CacheXRay: &report,
		References: []ReplayReference{{Kind: "entity", Label: "项目组"}, {Kind: "claim", Alias: "M1", Label: "周四产品评审"}, {Kind: "source", Label: "通知邮件"}},
		PromptJSON: []byte(`{"jev":{"candidates":[{"id":"S1","line":"S1 | today | gmail | 通知邮件"}],"open":["S1"],"keep":["M1"],"dropped":["M2"]}}`)}
	b := BuildReplayBundle(in)
	nodes := map[string]ReplayNode{}
	counts := map[string]int{}
	total := 0
	for _, n := range b.Nodes {
		nodes[n.ID] = n
		counts[n.Stage]++
		if n.Stage == "assemble" {
			total += n.Attrs["bytes"]
		}
	}
	if total != b.Assembly.TotalBytes || !reflect.DeepEqual(counts, map[string]int{"origin": 1, "expand": 3, "guard": 1, "sieve": 3, "assemble": 4}) {
		t.Fatal(b.Nodes)
	}
	for id, want := range map[string]string{"origin": "评审时间？", "ref-1": "项目组", "guard": "隐私守门：通过", "M1": "M1 · 周四产品评审", "S1": "S1 · 通知邮件", "bp2": "BP2 静态底本"} {
		if !strings.Contains(nodes[id].Label, want) {
			t.Fatal(id, nodes[id])
		}
	}
	next := map[string]string{"origin": "expand", "expand": "guard", "guard": "sieve", "sieve": "assemble"}
	incoming := map[string]bool{}
	for _, e := range b.Edges {
		if next[nodes[e.From].Stage] != nodes[e.To].Stage || e.From == "M2" {
			t.Fatal(e)
		}
		incoming[e.To] = true
	}
	for id := range nodes {
		if id != "origin" && !incoming[id] {
			t.Fatal("unreachable", id)
		}
	}
}

func TestReplayPrioritizesNamedAndRankedReferencesAndShowsSkippedReview(t *testing.T) {
	in := ReplayInput{Query: "lookup", PromptJSON: []byte(`{"jev":{"fallback":"skipped"}}`)}
	for i := 0; i < 25; i++ {
		score := float64(i)
		in.References = append(in.References, ReplayReference{Kind: "claim", Label: "record", Score: &score})
	}
	in.References = append(in.References, ReplayReference{Kind: "entity", Label: "Project"})
	b := BuildReplayBundle(in)
	if b.Nodes[1].Label != "Project" || *b.Nodes[2].Score != 24 || b.Coverage.Omitted["nodes"] != 16 || b.Stages[3].Status != "skipped" {
		t.Fatal(b.Nodes, b.Coverage)
	}
	var pass int
	for _, n := range b.Nodes {
		if n.Stage == "sieve" && n.Label == "直通（免筛）" {
			pass++
		}
	}
	if pass != 1 {
		t.Fatal(b.Nodes)
	}
}

func TestReplayBlockedAliasCannotDisclosePreviewOrReachAssembly(t *testing.T) {
	vault := ReplayReference{Kind: "claim", Alias: "M1", Privacy: "vault"}.WithPreview("secret")
	if vault.Label != "保险箱已拦截" {
		t.Fatal(vault)
	}
	vault.Label = "secret"
	b := BuildReplayBundle(ReplayInput{Query: "secret", References: []ReplayReference{vault, {Privacy: "private", Label: "secret"}, {Origin: "system_self", Label: "secret"}},
		PromptJSON: []byte(`{"jev":{"candidates":[{"id":"M1","line":"M1 | today | trust | secret"}],"keep":["M1"]}}`)})
	raw, err := json.Marshal(b)
	if err != nil || bytes.Contains(raw, []byte("secret")) || !bytes.Contains(raw, []byte("保险箱拦截 (1)")) {
		t.Fatal(err, string(raw))
	}
	for _, e := range b.Edges {
		if e.From == "M1" || strings.HasPrefix(e.From, "guard-") || strings.HasPrefix(e.From, "self-") {
			t.Fatal(e)
		}
	}
}

func TestReplaySingleRoundKeepsOriginalChapters(t *testing.T) {
	base := BuildReplayBundle(ReplayInput{})
	for _, meta := range []string{
		`{"roundUsages":[{"round":1}]}`,
		`{"roundTranscripts":[{"round":1,"assistantText":"secret"}]}`,
		`{"roundTranscripts":[{"round":1,"toolCalls":[{"tool":"self_read_diary"}]}]}`,
	} {
		b := BuildReplayBundle(ReplayInput{RequestMeta: []byte(meta)})
		if len(b.Stages) != 5 || !reflect.DeepEqual(b.Stages, base.Stages) || len(b.Rounds) != 0 {
			t.Fatal(b.Stages, b.Rounds)
		}
	}
}

func TestReplayRoundsFollowToolResultsWithoutExportingText(t *testing.T) {
	for name, meta := range map[string]string{
		"transcript": `{"roundTranscripts":[
			{"round":1,"toolsOffered":true,"assistantText":"secret private","toolCalls":[
				{"tool":"archivist_search_memories","role":"archivist","arguments":"secret query","output":"secret vault","outputBytes":72},
				{"tool":"self_read_diary","output":"secret diary"}]},
			{"round":2,"inputTokens":123,"cachedInputTokens":100,"cacheWriteTokens":10,"outputTokens":7,"durationMs":100,"costUsd":0.003,
			 "appendedBytes":72,"movingBreakpoint":true,"toolCalls":[{"tool":"secret","role":"secret","error":"secret","errorDetail":"secret"}]},
			{"round":3,"toolsDisabledWhy":"secret","assistantText":"secret final"}],
			"toolTraces":[{"round":1,"tool":"archivist_search_memories","count":3,"summary":"secret"}]}`,
		"legacy": `{"roundUsages":[{"round":1},{"round":2,"inputTokens":123,"movingBreakpoint":true},{"round":3}],
			"toolTraces":[{"round":1,"tool":"archivist_search_memories","count":3,"summary":"secret","query":"secret"},
			{"round":1,"tool":"self_read_diary","count":2},{"round":2,"tool":"scout_check_gmail","error":"secret","durationMs":20}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			b := BuildReplayBundle(ReplayInput{RequestMeta: []byte(meta), ExecutionTiming: []byte(`{"totalMs":900,"prepareMs":300}`)})
			if len(b.Stages) != 6 || b.Stages[5].ID != "rounds" || b.Stages[4].EndMS != b.Stages[5].StartMS ||
				b.Stages[4].DurationMS <= 0 || b.Stages[5].DurationMS <= 0 || b.Stages[5].EndMS != 900 {
				t.Fatal(b.Stages)
			}
			if len(b.Rounds) != 3 || len(b.SelfNotes) != 1 || b.Rounds[0].ToolCount != 1 || b.Rounds[0].Tools[0].Count != 3 ||
				b.Rounds[1].InputTokens != 123 || !b.Rounds[1].MovingBreakpoint || !b.Rounds[1].Tools[0].Error {
				t.Fatal(b.Rounds, b.SelfNotes)
			}
			if name == "transcript" && (b.Rounds[0].Tools[0].OutputBytes != 72 || b.Rounds[1].AppendedBytes != 72 || b.Rounds[1].CostUSD != .003) {
				t.Fatal(b.Rounds)
			}
			raw, err := json.Marshal(b)
			if err != nil || bytes.Contains(raw, []byte("secret")) || bytes.Contains(raw, []byte("self_read_diary")) {
				t.Fatal("unsafe metadata", err)
			}
			nodes := map[string]ReplayNode{}
			for _, n := range b.Nodes {
				nodes[n.ID] = n
			}
			if nodes["round-2"].Attrs["movingBreakpoint"] != 1 || nodes["tool-2-1"].Attrs["error"] != 1 || nodes["self-1"].Lane != "self" {
				t.Fatal(nodes)
			}
			var path []string
			edges := map[string]ReplayEdge{}
			for _, e := range b.Edges {
				edges[e.ID] = e
				if e.From == "self-1" || e.To == "self-1" && (e.Blocked == nil || e.Blocked.Reason != "self_terminal") {
					t.Fatal(e)
				}
			}
			var last int64
			for _, e := range b.Events {
				if e.T < last {
					t.Fatal(e)
				}
				last = e.T
				if e.T < b.Stages[5].StartMS {
					continue
				}
				if e.Kind == "node_on" {
					path = append(path, e.NodeID)
				} else if edge := edges[e.EdgeID]; e.Kind == "edge_run" {
					path = append(path, edge.From+"/"+edge.Via+"/"+edge.To)
				}
			}
			want := []string{"tail/round/round-1", "round-1", "round-1/tool/tool-1-1", "tool-1-1",
				"tool-1-1/append/round-2", "round-2", "round-2/tool/tool-2-1", "tool-2-1", "tool-2-1/append/round-3", "round-3"}
			if !reflect.DeepEqual(path, want) {
				t.Fatal(path)
			}
		})
	}
}

func TestReplayReservesRoundHubsAndCountsOmittedTools(t *testing.T) {
	tools := strings.Repeat(`{"tool":"web_search"},`, 59) + `{"tool":"web_search"}`
	meta := `{"roundTranscripts":[{"round":1,"toolCalls":[` + tools + `]},{"round":2},{"round":3}]}`
	b := BuildReplayBundle(ReplayInput{RequestMeta: []byte(meta)})
	if len(b.Nodes) != 50 || b.Coverage.Omitted["nodes"] != 20 || b.Nodes[49].ID != "round-3" {
		t.Fatal(len(b.Nodes), b.Coverage)
	}
	if edge := b.Edges[len(b.Edges)-1]; edge.From != "round-2" || edge.To != "round-3" || edge.Via != "round" {
		t.Fatal(edge)
	}
}

func TestReplayToolOnlyTraceAndPairedDiaryStayInTheirLanes(t *testing.T) {
	for _, meta := range []string{
		`{"toolTraces":[{"round":1,"tool":"self_read_diary","count":4},{"round":1,"tool":"web_search","count":2}]}`,
		`{"toolTraces":[{"round":1,"tool":"self_read_diary","count":4},{"round":1,"tool":"web_search","count":2}],
		 "roundTranscripts":[{"round":1,"toolCalls":[{"tool":"self_read_diary"},{"tool":"web_search"}]}]}`,
	} {
		b := BuildReplayBundle(ReplayInput{RequestMeta: []byte(meta)})
		if len(b.Stages) != 6 || len(b.Rounds) != 1 || len(b.SelfNotes) != 1 || b.SelfNotes[0].Hits != 4 {
			t.Fatal(b.Stages, b.Rounds, b.SelfNotes)
		}
		if tools := b.Rounds[0].Tools; len(tools) != 1 || tools[0].Tool != "web_search" || tools[0].Count != 2 {
			t.Fatal(tools)
		}
	}
}
