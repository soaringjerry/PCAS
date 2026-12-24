package postgres

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/contextbuilder"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/activity"
	"github.com/soaringjerry/PCAS/internal/workspace/selfmemory"
)

func TestObserveRejectsInvalidOrNonOwnerReadsBeforeOpeningTransaction(t *testing.T) {
	s := &Store{}
	scope := owner()
	id := string(memory.NewID())
	for _, ids := range [][2]string{{"invalid", ""}, {id, "invalid"}, {id, strings.ToUpper(id)}} {
		if _, err := s.ModelCallCacheXRay(t.Context(), scope, ids[0], ids[1]); !errors.Is(err, memory.ErrInvalid) {
			t.Fatal(err)
		}
	}
	if _, err := s.UsageCallReplay(t.Context(), scope, "bad"); !errors.Is(err, memory.ErrInvalid) {
		t.Fatal(err)
	}
	scope.IsOwner = false
	if _, err := s.ModelCallCacheXRay(t.Context(), scope, id, ""); !errors.Is(err, memory.ErrForbidden) {
		t.Fatal(err)
	}
	if _, err := s.UsageCallReplay(t.Context(), scope, id); !errors.Is(err, memory.ErrForbidden) {
		t.Fatal(err)
	}
}

func TestObserveOnlineDetailsRetainOverflowAndRecheckLinkedSources(t *testing.T) {
	s, scope, ctx := testStore(t), owner(), t.Context()
	source := b3Source(t, s, scope, "Confidential draft", time.Now())
	if err := s.ProcessChunks(ctx, leaseStage(t, s, scope, source, "source.chunk")); err != nil {
		t.Fatal(err)
	}
	chunk := memory.Ref{Kind: memory.ChunkKind}
	if err := s.Pool.QueryRow(ctx, `SELECT id::text,version FROM chunks WHERE owner_id=$1 AND source_id=$2 AND ordinal=0`,
		scope.OwnerID, source.ID).Scan(&chunk.ID, &chunk.Version); err != nil {
		t.Fatal(err)
	}
	summary, err := s.Summarize(ctx, scope, memory.SummaryRequest{ID: source.ID})
	if err != nil {
		t.Fatal(err)
	}
	usage := modelcall.Usage{ID: memory.NewID(), OwnerID: scope.OwnerID, Model: "sample", Purpose: "embedding", MemoryRefs: []memory.Ref{
		source, chunk, summary.Ref, {Kind: memory.ClaimKind, ID: memory.NewID(), Version: 1},
	}}
	for i := range 12 {
		usage.MemoryRefs = append(usage.MemoryRefs, b3Source(t, s, scope, fmt.Sprintf("Sample %02d", i), time.Now()))
	}
	if err := s.RecordUsage(ctx, usage); err != nil {
		t.Fatal(err)
	}
	check := func(private bool) {
		t.Helper()
		bundle, err := s.UsageCallReplay(ctx, scope, string(usage.ID))
		if err != nil {
			t.Fatal(err)
		}
		portable, err := json.Marshal(bundle)
		if err != nil || strings.Contains(string(portable), "Sample 11") || strings.Contains(string(portable), "memoryDetails") ||
			strings.Contains(string(portable), "graphKey") {
			t.Fatal("compact export included full inventory", err)
		}
		online := bundle.WithGraphKeys()
		overflow := false
		for _, item := range online.MemoryDetails {
			if item.Source != "reference" || item.Alias != "" || item.Via != "" || item.ParentID != "" {
				t.Fatal("legacy reference gained a retrieval path", item)
			}
			if item.GraphKey != "" && (item.NodeID != "" || item.Status != "visible" || item.Kind != "source") {
				t.Fatal("duplicate or unavailable workspace key", item)
			}
			if item.Label == "Sample 11" {
				overflow = item.NodeID == "" && item.GraphKey == "source:"+string(usage.MemoryRefs[len(usage.MemoryRefs)-1].ID)
			}
		}
		if !overflow {
			t.Fatal("overflow entry lost its exact workspace link", online.MemoryDetails)
		}
		details, err := json.Marshal(online.MemoryDetails)
		if err != nil || !strings.Contains(string(details), "Sample 11") || strings.Contains(string(details), string(source.ID)) ||
			strings.Contains(string(details), "Confidential draft") == private || strings.Count(string(details), `"nodeId":`) != 10 {
			t.Fatal("unexpected online inventory", online.MemoryDetails, err)
		}
		if !private && (len(online.MemoryDetails) != len(usage.MemoryRefs) || strings.Count(string(details), `"status":"unavailable"`) != 1) {
			t.Fatal("missing or duplicated rows", online.MemoryDetails)
		}
	}
	check(false)
	workspaceCommand(t, s, scope, workspace.Command{Type: "setMemoryPrivacyDrawer", ID: string(source.ID), Drawer: "private"})
	check(true)
}

func TestObserveSelectsScopedBaselinesAndReplaysRecordedUsage(t *testing.T) {
	s, scope, other := testStore(t), owner(), owner()
	ctx := t.Context()
	for _, who := range []memory.Scope{scope, other} {
		if _, err := s.Snapshot(ctx, who); err != nil {
			t.Fatal(err)
		}
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := s.Pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Unix(1000000000, 0).UTC()
	type sample struct{ call, usage, root string }
	seed := func(who memory.Scope, stage, role, conversation, root string) sample {
		t.Helper()
		now = now.Add(time.Second)
		if root == "" {
			root = string(memory.NewID())
		}
		v := sample{string(memory.NewID()), string(memory.NewID()), root}
		id, turn := string(who.OwnerID), string(memory.NewID())
		exec(`INSERT INTO desk_turns(owner_id,id,agent_id,question,answer,conversation_id,request_id)
    VALUES ($1,$2,'agent','sample question','sample answer',$3,$4)`, id, turn, conversation, string(memory.NewID()))
		exec(`INSERT INTO model_usage(owner_id,id,purpose,model,turn_id,input_tokens,cached_input_tokens,cache_write_tokens,output_tokens,cost,cache_savings,duration_ms)
   VALUES($1,$2,'secretary','sample',$3,5000,4000,500,120,0.1,0.08,700)`, id, v.usage, turn)
		exec(`INSERT INTO model_calls(owner_id,id,execution_id,root_execution_id,attempt_number,attempt_limit,function_name,stage,provider_id,model,actual_mode,input_manifest,outcome,usage_id,accounting_state,created_at,started_at,finished_at)
   VALUES($1,$2,$3,$3,1,1,'secretary',$4,'provider','sample',jsonb_build_object('routingRole',$5::text),'{}','returned',$6,'settled',$7,$7,$7)`, id, v.call, v.root, stage, role, v.usage, now)
		exec(`INSERT INTO model_call_payloads(owner_id,call_id,model_input,prompt_json,request_meta)
   VALUES($1,$2,'sample','{"jev":{"keep":["M1"]}}','{"toolTraces":[{"tool":"self_read_diary","round":1,"count":3}],"privacyBlocks":[{"drawer":"vault","count":2}]}')`, id, v.call)
		return v
	}
	conv := string(memory.NewID())
	prior := seed(scope, "answer", "one", conv, "")
	elsewhere := seed(scope, "answer", "one", string(memory.NewID()), "")
	foreign := seed(other, "answer", "one", conv, "")
	current := seed(scope, "answer", "two", conv, "")
	check := seed(scope, "selfcheck", "two", conv, current.root)
	first := seed(scope, "reader", "one", conv, "")
	second := seed(scope, "reader", "two", conv, "")
	last := seed(scope, "reader", "one", conv, "")
	for _, tc := range []struct{ call, compare, mode, want string }{
		{current.call, "", "prev_turn", prior.call}, {check.call, "", "selfcheck_answer", current.call},
		{last.call, "", "same_role", first.call}, {second.call, "", "same_role", first.call},
		{current.call, elsewhere.call, "manual", elsewhere.call},
	} {
		r, err := s.ModelCallCacheXRay(ctx, scope, tc.call, tc.compare)
		if err != nil || r.BaselineMode != tc.mode || r.Baseline == nil || r.Baseline.ID != tc.want || len(r.Candidates) != 6 || r.Rounds[0].UncachedTokens != 500 || r.Verdict.SavedUSD != .08 {
			t.Fatal(tc, r, err)
		}
		for _, ref := range r.Candidates {
			if ref.ID == foreign.call || ref.ID == tc.call {
				t.Fatal(ref)
			}
		}
	}
	if _, err := s.ModelCallCacheXRay(ctx, scope, current.call, foreign.call); !errors.Is(err, memory.ErrNotFound) {
		t.Fatal(err)
	}
	if _, err := s.ModelCallCacheXRay(ctx, scope, foreign.call, ""); !errors.Is(err, memory.ErrNotFound) {
		t.Fatal(err)
	}
	if _, err := s.UsageCallReplay(ctx, scope, foreign.usage); !errors.Is(err, memory.ErrNotFound) {
		t.Fatal(err)
	}
	entity := b3Entity(t, s, scope, "person", "Sample reviewer")
	visible := b3Source(t, s, scope, "Thursday review", now)
	hidden := b3Source(t, s, scope, "Withheld preview", now)
	exec(`UPDATE model_usage SET plan=jsonb_build_object('groups',jsonb_build_array($3::text)),
        memory_refs=jsonb_build_array(jsonb_build_object('kind','source','id',$4::text,'version',1),
        jsonb_build_object('kind','source','id',$5::text,'version',1)) WHERE owner_id=$1 AND id=$2`,
		string(scope.OwnerID), current.usage, "entity:"+string(entity), string(visible.ID), string(hidden.ID))
	workspaceCommand(t, s, scope, workspace.Command{Type: "setMemoryPrivacyDrawer", ID: string(hidden.ID), Drawer: "vault"})
	b, err := s.UsageCallReplay(ctx, scope, current.usage)
	if err != nil || b.CacheXRay == nil || b.CacheXRay.Baseline == nil || b.CacheXRay.Baseline.ID != prior.call || b.Summary.DurationMS != 700 || len(b.PrivacyBlocks) != 1 || len(b.SelfNotes) != 1 || len(b.JEVDecisions) != 1 {
		t.Fatal(b, err)
	}

	raw, err := json.Marshal(b)
	if err != nil || b.Summary.Role != "two" || b.Summary.Model != "sample" || b.PrivacyBlocks[0].Count != 3 ||
		!strings.Contains(string(raw), "Sample reviewer") || !strings.Contains(string(raw), "Thursday review") || strings.Contains(string(raw), "Withheld preview") {
		t.Fatal(b.Summary, b.PrivacyBlocks, b.Nodes, err)
	}

	if _, err := s.CreateSelfMemory(ctx, scope, selfmemory.SelfMemory{
		Kind: selfmemory.SharedExperience,
		Text: "Sample reviewer private diary slice that must remain one-hop terminal",
	}); err != nil {
		t.Fatal(err)
	}
	bWithLeaf, err := s.UsageCallReplay(ctx, scope, current.usage)
	if err != nil || len(bWithLeaf.SelfNotes) != 2 {
		t.Fatal(bWithLeaf.SelfNotes, err)
	}
	leafRaw, err := json.Marshal(bWithLeaf)
	if err != nil || strings.Contains(string(leafRaw), "private diary slice") {
		t.Fatal("leaked self memory body", err)
	}
	foundEntityToSelf := false
	for _, edge := range bWithLeaf.Edges {
		if edge.From == "ref-1" && edge.Blocked != nil && edge.Blocked.Reason == "self_terminal" {
			foundEntityToSelf = true
		}
	}
	if !foundEntityToSelf {
		t.Fatalf("expected 1-hop entity->self terminal edge, got edges=%+v", bWithLeaf.Edges)
	}
	if bWithLeaf.SelfNotes[0].Source != "tool" || bWithLeaf.SelfNotes[1].Source != "related" || bWithLeaf.SelfNotes[1].HitsKnown {
		t.Fatal(bWithLeaf.SelfNotes)
	}

	t.Run("link current public or work records to graph identities only online", func(t *testing.T) {
		place := b3Entity(t, s, scope, "place", "Sample hall")
		private := b3Source(t, s, scope, "Personal entry", now)
		workspaceCommand(t, s, scope, workspace.Command{Type: "setMemoryPrivacyDrawer", ID: string(private.ID), Drawer: "private"})
		stale := b3Source(t, s, scope, "Older record", now)
		stale.Version++
		claim := b3Claim(t, s, scope, b3ClaimSpec{Subject: entity, Text: "Reviewer meets at the sample hall", Source: visible, Mentions: []b3Mention{{ID: place, Role: "place"}}, Agents: []string{}})
		workspaceCommand(t, s, scope, workspace.Command{Type: "setMemoryPrivacyDrawer", ID: string(claim.ID), Drawer: "public"})
		sample := seed(scope, "answer", "one", conv, "")
		exec(`UPDATE model_usage SET plan=$3::jsonb,memory_refs=$4::jsonb WHERE owner_id=$1 AND id=$2`,
			string(scope.OwnerID), sample.usage, map[string]any{"groups": []string{"entity:" + string(entity), "entity:" + string(place)}},
			[]memory.Ref{claim, visible, hidden, private, stale})
		bundle, err := s.UsageCallReplay(ctx, scope, sample.usage)
		if err != nil {
			t.Fatal(err)
		}
		online := bundle.WithGraphKeys()
		counts := map[string]int{}
		for _, item := range online.MemoryDetails {
			counts[item.Status]++
			if item.Status == "unavailable" && (item.Label != "" || item.Preview != "") {
				t.Fatal("a later version was presented as a historical preview", item)
			}
		}
		if counts["visible"] != 4 || counts["unavailable"] != 1 || len(online.MemoryDetails) != 6 || counts["unlinked"] != 1 {
			t.Fatal(online.MemoryDetails)
		}
		detailJSON, err := json.Marshal(online.MemoryDetails)
		if err != nil || strings.Contains(string(detailJSON), "Personal entry") || strings.Contains(string(detailJSON), "Older record") ||
			strings.Contains(string(detailJSON), "Withheld preview") || strings.Contains(string(detailJSON), string(claim.ID)) {
			t.Fatal("unexpected details", string(detailJSON), err)
		}
		want := map[string]bool{"entity:" + string(entity): true, "place:" + string(place): true, "claim:" + string(claim.ID): true, "source:" + string(visible.ID): true}
		for _, node := range online.Nodes {
			if node.GraphKey == "" {
				continue
			}
			if !want[node.GraphKey] || node.Stage != "expand" || node.Privacy != "work" && node.Privacy != "public" {
				t.Fatal("unexpected link", node)
			}
			delete(want, node.GraphKey)
		}
		if len(want) != 0 {
			t.Fatal("missing graph keys", want)
		}
		portable, err := json.Marshal(bundle)
		if err != nil || strings.Contains(string(portable), "graphKey") || strings.Contains(string(portable), string(visible.ID)) ||
			strings.Contains(string(portable), "Older record") {
			t.Fatal("online projection modified the portable replay", err)
		}
		graph, err := s.ReadKnowledgeGraph(ctx, scope, 80)
		if err != nil {
			t.Fatal(err)
		}
		matched := map[string]bool{}
		for _, node := range graph.Nodes {
			matched[node.Key] = true
		}
		if !matched["entity:"+string(entity)] || !matched["place:"+string(place)] {
			t.Fatal("online entity keys do not match the live graph", matched)
		}
	})

	t.Run("link exact reader references including dropped candidates", func(t *testing.T) {
		reader := seed(scope, "reader:jev", "reader", conv, current.root)
		dropped := b3Source(t, s, scope, "Skipped notice", now)
		review := contextbuilder.JEVTrace{Query: "example", Candidates: []contextbuilder.JEVCandidate{
			{ID: "S1", Line: "S1 | today | memo | same title"},
			{ID: "S2", Line: "S2 | today | memo | same title"},
			{ID: "S3", Line: "S3 | today | memo | never shown"},
		}, Keep: []string{"S2", "S3"}, Dropped: []string{"S1"}}
		// The answer's references are not in reader order. Three inputs
		// exercise a drop, a visible pointer, and a drawer change.
		exec(`UPDATE model_usage SET turn_id=(SELECT turn_id FROM model_usage WHERE owner_id=$1 AND id=$2),
 memory_refs=$4::jsonb WHERE owner_id=$1 AND id=$3`, string(scope.OwnerID), current.usage, reader.usage, []memory.Ref{dropped, visible, hidden})
		exec(`UPDATE model_call_payloads SET model_input=$3 WHERE owner_id=$1 AND call_id=$2`, string(scope.OwnerID), reader.call, review.Prompt())
		exec(`UPDATE model_call_payloads SET model_input=$3,prompt_json=$4::jsonb WHERE owner_id=$1 AND call_id=$2`,
			string(scope.OwnerID), current.call, "相关原话\n"+review.Candidates[1].Line+"\n"+review.Candidates[2].Line, map[string]any{"jev": review})
		bundle, err := s.UsageCallReplay(ctx, scope, current.usage)
		if err != nil || len(bundle.JEVDecisions) != 2 {
			t.Fatal(err, bundle.JEVDecisions)
		}
		kept, removed := bundle.JEVDecisions[0], bundle.JEVDecisions[1]
		var read activity.ReplayRecordRequest
		for _, item := range bundle.WithGraphKeys().MemoryDetails {
			if item.Alias == "S1" {
				read.DetailKey = item.DetailKey
				if item.InputSegmentID != "" || item.InputForm != "" {
					t.Fatal("dropped source acquired an input placement", item)
				}
			}
			if item.Alias == "S2" && (item.InputSegmentID != "sources-0" || item.InputForm != "summary") {
				t.Fatal("missing verified historical pointer", item)
			}
		}
		if detail, err := s.UsageReplayMemory(ctx, scope, current.usage, read); err != nil || detail.Text != "Skipped notice" {
			t.Fatal("missing exact dropped candidate", detail, err)
		}
		if kept.Alias != "S2" || kept.Label != "Thursday review" || kept.SegmentID != "sources-0" || kept.RefNodeID == "" ||
			removed.Alias != "S1" || removed.Label != "Skipped notice" || removed.SegmentID != "" || removed.RefNodeID == "" || removed.RefNodeID == kept.RefNodeID {
			t.Fatal(bundle.JEVDecisions)
		}
		items := bundle.WithGraphKeys().MemoryDetails
		if len(items) != 3 || items[0].Source != "plan" || items[1].Source != "reference" ||
			items[1].Alias != "S2" || items[1].SegmentID != "sources-0" || items[1].Decision != "keep" ||
			items[2].Source != "candidate" || items[2].Alias != "S1" || items[2].Decision != "dropped" || items[2].Preview != "Skipped notice" {
			t.Fatal(items)
		}
		raw, err := json.Marshal(bundle)
		if err != nil || strings.Contains(string(raw), "never shown") || strings.Contains(string(raw), "Withheld preview") || strings.Contains(string(raw), string(dropped.ID)) {
			t.Fatal("the replay must not include a protected label or raw memory identity", err)
		}
		// Identical references in a different reader input must not be
		// attributed to this answer. The actual answer span is independent.
		exec(`UPDATE model_call_payloads SET model_input='different' WHERE owner_id=$1 AND call_id=$2`, string(scope.OwnerID), reader.call)
		other, err := s.UsageCallReplay(ctx, scope, current.usage)
		if _, err := s.UsageReplayMemory(ctx, scope, current.usage, read); !errors.Is(err, memory.ErrNotFound) {
			t.Fatal("inapplicable reader reference still selectable", err)
		}
		if err != nil || len(other.JEVDecisions) != 3 || other.JEVDecisions[0].SegmentID != "sources-0" {
			t.Fatal(err, other.JEVDecisions)
		}
		for _, d := range other.JEVDecisions {
			if d.RefNodeID != "" || d.Label != "" {
				t.Fatal(d)
			}
		}
	})
}
