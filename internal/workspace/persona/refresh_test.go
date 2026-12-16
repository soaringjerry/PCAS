package persona

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
	"github.com/soaringjerry/PCAS/internal/worker"
)

type refreshStore struct {
	Store
	start, resume chan struct{}
	row           Snapshot
}

func (s *refreshStore) LoadPersonaDataset(_ context.Context, _ memory.ID, now time.Time) (Dataset, string, error) {
	if s.start != nil {
		close(s.start)
		<-s.resume
		s.start = nil
	}
	return Dataset{Now: now, Records: archive(20, 0)}, "hash", nil
}
func (s *refreshStore) SavePersona(_ context.Context, _ memory.ID, row Snapshot, _ *worker.Job) error {
	s.row = row
	return nil
}
func (s *refreshStore) ReadPersona(context.Context, memory.ID) (Snapshot, error) { return s.row, nil }

type refreshReceipt struct {
	modelcall.Results
	modelcall.Accounting
	modelcall.Journal
}

func (refreshReceipt) Load(_ context.Context, req modelcall.Request) (*modelcall.PaidResult, error) {
	if req.Function != "persona" || req.Schema.Name() != "persona-mirror" || len(req.Refs) == 0 || req.Policy.(modelcall.InteractivePolicy).Usage.Purpose != "persona" {
		return nil, memory.ErrInvalid
	}
	return &modelcall.PaidResult{Model: "replay", Output: `{"headline":"Sketching","coreMotifs":[{"title":"Art","insight":"Practice","evidence":["E2","E1"]}],"workingAdviceForTeam":["ask","check","listen"]}`}, nil
}
func (refreshReceipt) Save(context.Context, modelcall.Request, *modelcall.PaidResult) error {
	return nil
}
func (refreshReceipt) Record(context.Context, modelcall.Request, *modelcall.PaidResult) error {
	return nil
}
func (refreshReceipt) Settle(context.Context, modelcall.Request, *modelcall.PaidResult) error {
	return nil
}
func (refreshReceipt) AccountingState(context.Context, modelcall.Request, *modelcall.PaidResult, string) error {
	return nil
}

func TestPersonaRefreshGuardsOwnerConcurrencyAndHourlyBudget(t *testing.T) {
	sc := memory.Scope{OwnerID: memory.NewID(), IsOwner: true}
	ctx := t.Context()
	store := &refreshStore{start: make(chan struct{}), resume: make(chan struct{})}
	receipt := refreshReceipt{}
	svc := Service{Store: store, Gateway: modelcall.New(nil, receipt, receipt, receipt), Now: func() time.Time { return time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC) }}
	if _, err := svc.RefreshNow(ctx, memory.Scope{OwnerID: sc.OwnerID}); !errors.Is(err, memory.ErrForbidden) {
		t.Fatal(err)
	}
	if _, err := svc.Get(ctx, memory.Scope{OwnerID: sc.OwnerID}); !errors.Is(err, memory.ErrForbidden) {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := svc.RefreshNow(ctx, sc); done <- err }()
	<-store.start
	_, err := svc.RefreshNow(ctx, sc)
	close(store.resume)
	if !errors.Is(err, ErrPersonaRunInFlight) {
		t.Fatal(err)
	}
	if err = <-done; err != nil {
		t.Fatal(err)
	}
	for i := 1; i < InteractiveHourlyCalls; i++ {
		view, err := svc.RefreshNow(ctx, sc)
		if err != nil || !view.Ready || view.Model != "replay" || len(store.row.Refs) != 2 {
			t.Fatal(err, view)
		}
	}
	if _, err = svc.RefreshNow(ctx, sc); !errors.Is(err, ErrPersonaRateLimited) {
		t.Fatal(err)
	}
	sc.OwnerID = memory.NewID()
	if _, err = svc.RefreshNow(ctx, sc); err != nil {
		t.Fatal(err)
	}
}
