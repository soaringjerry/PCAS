package retrieval

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
	"github.com/soaringjerry/PCAS/internal/worker"
)

type fakeProviders struct {
	id        string
	known     bool
	available bool
}

func (f fakeProviders) EmbeddingID() string { return f.id }
func (f fakeProviders) Get(string) (ai.Provider, bool) {
	return ai.Provider{ID: f.id, Model: "m"}, f.known
}
func (f fakeProviders) Available(string) bool { return f.available }

type fakeIndex struct {
	model     string
	refs      []memory.Ref
	texts     []string
	saves     int
	savedJob  worker.Job
	savedRefs []memory.Ref
	vectors   []memory.Embedding
}

func (f *fakeIndex) Missing(_ context.Context, _ worker.Job, model string) ([]memory.Ref, []string, bool, error) {
	f.model = model
	return f.refs, f.texts, f.texts != nil, nil
}
func (f *fakeIndex) Save(_ context.Context, job worker.Job, refs []memory.Ref, vectors []memory.Embedding) error {
	f.saves++
	f.savedJob, f.savedRefs, f.vectors = job, refs, vectors
	return nil
}

func TestEmbeddingJobWithoutAUsableProviderReadsNothing(t *testing.T) {
	for code, providers := range map[string]Providers{
		"provider_not_configured": nil,
		"provider_unavailable":    fakeProviders{id: "e", known: true},
	} {
		store := &fakeIndex{}
		err := Indexer{Store: store, Providers: providers}.Process(context.Background(), worker.Job{})
		var failure *worker.JobError
		if !errors.As(err, &failure) || failure.Code != code || !errors.Is(err, memory.ErrUnavailable) || failure.Retry != (code == "provider_unavailable") || store.model != "" {
			t.Fatal(code, err, store.model)
		}
	}
	for _, providers := range []Providers{fakeProviders{}, fakeProviders{id: "e"}} {
		err := Indexer{Store: &fakeIndex{}, Providers: providers}.Process(context.Background(), worker.Job{})
		var failure *worker.JobError
		if !errors.As(err, &failure) || failure.Code != "provider_not_configured" {
			t.Fatal(err)
		}
	}
}

func TestEmbeddingJobWithEveryVectorPresentMakesNoCall(t *testing.T) {
	store := &fakeIndex{}
	// The gateway is absent: a call would fail the test.
	if err := (Indexer{Store: store, Providers: fakeProviders{id: "e", known: true, available: true}}).Process(context.Background(), worker.Job{}); err != nil || store.model != "e:m" || store.saves != 0 {
		t.Fatal(err, store.model, store.saves)
	}
}

func TestEmbeddingJobWithOnlyBlankInputsFinishesWithoutACall(t *testing.T) {
	job := worker.Job{ID: memory.NewID(), OwnerID: memory.NewID(), Stage: "memory.embed"}
	for _, texts := range [][]string{{""}, {" \t\n", "\u3000"}, {}} {
		store := &fakeIndex{refs: make([]memory.Ref, len(texts)), texts: texts}
		// No gateway is installed. A call would fail the test.
		index := Indexer{Store: store, Providers: fakeProviders{id: "e", known: true, available: true}}
		if err := index.Process(t.Context(), job); err != nil {
			t.Fatal(err)
		}
		if store.saves != 1 || store.savedJob != job || store.savedRefs != nil || store.vectors != nil {
			t.Fatalf("inputs %q: expected one save with nil refs and vectors, got %+v", texts, store)
		}
	}
}

type recordingEmbedder struct {
	fakeDirectProviders
	inputs []string
}

func (p *recordingEmbedder) EmbedProviderUsage(_ context.Context, _ ai.Provider, texts []string) ([]memory.Embedding, ai.Result, error) {
	p.inputs = append(p.inputs, texts...)
	return p.vectors, ai.Result{}, nil
}

func TestEmbeddingJobKeepsNonblankInputsPairedWithTheirReferences(t *testing.T) {
	job := worker.Job{ID: memory.NewID(), OwnerID: memory.NewID(), Stage: "source.embed"}
	first, last := memory.Ref{ID: memory.NewID()}, memory.Ref{ID: memory.NewID()}
	store := &fakeIndex{refs: []memory.Ref{{}, first, {}, last}, texts: []string{"", "first", " \n", "last"}}
	provider := &recordingEmbedder{fakeDirectProviders: fakeDirectProviders{available: true, vectors: []memory.Embedding{{Model: "m"}, {Model: "m"}}}}
	index := Indexer{
		Store:     store,
		Providers: embeddingProviderRegistry{provider: ai.Provider{ID: "e", Model: "m", Embedding: true}},
		Calls:     (&modelcall.Gateway{}).WithDirectCalls(provider, fakeDirectJournal{}),
	}
	if err := index.Process(t.Context(), job); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(provider.inputs, []string{"first", "last"}) || !slices.Equal(store.savedRefs, []memory.Ref{first, last}) || len(store.vectors) != 2 {
		t.Fatalf("inputs %q, refs %v, vectors %v", provider.inputs, store.savedRefs, store.vectors)
	}
}

func TestEmbeddingJobDefersOnRateLimitInsteadOfBlockingPaidJob(t *testing.T) {
	job := worker.Job{ID: memory.NewID(), OwnerID: memory.NewID(), Stage: "memory.embed"}
	ref := memory.Ref{ID: memory.NewID(), Version: 1}
	store := &fakeIndex{refs: []memory.Ref{ref}, texts: []string{"paid text"}}
	provider := fakeDirectProviders{available: true, err: &ai.ProviderError{HTTPStatus: 429}}
	index := Indexer{
		Store:     store,
		Providers: embeddingProviderRegistry{provider: ai.Provider{ID: "e", Model: "m", Embedding: true, InputPerMillion: 1}},
		Calls:     (&modelcall.Gateway{}).WithDirectCalls(provider, fakeDirectJournal{}),
	}
	err := index.Process(t.Context(), job)
	var jobErr *worker.JobError
	if !errors.As(err, &jobErr) || jobErr.Code != modelcall.ErrRateLimited.Error() || !jobErr.NoAttempt || jobErr.Until.IsZero() {
		t.Fatalf("expected deferred JobError with NoAttempt and Until on 429, got %+v (err=%v)", jobErr, err)
	}
}
