package modelcall

import (
	"context"
	"errors"
	"sync/atomic"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
)

var ErrVaultCloudBlocked = errors.New("vault_cloud_blocked")

type PrivacyBlockEvent struct {
	Stage  string `json:"stage"`
	Drawer string `json:"drawer"`
	Reason string `json:"reason"`
	Count  int    `json:"count"`
}

type PrivacyGuard interface {
	HasVaultRefs(context.Context, memory.ID, []memory.Ref) (bool, error)
}

type privacyRecorder interface {
	RecordPrivacyBlock(context.Context, DirectRequest, []PrivacyBlockEvent) error
}

func (g *Gateway) WithPrivacyGuard(guard PrivacyGuard) *Gateway { g.privacy = guard; return g }

type privacyContextKey struct{}
type privacyState struct {
	filtered atomic.Int64
	local    atomic.Bool
}

// WithPrivacyTracking shares counters between the admission and cancellation
// contexts of one turn.
func WithPrivacyTracking(ctx context.Context) context.Context {
	if privacyFrom(ctx) != nil {
		return ctx
	}
	return context.WithValue(ctx, privacyContextKey{}, &privacyState{})
}

func privacyFrom(ctx context.Context) *privacyState {
	state, _ := ctx.Value(privacyContextKey{}).(*privacyState)
	return state
}

// CountFiltered records only an aggregate for the admitted execution.
func CountFiltered(ctx context.Context, n int) {
	if state := privacyFrom(ctx); state != nil && n > 0 {
		state.filtered.Add(int64(n))
	}
}

func privacyEvents(ctx context.Context, stage string) []PrivacyBlockEvent {
	if state := privacyFrom(ctx); state != nil {
		if n := state.filtered.Load(); n > 0 {
			return []PrivacyBlockEvent{{Stage: stage, Drawer: "vault", Reason: "vault_filtered", Count: int(n)}}
		}
	}
	return nil
}

func (g *Gateway) localRequired(ctx context.Context, owner memory.ID, refs []memory.Ref, required bool) (bool, error) {
	state := privacyFrom(ctx)
	if execution, ok := Execution(ctx); ok && execution.OwnerID == owner && execution.RequireLocal {
		required = true
	}
	if state != nil && state.local.Load() {
		return true, nil
	}
	if !required && g.privacy != nil && len(refs) > 0 {
		var err error
		required, err = g.privacy.HasVaultRefs(ctx, owner, refs)
		if err != nil {
			return false, err
		}
	}
	if required && state != nil {
		state.local.Store(true)
	}
	return required, nil
}

func (g *Gateway) blocked(ctx context.Context, r DirectRequest) error {
	if recorder, ok := g.privacy.(privacyRecorder); ok {
		events := append(privacyEvents(ctx, r.Stage), PrivacyBlockEvent{Stage: r.Stage, Drawer: "vault", Reason: ErrVaultCloudBlocked.Error(), Count: 1})
		r.InputPreview = ""
		r.Refs = nil
		if err := recorder.RecordPrivacyBlock(ctx, r, events); err != nil {
			return errors.Join(ErrVaultCloudBlocked, err)
		}
	}
	return ErrVaultCloudBlocked
}

func (r *Request) restrictLocal() {
	r.Search = false
	// Tool callbacks may themselves send data to external services.
	r.Tools = nil
	r.Execute = nil
}

func (r Request) directIdentity(p ai.Provider) DirectRequest {
	return DirectRequest{OwnerID: r.OwnerID, ExecutionID: r.ExecutionID, RootExecutionID: r.RootExecutionID, CausationID: r.CausationID, Function: r.Function, Stage: r.Stage, Provider: p}
}
