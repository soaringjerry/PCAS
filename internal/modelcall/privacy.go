package modelcall

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
)

var ErrVaultCloudBlocked = memory.ErrVaultCloudBlocked

type PrivacyBlockEvent struct {
	// Only the internal receipt may retain the versioned filter evidence.
	FilteredRefs []memory.Ref `json:"-"`
	Stage        string       `json:"stage"`
	Drawer       string       `json:"drawer"`
	Reason       string       `json:"reason"`
	Count        int          `json:"count"`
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
	mu       sync.Mutex
	seen     map[memory.Ref]bool
	refs     []memory.Ref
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

// CountFilteredRef records each rejection but retains each exact reference
// once. An unversioned filter decision contributes only to the count.
func CountFilteredRef(ctx context.Context, ref memory.Ref) {
	e := memory.ProbeFrom(ctx)
	e.Ref, e.Drawer, e.Actor, e.Reason = ref, "vault", "privacy_guard", "vault_blocked"
	memory.GatewayFrom(ctx).Block(e)
	if state := privacyFrom(ctx); state != nil {
		state.mu.Lock()
		defer state.mu.Unlock()
		state.filtered.Add(1)
		if !ref.ID.Valid() || ref.Version < 1 || ref.Kind == "" || state.seen[ref] {
			return
		}
		if state.seen == nil {
			state.seen = make(map[memory.Ref]bool)
		}
		state.seen[ref] = true
		state.refs = append(state.refs, ref)
	}
}

func privacyEvents(ctx context.Context, stage string) []PrivacyBlockEvent {
	if state := privacyFrom(ctx); state != nil {
		state.mu.Lock()
		defer state.mu.Unlock()
		if n := state.filtered.Load(); n > 0 {
			return []PrivacyBlockEvent{{Stage: stage, Drawer: "vault", Reason: "vault_filtered", Count: int(n), FilteredRefs: slices.Clone(state.refs)}}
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
