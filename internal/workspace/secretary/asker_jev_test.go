package secretary

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/contextbuilder"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
	"github.com/soaringjerry/PCAS/internal/prompts"
)

type reviewStages func(context.Context, string) string

func (s reviewStages) Call(ctx, _ context.Context, _ memory.Scope, _, stage string, _ prompts.Definition, _ string, _ prompts.Schema, _ modelcall.Usage) (ai.Result, error) {
	return ai.Result{Text: s(ctx, stage)}, ctx.Err()
}

const primaryReview = `{"keep":["M1"],"open":[],"reason":"primary"}`
const localReview = `{"keep":["S1"],"open":["S1"],"reason":"local"}`

func routedReview(t *testing.T, percent int, stages reviewStages) contextbuilder.JEVTrace {
	t.Helper()
	a := asker(&fakeAsk{})
	a.Request = t.Context()
	a.Calls = modelcall.New(&ai.Registry{Config: ai.Configuration{JEVShadowProvider: "local", JEVCanaryPercent: percent, Providers: []ai.Provider{{ID: "local", Protocol: "openai", Local: true, Model: "adapter", CostMode: "free"}}}}, nil, nil, nil)
	a.Stages = stages
	return a.judgeEvidence(t.Context(), "medium", contextbuilder.JEVTrace{Candidates: []contextbuilder.JEVCandidate{{ID: "M1"}, {ID: "S1"}}})
}

func TestShadowCannotChangeOrDelayPrimaryReview(t *testing.T) {
	for _, slow := range []bool{true, false} {
		started := make(chan struct{})
		got := routedReview(t, 0, func(ctx context.Context, stage string) string {
			if stage == modelcall.JEVShadowStage {
				close(started)
				if slow {
					<-ctx.Done()
				}
				return localReview
			}
			<-started
			if !slow {
				time.Sleep(20 * time.Millisecond)
			}
			return primaryReview
		})
		if got.Fallback != "" || got.Reason != "primary" || !slices.Equal(got.Keep, []string{"M1"}) || got.Shadow == nil || got.Shadow.Model != "adapter" {
			t.Fatal(got)
		}
		if slow && (got.Shadow.Fallback != "not_ready" || got.DurationMS >= 500) {
			t.Fatal(got.Shadow)
		}
		if !slow && (got.Shadow.KeepOverlapPct != 0 || got.Shadow.OpenMatch || got.Shadow.Fallback != "") {
			t.Fatal(got.Shadow)
		}
	}
}

func TestCanaryUsesLocalDecisionOrFallsBackWithinReaderDeadline(t *testing.T) {
	for _, reply := range []string{localReview, "invalid", "timeout"} {
		calls := make(chan string, 2)
		got := routedReview(t, 100, func(ctx context.Context, stage string) string {
			calls <- stage
			if stage == modelcall.JEVCanaryStage {
				if reply == "timeout" {
					<-ctx.Done()
				}
				return reply
			}
			return primaryReview
		})
		if <-calls != modelcall.JEVCanaryStage || got.Fallback != "" {
			t.Fatal(got)
		}
		if reply == localReview {
			if got.Reason != "local" || got.Shadow != nil || len(calls) != 0 {
				t.Fatal(got)
			}
		} else if len(calls) != 1 || <-calls != "reader:jev" || got.Reason != "primary" || got.Shadow == nil || got.Shadow.Fallback == "" || got.DurationMS > 600 {
			t.Fatal(got)
		}
	}
}
