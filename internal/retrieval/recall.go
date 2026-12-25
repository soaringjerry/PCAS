package retrieval

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
)

type interactiveEmbedTimeoutKey struct{}
type queryEmbedPrefetchKey struct{}

// WithInteractiveEmbedTimeout propagates the interactive soft-timeout budget
// to PrefetchEmbed without coupling internal/retrieval to storage packages.
func WithInteractiveEmbedTimeout(ctx context.Context, d time.Duration) context.Context {
	if d <= 0 {
		return ctx
	}
	return context.WithValue(ctx, interactiveEmbedTimeoutKey{}, d)
}

type queryEmbedFuture struct {
	owner  memory.ID
	query  string
	done   chan struct{}
	values []float32
	model  string
	gap    string
	err    error
}

// PrefetchEmbed starts query embedding in the background so static database
// context preparation can run concurrently with the embedding network RTT.
func (r Recaller) PrefetchEmbed(ctx context.Context, scope memory.Scope, query string) (context.Context, func()) {
	query = strings.TrimSpace(query)
	if query == "" || r.Providers == nil || r.Calls == nil || !scope.Valid() {
		return ctx, func() {}
	}
	child, cancel := context.WithCancel(ctx)
	f := &queryEmbedFuture{owner: scope.OwnerID, query: query, done: make(chan struct{})}
	go func() {
		defer close(f.done)
		embedCtx := child
		var timeoutCancel context.CancelFunc
		if scope.Team {
			if d, _ := child.Value(interactiveEmbedTimeoutKey{}).(time.Duration); d > 0 {
				if deadline, ok := child.Deadline(); !ok || time.Until(deadline) > d {
					embedCtx, timeoutCancel = context.WithTimeout(child, d)
					embedCtx = modelcall.WithSoftTimeoutFallback(embedCtx, "lexical_recall_fallback")
				}
			}
		}
		if timeoutCancel != nil {
			defer timeoutCancel()
		}
		f.values, f.model, f.gap, f.err = r.embedDirect(embedCtx, scope, query)
		if f.err == nil && len(f.values) == 0 && embedCtx.Err() != nil && child.Err() == nil {
			f.err = embedCtx.Err()
		}
	}()
	return context.WithValue(ctx, queryEmbedPrefetchKey{}, f), func() {
		cancel()
		<-f.done
	}
}

// QueryEmbed returns the vector of a query. gap is not empty when there is no
// vector: it is the sentence that the recall reports in its coverage, and the
// recall continues with text and attribute search. err ends the recall.
type QueryEmbed func(ctx context.Context, scope memory.Scope, query string) (values []float32, model string, gap string, err error)

// RecallStore searches memory. It calls embed once at most, after it checked
// the request.
type RecallStore interface {
	RecallWith(ctx context.Context, scope memory.Scope, in memory.RecallRequest, embed QueryEmbed) (memory.RecallResult, error)
}

// Recaller answers a recall: it requests the query's vector from the model
// and lets storage search.
type Recaller struct {
	Store RecallStore
	// Providers is nil when no model is configured.
	Providers Providers
	Calls     *modelcall.Gateway
}

// Recall returns the memories and the sources for the request.
func (r Recaller) Recall(ctx context.Context, scope memory.Scope, in memory.RecallRequest) (memory.RecallResult, error) {
	return r.Store.RecallWith(ctx, scope, in, r.Embed)
}

// Embed requests the vector of a query. The call is recorded with its cost;
// the query text and the vector are not saved. A call whose record could not
// be written ends the recall.
func (r Recaller) Embed(ctx context.Context, scope memory.Scope, query string) ([]float32, string, string, error) {
	if f, ok := ctx.Value(queryEmbedPrefetchKey{}).(*queryEmbedFuture); ok && f.owner == scope.OwnerID && f.query == query {
		select {
		case <-f.done:
			return f.values, f.model, f.gap, f.err
		case <-ctx.Done():
			return nil, "", "", ctx.Err()
		}
	}
	return r.embedDirect(ctx, scope, query)
}

func (r Recaller) embedDirect(ctx context.Context, scope memory.Scope, query string) ([]float32, string, string, error) {
	provider, ok, err := selectedEmbedding(ctx, r.Store, scope.OwnerID, r.Providers)
	if err != nil {
		return nil, "", "", err
	}
	if !ok && (r.Providers == nil || r.Providers.EmbeddingID() == "") {
		return nil, "", "未配置语义索引；模糊措辞的覆盖尚不完整", nil
	}
	embeddingID := r.Providers.EmbeddingID()

	if !ok {
		slog.WarnContext(ctx, "query embedding provider missing", "provider", embeddingID)
		return nil, "", "语义检索暂不可用，已使用原文与属性检索", nil
	}
	reserved := float64(len(query)+16) * provider.InputPerMillion / 1e6
	// A query inside a secretary or deputy execution keeps that root.
	// Its own execution identity lets concurrent queries stay separate.
	request := modelcall.DirectRequest{OwnerID: scope.OwnerID, ExecutionID: memory.NewID(), Function: "query_embedding", Stage: "query", Provider: provider, Estimate: reserved}
	request.RootExecutionID = request.ExecutionID
	if parent, ok := modelcall.Execution(ctx); ok && parent.OwnerID == scope.OwnerID {
		request.RootExecutionID, request.CausationID = parent.RootExecutionID, parent.ExecutionID
	}
	if provider.Protocol != "gemini" {
		query = provider.EmbeddingQueryPrefix + query
	}
	embeddings, err := r.Calls.CallEmbedding(ctx, request, []string{query})
	var persistence *modelcall.PersistenceError
	if errors.As(err, &persistence) {
		slog.ErrorContext(ctx, "query embedding persistence failed", "provider", provider.ID, "model", provider.Model, "execution_id", string(request.ExecutionID), "root_execution_id", string(request.RootExecutionID), "error", err)
		return nil, "", "", err
	}
	if err == nil && len(embeddings) == 1 {
		return embeddings[0].Values, embeddings[0].Model, "", nil
	}
	logQueryEmbeddingFailure(ctx, request, err, len(embeddings))
	return nil, "", "语义检索暂不可用，已使用原文与属性检索", nil
}

func logQueryEmbeddingFailure(ctx context.Context, request modelcall.DirectRequest, err error, vectors int) {
	attrs := []any{
		"provider", request.Provider.ID,
		"model", request.Provider.Model,
		"execution_id", string(request.ExecutionID),
		"root_execution_id", string(request.RootExecutionID),
	}
	if err == nil {
		attrs = append(attrs, "vectors", vectors)
		slog.WarnContext(ctx, "query embedding returned unexpected vector count", attrs...)
		return
	}
	var failure *modelcall.Failure
	if errors.As(err, &failure) {
		attrs = append(attrs, "error_code", failure.Code)
		if failure.InvocationID != "" {
			attrs = append(attrs, "invocation_id", string(failure.InvocationID))
		}
		if failure.Details != nil {
			if failure.Details.HTTPStatus != 0 {
				attrs = append(attrs, "http_status", failure.Details.HTTPStatus)
			}
			if failure.Details.Cancellation != "" {
				attrs = append(attrs, "cancellation", failure.Details.Cancellation)
			}
			if failure.Details.OutcomeUnknown {
				attrs = append(attrs, "outcome_unknown", true)
			}
			if failure.Details.Codex != nil && failure.Details.Codex.Category != "" {
				attrs = append(attrs, "codex_category", failure.Details.Codex.Category)
				if failure.Details.Codex.HTTPStatus != 0 {
					attrs = append(attrs, "codex_http_status", failure.Details.Codex.HTTPStatus)
				}
			}
		}
	}
	attrs = append(attrs, "error", err.Error())
	slog.WarnContext(ctx, "query embedding failed", attrs...)
}
