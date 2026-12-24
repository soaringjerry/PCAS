package activity

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/contextbuilder"
	"github.com/soaringjerry/PCAS/internal/memory"
)

func TestReplayOnlineKeysStayOnEligibleReferencesOnly(t *testing.T) {
	id := string(memory.NewID())
	valid := "entity:" + id
	b := BuildReplayBundle(ReplayInput{References: []ReplayReference{
		{Kind: "entity", Privacy: "work", GraphKey: valid},
		{Kind: "source", Privacy: "public", GraphKey: "source:" + string(memory.NewID())},
		{Kind: "entity", Privacy: "private", GraphKey: valid},
		{Kind: "entity", Privacy: "vault", GraphKey: valid},
		{Kind: "entity", Privacy: "public", Origin: "system_self", GraphKey: valid},
		{Kind: "entity", GraphKey: valid},
		{Kind: "source", Privacy: "public", GraphKey: valid},
		{Kind: "chunk", Privacy: "work", GraphKey: "source:" + id},
		{Kind: "claim", Privacy: "work", GraphKey: "claim:malformed"},
	}})
	view := b.WithGraphKeys()
	found := 0
	for i, n := range view.Nodes {
		if b.Nodes[i].GraphKey != "" {
			t.Fatal("portable replay was changed")
		}
		if n.GraphKey != "" {
			found++
			if n.Stage != "expand" || n.Lane != "main" || (n.GraphKey != valid && !strings.HasPrefix(n.GraphKey, "source:")) {
				t.Fatal(n)
			}
		}
	}
	if found != 2 {
		t.Fatal(view.Nodes)
	}
	raw, err := json.Marshal(b)
	if err != nil || bytes.Contains(raw, []byte("graphKey")) || bytes.Contains(raw, []byte(id)) {
		t.Fatal("workspace keys included in portable JSON", err)
	}
}

func TestReplayRequiresUnambiguousVisibleDiscoveryEndpoints(t *testing.T) {
	record := func(label string) ReplayReference {
		r := memory.Ref{ID: memory.NewID(), Kind: memory.ClaimKind, Version: 1}
		return ReplayReference{Kind: "claim", Privacy: "work", Label: label, RecallRef: r, GraphKey: "claim:" + string(r.ID)}
	}
	root, child, leaf := record("root"), record("child"), record("leaf")
	hit := memory.RecallLink{Via: "vector", To: root.RecallRef}
	first := memory.RecallLink{Via: "hop", From: root.RecallRef, To: child.RecallRef}
	next := memory.RecallLink{Via: "hop", From: child.RecallRef, To: leaf.RecallRef}
	refs := []ReplayReference{leaf, child, root}
	// Unrelated items would fill all ten expansion slots if clipping came
	// before path ordering. The child is also earlier than its parent.
	for range 10 {
		refs = append([]ReplayReference{record("other")}, refs...)
	}
	path := func(refs []ReplayReference, links ...memory.RecallLink) []string {
		b := BuildReplayBundle(ReplayInput{References: refs, RecallLinks: links})
		labels := map[string]string{"origin": "origin"}
		for _, n := range b.Nodes {
			if n.Stage == "expand" {
				labels[n.ID] = n.Label
			}
		}
		var out []string
		for _, e := range b.Edges {
			if labels[e.To] != "" && (e.Via == "vector" || e.From != "origin") {
				if e.Basis != "recorded" || labels[e.From] == "" {
					t.Fatal(e)
				}
				out = append(out, labels[e.From]+" "+e.Via+" "+labels[e.To])
			}
		}
		return out
	}
	if got := path(refs, hit, first, next); !reflect.DeepEqual(got, []string{"origin vector root", "root hop child", "child hop leaf"}) {
		t.Fatal(got)
	}
	old := first
	old.From.Version++
	conflict := first
	conflict.From = leaf.RecallRef
	cycle := first
	cycle.From, cycle.To = child.RecallRef, root.RecallRef
	for _, links := range [][]memory.RecallLink{nil, {old}, {first, conflict}, {first, cycle}, {{Via: "vector", From: root.RecallRef, To: child.RecallRef}}} {
		if got := path(refs, links...); len(got) > 0 {
			t.Fatal(links, got)
		}
	}
	for _, privacy := range []string{"private", "vault", ""} {
		hidden := root
		hidden.Privacy = privacy
		if got := path([]ReplayReference{hidden, child}, hit, first); len(got) > 0 {
			t.Fatal(got)
		}
	}
}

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
	if bundle.PrivacyBlocks[0].RecordedCount != 5 || bundle.PrivacyBlocks[0].CurrentCount != 0 ||
		bundle.PrivacyBlocks[1].RecordedCount != 1 || bundle.PrivacyBlocks[1].CurrentCount != 1 {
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
	j := contextbuilder.JEVTrace{Query: "example", Keep: []string{"M1", "S1"}, Open: []string{"S1"}, Dropped: []string{"M2"}, DurationMS: 70,
		Candidates: []contextbuilder.JEVCandidate{
			{ID: "M1", Line: "M1 | today | trust | 上午"},
			{ID: "S1", Line: "S1 | today | mail | 通知"},
			{ID: "M2", Line: "M2 | today | trust | 下午"},
		},
	}
	review, err := json.Marshal(map[string]any{"jev": j})
	if err != nil {
		t.Fatal(err)
	}
	c := cacheSample("补充记忆：\n" + j.Candidates[0].Line + "\n相关原话\n" + j.Candidates[1].Line + "\n[S1] 正文")
	report := BuildCacheXRay(CacheXRayInput{Current: c, Baseline: &c})
	in := ReplayInput{ID: "sample", At: c.Ref.At, Summary: ReplaySummary{Kind: "secretary", DurationMS: 400, CostUSD: .01},
		CacheXRay: &report, ExecutionTiming: []byte(`{"totalMs":600,"prepareMs":200}`),
		References: []ReplayReference{{Alias: "M1"}, {Alias: "M2"}, {Alias: "S1"}}, PromptJSON: review}
	in.LocateCandidates(c, &j)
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
	if b.Stages[3].Timing != "measured" || b.Stages[4].Timing != "logical" {
		t.Fatal(b.Stages)
	}
	for _, d := range b.JEVDecisions {
		if d.RefNodeID == "" || (d.SegmentID != "") != (d.Decision != "dropped") {
			t.Fatal(d)
		}
	}
	for _, e := range b.Edges {
		if replayAlias.MatchString(e.From) && (e.To != "tail" || e.Basis != "recorded" || e.From == "M2") {
			t.Fatal(e)
		}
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
			if e.T < 200 || e.Stage != "assemble" {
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

func TestReplayDoesNotConnectSimilarPreviewsOrAmbiguousPromptLines(t *testing.T) {
	const line = "M1 | today | trust | 通知邮件"
	j := contextbuilder.JEVTrace{Candidates: []contextbuilder.JEVCandidate{{ID: "M1", Line: line}}, Keep: []string{"M1"}}
	review, err := json.Marshal(map[string]any{"jev": j})
	if err != nil {
		t.Fatal(err)
	}
	for _, input := range []string{
		"补充记忆：\n[M1] 通知邮件",
		"补充记忆：\n" + line + "\n" + line,
		"本对话历史：\n" + line,
		"用户请求：\n" + line,
	} {
		c := cacheSample(input)
		report := BuildCacheXRay(CacheXRayInput{Current: c, Baseline: &c})
		in := ReplayInput{References: []ReplayReference{{Label: "通知邮件", Kind: "claim"}}, CacheXRay: &report, PromptJSON: review}
		in.LocateCandidates(c, &j)
		b := BuildReplayBundle(in)
		if len(b.JEVDecisions) != 1 || !b.Coverage.Partial || b.JEVDecisions[0] != (ReplayJEVDecision{Alias: "M1", Decision: "keep"}) {
			t.Fatal(input, b.JEVDecisions, b.Coverage)
		}
		for _, edge := range b.Edges {
			if edge.From == "M1" || edge.To == "M1" && edge.Basis != "logical" {
				t.Fatal(edge)
			}
		}
	}
}

func TestReplayPreservesMeasuredZeroAndMissingToolResults(t *testing.T) {
	in := ReplayInput{RequestMeta: []byte(`{"roundTranscripts":[
 {"round":1,"toolCalls":[{"tool":"web_search","outputBytes":0},{"tool":"web_search"}]},
 {"round":2},{"round":4}],"toolTraces":[
 {"round":1,"tool":"web_search","role":"scout","count":0,"startedOffsetMs":14},
 {"round":1,"tool":"web_search","role":"scout","startedOffsetMs":18}]}`)}
	b := BuildReplayBundle(in)
	tools := b.Rounds[0].Tools
	if len(tools) != 2 || !tools[0].CountKnown || !tools[0].OutputKnown || tools[1].CountKnown || tools[1].OutputKnown ||
		tools[0].StartedOffsetMS == nil || *tools[0].StartedOffsetMS != 14 || tools[1].StartedOffsetMS == nil || *tools[1].StartedOffsetMS != 18 {
		t.Fatal(tools)
	}
	var returns int
	for _, edge := range b.Edges {
		if edge.Via == "append" {
			returns++
			if edge.From != "tool-1-1" || edge.To != "round-2" || edge.Basis != "recorded" {
				t.Fatal(edge)
			}
		}
	}
	if returns != 1 {
		t.Fatal(b.Edges)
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
		References: []ReplayReference{{Kind: "entity", Label: "项目组"}, {Kind: "claim", Alias: "M1", Label: "周四产品评审"}, {Kind: "source", Alias: "S1", Label: "通知邮件"}},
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
	for id, want := range map[string]string{"origin": "评审时间？", "ref-1": "项目组", "guard": "隐私检查", "M1": "M1 · 周四产品评审", "S1": "S1 · 通知邮件", "bp2": "BP2 静态底本"} {
		if !strings.Contains(nodes[id].Label, want) {
			t.Fatal(id, nodes[id])
		}
	}
	// The only observed candidate links here are reference -> decision.
	// There is no line in the input tying either candidate to a prompt span.
	next := map[string]string{"origin": "expand", "expand": "guard", "guard": "sieve"}
	incoming := map[string]bool{}
	for _, e := range b.Edges {
		switch {
		case e.To == "S1" || e.To == "M1":
			if e.Basis != "recorded" || nodes[e.From].Alias != e.To {
				t.Fatal(e)
			}
		case nodes[e.To].Stage == "assemble":
			if e.Basis != "logical" || e.From != "guard" {
				t.Fatal(e)
			}
		case next[nodes[e.From].Stage] != nodes[e.To].Stage || e.From == "M2":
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
	if err != nil || bytes.Contains(raw, []byte("secret")) || !bytes.Contains(raw, []byte("保险箱隔离 (1)")) {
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
			if edges["edge-round-1-self-1"].Basis != "recorded" || b.SelfNotes[0].Source != "tool" || b.SelfNotes[0].StageID != "rounds" {
				t.Fatal(b.SelfNotes, edges)
			}
			first := b.Rounds[0].Tools[0]
			if !first.CountKnown || b.Rounds[1].Tools[0].CountKnown || b.Rounds[1].Tools[0].OutputKnown {
				t.Fatal(b.Rounds)
			}
			returnPath := "round-1/round/round-2"
			if name == "transcript" {
				if first.Source != "both" || !first.OutputKnown || first.Role != "archivist" {
					t.Fatal(first)
				}
				returnPath = "tool-1-1/append/round-2"
			} else if first.Source != "trace" || first.OutputKnown {
				t.Fatal(first)
			}
			want := []string{"tail/round/round-1", "round-1", "self-1", "round-1/tool/tool-1-1", "tool-1-1",
				returnPath, "round-2", "round-2/tool/tool-2-1", "tool-2-1", "round-2/round/round-3", "round-3"}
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
