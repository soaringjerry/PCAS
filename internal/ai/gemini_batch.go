package ai

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/soaringjerry/PCAS/internal/memory"
)

var geminiBatchName = regexp.MustCompile(`^batches/[a-zA-Z0-9_-]+$`)

type EmbeddingBatch struct {
	Name    string
	State   string
	Vectors []memory.Embedding
}

type geminiOperation struct {
	Name     string
	Done     bool
	Error    *struct{}
	Metadata struct{ State string }
	Response struct {
		InlinedResponses struct {
			InlinedResponses []struct {
				Error    *struct{}
				Response geminiVector
			}
		}
	}
}

func (r *Registry) SubmitEmbeddingBatch(ctx context.Context, p Provider, id string, texts []string) (batch EmbeddingBatch, usage Result, err error) {
	if len(texts) == 0 || id == "" {
		return batch, usage, memory.ErrInvalid
	}
	if !r.providerAvailable(p) {
		return batch, usage, memory.ErrUnavailable
	}
	requests := make([]any, 0, len(texts))
	tokens := 0
	for _, text := range texts {
		req, err := geminiRequest(p, EmbeddingInput{Modality: "text", Text: text})
		if err != nil {
			return batch, usage, err
		}
		requests = append(requests, map[string]any{"request": req})
		tokens += utf8.RuneCountInString(text)
	}
	model := "models/" + strings.TrimPrefix(p.Model, "models/")
	body := map[string]any{"batch": map[string]any{"displayName": id, "model": model, "inputConfig": map[string]any{"requests": map[string]any{"requests": requests}}}}
	var operation geminiOperation
	defer measureInvocation(ctx, &usage)()
	if err = r.call(ctx, p, "/"+model+":asyncBatchEmbedContent", body, &operation); err != nil {
		return batch, usage, err
	}
	if !geminiBatchName.MatchString(operation.Name) || operation.Error != nil {
		return batch, usage, errors.New("invalid Gemini batch operation")
	}
	usage.InputTokens, usage.InputEstimated = tokens, true
	usage.Cost = float64(tokens) * p.InputPerMillion / 2e6
	usage.CostEstimated = usage.Cost > 0
	return EmbeddingBatch{Name: operation.Name, State: "running"}, usage, nil
}

func (r *Registry) PollEmbeddingBatch(ctx context.Context, p Provider, name string, count int) (batch EmbeddingBatch, usage Result, err error) {
	if !p.Embedding || p.Protocol != "gemini" || !geminiBatchName.MatchString(name) || count < 1 {
		return batch, usage, memory.ErrInvalid
	}
	if !r.providerAvailable(p) {
		return batch, usage, memory.ErrUnavailable
	}
	defer measureInvocation(ctx, &usage)()
	var op geminiOperation
	if err = r.call(ctx, p, "/"+name, nil, &op); err != nil {
		return batch, usage, err
	}
	batch.State = "failed"
	if op.Name != name {
		return batch, usage, errors.New("unexpected Gemini batch operation")
	}
	batch.Name = name
	switch op.Metadata.State {
	case "BATCH_STATE_FAILED", "BATCH_STATE_CANCELLED", "BATCH_STATE_EXPIRED":
		batch.State = "failed"
		return batch, usage, nil
	}
	if op.Error != nil {
		batch.State = "failed"
		return batch, usage, nil
	}
	if !op.Done && op.Metadata.State != "BATCH_STATE_SUCCEEDED" {
		batch.State = "running"
		return batch, usage, nil
	}
	results := op.Response.InlinedResponses.InlinedResponses
	if len(results) != count {
		return batch, usage, errors.New("incomplete Gemini batch response")
	}
	for _, item := range results {
		if item.Error != nil {
			batch.State = "failed"
			batch.Vectors = nil
			return batch, usage, nil
		}
		v, err := item.Response.result(p)
		if err != nil {
			return batch, usage, err
		}
		batch.Vectors = append(batch.Vectors, v)
	}
	batch.State = "completed"
	return batch, usage, nil
}
