package usestore

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/soaringjerry/PCAS/internal/contextbuilder"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

// UseCache holds per-turn read snapshots prefetched inside the same database
// transaction so static reads can overlap with remote query embedding and
// recalled claims are not hydrated through ReadMemoriesTx twice.
type UseCache struct {
	Preloaded map[string]workspace.Memory

	hasGroups       bool
	visibleGroups   []workspace.StatusCardRef
	hasRequirements bool
	requirements    workspace.AssistantRequirementList
	hasDeadlines    bool
	deadlines       workspace.DeadlineList
}

// PrefetchStaticUseTx populates recall-independent directory, requirement, and
// deadline reads inside the turn transaction while query embedding is in flight.
func (s *Use) PrefetchStaticUseTx(ctx context.Context, tx pgx.Tx, scope memory.Scope, agent workspace.Agent, thing *string) (*UseCache, error) {
	u := useUnit{store: s, tx: tx, scope: scope}
	groups, err := u.VisibleGroups(ctx, agent, thing)
	if err != nil {
		return nil, err
	}
	reqs, err := u.Requirements(ctx)
	if err != nil {
		return nil, err
	}
	deadlines, err := u.Deadlines(ctx)
	if err != nil {
		return nil, err
	}
	return &UseCache{
		hasGroups:       true,
		visibleGroups:   groups,
		hasRequirements: true,
		requirements:    reqs,
		hasDeadlines:    true,
		deadlines:       deadlines,
	}, nil
}

// FinishUseContextCachedTx completes the memory given to a turn while reusing
// prefetched static reads and already-hydrated recalled claims from the same tx.
func (s *Use) FinishUseContextCachedTx(ctx context.Context, tx pgx.Tx, scope memory.Scope, agent workspace.Agent, thing *string, _ string, ranked []workspace.Memory, u *UseContext, cache *UseCache) error {
	if err := contextbuilder.FinishUse(ctx, useUnit{store: s, tx: tx, scope: scope, cache: cache}, agent, thing, ranked, u); err != nil {
		return err
	}
	return s.observeDirectory(ctx, tx, scope.OwnerID, agent.ID, ranked, u)
}
