package workspace

import (
	"context"
	"errors"
	"sync/atomic"
)

var ErrSuperseded = errors.New("turn_superseded")

const (
	inflight uint32 = iota
	superseded
	committed
)

type supersededCause struct{}

func (supersededCause) Error() string        { return ErrSuperseded.Error() }
func (supersededCause) Is(target error) bool { return target == ErrSuperseded }
func (supersededCause) Superseded() bool     { return true }

type supersedeKey struct{}

// SupersedeController lets exactly one of cancellation and the first write win.
// Committed here means the turn owns the right to write, even during rollback.
type SupersedeController struct {
	state  atomic.Uint32
	cancel context.CancelCauseFunc
}

func WithSupersede(parent context.Context) (context.Context, *SupersedeController) {
	ctx, cancel := context.WithCancelCause(parent)
	c := &SupersedeController{cancel: cancel}
	return context.WithValue(ctx, supersedeKey{}, c), c
}

func (c *SupersedeController) TrySupersede() bool {
	if c.state.CompareAndSwap(inflight, superseded) {
		c.cancel(supersededCause{})
		return true
	}
	return c.IsSuperseded()
}

func (c *SupersedeController) IsSuperseded() bool {
	return c != nil && c.state.Load() == superseded
}

func HasSupersede(ctx context.Context) bool {
	return ctx.Value(supersedeKey{}) != nil
}

func IsSuperseded(ctx context.Context) bool {
	c, _ := ctx.Value(supersedeKey{}).(*SupersedeController)
	return c.IsSuperseded()
}

// CommitSupersedePoint fences all writes, including the fallback capture.
func CommitSupersedePoint(ctx context.Context) bool {
	c, _ := ctx.Value(supersedeKey{}).(*SupersedeController)
	return c == nil || c.state.CompareAndSwap(inflight, committed) || c.state.Load() == committed
}
