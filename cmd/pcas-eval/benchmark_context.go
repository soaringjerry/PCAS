package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/cmd/pcas-eval/bench"
	"github.com/soaringjerry/PCAS/internal/app"
	"github.com/soaringjerry/PCAS/internal/contextbuilder"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/intakestore"
	"github.com/soaringjerry/PCAS/internal/prompts"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/secretary"
)

func benchmarkRecall(s snapshot, copies chan *tierDatabase, k int) bench.Recall {
	return func(ctx context.Context, q bench.Question, arm string) (bench.Evidence, error) {
		if arm == bench.Raw {
			return bench.RawContext(q, k)
		}
		var d *tierDatabase
		select {
		case d = <-copies:
		case <-ctx.Done():
			return bench.Evidence{}, ctx.Err()
		}
		defer func() { copies <- d }()
		scope := memory.Scope{OwnerID: s.Owners[q.History], PrincipalID: "owner", IsOwner: true}
		d.store.SetBusinessClock(func() time.Time { return q.At })
		return memoryEvidence(ctx, d.app, scope, q, arm)
	}
}

// No DeskTurn is submitted. Roll back composition bookkeeping and never
// persist questions or answers into the next question's searchable history.
func memoryEvidence(ctx context.Context, db app.Store, scope memory.Scope, q bench.Question, arm string) (bench.Evidence, error) {
	var out bench.Evidence
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Rollback(context.Background())
	req := workspace.DeskTurnRequest{RequestID: string(memory.NewID()), AgentID: benchmarkAgent, Text: q.Text}
	c, err := db.SecretaryContextTx(ctx, tx, scope, req, string(memory.NewID()))
	if err != nil {
		return out, err
	}
	recaller := app.Recall(db)
	if arm == bench.Structured {
		recaller.Providers = nil
	}
	search := func(ctx context.Context, agent memory.Scope, in memory.RecallRequest) (memory.RecallResult, error) {
		in.Team.RankFusion = arm != bench.Structured
		return db.RecallWith(ctx, agent, in, func(ctx context.Context, scope memory.Scope, query string) ([]float32, string, string, error) {
			values, model, gap, err := recaller.Embed(ctx, scope, query)
			if err == nil && arm != bench.Structured {
				if gap != "" || len(values) == 0 {
					return nil, "", "", fmt.Errorf("query vector unavailable")
				}
				// One caller per clone. No background work runs during scoring.
				vector, _ := db.Models.Get(benchmarkVector)
				err = db.Pool.QueryRow(ctx, `SELECT input_tokens*$2::float8/1000000 FROM model_usage WHERE owner_id=$1 AND purpose='query_embedding' ORDER BY at DESC LIMIT 1`, string(scope.OwnerID), vector.InputPerMillion).Scan(&out.USD)
			}
			return values, model, gap, err
		})
	}
	if arm == bench.Structured || arm == bench.Hybrid {
		plan := memory.PlanQuery(q.Text, q.At, time.UTC)
		result, err := search(ctx, memory.Scope{OwnerID: scope.OwnerID, PrincipalID: c.Agent.ID, Team: true}, memory.RecallRequest{
			Query: q.Text, Mode: memory.Remember, Context: memory.WorkingContext{Objects: []memory.ID{}},
			Team:   &memory.TeamRecall{Text: q.Text, Plan: plan, Candidates: 20},
			Budget: memory.Budget{Candidates: 20, Tokens: 6000, Edges: 15, Hops: 1},
		})
		if err != nil {
			return out, err
		}
		var ids []string
		if arm == bench.Structured {
			// The directly ranked rows have excerpts. Graph neighbors are appended
			// only to Memories by RecallTx.
			for _, e := range result.Excerpts {
				if e.Kind == memory.ClaimKind {
					ids = append(ids, string(e.ID))
				}
			}
		} else {
			for _, ref := range result.Memories {
				if ref.Kind == memory.ClaimKind {
					ids = append(ids, string(ref.ID))
				}
			}
		}
		claims, err := db.UseMemoriesTx(ctx, tx, scope, c.Agent, nil, ids)
		if err != nil {
			return out, err
		}
		byID := map[string]workspace.Memory{}
		for _, m := range claims {
			byID[m.ID] = m
		}
		var ranked []workspace.Memory
		for _, id := range ids {
			if m, ok := byID[id]; ok {
				ranked = append(ranked, m)
			}
		}
		out.Text = secretary.RenderMemories(secretary.Memories{Recalled: ranked, Location: time.UTC, TimeRelaxed: result.TimeRelaxed}).Text
		if arm == bench.Hybrid {
			contextbuilder.OrderExcerpts(result.Excerpts, plan)
			excerpts, err := intakestore.TeamSourceExcerptsTx(ctx, tx, scope, c.Agent.ID, nil, result.Excerpts, nil, 6, contextbuilder.JEVRunes)
			if err != nil {
				return out, err
			}
			text, _ := secretary.RenderExcerpts(excerpts, time.UTC, map[string]workspace.DeskSourceItem{})
			out.Text += text
		}
		return out, nil
	}
	var reviewErr error
	if arm == bench.Sieve {
		c.Judge = func(ctx context.Context, _ string, t contextbuilder.JEVTrace) contextbuilder.JEVTrace {
			// Offline reader:jev uses the same candidate digest, instruction,
			// validator and pointer expansion as a live turn, without its UI deadline.
			reader := benchmarkAgent
			if _, ok := db.Models.Get(benchmarkDecision); ok {
				reader = benchmarkDecision
			}
			result, err := db.Models.Generate(ctx, reader, prompts.Must("jev-sieve").Text(), t.Prompt())
			if err != nil {
				reviewErr = fmt.Errorf("reader:jev: %w", err)
				t.Fallback = "call_failed"
				return t
			}
			t.DecideResult(result, false)
			if t.Fallback != "" {
				reviewErr = fmt.Errorf("reader:jev: %s", t.Fallback)
			}
			out.JEV = &t
			out.ReaderTokens = result.InputTokens
			out.USD += result.Cost
			return t
		}
	}
	prompt, _, err := db.SecretaryPrompt(ctx, tx, scope, req, &c, search)
	if err != nil {
		return out, err
	}
	if reviewErr != nil {
		return out, reviewErr
	}
	suffix := secretary.RenderRequest(secretary.Request{Now: q.At, Location: c.Settings.Location(), Text: q.Text})
	var ok bool
	out.Text, ok = strings.CutSuffix(prompt, contextbuilder.HideIdentifiers(suffix))
	if !ok {
		return out, fmt.Errorf("unrecognized secretary request boundary")
	}
	return out, nil
}
