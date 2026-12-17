package jobcall

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/modelcall"
	"github.com/soaringjerry/PCAS/internal/prompts"
	"github.com/soaringjerry/PCAS/internal/worker"
)

type noSavedResult struct{ modelcall.Results }

func (noSavedResult) Load(context.Context, modelcall.Request) (*modelcall.PaidResult, error) {
	return nil, nil
}

func TestInteractiveTrafficDefersOneJobWithoutChargingAnAttempt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &ai.Registry{}
		defer r.BeginInteractiveCall(t.Context())()
		gen := Generator{Calls: modelcall.New(r, nil, noSavedResult{}, nil)}
		job := worker.Job{OwnerID: "owner", ID: "job", Stage: "memory.organize"}
		_, err := gen.Generate(t.Context(), job, "organize", prompts.Must("organize"), "", nil, nil)
		var wait *worker.JobError
		if !errors.As(err, &wait) || !wait.NoAttempt || wait.Code != "interactive_busy" || time.Until(wait.Until) != 10*time.Second {
			t.Fatal(err)
		}
	})
}
