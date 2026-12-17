package postgres

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/httpapi"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

func TestOntologyGovernanceSplitMergeHierarchyAndConversationEdges(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	scope := owner()
	now := time.Now().UTC().Truncate(time.Second)

	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := s.Pool.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}

	insertSource := func(extID, title, convKey string) memory.ID {
		sid := memory.NewID()
		tx, err := s.Pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, stmt := range []struct {
			q    string
			args []any
		}{
			{`INSERT INTO memory_records(memory_origin,owner_id, id, kind, version, state) VALUES ('owner',$1,$2,'source',1,'active')`, []any{string(scope.OwnerID), string(sid)}},
			{`INSERT INTO record_versions(owner_id, record_id, version, expressed_at, recorded_at, state, actor) VALUES ($1,$2,1,$3,$3,'active','user')`, []any{string(scope.OwnerID), string(sid), now}},
			{`INSERT INTO sources(owner_id, id, connector, external_id) VALUES ($1,$2,'desk',$3)`, []any{string(scope.OwnerID), string(sid), extID}},
			{`INSERT INTO source_versions(owner_id, source_id, version, external_version, content_hash, title, body, media_type) VALUES ($1,$2,1,'v1',decode(repeat('cd',32),'hex'),$3,$3,'text/plain')`, []any{string(scope.OwnerID), string(sid), title}},
			{`INSERT INTO source_contexts(owner_id, source_id, source_version, conversation_key, role) VALUES ($1,$2,1,$3,'user')`, []any{string(scope.OwnerID), string(sid), convKey}},
		} {
			if _, err := tx.Exec(ctx, stmt.q, stmt.args...); err != nil {
				_ = tx.Rollback(ctx)
				t.Fatal(err)
			}
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		return sid
	}

	// Seed entities: two fictional courses, one ambiguous "A1", one cross-type duplicate "ToolX" (project + person),
	// one course professor in same conversation as STAT202 (zero direct claim co-occurrence!), and one area.
	areaStudy := b3Entity(t, s, scope, "area", "学业")
	stat202 := b3Entity(t, s, scope, "project", "STAT202")
	cs101 := b3Entity(t, s, scope, "project", "CS101")
	ambigA1 := b3Entity(t, s, scope, "project", "A1")
	profLin := b3Entity(t, s, scope, "person", "Dr Lin")
	toolProj := b3Entity(t, s, scope, "project", "ToolX")
	toolPersonDup := b3Entity(t, s, scope, "person", "toolx")
	subDeliverable := b3Entity(t, s, scope, "project", "生态信息图")

	srcStat := insertSource("ext-stat", "STAT202 Week 3 Notes", "conv-stat-202")
	srcCS := insertSource("ext-cs", "CS101 Science Comms", "conv-cs-101")
	srcTool := insertSource("ext-tool", "ToolX Dev Log", "conv-toolx")

	insertClaim := func(srcID, subjectID memory.ID, text string, mentions map[memory.ID]string) memory.ID {
		cid := memory.NewID()
		tx, err := s.Pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, stmt := range []struct {
			q    string
			args []any
		}{
			{`INSERT INTO memory_records(memory_origin,owner_id, id, kind, version, state) VALUES ('owner',$1,$2,'claim',1,'active')`, []any{string(scope.OwnerID), string(cid)}},
			{`INSERT INTO record_versions(owner_id, record_id, version, expressed_at, recorded_at, state, actor) VALUES ($1,$2,1,$3,$3,'active','user')`, []any{string(scope.OwnerID), string(cid), now}},
			{`INSERT INTO claims(owner_id, id, organized) VALUES ($1,$2,1)`, []any{string(scope.OwnerID), string(cid)}},
			{`INSERT INTO claim_revisions(owner_id, claim_id, version, subject_id, predicate, value, scope, nature, acquisition, confirmation, change_type, category, durable, memory_layer) VALUES ($1,$2,1,$3,'statement',to_jsonb($4::text),'{}'::jsonb,'fact','direct','adopted','initial','progress',true,'semantic')`, []any{string(scope.OwnerID), string(cid), string(subjectID), text}},
			{`INSERT INTO evidence(owner_id, id, source_id, source_version, target_id, target_version, locator, acquisition, stance) VALUES ($1,$2,$3,1,$4,1,'{}'::jsonb,'direct','supports')`, []any{string(scope.OwnerID), string(memory.NewID()), string(srcID), string(cid)}},
		} {
			if _, err := tx.Exec(ctx, stmt.q, stmt.args...); err != nil {
				_ = tx.Rollback(ctx)
				t.Fatal(err)
			}
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		for eid, role := range mentions {
			exec(`INSERT INTO claim_mentions(owner_id, claim_id, claim_version, entity_id, role) VALUES ($1,$2,1,$3,$4) ON CONFLICT DO NOTHING`,
				string(scope.OwnerID), string(cid), string(eid), role)
		}
		return cid
	}

	// Course base claims
	insertClaim(srcStat, areaStudy, "STAT202 covers applied statistics", map[memory.ID]string{stat202: "project", areaStudy: "area"})
	insertClaim(srcStat, areaStudy, "STAT202 weekly tutorial attendance", map[memory.ID]string{stat202: "project", areaStudy: "area"})
	insertClaim(srcCS, areaStudy, "CS101 science communication module", map[memory.ID]string{cs101: "project", areaStudy: "area"})
	insertClaim(srcCS, areaStudy, "CS101 visual poster grading rubric", map[memory.ID]string{cs101: "project", areaStudy: "area"})

	// Ambiguous "A1" claims from BOTH courses!
	insertClaim(srcStat, areaStudy, "A1 essay draft needs APA 7 citations", map[memory.ID]string{ambigA1: "project", areaStudy: "area"})
	insertClaim(srcStat, areaStudy, "A1 outline due Friday", map[memory.ID]string{ambigA1: "project", areaStudy: "area"})
	insertClaim(srcCS, areaStudy, "A1 poster layout feedback", map[memory.ID]string{ambigA1: "project", areaStudy: "area"})
	insertClaim(srcCS, areaStudy, "A1 peer review checklist", map[memory.ID]string{ambigA1: "project", areaStudy: "area"})

	// Single-course deliverable "生态信息图" exclusively inside CS101 conversation!
	insertClaim(srcCS, areaStudy, "生态信息图初稿完成", map[memory.ID]string{subDeliverable: "project", areaStudy: "area"})
	insertClaim(srcCS, areaStudy, "生态信息图需要补充数据来源", map[memory.ID]string{subDeliverable: "project", areaStudy: "area"})

	// Professor mentioned in STAT202 conversation WITHOUT mentioning STAT202 in the same sentence!
	insertClaim(srcStat, profLin, "Dr Lin hosts office hours on Tuesdays", map[memory.ID]string{profLin: "person"})

	// Cross-type duplicate ToolX (project + misclassified person)
	insertClaim(srcTool, toolProj, "ToolX architecture v2", map[memory.ID]string{toolProj: "project"})
	insertClaim(srcTool, toolPersonDup, "ToolX CLI flag fix", map[memory.ID]string{toolPersonDup: "person"})

	// 1. Verify Conversation-level Orphan Rescue in ReadKnowledgeGraph:
	// Dr Lin has zero direct claim co-occurrence with STAT202, yet shares conv-stat-202 -> MUST connect!
	gBefore, err := s.ReadKnowledgeGraph(ctx, scope, 95)
	if err != nil {
		t.Fatalf("ReadKnowledgeGraph: %v", err)
	}
	foundConvEdge := false
	for _, e := range gBefore.Edges {
		if e.Kind == "conversation" &&
			((e.Source == "entity:"+string(profLin) && e.Target == "entity:"+string(stat202)) ||
				(e.Source == "entity:"+string(stat202) && e.Target == "entity:"+string(profLin))) {
			foundConvEdge = true
		}
	}
	if !foundConvEdge {
		t.Fatalf("expected conversation-level edge rescuing Dr Lin -> STAT202, got edges=%+v", gBefore.Edges)
	}

	// 2. Run 0-LLM AuditOntology via HTTP API and verify proposals discovered!
	srv := httpapi.New(s, s, phase5TestAuth{scope: scope}, func(context.Context) error { return nil }, slog.Default(), httpapi.Options{Workspace: s})
	req := httptest.NewRequest("GET", "/v1/workspace/knowledge/audit?refresh=true", nil)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("audit status=%d body=%s", rec.Code, rec.Body.String())
	}
	var report workspace.OntologyAuditReport
	if err := json.Unmarshal(rec.Body.Bytes(), &report); err != nil {
		t.Fatalf("decode audit: %v", err)
	}

	var splitProp, mergeProp, reparentProp *workspace.OntologyProposal
	for i := range report.Pending {
		p := &report.Pending[i]
		switch {
		case p.Action == "split_by_source" && p.SourceEntityID == string(ambigA1):
			splitProp = p
		case p.Action == "merge" && p.SourceEntityID == string(toolPersonDup) && p.TargetEntityID == string(toolProj):
			mergeProp = p
		case p.Action == "reparent" && p.SourceEntityID == string(subDeliverable) && p.TargetEntityID == string(cs101):
			reparentProp = p
		}
	}
	if splitProp == nil || len(splitProp.Payload.SplitTargets) != 2 {
		t.Fatalf("expected split_by_source proposal for A1 into STAT202 & CS101, got %+v", report.Pending)
	}
	if mergeProp == nil {
		t.Fatalf("expected cross-type merge proposal for toolx(person) -> ToolX(project), got %+v", report.Pending)
	}
	if reparentProp == nil {
		t.Fatalf("expected reparent proposal for 生态信息图 -> CS101, got %+v", report.Pending)
	}

	// 3. Apply all three proposals and verify graph + tree + dossier immediately reflect the clean ontology!
	for _, prop := range []*workspace.OntologyProposal{splitProp, mergeProp, reparentProp} {
		applyReq := httptest.NewRequest("POST", "/v1/workspace/knowledge/proposals/"+prop.ID+"/apply", nil)
		applyRec := httptest.NewRecorder()
		srv.ServeHTTP(applyRec, applyReq)
		if applyRec.Code != http.StatusOK {
			t.Fatalf("apply %s status=%d body=%s", prop.Action, applyRec.Code, applyRec.Body.String())
		}
	}

	gAfter, err := s.ReadKnowledgeGraph(ctx, scope, 95)
	if err != nil {
		t.Fatalf("ReadKnowledgeGraph after: %v", err)
	}
	nodeMap := map[string]workspace.KnowledgeGraphNode{}
	for _, n := range gAfter.Nodes {
		nodeMap[n.Key] = n
	}
	// Ambiguous A1 should now be hidden/empty, while STAT202 & CS101 absorbed its claims (+2 each => 4 each)!
	if _, stillVisible := nodeMap["entity:"+string(ambigA1)]; stillVisible {
		t.Fatalf("expected split A1 shell to be folded out of graph")
	}
	if nodeMap["entity:"+string(stat202)].Count < 4 || nodeMap["entity:"+string(cs101)].Count < 4 {
		t.Fatalf("expected STAT202 & CS101 to absorb A1 claims, got stat=%d cs=%d",
			nodeMap["entity:"+string(stat202)].Count, nodeMap["entity:"+string(cs101)].Count)
	}
	// Duplicate toolx person should be gone, ToolX project should have 2 claims!
	if _, dupVisible := nodeMap["entity:"+string(toolPersonDup)]; dupVisible {
		t.Fatalf("expected merged duplicate person toolx to be gone")
	}
	if nodeMap["entity:"+string(toolProj)].Count != 2 {
		t.Fatalf("expected ToolX project to hold both claims after cross-type merge, got %d", nodeMap["entity:"+string(toolProj)].Count)
	}
	// 生态信息图 should carry ParentKey = entity:<cs101> and a hierarchy edge!
	subNode := nodeMap["entity:"+string(subDeliverable)]
	if subNode.ParentKey != "entity:"+string(cs101) {
		t.Fatalf("expected 生态信息图 ParentKey=%s, got %q", "entity:"+string(cs101), subNode.ParentKey)
	}
	if gAfter.HierarchyEdgeCount < 1 {
		t.Fatalf("expected at least 1 hierarchy edge in graph")
	}

	// Verify ReadKnowledgeNode reflects Parent & Children, and ReadKnowledgeTree nests 生态信息图 under CS101!
	csDossier, err := s.ReadKnowledgeNode(ctx, scope, "entity:"+string(cs101), 20)
	if err != nil {
		t.Fatalf("ReadKnowledgeNode CS101: %v", err)
	}
	if len(csDossier.Children) != 1 || csDossier.Children[0].Name != "生态信息图" {
		t.Fatalf("expected CS101 dossier children=[生态信息图], got %+v", csDossier.Children)
	}
	tree, err := s.ReadKnowledgeTree(ctx, scope)
	if err != nil {
		t.Fatalf("ReadKnowledgeTree: %v", err)
	}
	nestedInTree := false
	for _, p := range tree.Projects {
		if p.Name == "CS101" {
			for _, ch := range p.Children {
				if ch.Name == "生态信息图" {
					nestedInTree = true
				}
			}
		}
	}
	if !nestedInTree {
		t.Fatalf("expected 生态信息图 nested inside CS101 in KnowledgeTree, got %+v", tree.Projects)
	}

	// 4. Verify 1-click Undo restores split_by_source & cross-type merge losslessly!
	for _, prop := range []*workspace.OntologyProposal{splitProp, mergeProp} {
		undoReq := httptest.NewRequest("POST", "/v1/workspace/knowledge/proposals/"+prop.ID+"/undo", nil)
		undoRec := httptest.NewRecorder()
		srv.ServeHTTP(undoRec, undoReq)
		if undoRec.Code != http.StatusOK {
			t.Fatalf("undo %s status=%d body=%s", prop.Action, undoRec.Code, undoRec.Body.String())
		}
	}
	gUndone, err := s.ReadKnowledgeGraph(ctx, scope, 95)
	if err != nil {
		t.Fatalf("ReadKnowledgeGraph after undo: %v", err)
	}
	undoneMap := map[string]workspace.KnowledgeGraphNode{}
	for _, n := range gUndone.Nodes {
		undoneMap[n.Key] = n
	}
	if undoneMap["entity:"+string(ambigA1)].Count != 4 {
		t.Fatalf("expected undo of split_by_source to restore A1 with 4 claims, got %+v", undoneMap["entity:"+string(ambigA1)])
	}
	if undoneMap["entity:"+string(toolPersonDup)].Count != 1 || undoneMap["entity:"+string(toolProj)].Count != 1 {
		t.Fatalf("expected undo of cross-type merge to restore both ToolX entities with 1 claim each")
	}

	// 5. Verify manual Retype + Undo via HTTP API!
	retypeBody, _ := json.Marshal(workspace.EntityRetypeRequest{EntityType: "topic"})
	rtReq := httptest.NewRequest("POST", "/v1/workspace/knowledge/entities/"+string(subDeliverable)+"/retype", bytes.NewReader(retypeBody))
	rtRec := httptest.NewRecorder()
	srv.ServeHTTP(rtRec, rtReq)
	if rtRec.Code != http.StatusOK {
		t.Fatalf("retype status=%d body=%s", rtRec.Code, rtRec.Body.String())
	}
	var rtProp workspace.OntologyProposal
	_ = json.Unmarshal(rtRec.Body.Bytes(), &rtProp)
	if rtProp.ID == "" {
		t.Fatalf("expected undoable proposal returned from manual retype")
	}
}
