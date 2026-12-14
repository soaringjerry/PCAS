package teamtools

import (
	"context"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
)

func (f *fakeToolsStore) ModelUsageOverview(context.Context, memory.Scope, time.Time, time.Time, time.Time, string) (ModelUsageOverview, error) {
	return ModelUsageOverview{}, nil
}

type usageStore struct {
	*fakeToolsStore
	scope                  memory.Scope
	weekStart, today, asOf time.Time
	excluded               string
	usage                  ModelUsageOverview
	err                    error
}

func (f *usageStore) ModelUsageOverview(_ context.Context, scope memory.Scope, weekStart, today, asOf time.Time, currentTurn string) (ModelUsageOverview, error) {
	f.scope, f.weekStart, f.today, f.asOf, f.excluded = scope, weekStart, today, asOf, currentTurn
	return f.usage, f.err
}

func TestUsageUsesOwnerCalendarDaysAndExcludesThePendingTurn(t *testing.T) {
	loc, err := time.LoadLocation("Australia/Sydney")
	if err != nil {
		t.Fatal(err)
	}
	scope := memory.Scope{OwnerID: memory.NewID(), PrincipalID: "owner", IsOwner: true}
	turn := string(memory.NewID())
	store := &usageStore{fakeToolsStore: &fakeToolsStore{}}
	s := NewSession(SessionConfig{Location: loc, Scope: scope, TurnID: turn, Deps: Dependencies{Store: store}})
	now := time.Date(2026, 10, 5, 14, 30, 0, 0, time.UTC)
	if _, err := s.usageAt(t.Context(), now); err != nil {
		t.Fatal(err)
	}
	if store.scope != scope || store.excluded != turn || !store.asOf.Equal(now) ||
		!store.today.Equal(time.Date(2026, 10, 6, 0, 0, 0, 0, loc)) ||
		!store.weekStart.Equal(time.Date(2026, 9, 30, 0, 0, 0, 0, loc)) {
		t.Fatalf("wrong owner or time bounds: %+v", store)
	}
}
