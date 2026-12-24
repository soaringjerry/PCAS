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

// EstimateMultimodalTokens approximates Gemini's modality-aware token billing
// without inflating binary image/audio/PDF byte counts by 1000x-5000x.
func EstimateMultimodalTokens(in EmbeddingInput) int {
	switch in.Modality {
	case "text":
		return max(1, utf8.RuneCountInString(in.Text))
	case "image":
		return 258
	case "audio":
		// Approximate 16 KB/sec compressed audio at ~32 tokens/sec, bounded.
		estSec := max(1, (len(in.Data)+15999)/16000)
		return min(128000, estSec*32)
	case "pdf":
		// Approximate ~100 KB per page at ~258 tokens/page, bounded.
		estPages := max(1, (len(in.Data)+99999)/100000)
		return min(128000, estPages*258)
	default:
		return max(1, utf8.RuneCountInString(in.Text))
	}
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
	usage.InputTokens = EstimateMultimodalTokens(in)
	usage.InputEstimated = true
	usage.Cost = float64(usage.InputTokens) * p.InputPerMillion / 1e6
	usage.CostEstimated = usage.Cost > 0
	vector, err = out.result(p)
	return
}
