package ai

import (
	"context"
	"encoding/base64"
	"errors"
	"math"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/soaringjerry/PCAS/internal/memory"
)

const GeminiDimensions = 3072

type EmbeddingInput struct {
	Modality string
	Title    string
	Text     string
	MIMEType string
	Data     []byte
	Query    bool
}

var geminiModel = regexp.MustCompile(`^models/[a-zA-Z0-9._-]+$`)

func geminiRequest(p Provider, in EmbeddingInput) (map[string]any, error) {
	model := "models/" + strings.TrimPrefix(p.Model, "models/")
	if !p.Embedding || p.Protocol != "gemini" || !geminiModel.MatchString(model) {
		return nil, memory.ErrInvalid
	}
	body := map[string]any{"model": model, "outputDimensionality": GeminiDimensions}
	var part map[string]any
	if in.Modality == "text" {
		if len(in.Data) > 0 || in.MIMEType != "" || strings.TrimSpace(in.Text) == "" {
			return nil, memory.ErrInvalid
		}
		body["taskType"] = "RETRIEVAL_DOCUMENT"
		if in.Query {
			if in.Title != "" {
				return nil, memory.ErrInvalid
			}
			body["taskType"] = "RETRIEVAL_QUERY"
		} else if strings.TrimSpace(in.Title) != "" {
			body["title"] = strings.TrimSpace(in.Title)
		}
		part = map[string]any{"text": in.Text}
	} else {
		modality := map[string]string{"image/png": "image", "image/jpeg": "image", "image/webp": "image", "audio/mpeg": "audio", "audio/wav": "audio", "audio/ogg": "audio", "audio/mp4": "audio", "application/pdf": "pdf"}[in.MIMEType]
		if modality == "" || modality != in.Modality || len(in.Data) == 0 || in.Text != "" || in.Title != "" {
			return nil, memory.ErrInvalid
		}
		part = map[string]any{"inline_data": map[string]string{"mime_type": in.MIMEType, "data": base64.StdEncoding.EncodeToString(in.Data)}}
	}
	body["content"] = map[string]any{"parts": []any{part}}
	return body, nil
}

type geminiVector struct {
	Embedding struct {
		Values []float32 `json:"values"`
	} `json:"embedding"`
}

func (v geminiVector) result(p Provider) (memory.Embedding, error) {
	values := v.Embedding.Values
	if len(values) != GeminiDimensions {
		return memory.Embedding{}, errors.New("invalid Gemini embedding dimension")
	}
	for _, x := range values {
		if math.IsNaN(float64(x)) || math.Abs(float64(x)) > 65504 {
			return memory.Embedding{}, errors.New("invalid half precision value")
		}
	}
	return memory.Embedding{Model: p.ID + ":" + p.Model, Values: values}, nil
}

func (r *Registry) EmbedMultimodal(ctx context.Context, p Provider, in EmbeddingInput) (vector memory.Embedding, usage Result, err error) {
	body, err := geminiRequest(p, in)
	if err != nil {
		return vector, usage, err
	}
	if !r.providerAvailable(p) {
		return vector, usage, memory.ErrUnavailable
	}
	defer measureInvocation(ctx, &usage)()
	var out geminiVector
	if err = r.call(ctx, p, "/"+body["model"].(string)+":embedContent", body, &out); err != nil {
		return vector, usage, err
	}
	usage.InputTokens = utf8.RuneCountInString(in.Text) + len(in.Data)
	usage.InputEstimated = true
	usage.Cost = float64(usage.InputTokens) * p.InputPerMillion / 1e6
	usage.CostEstimated = usage.Cost > 0
	vector, err = out.result(p)
	return
}
