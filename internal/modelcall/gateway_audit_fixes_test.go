package modelcall

import (
	"context"
	"errors"
	"io"
	"math"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/prompts"
)

type bgCoordinatedDirectFixture struct {
	directFixture
	gateAcquired   atomic.Int32
	interactiveBeg atomic.Int32
	prepareCalls   atomic.Int32
	successCalls   atomic.Int32
	cooldownUntil  time.Time
	coolingIDs     map[string]bool
	targets        []ai.SearchTarget
	searchHits     []ai.SearchHit
	searchCalls    atomic.Int32
	batchState     string
}

func (f *bgCoordinatedDirectFixture) Get(string) (ai.Provider, bool) { return ai.Provider{}, false }
func (f *bgCoordinatedDirectFixture) ExtractionID() string           { return "" }
func (f *bgCoordinatedDirectFixture) CheckGeneration(ai.Provider, ai.GenerationMode) error {
	return nil
}
func (f *bgCoordinatedDirectFixture) GenerateProvider(context.Context, ai.Provider, string, string, ...ai.GenerationMode) (ai.Result, error) {
	return ai.Result{}, nil
}
func (f *bgCoordinatedDirectFixture) AcquireBackgroundGate(context.Context) (func(), error) {
	f.gateAcquired.Add(1)
	return func() {}, nil
}
func (f *bgCoordinatedDirectFixture) BeginInteractiveCall(context.Context) func() {
	f.interactiveBeg.Add(1)
	return func() {}
}
func (f *bgCoordinatedDirectFixture) PrepareBackgroundCall(context.Context, ai.Provider) (time.Time, error) {
	f.prepareCalls.Add(1)
	return f.cooldownUntil, nil
}
func (f *bgCoordinatedDirectFixture) RecordCallSuccess(string) {
	f.successCalls.Add(1)
}
func (f *bgCoordinatedDirectFixture) RecordRateLimit(context.Context, ai.Provider, error) time.Time {
	return time.Now().Add(time.Minute)
}
func (f *bgCoordinatedDirectFixture) IsProviderCoolingDown(id string) bool {
	return f.coolingIDs[id]
}
func (f *bgCoordinatedDirectFixture) EmbedMultimodal(context.Context, ai.Provider, ai.EmbeddingInput) (memory.Embedding, ai.Result, error) {
	return memory.Embedding{Model: "g", Values: make([]float32, 3072)}, ai.Result{InputTokens: 258, Cost: 0.000258}, nil
}
func (f *bgCoordinatedDirectFixture) SubmitEmbeddingBatch(context.Context, ai.Provider, string, []string) (ai.EmbeddingBatch, ai.Result, error) {
	return ai.EmbeddingBatch{Name: "batches/b1", State: "running"}, ai.Result{InputTokens: 10, Cost: 0.000005}, nil
}
func (f *bgCoordinatedDirectFixture) PollEmbeddingBatch(context.Context, ai.Provider, string, int) (ai.EmbeddingBatch, ai.Result, error) {
	return ai.EmbeddingBatch{Name: "batches/b1", State: f.batchState}, ai.Result{}, nil
}
func (f *bgCoordinatedDirectFixture) SearchTargets(string) ([]ai.SearchTarget, error) {
	return f.targets, nil
}
func (f *bgCoordinatedDirectFixture) WebSearchProvider(context.Context, ai.SearchTarget, string, int) ([]ai.SearchHit, error) {
	f.searchCalls.Add(1)
	return f.searchHits, f.err
}

type openRouterTranscribeFixture struct {
	directFixture
	res ai.Result
}

func (f *openRouterTranscribeFixture) TranscribeProviderUsage(context.Context, ai.Provider, io.Reader, string, bool) (ai.Result, error) {
	return f.res, f.err
}

func TestCallTranscriptionAdoptsExactOpenRouterCostAndZerosFailedTokens(t *testing.T) {
	ms := int64(450)
	f := &openRouterTranscribeFixture{
		res: ai.Result{Text: "hello", DurationMS: &ms, InputTokens: 88, OutputTokens: 5, Cost: 0.00042, CostEstimated: false},
	}
	g := New(nil, nil, nil, nil).WithDirectCalls(f, &f.directFixture)
	req := directRequest(ai.Provider{Transcription: true, AudioPerMinute: 0.06})
	text, usage, _, err := g.CallTranscription(context.Background(), req, strings.NewReader("audio"), "voice.ogg", 30)
	if err != nil || text != "hello" {
		t.Fatalf("err=%v text=%q", err, text)
	}
	if math.Abs(usage.Cost-0.00042) > 1e-12 || usage.CostEstimated || usage.InputTokens != 88 || usage.OutputTokens != 5 {
		t.Fatalf("expected exact OpenRouter cost 0.00042 and tokens 88/5, got %+v", usage)
	}

	// Failed transcription with empty output must record zero tokens and zero cost.
	f.res = ai.Result{DurationMS: &ms}
	f.err = &ai.ProviderError{HTTPStatus: 429}
	_, _, _, err = g.CallTranscription(context.Background(), req, strings.NewReader("audio"), "voice.ogg", 30)
	if !errors.Is(err, ErrRateLimited) {
		t.Fatalf("expected ErrRateLimited, got %v", err)
	}
	if f.usage.InputTokens != 0 || f.usage.OutputTokens != 0 || f.usage.Cost != 0 {
		t.Fatalf("expected zero usage on failed empty transcription, got %+v", f.usage)
	}
}

func TestDirectCallsEnforceBackgroundGatePacingAndSuccessRecovery(t *testing.T) {
	f := &bgCoordinatedDirectFixture{directFixture: directFixture{text: "ok"}}
	g := New(f, nil, nil, nil).WithDirectCalls(f, &f.directFixture)

	// Background Vision (UsageJob set, Job nil) must go through background gate + pacing + success recovery.
	req := directRequest(ai.Provider{Protocol: "openai"})
	req.Instructions = prompts.Must("vision")
	req.UsageJob = memory.NewID()
	if _, _, err := g.CallVision(context.Background(), req, ai.Image{MediaType: "image/png", Data: []byte("img")}); err != nil {
		t.Fatalf("CallVision: %v", err)
	}
	if f.gateAcquired.Load() != 1 || f.prepareCalls.Load() != 1 || f.successCalls.Load() != 1 || f.interactiveBeg.Load() != 0 {
		t.Fatalf("expected background gate/prepare/success for UsageJob vision, got gate=%d prepare=%d success=%d interactive=%d",
			f.gateAcquired.Load(), f.prepareCalls.Load(), f.successCalls.Load(), f.interactiveBeg.Load())
	}

	// Background shadow batch (Background=true, Job=nil) must respect cooldown from PrepareBackgroundCall.
	f.cooldownUntil = time.Now().Add(2 * time.Minute)
	batchReq := directRequest(ai.Provider{Protocol: "gemini", Embedding: true, InputPerMillion: 1})
	batchReq.Background = true
	_, err := g.CallEmbeddingBatchSubmit(context.Background(), batchReq, []string{"hello"})
	if !errors.Is(err, ErrRateLimited) {
		t.Fatalf("expected ErrRateLimited during cooldown, got %v", err)
	}
	if f.gateAcquired.Load() != 2 || f.prepareCalls.Load() != 2 {
		t.Fatalf("expected gate & prepare called for Background batch, got gate=%d prepare=%d", f.gateAcquired.Load(), f.prepareCalls.Load())
	}

	// Interactive query embedding uses BeginInteractiveCall, not background gate.
	f.cooldownUntil = time.Time{}
	queryReq := directRequest(ai.Provider{Protocol: "gemini", Embedding: true, InputPerMillion: 1})
	queryReq.Estimate = 0
	if _, err := g.CallMultimodal(context.Background(), queryReq, ai.EmbeddingInput{Modality: "image", MIMEType: "image/png", Data: make([]byte, 2<<20)}); err != nil {
		t.Fatalf("CallMultimodal: %v", err)
	}
	if f.interactiveBeg.Load() != 1 {
		t.Fatalf("expected interactive call gate for foreground CallMultimodal, got %d", f.interactiveBeg.Load())
	}
	if math.Abs(f.begun.Estimate-258e-6) > 1e-12 || !strings.Contains(f.begun.InputPreview, "modality=image") {
		t.Fatalf("expected modality-aware estimate 258e-6 and preview, got estimate=%v preview=%q", f.begun.Estimate, f.begun.InputPreview)
	}
}

func TestCallEmbeddingBatchPollFailedReportsErrBatchFailedToJournal(t *testing.T) {
	f := &bgCoordinatedDirectFixture{batchState: "failed"}
	g := New(f, nil, nil, nil).WithDirectCalls(f, &f.directFixture)
	req := directRequest(ai.Provider{Protocol: "gemini", Embedding: true})
	req.Background = true
	batch, err := g.CallEmbeddingBatchPoll(context.Background(), req, "batches/b1", 2)
	if err != nil || batch.State != "failed" {
		t.Fatalf("expected batch.State=failed with nil caller err, got batch=%+v err=%v", batch, err)
	}
	if !errors.Is(f.finished, ErrBatchFailed) {
		t.Fatalf("expected DirectJournal.Finish to receive ErrBatchFailed, got %v", f.finished)
	}
}

func TestCuriositySearchSetsUsageJobAndDefersWhenAllTargetsCooling(t *testing.T) {
	reg := &ai.Registry{SettingsPath: t.TempDir() + "/settings.json"}
	if _, err := reg.UpsertSearchProvider(ai.SearchConfig{ID: "brave-1", Provider: "brave", BaseURL: "https://api.search.brave.com/res/v1/web/search", APIKey: "k", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	targets, err := reg.SearchTargets("")
	if err != nil || len(targets) != 1 {
		t.Fatalf("SearchTargets: %v", err)
	}
	f := &bgCoordinatedDirectFixture{
		targets:    targets,
		searchHits: []ai.SearchHit{{Title: "t", URL: "https://example.org/a"}},
		coolingIDs: map[string]bool{},
	}
	g := New(f, nil, nil, nil).WithDirectCalls(f, &f.directFixture)
	jobID := memory.NewID()
	hits, err := g.CallWebSearch(context.Background(), memory.NewID(), jobID, jobID, "curiosity", "go lang", 3)
	if err != nil || len(hits) != 1 {
		t.Fatalf("CallWebSearch: hits=%v err=%v", hits, err)
	}
	if f.begun.UsageJob != jobID || !f.begun.Background || f.begun.Estimate <= 0 || f.usage.Cost <= 0 {
		t.Fatalf("expected curiosity search UsageJob=%s, Background=true, positive estimate/cost, got begun=%+v usage=%+v", jobID, f.begun, f.usage)
	}

	// When the only eligible curiosity search provider is cooling down, defer with ErrRateLimited.
	f.coolingIDs["brave-1"] = true
	if _, err := g.CallWebSearch(context.Background(), memory.NewID(), jobID, jobID, "curiosity", "go lang", 3); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("expected ErrRateLimited when all curiosity search targets cooling, got %v", err)
	}
}

func TestVaultJEVSkipsCloudDecisionAndRoutesLocal(t *testing.T) {
	reg := &ai.Registry{
		SettingsPath: t.TempDir() + "/settings.json",
		Config: ai.Configuration{
			Extraction: "local-llm",
			Providers: []ai.Provider{
				{ID: "local-llm", Name: "Local", Protocol: "openai", BaseURL: "http://127.0.0.1:11434/v1", Model: "qwen", Local: true, CostMode: "free"},
			},
		},
	}
	if _, err := reg.SaveOpenRouterConfig(ai.OpenRouterConfig{APIKey: "sk-or-test"}); err != nil {
		t.Fatal(err)
	}
	g := New(reg, nil, nil, nil)
	req := Request{
		OwnerID:      memory.NewID(),
		Function:     "secretary",
		Stage:        "reader:jev",
		Instructions: prompts.Must("jev-sieve"),
		RequireLocal: true,
	}
	p, err := g.resolveProvider(context.Background(), &req)
	if err != nil {
		t.Fatalf("expected local provider resolved for vault JEV, got err=%v", err)
	}
	if p.ID != "local-llm" || !p.IsLocalOrLAN() {
		t.Fatalf("expected local-llm, got %+v", p)
	}
}
