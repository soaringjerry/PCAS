package retrieval

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
)

type batchFixture struct {
	ShadowStore
	RecallStore
	job     ShadowBatch
	active  string
	vectors []memory.Embedding
}

func (f *batchFixture) ActiveEmbedding(context.Context, memory.ID) (string, error) {
	return f.active, nil
}
func (f *batchFixture) ClaimEmbeddingBatch(context.Context) (*ShadowBatch, error) { return &f.job, nil }
func (f *batchFixture) SaveEmbeddingBatch(_ context.Context, j ShadowBatch, result ai.EmbeddingBatch, code string) error {
	f.job.Name, f.job.State, f.job.ErrorCode = result.Name, result.State, code
	f.vectors = result.Vectors
	return nil
}

type batchTransport func(*http.Request) (*http.Response, error)

func (f batchTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestShadowWorkerPinsModelAndQueriesOnlyAfterCutover(t *testing.T) {
	ctx := t.Context()
	owner := memory.NewID()
	store := &batchFixture{job: ShadowBatch{ID: memory.NewID(), OwnerID: owner, Model: "shadow:example", Texts: []string{"sample"}, Refs: []memory.Ref{{ID: memory.NewID(), Version: 1}}}}
	reg := &ai.Registry{Config: ai.Configuration{Embedding: "legacy", Providers: []ai.Provider{
		{ID: "legacy", Model: "existing", Embedding: true, Protocol: "openai"},
		{ID: "shadow", Model: "example", Embedding: true, EmbeddingQueryPrefix: "must not leak", Protocol: "gemini", BaseURL: "https://example.org/v1beta"},
	}}}
	count := 0
	reg.HTTP = &http.Client{Transport: batchTransport(func(req *http.Request) (*http.Response, error) {
		count++
		vector := `{"embedding":{"values":[1` + strings.Repeat(",0", 3071) + `]}}`
		var reply string
		switch req.URL.Path {
		case "/v1beta/models/example:asyncBatchEmbedContent":
			reply = `{"name":"batches/sample"}`
		case "/v1beta/batches/sample":
			reply = `{"name":"batches/sample","done":true,"response":{"inlinedResponses":{"inlinedResponses":[{"response":` + vector + `}]}}}`
		case "/v1beta/models/example:embedContent":
			raw, _ := io.ReadAll(req.Body)
			if !strings.Contains(string(raw), `"text":"query"`) || !strings.Contains(string(raw), "RETRIEVAL_QUERY") {
				t.Fatal(string(raw))
			}
			reply = vector
		default:
			t.Fatal(req.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(reply))}, nil
	})}
	gateway := (&modelcall.Gateway{}).WithDirectCalls(reg, fakeDirectJournal{})
	service := ShadowService{Store: store, Models: reg, Gateway: gateway}
	if err := service.ProcessOne(ctx); err != nil || store.job.Name != "batches/sample" {
		t.Fatal(err, store.job)
	}
	if err := service.ProcessOne(ctx); err != nil || store.job.State != "completed" || len(store.vectors) != 1 {
		t.Fatal(err, store.job)
	}
	if p, ok, err := selectedEmbedding(ctx, store, owner, reg); err != nil || !ok || p.ID != "legacy" {
		t.Fatal(err, p.ID)
	}
	store.active = store.job.Model
	r := Recaller{Store: store, Providers: reg, Calls: gateway}
	values, model, gap, err := r.Embed(ctx, memory.Scope{OwnerID: owner}, "query")
	if err != nil || gap != "" || model != store.active || len(values) != 3072 || count != 3 {
		t.Fatal(err, gap, count)
	}
}

type alwaysVaultGuard struct{}

func (alwaysVaultGuard) HasVaultRefs(context.Context, memory.ID, []memory.Ref) (bool, error) {
	return true, nil
}

func TestShadowWorkerStopsVaultPollRetryStorm(t *testing.T) {
	ctx := t.Context()
	owner := memory.NewID()
	store := &batchFixture{job: ShadowBatch{
		ID: memory.NewID(), OwnerID: owner, Model: "shadow:example",
		Name: "batches/already-submitted", State: "running",
		Refs: []memory.Ref{{ID: memory.NewID(), Version: 1}},
	}}
	reg := &ai.Registry{Config: ai.Configuration{Providers: []ai.Provider{
		{ID: "shadow", Model: "example", Embedding: true, Protocol: "gemini", BaseURL: "https://example.org/v1beta"},
	}}}
	gateway := (&modelcall.Gateway{}).WithPrivacyGuard(alwaysVaultGuard{}).WithDirectCalls(reg, fakeDirectJournal{})
	service := ShadowService{Store: store, Models: reg, Gateway: gateway}
	if err := service.ProcessOne(ctx); err != nil {
		t.Fatalf("expected vault-blocked poll to persist failed state cleanly without error, got %v", err)
	}
	if store.job.State != "failed" || store.job.ErrorCode != modelcall.ErrVaultCloudBlocked.Error() {
		t.Fatalf("expected state=failed errorCode=vault_cloud_blocked, got %+v", store.job)
	}
}
