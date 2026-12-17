package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/input/attachment"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/statestore"
	"github.com/soaringjerry/PCAS/internal/worker"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/graphintel"
	"github.com/soaringjerry/PCAS/internal/workspace/memorypolicy"
	"github.com/soaringjerry/PCAS/internal/workspace/persona"
	"github.com/soaringjerry/PCAS/internal/workspace/teamtools"
)

func TestTeamToolsRetiredMemoriesRequireGrantAndDestinationAccess(t *testing.T) {
	s := testStore(t)
	scope := owner()
	project := workspaceCommand(t, s, scope, workspace.Command{Type: "addProject", Name: "Visible"}).Projects[0].ID
	agent := workspace.Agent{ID: "restricted", Channel: "api", MemoryKinds: []string{"fact"}}
	pol := memorypolicy.DefaultPolicy()
	pol.Sensitivity.SensitiveConnectors = []string{"private"}
	pol.Sensitivity.AllowTrustedCloudSensitive = false
	if err := s.UpsertMemoryPolicy(t.Context(), scope, pol, false); err != nil {
		t.Fatal(err)
	}
	subject := b3Entity(t, s, scope, "person", "Test")
	now := time.Now().Add(-time.Hour)
	for _, name := range []string{"allowed", "ungranted", "excluded", "other-project", "wrong-kind", "inferred", "private"} {
		connector, kind := "desk", "fact"
		if name == "private" {
			connector = "private"
		}
		if name == "wrong-kind" {
			kind = "plan"
		}
		src := insertGraphTestSource(t, s, scope, connector, name, "", name, name, now)
		id := insertGraphTestClaim(t, s, scope, src, subject, kind, "history "+name, now, nil)
		b4Exec(t, s, `UPDATE claims SET retired='noise' WHERE owner_id=$1 AND id=$2`, scope.OwnerID, id)
		if name != "ungranted" {
			b4Exec(t, s, `INSERT INTO record_grants VALUES($1,$2,$3)`, scope.OwnerID, id, agent.ID)
		}
		switch name {
		case "excluded":
			b4Exec(t, s, `INSERT INTO context_exclusions VALUES($1,$2,$3)`, scope.OwnerID, project, id)
		case "other-project", "allowed":
			pid := project
			if name == "other-project" {
				pid = string(memory.NewID())
			}
			b4Exec(t, s, `UPDATE claim_revisions SET scope=jsonb_build_object('project_id',$3::text) WHERE owner_id=$1 AND claim_id=$2`, scope.OwnerID, id, pid)
		case "inferred":
			b4Exec(t, s, `UPDATE claim_revisions SET acquisition='inferred' WHERE owner_id=$1 AND claim_id=$2`, scope.OwnerID, id)
		}
	}
	store := s.TeamToolsStore()
	ms, err := store.ListMemoriesForAgent(t.Context(), scope, agent, &project, workspace.MemoryQuery{Retired: true})
	if err != nil || len(ms) != 1 || ms[0].Text != "history allowed" || ms[0].Retired != "noise" {
		t.Fatal(ms, err)
	}
	session := teamtools.NewSession(teamtools.SessionConfig{Scope: scope, Agent: agent, Thing: &project, Deps: teamtools.Dependencies{Store: store}})
	out, tr := session.Execute(t.Context(), ai.ToolCall{Name: "archivist_search_memories", Arguments: json.RawMessage(`{"include_retired":true,"query":"history"}`)})
	if tr.Count != 1 || !strings.Contains(out, "history allowed") {
		t.Fatal(tr, out)
	}
}

func TestMultimodalParseReleasesConnectionAndRejectsConcurrentDeletion(t *testing.T) {
	s, scope, _ := m1Setup(t)
	ref := m1Upload(t, s, scope)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	// Leave exactly one connection for metadata, parsing and the deletion.
	for i := int32(1); i < s.Pool.Config().MaxConns; i++ {
		c, err := s.Pool.Acquire(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Release()
	}
	read := func(ctx context.Context, _ attachment.Receipts, scope memory.Scope, ref memory.Ref, _ *worker.Job, _ io.Reader, title, media string) (attachment.Parsed, error) {
		err := s.Delete(ctx, scope, memory.DeleteRequest{Targets: []memory.Ref{ref}})
		return attachment.Parsed{Text: "no longer valid", Representation: "ocr", Title: title, Media: media}, err
	}
	if parsed, err := s.ReadAttachmentWith(ctx, scope, ref, nil, read); !errors.Is(err, memory.ErrNotFound) || parsed.Text != "" {
		t.Fatal(parsed, err)
	}
}

func TestSecurityAnchorAndGraphEvidenceFollowGrantsAndExclusions(t *testing.T) {
	s := testStore(t)
	scope := owner()
	ctx := t.Context()
	project := workspaceCommand(t, s, scope, workspace.Command{Type: "addProject", Name: "Test"}).Projects[0].ID
	agent := workspace.Agent{ID: "restricted", Channel: "api", MemoryKinds: []string{"fact"}}
	subject := b3Entity(t, s, scope, "person", "Pat")
	now := time.Now().Add(-time.Hour)
	var evidence []graphintel.InsightSource
	var refs []memory.Ref
	for i := 0; i < 10; i++ {
		sid := insertGraphTestSource(t, s, scope, "desk", string(memory.NewID()), "", "Activity", "Example", now)
		cid := insertGraphTestClaim(t, s, scope, sid, subject, "fact", "Activity", now, nil)
		evidence = append(evidence, graphintel.InsightSource{ClaimID: string(cid), SourceID: string(sid), Connector: "desk"})
		refs = append(refs, memory.Ref{Kind: memory.ClaimKind, ID: cid, Version: 1}, memory.Ref{Kind: memory.SourceKind, ID: sid, Version: 1})
		b4Exec(t, s, `INSERT INTO record_grants VALUES($1,$2,$3)`, scope.OwnerID, cid, agent.ID)
	}
	b4Exec(t, s, `INSERT INTO memory_patterns(owner_id,id,kind,title,entity_id,confidence,evidence_refs,dedupe_key)
 VALUES($1,$2,'say_do_gap','Detective cue',$3,0.95,$4,'test')`, scope.OwnerID, memory.NewID(), subject, evidence)
	b4Exec(t, s, `INSERT INTO memory_signals(owner_id,id,kind,occurred_at,payload) VALUES($1,$2,'location',now(),'{"label":"Private place"}')`, scope.OwnerID, memory.NewID())
	m := persona.PersonaMirror{Headline: "Mirror headline [E1]", CoreMotifs: []persona.MirrorInsight{{Title: "Work", Insight: "Practice", Evidence: []string{"E1", "E2"}}}, WorkingAdviceForTeam: []string{"Brief"}}
	if err := s.SavePersona(ctx, scope.OwnerID, persona.Snapshot{PersonaView: persona.PersonaView{Mirror: &m, BuiltAt: &now}, Refs: refs[:2]}, nil); err != nil {
		t.Fatal(err)
	}
	check := func(allowed bool) {
		t.Helper()
		access := statestore.EvidenceAccess{Scope: scope, Agent: agent, Thing: &project, Reader: s}
		if err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
			for _, role := range []string{"deputy", "secretary"} {
				anchor, err := access.ReadContextAnchorTx(ctx, tx, role, project)
				if err != nil {
					return err
				}
				cues := strings.Join(anchor.DynamicCues, " ")
				if strings.Contains(anchor.PersonaBrief, "Mirror headline") != allowed || strings.Contains(cues, "Detective cue") != (role == "secretary" && allowed) || (anchor.LatestPlace != "") != (role == "secretary" && allowed) {
					t.Errorf("%s: %+v", role, anchor)
				}
				if !allowed && len(anchor.Refs) != 0 {
					t.Error(anchor.Refs)
				}
				if allowed {
					want := refs
					if role == "deputy" {
						want = refs[:2]
					}
					for _, ref := range want {
						if !slices.Contains(anchor.Refs, ref) {
							t.Error("missing", ref)
						}
					}
				}
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		var deps []memory.Ref
		session := teamtools.NewSession(teamtools.SessionConfig{Scope: scope, Agent: agent, Thing: &project, Deps: teamtools.Dependencies{Store: s.TeamToolsStore()}, Dependencies: &deps})
		out, tr := session.Execute(ctx, ai.ToolCall{Name: "archivist_investigate_graph", Arguments: json.RawMessage(`{"mode":"insights"}`)})
		if tr.Error != "" || strings.Contains(out, "Detective cue") != allowed || (allowed && len(deps) != len(refs)) || (!allowed && len(deps) != 0) {
			t.Fatal(tr, out, deps)
		}
	}
	check(true)
	b4Exec(t, s, `INSERT INTO context_exclusions VALUES($1,$2,$3)`, scope.OwnerID, project, refs[0].ID)
	pol := memorypolicy.DefaultPolicy()
	pol.Sensitivity.SensitiveConnectors = []string{"location"}
	pol.Sensitivity.AllowTrustedCloudSensitive = false
	if err := s.UpsertMemoryPolicy(ctx, scope, pol, false); err != nil {
		t.Fatal(err)
	}
	check(false)
}

func TestPersonaAnchorDependenciesPersistWithoutExtraCards(t *testing.T) {
	s := testStore(t)
	scope := owner()
	ctx := t.Context()
	secretaryModel(t, s, func(w http.ResponseWriter, r *http.Request) {
		secretaryModelReply(w, `{"reply":"Done","used":[],"links":[],"show":[],"remember":false,"missingKeyInfo":false,"actions":[],"ask":null}`)
	})
	project := workspaceCommand(t, s, scope, workspace.Command{Type: "addProject", Name: "Project"}).Projects[0].ID
	now := time.Now().Add(-time.Hour)
	sid := insertGraphTestSource(t, s, scope, "desk", "unrelated", "", "Topic", "Unrelated observation", now)
	ref := memory.Ref{ID: sid, Kind: memory.SourceKind, Version: 1}
	m := persona.PersonaMirror{Headline: "Mirror headline [E1]", CoreMotifs: []persona.MirrorInsight{{Title: "Work", Insight: "Practice", Evidence: []string{"E1"}}}, WorkingAdviceForTeam: []string{"Brief"}}
	if err := s.SavePersona(ctx, scope.OwnerID, persona.Snapshot{PersonaView: persona.PersonaView{Mirror: &m, BuiltAt: &now}, Refs: []memory.Ref{ref}}, nil); err != nil {
		t.Fatal(err)
	}
	req := turnRequest("Hello")
	resp := mustTurn(t, s, scope, req)
	var deps []memory.Ref
	if err := s.Pool.QueryRow(ctx, `SELECT dependencies FROM desk_turns WHERE owner_id=$1 AND request_id=$2`, scope.OwnerID, req.RequestID).Scan(&deps); err != nil || !slices.Contains(deps, ref) || len(resp.Turn.Cards) != 0 {
		t.Fatal(deps, resp.Turn.Cards, err)
	}
	workspaceCommand(t, s, scope, workspace.Command{Type: "requestRun", ThingID: project, AgentID: "model", Kind: "plan", Prompt: "Next steps"})
	var found bool
	if err := s.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM run_dependencies WHERE owner_id=$1 AND memory_id=$2 AND memory_version=1)`, scope.OwnerID, sid).Scan(&found); err != nil || !found {
		t.Fatal(found, err)
	}
	if err := s.Delete(ctx, scope, memory.DeleteRequest{Targets: []memory.Ref{ref}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Pool.QueryRow(ctx, `SELECT answer='' AND dependencies='[]' AND NOT EXISTS(SELECT 1 FROM agent_runs WHERE owner_id=$1) FROM desk_turns WHERE owner_id=$1 AND request_id=$2`, scope.OwnerID, req.RequestID).Scan(&found); err != nil || !found {
		t.Fatal(found, err)
	}
}

func TestTeamToolsGraphPathAndNeighborhoodRequireAllEvidence(t *testing.T) {
	s := testStore(t)
	scope := owner()
	project := workspaceCommand(t, s, scope, workspace.Command{Type: "addProject", Name: "Visible"}).Projects[0].ID
	a := b3Entity(t, s, scope, "person", "Alice")
	b := b3Entity(t, s, scope, "organization", "Company")
	now := time.Now().Add(-time.Hour)
	sid := insertGraphTestSource(t, s, scope, "desk", "graph", "", "Work", "Example", now)
	cid := insertGraphTestClaim(t, s, scope, sid, a, "fact", "Employer", now, []struct {
		ID   memory.ID
		Role string
	}{{a, "person"}, {b, "organization"}})
	b4Exec(t, s, `INSERT INTO entity_relations(owner_id,from_entity_id,to_entity_id,relation_type,origin,label,evidence_claim_ids,evidence_source_ids)
 VALUES($1,$2,$3,'works_at','graph_weaver','Employment',jsonb_build_array($4::uuid),jsonb_build_array($5::uuid))`, scope.OwnerID, a, b, cid, sid)
	agent := workspace.Agent{ID: "agent", MemoryKinds: []string{"fact"}}
	check := func(allowed bool) {
		t.Helper()
		for _, args := range []string{`{"mode":"neighborhood","entity":"Alice"}`, `{"mode":"path","entity":"Alice","target":"Company"}`} {
			var deps []memory.Ref
			session := teamtools.NewSession(teamtools.SessionConfig{Scope: scope, Agent: agent, Thing: &project, Deps: teamtools.Dependencies{Store: s.TeamToolsStore()}, Dependencies: &deps})
			out, tr := session.Execute(t.Context(), ai.ToolCall{Name: "archivist_investigate_graph", Arguments: json.RawMessage(args)})
			if tr.Error != "" || (tr.Count > 0) != allowed || (allowed && len(deps) != 2) || (!allowed && (len(deps) != 0 || strings.Contains(out, "Employment") || strings.Contains(out, "Company"))) {
				t.Fatal(args, allowed, tr, out, deps)
			}
		}
	}
	check(false)
	b4Exec(t, s, `INSERT INTO record_grants VALUES($1,$2,$3)`, scope.OwnerID, cid, agent.ID)
	check(true)
	b4Exec(t, s, `UPDATE source_versions SET scope=jsonb_build_object('project_id',$3::text) WHERE owner_id=$1 AND source_id=$2`, scope.OwnerID, sid, string(memory.NewID()))
	check(false)
}
