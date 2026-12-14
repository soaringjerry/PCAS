package accessstore

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/itemstore"
	"github.com/soaringjerry/PCAS/internal/postgres/kernel"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/access"
)

// referenceSnapshot supplies access.Verify for one agent and one destination.
// Its lifetime ends before the next grant or version check.
type referenceSnapshot struct {
	agent    workspace.Agent
	excluded []string
	claims   map[string]access.Claim
	sources  map[string]int
}

func (s referenceSnapshot) Agent(context.Context, string) (workspace.Agent, error) {
	return s.agent, nil
}

func (s referenceSnapshot) Excluded(context.Context, string) ([]string, error) {
	return s.excluded, nil
}

func (s referenceSnapshot) Claims(context.Context, string, []string) (map[string]access.Claim, error) {
	return s.claims, nil
}

func (s referenceSnapshot) Sources(context.Context, string, *string, []string) (map[string]int, error) {
	return s.sources, nil
}

// VerifyReferenceSetsTx reads shared inputs once. Each history turn or
// recalled memory still gets an independent domain decision.
func VerifyReferenceSetsTx(ctx context.Context, tx pgx.Tx, scope memory.Scope, agent, thing string, sets [][]memory.Ref) ([]bool, error) {
	var all []memory.Ref
	for _, refs := range sets {
		all = append(all, refs...)
	}
	allowed := make([]bool, len(sets))
	if len(sets) == 0 {
		return allowed, nil
	}
	u := accessUnit{tx: tx, scope: scope}
	var s referenceSnapshot
	var item *workspace.Item
	var destination *string
	if thing != "" {
		current, err := itemstore.GetItem(ctx, tx, scope, thing)
		if err != nil {
			return nil, err
		}
		item, destination = &current, &current.ID
	}
	var err error
	if s.agent, err = u.Agent(ctx, agent); err != nil {
		return nil, err
	}
	if item != nil {
		if s.excluded, err = u.Excluded(ctx, item.ID); err != nil {
			return nil, err
		}
	}
	var claims, sources []string
	for _, ref := range kernel.UniqueRefs(all) {
		if ref.Kind == memory.SourceKind {
			sources = append(sources, string(ref.ID))
		} else {
			claims = append(claims, string(ref.ID))
		}
	}
	if len(claims) > 0 {
		if s.claims, err = u.Claims(ctx, agent, claims); err != nil {
			return nil, err
		}
	}
	if len(sources) > 0 {
		if s.sources, err = u.Sources(ctx, agent, destination, sources); err != nil {
			return nil, err
		}
	}
	for i, refs := range sets {
		run := workspace.Run{AgentID: agent, ThingID: thing, ContextVersions: refs}
		allowed[i] = access.Verify(ctx, s, run, item, false) == nil
	}
	return allowed, nil
}
