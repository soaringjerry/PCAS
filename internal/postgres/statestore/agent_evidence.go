package statestore

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/accessstore"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/postgres/memoryread"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/graphintel"
	"github.com/soaringjerry/PCAS/internal/workspace/skins"
)

// EvidenceAccess binds an agent to the destination of a turn or run.
// The owner preview has no agent and never supplies a model input.
type EvidenceAccess struct {
	DB             *kernel.DB
	Scope          memory.Scope
	Agent          workspace.Agent
	Thing          *string
	FocusQuery     string
	RecalledClaims []string
	Skins          *skins.Loader
	Reader         interface {
		UseMemoriesTx(context.Context, pgx.Tx, memory.Scope, workspace.Agent, *string, []string) ([]workspace.Memory, error)
	}
}

type EvidenceIDs struct{ Claims, Sources []string }

func (ids *EvidenceIDs) AddInsight(ins graphintel.Insight) {
	for _, ev := range ins.Evidence {
		if ev.ClaimID != "" {
			ids.Claims = append(ids.Claims, ev.ClaimID)
		}
		if ev.SourceID != "" {
			ids.Sources = append(ids.Sources, ev.SourceID)
		}
	}
}

type VisibleEvidence map[string]memory.Ref

// Refs rejects partial evidence. A label or summary can reveal the denied
// part even if the other supporting records are readable.
func (visible VisibleEvidence) Refs(ids EvidenceIDs) ([]memory.Ref, bool) {
	var refs []memory.Ref
	for _, id := range ids.Claims {
		ref := visible[id]
		if ref.Kind != memory.ClaimKind {
			return nil, false
		}
		refs = append(refs, ref)
	}
	for _, id := range ids.Sources {
		ref := visible[id]
		if ref.Kind != memory.SourceKind {
			return nil, false
		}
		refs = append(refs, ref)
	}
	return refs, len(refs) > 0
}

func (a EvidenceAccess) VisibleEvidenceTx(ctx context.Context, tx pgx.Tx, f GraphSensitivityFilter, ids EvidenceIDs) (VisibleEvidence, error) {
	owner := string(a.Scope.OwnerID)
	out := VisibleEvidence{}
	if !a.Scope.Valid() || !a.Scope.IsOwner || (a.Reader == nil) != (a.Agent.ID == "") {
		return nil, memory.ErrForbidden
	}
	valid := func(list []string) []string {
		seen := map[string]bool{}
		var result []string
		for _, id := range list {
			if !seen[id] && memory.ID(id).Valid() {
				seen[id] = true
				result = append(result, id)
			}
		}
		return result
	}
	claims, sources := valid(ids.Claims), valid(ids.Sources)
	blocked, err := BlockedEvidenceClaimsTx(ctx, tx, owner, claims, f)
	if err != nil {
		return nil, err
	}
	if len(claims) > 0 && a.Reader != nil {
		ms, err := a.Reader.UseMemoriesTx(ctx, tx, a.Scope, a.Agent, a.Thing, claims)
		if err != nil {
			return nil, err
		}
		for _, m := range ms {
			if !blocked[m.ID] {
				out[m.ID] = memory.Ref{ID: memory.ID(m.ID), Kind: memory.ClaimKind, Version: m.Version}
			}
		}
	} else if len(claims) > 0 {
		refs, err := kernel.QueryDocuments[memory.Ref](ctx, tx, `SELECT jsonb_build_object('id',r.id,'version',r.version,'kind',r.kind)
 FROM owner_memory_records r JOIN claims c ON (c.owner_id,c.id)=(r.owner_id,r.id)
 WHERE r.owner_id=$1 AND r.id=ANY($2::uuid[]) AND r.state='active' AND c.retired=''`, owner, claims)
		if err != nil {
			return nil, err
		}
		for _, ref := range refs {
			if !blocked[string(ref.ID)] {
				out[string(ref.ID)] = ref
			}
		}
	}
	if len(sources) == 0 {
		return out, nil
	}
	vis := "true"
	args := []any{owner, sources, f.BlockedConnectorsSlice()}
	if a.Reader != nil {
		vis = accessstore.TeamEvidenceSourceVisibleSQL("r", "$4", "$5")
		args = append(args, a.Agent.ID, a.Thing)
	}
	refs, err := kernel.QueryDocuments[memory.Ref](ctx, tx, `SELECT jsonb_build_object('id',r.id,'version',r.version,'kind',r.kind)
 FROM owner_memory_records r JOIN record_versions rv ON (rv.owner_id,rv.record_id,rv.version)=(r.owner_id,r.id,r.version)
 JOIN sources s ON (s.owner_id,s.id)=(r.owner_id,r.id)
 WHERE r.owner_id=$1 AND r.id=ANY($2::uuid[]) AND r.state='active' AND rv.state='active'
 AND NOT s.connector=ANY($3::text[]) AND `+vis, args...)
	if err != nil {
		return nil, err
	}
	if a.Reader != nil {
		vault, err := memoryread.VaultIDsTx(ctx, tx, a.DB, a.Scope.OwnerID, a.Agent.ID, sources)
		if err != nil {
			return nil, err
		}
		refs = memoryread.FilterVaultRefs(ctx, refs, vault)
	}
	for _, ref := range refs {
		out[string(ref.ID)] = ref
	}
	return out, nil
}

// FilterInsightsTx resolves the exact record versions for all candidates in one batch.
func (a EvidenceAccess) FilterInsightsTx(ctx context.Context, tx pgx.Tx, f GraphSensitivityFilter, blocked map[string]bool, list []graphintel.Insight) ([]graphintel.Insight, error) {
	var all EvidenceIDs
	for _, ins := range list {
		all.AddInsight(ins)
	}
	visible, err := a.VisibleEvidenceTx(ctx, tx, f, all)
	if err != nil {
		return nil, err
	}
	out := make([]graphintel.Insight, 0, len(list))
	for _, ins := range list {
		if blocked[ins.EntityID] || blocked[ins.SecondaryEntityID] {
			continue
		}
		denied := false
		for _, ev := range ins.Evidence {
			if f.ConnectorBlocked(ev.Connector) {
				denied = true
				break
			}
		}
		if denied {
			continue
		}
		var ids EvidenceIDs
		ids.AddInsight(ins)
		refs, ok := visible.Refs(ids)
		if !ok {
			continue
		}
		ins.EvidenceRefs = refs
		out = append(out, ins)
	}
	return out, nil
}
