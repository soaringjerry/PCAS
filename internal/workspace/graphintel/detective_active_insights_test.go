package graphintel

import (
	"context"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
)

type manualScanStore struct {
	DetectiveStore
	ds DetectiveDataset
}

func (s manualScanStore) LoadDetectiveDataset(context.Context, memory.ID, time.Time) (DetectiveDataset, error) {
	return s.ds, nil
}

func (s manualScanStore) SaveDetectiveInsights(_ context.Context, _ memory.ID, items []VerifiedInsight) (int, int, error) {
	return len(items), 0, nil
}

func (s manualScanStore) ListInsights(_ context.Context, _ memory.Scope, state string) ([]Insight, error) {
	var out []Insight
	for _, row := range []Insight{{State: "active"}, {State: "confirmed"}} {
		if state == "" || row.State == state {
			out = append(out, row)
		}
	}
	return out, nil
}

// Replay an already-paid response through the gateway without a provider call.
type scanReceipt struct {
	modelcall.Results
	modelcall.Accounting
	modelcall.Journal
}

func (scanReceipt) Load(context.Context, modelcall.Request) (*modelcall.PaidResult, error) {
	return &modelcall.PaidResult{Output: `{"insights":[{"candidate":"K1","title":"Renewal","summary":"Trial ending","confidence":0.9}]}`}, nil
}
func (scanReceipt) Save(context.Context, modelcall.Request, *modelcall.PaidResult) error { return nil }
func (scanReceipt) Record(context.Context, modelcall.Request, *modelcall.PaidResult) error {
	return nil
}
func (scanReceipt) Settle(context.Context, modelcall.Request, *modelcall.PaidResult) error {
	return nil
}
func (scanReceipt) AccountingState(context.Context, modelcall.Request, *modelcall.PaidResult, string) error {
	return nil
}

func TestRunNowReturnsOnlyActiveInsightsWithOrWithoutCandidates(t *testing.T) {
	receipt := scanReceipt{}
	for saved, ds := range []DetectiveDataset{{}, trialDeadline()} {
		service := DetectiveService{Store: manualScanStore{ds: ds}, Gateway: modelcall.New(nil, receipt, receipt, receipt)}
		result, err := service.RunNow(t.Context(), memory.Scope{OwnerID: memory.NewID(), IsOwner: true})
		if err != nil || result.InsightsSaved != saved || len(result.Insights) != 1 || result.Insights[0].State != "active" {
			t.Fatalf("expected %d saves and only active results, got %+v, %v", saved, result, err)
		}
	}
}
