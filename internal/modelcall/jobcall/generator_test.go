package jobcall

import (
	"context"
	"errors"
	"testing"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
	"github.com/soaringjerry/PCAS/internal/prompts"
	"github.com/soaringjerry/PCAS/internal/worker"
)

func TestJobWithoutAGatewayIsNotConfigured(t *testing.T) {
	_, _, err := Generator{}.GenerateForJob(context.Background(), worker.Job{}, "organize", prompts.Must("organize"), "", nil, nil)
	var failure *worker.JobError
	if !errors.As(err, &failure) || failure.Code != "provider_not_configured" || failure.Retry {
		t.Fatal(err)
	}
}

type cloudOnly struct{ modelcall.Providers }

func (cloudOnly) ExtractionID() string  { return "cloud" }
func (cloudOnly) Available(string) bool { return true }
func (cloudOnly) Get(string) (ai.Provider, bool) {
	return ai.Provider{ID: "cloud", Protocol: "openai", BaseURL: "https://example.org"}, true
}
func (cloudOnly) HasVaultRefs(context.Context, memory.ID, []memory.Ref) (bool, error) {
	return true, nil
}

func TestVaultExtractionBlocksWithoutRetry(t *testing.T) {
	g := Generator{Calls: modelcall.New(cloudOnly{}, nil, noSavedResult{}, nil).WithPrivacyGuard(cloudOnly{})}
	job := worker.Job{OwnerID: memory.NewID(), ID: memory.NewID(), Stage: "source.extract"}
	paid, err := g.Generate(t.Context(), job, "extraction", prompts.Must("structured-extraction"), "", nil, []memory.Ref{{ID: memory.NewID()}})
	var failure *worker.JobError
	if paid != nil || !errors.As(err, &failure) || failure.Code != "vault_cloud_blocked" || failure.Retry || !failure.Until.IsZero() {
		t.Fatal(paid, err)
	}
}
