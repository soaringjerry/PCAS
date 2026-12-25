package modelcall

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/prompts"
	"github.com/soaringjerry/PCAS/internal/worker"
)

// ErrBatchFailed marks an asynchronous embedding batch that terminated in a
// failed state on the provider side so its submission charge can be reversed.
var ErrBatchFailed = errors.New("batch_failed")

// The provider request accepts at most this many inputs. A call with more
// inputs submits several requests and records their total usage once.
const embeddingBatch = 32

// DirectRequest identifies an invocation that needs no paid-result recovery.
// The journal keeps the provider, the sizes, the outcome, and the accounting.
type DirectRequest struct {
	RequireLocal    bool
	PrivacyBlocks   []PrivacyBlockEvent
	OwnerID         memory.ID
	ExecutionID     memory.ID
	RootExecutionID memory.ID
	CausationID     memory.ID
	Function        string
	Stage           string
	Provider        ai.Provider
	Estimate        float64
	// Instructions identifies the registered prompt for vision or a model probe.
	// Embeddings and transcriptions have none.
	Instructions prompts.Definition
	// Refs name the records that the input belongs to. A query has none.
	Refs []memory.Ref
	// Job is the leased background job that pays for this call. A read has none.
	// The gateway carries it to the journal and does not apply queue rules.
	Job *worker.Job
	// UsageJob names a job in the usage record when that job's queue budget
	// rules do not apply to this call.
	UsageJob memory.ID
	// Background marks background direct invocations that do not hold a single
	// worker.Job lease (such as shadow batch backfill or curiosity discovery).
	Background bool
	// The gateway sets the operation and the input sizes for the journal.
	Operation    string
	Inputs       int
	Bytes        int
	InputPreview string
}

// IsBackground reports whether this direct call belongs to background traffic
// and must obey background lane gating, pacing, and budget caps.
func (r DirectRequest) IsBackground() bool {
	return r.Job != nil || r.UsageJob != "" || r.Background
}

// DirectCall links the journal record to its budget reservation.
type DirectCall struct {
	InvocationID memory.ID
	Reservation  string
}

// DirectProviders are the provider entries of the direct operations.
type DirectProviders interface {
	Available(string) bool
	EmbedProviderUsage(context.Context, ai.Provider, []string) ([]memory.Embedding, ai.Result, error)
	Vision(context.Context, string, string, ai.Image) (ai.Result, error)
	TranscribeProviderUsage(context.Context, ai.Provider, io.Reader, string, bool) (ai.Result, error)
}

// DirectJournal records an invocation and its accounting.
// Begin reserves the estimate and records the started call in one transaction.
// Finish records usage, settles the reservation, and stores the outcome in one
// transaction that does not depend on the caller's context.
type DirectJournal interface {
	Begin(context.Context, DirectRequest) (DirectCall, error)
	Finish(context.Context, DirectRequest, DirectCall, ai.Result, error) error
}

// WithDirectCalls enables direct operations, including probes and search.
func (g *Gateway) WithDirectCalls(providers DirectProviders, journal DirectJournal) *Gateway {
	g.direct, g.directJournal = providers, journal
	return g
}

// recorded runs one direct call. It keeps no result: a caller that loses the
// output submits a new call. A failed accounting write returns
// PersistenceError, and the caller must not use the output as if the call had
// been recorded.
func (g *Gateway) recorded(ctx context.Context, request DirectRequest, capable bool, invoke func() (ai.Result, error)) (DirectCall, error) {
	if request.OwnerID == "" || request.ExecutionID == "" || request.RootExecutionID == "" || request.Function == "" || request.Stage == "" || request.Provider.ID == "" || request.Provider.Model == "" || request.Inputs == 0 || request.Estimate < 0 || math.IsNaN(request.Estimate) || math.IsInf(request.Estimate, 0) {
		return DirectCall{}, memory.ErrInvalid
	}
	required, err := g.localRequired(ctx, request.OwnerID, request.Refs, request.RequireLocal)
	if err != nil {
		return DirectCall{}, err
	}
	if required && (request.Operation == "web_search" || !request.Provider.IsLocalOrLAN()) {
		return DirectCall{}, g.blocked(ctx, request)
	}
	request.PrivacyBlocks = append(request.PrivacyBlocks, privacyEvents(ctx, request.Stage)...)
	if g.direct == nil || g.directJournal == nil {
		return DirectCall{}, ErrNotConfigured
	}
	if !capable {
		return DirectCall{}, &ai.CapabilityError{Capability: request.Operation}
	}
	if request.Operation != "web_search" && !g.direct.Available(request.Provider.ID) {
		return DirectCall{}, ErrNotAvailable
	}
	isBackground := request.IsBackground()
	if isBackground || request.Operation != "web_search" {
		if coordinator, ok := g.providers.(callCoordinator); ok {
			if isBackground {
				release, err := coordinator.AcquireBackgroundGate(ctx)
				if err != nil {
					return DirectCall{}, err
				}
				defer release()
			} else {
				defer coordinator.BeginInteractiveCall(ctx)()
			}
		}
	}
	if isBackground {
		if rl, ok := g.providers.(rateLimitedProviders); ok {
			cooldownUntil, err := rl.PrepareBackgroundCall(ctx, request.Provider)
			if err != nil {
				return DirectCall{}, err
			}
			if !cooldownUntil.IsZero() {
				return DirectCall{}, &RateLimitError{Until: cooldownUntil}
			}
		}
	}
	call, err := g.directJournal.Begin(ctx, request)
	if err != nil {
		return DirectCall{}, err
	}
	usage, callErr := invoke()
	replacement, _, detail := Replacement(ctx, callErr)
	if replacement != "" {
		usage = ReplacementUsage(usage)
	}
	if callErr != nil && ai.IsRateLimited(callErr) && usage.InputTokens == 0 && usage.OutputTokens == 0 {
		usage.Cost = 0
	}
	if callErr == nil && replacement == "" {
		if rl, ok := g.providers.(rateLimitedProviders); ok {
			cooldowns, _ := g.providers.(interface{ IsProviderCoolingDown(string) bool })
			if isBackground || request.Operation == "web_search" || cooldowns == nil || !cooldowns.IsProviderCoolingDown(request.Provider.ID) {
				rl.RecordCallSuccess(request.Provider.ID)
			}
		}
	}
	if err := g.directJournal.Finish(ctx, request, call, usage, callErr); err != nil {
		return call, &PersistenceError{Err: errors.Join(err, callErr)}
	}
	if replacement != "" {
		return call, &Failure{Code: replacement, InvocationID: call.InvocationID, Details: replacementDetails(replacement, detail), Reservation: call.Reservation}
	}
	if callErr != nil {
		if errors.Is(callErr, ErrBatchFailed) {
			return call, ErrBatchFailed
		}
		// The probe formatter needs the original provider diagnostic. It only
		// returns allowlisted messages to the settings client.
		if request.Function == "probe" && request.Operation != "web_search" {
			return call, callErr
		}
		if ai.IsRateLimited(callErr) {
			until := time.Now().Add(time.Minute)
			if rl, ok := g.providers.(rateLimitedProviders); ok {
				until = rl.RecordRateLimit(ctx, request.Provider, callErr)
			} else if retryAfter := ai.RetryAfterDuration(callErr); retryAfter > 0 {
				until = time.Now().Add(retryAfter)
			}
			return call, &Failure{Code: ErrRateLimited.Error(), InvocationID: call.InvocationID, Details: failureDetails(callErr), Reservation: call.Reservation, RetryUntil: until}
		}
		code := "model_call_failed"
		if errors.Is(callErr, memory.ErrUnavailable) {
			code = ErrNotAvailable.Error()
		}
		if OutcomeUnknown(callErr) {
			code = ErrOutcomeUnknown.Error()
		}
		return call, &Failure{Code: code, InvocationID: call.InvocationID, Details: failureDetails(callErr), Reservation: call.Reservation}
	}
	return call, nil
}

// CallEmbedding returns one vector for each text, in order.
func (g *Gateway) CallEmbedding(ctx context.Context, request DirectRequest, texts []string) ([]memory.Embedding, error) {
	if request.Provider.Protocol == "gemini" && request.Function == "query_embedding" {
		if len(texts) != 1 {
			return nil, memory.ErrInvalid
		}
		v, err := g.CallMultimodal(ctx, request, ai.EmbeddingInput{Modality: "text", Text: texts[0], Query: true})
		if err != nil {
			return nil, err
		}
		return []memory.Embedding{v}, nil
	}
	request.Operation, request.Inputs, request.Bytes = "embedding", len(texts), 0
	var preview strings.Builder
	for i, text := range texts {
		request.Bytes += len(text)
		if preview.Len() < 64*1024 {
			if i > 0 {
				preview.WriteString("\n\n")
			}
			fmt.Fprintf(&preview, "[%d] %s", i, text)
		}
	}
	request.InputPreview = preview.String()
	var vectors []memory.Embedding
	_, err := g.recorded(ctx, request, request.Provider.Embedding, func() (ai.Result, error) {
		var usage ai.Result
		var callErr error
		for start := 0; start < len(texts) && callErr == nil; start += embeddingBatch {
			batch, batchUsage, err := g.direct.EmbedProviderUsage(ctx, request.Provider, texts[start:min(start+embeddingBatch, len(texts))])
			vectors, callErr = append(vectors, batch...), err
			if code, _, _ := Replacement(ctx, err); code != "" {
				// Remove the failed batch estimate before combining it with paid batches.
				batchUsage = ReplacementUsage(batchUsage)
			}
			usage.InputTokens += batchUsage.InputTokens
			usage.Cost += batchUsage.Cost
			usage.InputEstimated = usage.InputEstimated || batchUsage.InputEstimated
			usage.CostEstimated = usage.CostEstimated || batchUsage.CostEstimated
			if batchUsage.DurationMS != nil {
				total := *batchUsage.DurationMS
				if usage.DurationMS != nil {
					total += *usage.DurationMS
				}
				usage.DurationMS = &total
			}
		}
		return usage, callErr
	})
	if err != nil {
		return nil, err
	}
	return vectors, nil
}

// CallVision interprets one image with the registered instructions.
// The result carries the text and the usage that the journal recorded.
func (g *Gateway) CallVision(ctx context.Context, request DirectRequest, image ai.Image) (ai.Result, DirectCall, error) {
	request.Operation, request.Inputs, request.Bytes = "vision", 1, len(image.Data)
	request.InputPreview = fmt.Sprintf("[image mediaType=%s bytes=%d]", image.MediaType, len(image.Data))
	if request.Instructions.Name() == "" {
		return ai.Result{}, DirectCall{}, memory.ErrInvalid
	}
	var result ai.Result
	call, err := g.recorded(ctx, request, request.Provider.SupportsVision(), func() (ai.Result, error) {
		var callErr error
		result, callErr = g.direct.Vision(ai.WithVisionProvider(ctx, request.Provider), request.Provider.ID, request.Instructions.Text(), image)
		return result, callErr
	})
	return result, call, err
}

// CallTranscription transcribes audio of a known length with the configured
// transcription provider. When the provider reports exact billing (e.g. OpenRouter
// usage.cost), that billed amount is recorded; otherwise cost is estimated from
// audio length at AudioPerMinute. A failed call with no text records zero usage.
func (g *Gateway) CallTranscription(ctx context.Context, request DirectRequest, audio io.Reader, name string, seconds float64) (string, ai.Result, DirectCall, error) {
	request.Operation, request.Inputs, request.Bytes = "transcription", 1, 0
	request.InputPreview = fmt.Sprintf("[audio file=%s duration=%.1fs]", name, seconds)
	if seconds <= 0 || math.IsNaN(seconds) || math.IsInf(seconds, 0) {
		return "", ai.Result{}, DirectCall{}, memory.ErrInvalid
	}
	var text string
	var usage ai.Result
	call, err := g.recorded(ctx, request, request.Provider.Transcription, func() (ai.Result, error) {
		res, callErr := g.direct.TranscribeProviderUsage(ctx, request.Provider, audio, name, request.Function == "probe")
		text = res.Text
		usage = res
		if callErr != nil && strings.TrimSpace(text) == "" {
			usage.InputTokens, usage.OutputTokens = 0, 0
			usage.InputEstimated, usage.OutputEstimated = false, false
			usage.Cost, usage.CostEstimated = 0, false
			return usage, callErr
		}
		if usage.InputTokens == 0 {
			usage.InputTokens = int(math.Ceil(seconds * 50))
			usage.InputEstimated = true
		}
		if usage.OutputTokens == 0 {
			usage.OutputTokens = len([]rune(text))
			usage.OutputEstimated = true
		}
		if usage.Cost <= 0 {
			usage.Cost = seconds / 60 * request.Provider.AudioPerMinute
			usage.CostEstimated = request.Provider.CostMode != "free"
		}
		return usage, callErr
	})
	return text, usage, call, err
}

type multimodalProviders interface {
	EmbedMultimodal(context.Context, ai.Provider, ai.EmbeddingInput) (memory.Embedding, ai.Result, error)
	SubmitEmbeddingBatch(context.Context, ai.Provider, string, []string) (ai.EmbeddingBatch, ai.Result, error)
	PollEmbeddingBatch(context.Context, ai.Provider, string, int) (ai.EmbeddingBatch, ai.Result, error)
}

func (g *Gateway) CallMultimodal(ctx context.Context, r DirectRequest, in ai.EmbeddingInput) (memory.Embedding, error) {
	p, ok := g.direct.(multimodalProviders)
	r.Operation, r.Inputs, r.Bytes = "embedding", 1, len(in.Data)+len(in.Text)
	if in.Modality == "text" {
		r.InputPreview = in.Text
		if len(r.InputPreview) > 64*1024 {
			r.InputPreview = r.InputPreview[:64*1024]
		}
	} else {
		r.InputPreview = fmt.Sprintf("[multimodal modality=%s mime=%s bytes=%d]", in.Modality, in.MIMEType, len(in.Data))
	}
	if r.Estimate == 0 {
		r.Estimate = float64(ai.EstimateMultimodalTokens(in)) * r.Provider.InputPerMillion / 1e6
	}
	var v memory.Embedding
	_, err := g.recorded(ctx, r, ok && r.Provider.Embedding && r.Provider.Protocol == "gemini", func() (ai.Result, error) {
		var usage ai.Result
		var err error
		v, usage, err = p.EmbedMultimodal(ctx, r.Provider, in)
		return usage, err
	})
	if err != nil {
		return memory.Embedding{}, err
	}
	return v, nil
}

func (g *Gateway) CallEmbeddingBatchSubmit(ctx context.Context, r DirectRequest, texts []string) (ai.EmbeddingBatch, error) {
	p, ok := g.direct.(multimodalProviders)
	r.Operation, r.Inputs = "embedding", len(texts)
	tokens := 0
	for _, text := range texts {
		r.Bytes += len(text)
		tokens += utf8.RuneCountInString(text)
	}
	r.InputPreview = fmt.Sprintf("[embedding batch submit count=%d bytes=%d]", len(texts), r.Bytes)
	r.Estimate = float64(tokens) * r.Provider.InputPerMillion / 2e6
	var batch ai.EmbeddingBatch
	_, err := g.recorded(ctx, r, ok && r.Provider.Embedding && r.Provider.Protocol == "gemini", func() (ai.Result, error) {
		var usage ai.Result
		var err error
		batch, usage, err = p.SubmitEmbeddingBatch(ctx, r.Provider, string(r.ExecutionID), texts)
		return usage, err
	})
	return batch, err
}

func (g *Gateway) CallEmbeddingBatchPoll(ctx context.Context, r DirectRequest, name string, count int) (ai.EmbeddingBatch, error) {
	p, ok := g.direct.(multimodalProviders)
	r.Operation, r.Inputs = "embedding", 1
	r.InputPreview = fmt.Sprintf("[embedding batch poll name=%s count=%d]", name, count)
	var batch ai.EmbeddingBatch
	_, err := g.recorded(ctx, r, ok && r.Provider.Embedding && r.Provider.Protocol == "gemini", func() (ai.Result, error) {
		var usage ai.Result
		var err error
		batch, usage, err = p.PollEmbeddingBatch(ctx, r.Provider, name, count)
		if err == nil && batch.State == "failed" {
			return usage, ErrBatchFailed
		}
		return usage, err
	})
	if errors.Is(err, ErrBatchFailed) {
		return batch, nil
	}
	return batch, err
}
