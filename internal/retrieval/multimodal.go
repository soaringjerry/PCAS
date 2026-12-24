package retrieval

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/modelcall"
)

type embeddingState interface {
	ActiveEmbedding(context.Context, memory.ID) (string, error)
}

func selectedEmbedding(ctx context.Context, store any, owner memory.ID, providers Providers) (ai.Provider, bool, error) {
	if providers == nil {
		return ai.Provider{}, false, nil
	}
	id := providers.EmbeddingID()
	var model string
	if db, ok := store.(embeddingState); ok {
		active, err := db.ActiveEmbedding(ctx, owner)
		if err != nil {
			return ai.Provider{}, false, err
		}
		if active != "" {
			id, model, _ = strings.Cut(active, ":")
		}
	}
	if id == "" {
		return ai.Provider{}, false, nil
	}
	p, ok := providers.Get(id)
	return p, ok && (model == "" || p.Protocol == "gemini" && p.Model == model), nil
}

type ShadowBatch struct {
	OwnerID   memory.ID    `json:"-"`
	ID        memory.ID    `json:"id"`
	Model     string       `json:"model"`
	Name      string       `json:"batchJobName"`
	State     string       `json:"state"`
	Total     int          `json:"totalRecords"`
	Completed int          `json:"completedRecords"`
	ErrorCode string       `json:"errorCode,omitempty"`
	CreatedAt time.Time    `json:"createdAt"`
	UpdatedAt time.Time    `json:"updatedAt"`
	CutoverAt *time.Time   `json:"cutoverAt,omitempty"`
	Refs      []memory.Ref `json:"-"`
	Texts     []string     `json:"-"`
}

type ShadowStatus struct {
	ActiveStore string        `json:"activeVectorStore"`
	ActiveModel string        `json:"activeModel"`
	ShadowModel string        `json:"shadowModel"`
	Legacy      int           `json:"legacyCount"`
	Half        int           `json:"halfvec3072Count"`
	Total       int           `json:"totalRecords"`
	Completed   int           `json:"completedRecords"`
	Ready       bool          `json:"ready"`
	Jobs        []ShadowBatch `json:"jobs"`
}

type ShadowStore interface {
	EmbeddingStatus(context.Context, memory.Scope) (ShadowStatus, error)
	StartEmbeddingShadow(context.Context, memory.Scope, string) error
	CutoverEmbeddingShadow(context.Context, memory.Scope, string, string) error
	ClaimEmbeddingBatch(context.Context) (*ShadowBatch, error)
	SaveEmbeddingBatch(context.Context, ShadowBatch, ai.EmbeddingBatch, string) error
}

type ShadowService struct {
	Store   ShadowStore
	Models  *ai.Registry
	Gateway *modelcall.Gateway
}

func (s ShadowService) Start(ctx context.Context, scope memory.Scope, id string) error {
	if !scope.IsOwner {
		return memory.ErrForbidden
	}
	if s.Models == nil {
		return memory.ErrUnavailable
	}
	if id == "" {
		for _, p := range s.Models.Providers() {
			if p.Protocol == "gemini" && p.Embedding && !p.Disabled {
				if id != "" {
					return memory.ErrInvalid
				}
				id = p.ID
			}
		}
	}
	p, ok := s.Models.Get(id)
	if !ok || !p.Embedding || p.Protocol != "gemini" || !s.Models.Available(id) {
		return memory.ErrUnavailable
	}
	return s.Store.StartEmbeddingShadow(ctx, scope, p.ID+":"+p.Model)
}

func (s ShadowService) Cutover(ctx context.Context, scope memory.Scope, target string) error {
	if !scope.IsOwner {
		return memory.ErrForbidden
	}
	if target == "legacy" {
		return s.Store.CutoverEmbeddingShadow(ctx, scope, target, "")
	}
	if target != "halfvec3072" {
		return memory.ErrInvalid
	}
	status, err := s.Store.EmbeddingStatus(ctx, scope)
	if err != nil {
		return err
	}
	if !status.Ready {
		return memory.ErrConflict
	}
	if _, ok := s.provider(status.ShadowModel); !ok {
		return memory.ErrUnavailable
	}
	return s.Store.CutoverEmbeddingShadow(ctx, scope, target, status.ShadowModel)
}

func (s ShadowService) provider(model string) (ai.Provider, bool) {
	id, original, _ := strings.Cut(model, ":")
	p, ok := s.Models.Get(id)
	return p, ok && p.Embedding && p.Protocol == "gemini" && p.Model == original && s.Models.Available(id)
}

// ProcessOne never repeats an uncertain submission. Only an already named
// operation can be polled again after a transport or storage failure.
func (s ShadowService) ProcessOne(ctx context.Context) error {
	job, err := s.Store.ClaimEmbeddingBatch(ctx)
	if err != nil || job == nil {
		return err
	}
	p, ok := s.provider(job.Model)
	if !ok {
		return s.Store.SaveEmbeddingBatch(ctx, *job, ai.EmbeddingBatch{State: "failed"}, "provider_unavailable")
	}
	req := modelcall.DirectRequest{OwnerID: job.OwnerID, ExecutionID: job.ID, RootExecutionID: job.ID, Function: "embedding", Stage: "memory.embed", Provider: p, Refs: job.Refs, Background: true}
	var result ai.EmbeddingBatch
	if job.Name == "" {
		if len(job.Texts) == 0 {
			result.State = "completed"
		} else {
			result, err = s.Gateway.CallEmbeddingBatchSubmit(ctx, req, job.Texts)
		}
	} else {
		req.ExecutionID = memory.NewID()
		result, err = s.Gateway.CallEmbeddingBatchPoll(ctx, req, job.Name, len(job.Refs))
	}
	code := ""
	if err != nil {
		if errors.Is(err, modelcall.ErrVaultCloudBlocked) {
			result.State = "failed"
			result.Vectors = nil
			code = modelcall.ErrVaultCloudBlocked.Error()
		} else if errors.Is(err, modelcall.ErrRateLimited) || errors.Is(err, ai.ErrInteractiveBusy) {
			if job.Name != "" {
				return err
			}
			// Pre-submission throttling never sent a batch; return to queued so it runs after cooldown.
			var rateLimited *modelcall.RateLimitError
			if errors.As(err, &rateLimited) || errors.Is(err, ai.ErrInteractiveBusy) {
				result.State = "queued"
				result.Vectors = nil
				code = ""
			} else {
				result.State = "failed"
				result.Vectors = nil
				code = modelcall.ErrRateLimited.Error()
			}
		} else if job.Name != "" && result.State == "" {
			return err
		} else {
			result.State = "failed"
			result.Vectors = nil
			code = "model_call_failed"
		}
	} else if result.State == "failed" {
		code = "batch_failed"
	}
	persist, cancel := context.WithTimeout(context.WithoutCancel(ctx), modelcall.PersistenceTimeout)
	defer cancel()
	return s.Store.SaveEmbeddingBatch(persist, *job, result, code)
}

func (s ShadowService) Run(ctx context.Context, logger *slog.Logger) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := s.ProcessOne(ctx); err != nil && ctx.Err() == nil {
				logger.Warn("embedding batch check failed")
			}
		}
	}
}
