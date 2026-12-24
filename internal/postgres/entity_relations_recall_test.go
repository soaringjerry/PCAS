package postgres

import (
	"context"
	"slices"
	"testing"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/retrieval"
	"github.com/soaringjerry/PCAS/internal/workspace/secretary"
)

func TestRecallTraversesEntityRelationsAndRecordsObserveGraphHop(t *testing.T) {
	ctx, s, scope := t.Context(), testStore(t), owner()
	model := b1Model(t, s, `{"reply":"Synthetic status update","used":["M1"],"actions":[]}`)

	proj := b3Entity(t, s, scope, "project", "Atlas Project")
	vendor := b3Entity(t, s, scope, "organization", "Beacon Vendor")
	rumor := b3Entity(t, s, scope, "organization", "Rumor Org")
	undoneOrg := b3Entity(t, s, scope, "organization", "Undone Org")
	vaultOrg := b3Entity(t, s, scope, "organization", "Vault Bridge Org")
	afterVault := b3Entity(t, s, scope, "organization", "Behind Vault Org")

	seedClaim := b3Claim(t, s, scope, b3ClaimSpec{Subject: proj, Text: "Atlas launch target is Friday"})
	hopClaim := b3Claim(t, s, scope, b3ClaimSpec{Subject: vendor, Text: "Beacon shipment arrives Thursday morning"})
	rumorClaim := b3Claim(t, s, scope, b3ClaimSpec{Subject: rumor, Text: "Unverified rumor about shipping"})
	undoneClaim := b3Claim(t, s, scope, b3ClaimSpec{Subject: undoneOrg, Text: "Old undone partner note"})
	behindVaultClaim := b3Claim(t, s, scope, b3ClaimSpec{Subject: afterVault, Text: "Non-vault claim behind vault entity"})
	for _, cid := range []memory.ID{seedClaim.ID, hopClaim.ID, rumorClaim.ID, undoneClaim.ID, behindVaultClaim.ID} {
		b3Exec(t, s, `INSERT INTO record_grants(owner_id,record_id,principal_id) VALUES($1,$2,'cloud-model') ON CONFLICT DO NOTHING`, scope.OwnerID, cid)
	}

	// Active fact edge: Atlas Project --depends_on--> Beacon Vendor
	b3Exec(t, s, `INSERT INTO entity_relations(owner_id,from_entity_id,to_entity_id,relation_type,confidence,origin,epistemic_tier)
 VALUES($1,$2,$3,'depends_on',0.92,'graph_weaver','fact')`, scope.OwnerID, proj, vendor)
	// Hypothesis edge: must never be traversed
	b3Exec(t, s, `INSERT INTO entity_relations(owner_id,from_entity_id,to_entity_id,relation_type,confidence,origin,epistemic_tier)
 VALUES($1,$2,$3,'hypothesized_link',0.95,'detective','hypothesis')`, scope.OwnerID, proj, rumor)
	// Undone edge: must never be traversed
	b3Exec(t, s, `INSERT INTO entity_relations(owner_id,from_entity_id,to_entity_id,relation_type,confidence,origin,epistemic_tier,undone_at)
 VALUES($1,$2,$3,'collaborates_with',0.95,'manual','fact',now())`, scope.OwnerID, proj, undoneOrg)
	// Vault bridge: Atlas -> Vault Bridge -> Behind Vault (must not leak through vault in cloud team recall)
	b3Exec(t, s, `UPDATE memory_records SET privacy_drawer='vault',privacy_manual=true WHERE owner_id=$1 AND id=$2`, scope.OwnerID, vaultOrg)
	b3Exec(t, s, `INSERT INTO entity_relations(owner_id,from_entity_id,to_entity_id,relation_type,confidence,origin,epistemic_tier)
 VALUES($1,$2,$3,'works_on',0.95,'manual','fact'),
       ($1,$3,$4,'depends_on',0.95,'manual','fact')`, scope.OwnerID, proj, vaultOrg, afterVault)

	// Only seedClaim matches the vector query [1,0]; all others are orthogonal [0,1].
	b3Exec(t, s, `INSERT INTO embeddings(owner_id,record_id,record_version,model,dimensions,embedding)
 VALUES($1,$2,1,'sample',2,'[1,0]'),
       ($1,$3,1,'sample',2,'[0,1]'),
       ($1,$4,1,'sample',2,'[0,1]'),
       ($1,$5,1,'sample',2,'[0,1]'),
       ($1,$6,1,'sample',2,'[0,1]')`,
		scope.OwnerID, seedClaim.ID, hopClaim.ID, rumorClaim.ID, undoneClaim.ID, behindVaultClaim.ID)

	recall := func(ctx context.Context, who memory.Scope, in memory.RecallRequest) (memory.RecallResult, error) {
		return s.RecallWith(ctx, who, in, func(context.Context, memory.Scope, string) ([]float32, string, string, error) {
			return []float32{1, 0}, "sample", "", nil
		})
	}

	// Use a cloud principal (CanReadVault == false) so the vault bridge barrier is enforced.
	team := memory.Scope{OwnerID: scope.OwnerID, PrincipalID: "cloud-model", Team: true}
	req := memory.RecallRequest{
		Query:  "unmatched",
		Mode:   memory.Remember,
		Budget: memory.Budget{Candidates: 10, Edges: 15, Hops: 2},
		Team:   &memory.TeamRecall{RankFusion: true, TraceLinks: true},
	}
	res, err := recall(ctx, team, req)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(res.Memories, seedClaim) || !slices.Contains(res.Memories, hopClaim) {
		t.Fatalf("expected seedClaim and entity_relations hopClaim in memories, got %v", res.Memories)
	}
	for _, forbidden := range []memory.Ref{rumorClaim, undoneClaim, behindVaultClaim} {
		if slices.Contains(res.Memories, forbidden) {
			t.Fatalf("forbidden claim %v leaked into memories via graph hop", forbidden)
		}
	}
	wantHop := memory.RecallLink{From: seedClaim, To: hopClaim, Via: "hop"}
	if !slices.Contains(res.Links, wantHop) {
		t.Fatalf("missing hop link %v in %v", wantHop, res.Links)
	}

	// Tracing must not change which memories are recalled.
	reqNoTrace := req
	reqNoTrace.Team = &memory.TeamRecall{RankFusion: true, TraceLinks: false}
	resNoTrace, err := recall(ctx, team, reqNoTrace)
	if err != nil {
		t.Fatal(err)
	}
	if len(resNoTrace.Links) != 0 || !slices.Equal(res.Memories, resNoTrace.Memories) {
		t.Fatalf("tracing changed recall: with=%v without=%v links=%v", res.Memories, resNoTrace.Memories, resNoTrace.Links)
	}

	// End-to-end secretary turn + Observe v4 replay must record native graph_hop.
	service := secretary.Service{Store: s.DeskStore(), Calls: s.Gateway(), Stages: s.stageCalls(), Reader: s.memoryReader(), Recall: recall}
	if _, err := service.DeskTurn(ctx, scope, turnRequest("unmatched")); err != nil {
		t.Fatal(err)
	}
	_ = model
	var usage string
	if err := s.Pool.QueryRow(ctx, `SELECT usage_id::text FROM model_calls WHERE owner_id=$1 AND stage='answer'`, scope.OwnerID).Scan(&usage); err != nil {
		t.Fatal(err)
	}
	bundle, err := s.UsageCallReplay(ctx, scope, usage)
	if err != nil {
		t.Fatal(err)
	}
	var seedMemID string
	foundGraphHop := false
	for _, e := range bundle.ContextEvents {
		if e.Source == "vector_seed" {
			seedMemID = e.MemoryID
		}
		if e.Source == "graph_hop" && e.ParentID == seedMemID && seedMemID != "" {
			foundGraphHop = true
		}
	}
	if !foundGraphHop {
		t.Fatalf("expected native graph_hop in Observe replay ContextEvents, got %+v", bundle.ContextEvents)
	}
}

func TestRecallEntityRelationsAdditiveSlotWhenDirectRecallFillsBudget(t *testing.T) {
	ctx, s, scope := t.Context(), testStore(t), owner()
	_ = b1Model(t, s, `{"reply":"ok","used":[],"actions":[]}`)
	proj := b3Entity(t, s, scope, "project", "Orion Project")
	partner := b3Entity(t, s, scope, "organization", "Nova Lab")

	// Fill all 8 direct candidate slots with matching text.
	var firstDirect memory.Ref
	for i := range 8 {
		c := b3Claim(t, s, scope, b3ClaimSpec{Subject: proj, Text: "Orion milestone item " + string(rune('A'+i))})
		if i == 0 {
			firstDirect = c
		}
	}
	hopClaim := b3Claim(t, s, scope, b3ClaimSpec{Subject: partner, Text: "Nova Lab delivers prototype next week"})
	b3Exec(t, s, `INSERT INTO entity_relations(owner_id,from_entity_id,to_entity_id,relation_type,confidence,origin,epistemic_tier)
 VALUES($1,$2,$3,'collaborates_with',0.9,'graph_weaver','inferred')`, scope.OwnerID, proj, partner)

	recall := func(ctx context.Context, who memory.Scope, in memory.RecallRequest) (memory.RecallResult, error) {
		return s.RecallWith(ctx, who, in, func(context.Context, memory.Scope, string) ([]float32, string, string, error) {
			return nil, "", retrieval.GapNoVector, nil
		})
	}
	team := memory.Scope{OwnerID: scope.OwnerID, PrincipalID: "model", Team: true}
	res, err := recall(ctx, team, memory.RecallRequest{
		Query:  "Orion milestone",
		Mode:   memory.Remember,
		Budget: memory.Budget{Candidates: 8, Edges: 10, Hops: 1},
		Team:   &memory.TeamRecall{RankFusion: true, TraceLinks: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(res.Memories, firstDirect) || !slices.Contains(res.Memories, hopClaim) {
		t.Fatalf("expected hopClaim to survive additive graph slot when direct budget is full, got %v", res.Memories)
	}
	if !slices.ContainsFunc(res.Links, func(l memory.RecallLink) bool { return l.To == hopClaim && l.Via == "hop" }) {
		t.Fatalf("expected recorded hop link to %v, got %v", hopClaim, res.Links)
	}
}
