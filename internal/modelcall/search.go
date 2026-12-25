package modelcall

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
)

type searchProviders interface {
	SearchTargets(string) ([]ai.SearchTarget, error)
	WebSearchProvider(context.Context, ai.SearchTarget, string, int) ([]ai.SearchHit, error)
}

func (g *Gateway) ProbeWebSearch(ctx context.Context, ownerID memory.ID, id, query string) ([]ai.SearchHit, error) {
	if strings.TrimSpace(query) == "" {
		query = "OpenAI"
	}
	execution := memory.NewID()
	return g.search(ctx, DirectRequest{OwnerID: ownerID, ExecutionID: execution, RootExecutionID: execution, Function: "probe"}, strings.TrimSpace(id), query, 3)
}

func (g *Gateway) CallWebSearch(ctx context.Context, ownerID, executionID, rootExecutionID memory.ID, purpose, query string, maxResults int) ([]ai.SearchHit, error) {
	if purpose == "" {
		purpose = "web_search"
	}
	return g.search(ctx, DirectRequest{OwnerID: ownerID, ExecutionID: executionID, RootExecutionID: rootExecutionID, Function: purpose}, "", query, maxResults)
}

// Each provider attempt, including fallback, has its own reservation and latency.
// A unique stage permits simultaneous searches in the same admitted execution.
func (g *Gateway) search(ctx context.Context, request DirectRequest, id, query string, maxResults int) ([]ai.SearchHit, error) {
	if execution, ok := Execution(ctx); ok && execution.OwnerID == request.OwnerID {
		request.RequireLocal = request.RequireLocal || execution.RequireLocal
		request.Refs = append(request.Refs, execution.Refs...)
	}
	required, err := g.localRequired(ctx, request.OwnerID, request.Refs, request.RequireLocal)
	if err != nil {
		return nil, err
	}
	if required {
		request.Provider = ai.Provider{ID: "web_search", Model: "web_search"}
		request.Stage = "web_search"
		return nil, g.blocked(ctx, request)
	}
	providers, ok := g.providers.(searchProviders)
	if !ok {
		return nil, ErrNotConfigured
	}
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, memory.ErrInvalid
	}
	if maxResults <= 0 || maxResults > 10 {
		maxResults = 5
	}
	targets, err := providers.SearchTargets(id)
	if err != nil {
		return nil, err
	}
	if request.Function == "curiosity" {
		request.Background = true
		if request.ExecutionID.Valid() {
			request.UsageJob = request.ExecutionID
		}
		var allowed []ai.SearchTarget
		for _, target := range targets {
			if target.PublicGET() {
				allowed = append(allowed, target)
			}
		}
		targets = allowed
	}
	if len(targets) == 0 {
		return nil, memory.ErrUnavailable
	}
	var coolingFallback []ai.SearchTarget
	if cooldowns, ok := g.providers.(interface{ IsProviderCoolingDown(string) bool }); ok {
		var healthy, cooling []ai.SearchTarget
		for _, target := range targets {
			if cooldowns.IsProviderCoolingDown(target.Provider().ID) {
				cooling = append(cooling, target)
			} else {
				healthy = append(healthy, target)
			}
		}
		if len(healthy) > 0 {
			targets = healthy
			if request.Function != "curiosity" {
				coolingFallback = cooling
			}
		} else if request.Function == "curiosity" {
			return nil, &RateLimitError{Until: time.Now().Add(time.Minute)}
		}
	}
	invoke := func(ctx context.Context, target ai.SearchTarget) ([]ai.SearchHit, error) {
		req := request
		req.Operation, req.Stage = "web_search", "web_search:"+string(memory.NewID())
		req.Inputs, req.Bytes, req.Provider = 1, len(query), target.Provider()
		price := target.QueryPrice()
		req.Estimate = price
		req.InputPreview = fmt.Sprintf("[web_search provider=%s query=%s]", req.Provider.ID, query)
		var hits []ai.SearchHit
		_, err := g.recorded(ctx, req, true, func() (ai.Result, error) {
			start := time.Now()
			var callErr error
			hits, callErr = providers.WebSearchProvider(ctx, target, query, maxResults)
			ms := time.Since(start).Milliseconds()
			cost := price
			if callErr != nil {
				cost = 0
			}
			return ai.Result{DurationMS: &ms, Cost: cost, CostEstimated: cost > 0}, callErr
		})
		if err != nil {
			return nil, err
		}
		return hits, nil
	}
	if len(targets) == 1 {
		hits, err := invoke(ctx, targets[0])
		if err == nil || len(coolingFallback) == 0 {
			return hits, err
		}
		var failure *Failure
		if !errors.As(err, &failure) {
			return nil, err
		}
		for _, fallback := range coolingFallback {
			if fbHits, fbErr := invoke(ctx, fallback); fbErr == nil {
				return fbHits, nil
			}
		}
		return nil, err
	}

	// Merge the first two providers in configuration order. After the first
	// hit, give its peer 3.5 seconds, then cancel and finish its accounting.
	fanCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	type outcome struct {
		index int
		hits  []ai.SearchHit
		err   error
	}
	results := make(chan outcome, 2)
	for i, target := range targets[:2] {
		go func() {
			hits, err := invoke(fanCtx, target)
			results <- outcome{i, hits, err}
		}()
	}
	first := <-results
	if len(first.hits) > 0 {
		timer := time.AfterFunc(3500*time.Millisecond, cancel)
		defer timer.Stop()
	}
	second := <-results
	if first.index != 0 {
		first, second = second, first
	}
	var merged []ai.SearchHit
	seen := map[string]bool{}
	var firstErr error
	success := false
	for i, target := range targets {
		var hits []ai.SearchHit
		var err error
		switch i {
		case 0:
			hits, err = first.hits, first.err
		case 1:
			hits, err = second.hits, second.err
		default:
			if len(merged) > 0 {
				return merged, nil
			}
			hits, err = invoke(ctx, target)
		}
		if err != nil {
			// Only a provider failure permits another attempt.
			var failure *Failure
			if !errors.As(err, &failure) {
				return nil, err
			}
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		success = true
		for _, hit := range hits {
			key := strings.TrimRight(strings.ToLower(strings.TrimSpace(hit.URL)), "/")
			if key != "" && seen[key] {
				continue
			}
			seen[key] = true
			if len(merged) < maxResults {
				merged = append(merged, hit)
			}
		}
	}
	if !success {
		for _, fallback := range coolingFallback {
			if fbHits, fbErr := invoke(ctx, fallback); fbErr == nil {
				return fbHits, nil
			}
		}
		return nil, firstErr
	}
	return merged, nil
}
