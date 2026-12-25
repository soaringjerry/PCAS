package modelcall

import (
	"context"
	"encoding/json"
	"time"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
)

// Usage is the usage record of one model call. References contain identity
// only, never text.
type Usage struct {
	DurationMS        *int64
	Tier              string
	OwnerID           memory.ID
	ID                memory.ID
	At                time.Time
	Purpose           string
	AgentID           string
	Model             string
	InputTokens       int
	CachedInputTokens int
	CacheWriteTokens  int
	OutputTokens      int
	InputEstimated    bool
	OutputEstimated   bool
	CostEstimated     bool
	Cost              float64
	CacheSavings      float64
	TurnID            string
	RunID             string
	JobID             string
	MemoryRefs        []memory.Ref
	Plan              json.RawMessage
}

// InteractivePolicy is the execution policy of the calls of an admitted
// secretary turn or a leased deputy run. The storage of interactive calls
// reads it to reserve, record, and settle each call.
type InteractivePolicy struct {
	Kind        string
	Token       string
	Origin      string
	RequestHash []byte
	AgentID     string
	ThingID     string
	Usage       Usage
	RetryOf     memory.ID
	InputPolicy string
	BudgetOwner string
}

// CallPolicy marks an admitted execution as the execution policy of a model call.
func (InteractivePolicy) CallPolicy() {}

type executionKey struct{}

// WithExecution gives ctx the identity of an admitted execution. An admitted
// request or a committed deputy lease supplies it. Child stages inherit it;
// they cannot create an execution from a turn ID.
func WithExecution(ctx context.Context, execution Request) context.Context {
	return context.WithValue(WithPrivacyTracking(ctx), executionKey{}, execution)
}

// Execution returns the admitted execution of ctx.
func Execution(ctx context.Context) (Request, bool) {
	execution, ok := ctx.Value(executionKey{}).(Request)
	return execution, ok
}

// Timer collects the model time of one execution by the purpose of each call.
type Timer interface {
	AddModelTime(purpose string, ms int64)
}

type timerKey struct{}

// WithTimer gives ctx the timer of its execution.
func WithTimer(ctx context.Context, timer Timer) context.Context {
	return context.WithValue(ctx, timerKey{}, timer)
}

// Timed returns a context whose provider invocations add their time to the
// execution's timer under purpose. Without a timer it returns ctx.
func Timed(ctx context.Context, purpose string) context.Context {
	timer, ok := ctx.Value(timerKey{}).(Timer)
	if !ok {
		return ctx
	}
	return ai.WithInvocationObserver(ctx, func(ms int64) { timer.AddModelTime(purpose, ms) })
}

// CacheBounds carries a parent call's prompt-cache prefix boundaries so child
// stages (such as self-checks) keep identical block boundaries instead of
// rewriting a throwaway cache entry over the dynamic tail.
type CacheBounds struct {
	CachePrefixBytes   int
	StaticPrefixBytes  int
	HistoryPrefixBytes int
	HistoryTurnOffsets []int
}

type cacheBoundsKey struct{}

// WithCacheBounds attaches the parent call's prompt-cache boundaries to ctx.
func WithCacheBounds(ctx context.Context, bounds CacheBounds) context.Context {
	if bounds.CachePrefixBytes <= 0 && bounds.StaticPrefixBytes <= 0 && bounds.HistoryPrefixBytes <= 0 {
		return ctx
	}
	bounds.HistoryTurnOffsets = append([]int(nil), bounds.HistoryTurnOffsets...)
	return context.WithValue(ctx, cacheBoundsKey{}, bounds)
}

// CacheBoundsFrom returns any prompt-cache boundaries attached to ctx.
func CacheBoundsFrom(ctx context.Context) CacheBounds {
	if b, ok := ctx.Value(cacheBoundsKey{}).(CacheBounds); ok {
		return b
	}
	if n := CachePrefix(ctx); n > 0 {
		return CacheBounds{CachePrefixBytes: n}
	}
	return CacheBounds{}
}

type cachePrefixKey struct{}

// WithCachePrefix attaches the stable user-prompt prefix byte offset to ctx so
// child stage calls (such as self-checks) reuse the exact same cache boundary.
func WithCachePrefix(ctx context.Context, prefixBytes int) context.Context {
	if prefixBytes <= 0 {
		return ctx
	}
	return context.WithValue(ctx, cachePrefixKey{}, prefixBytes)
}

// CachePrefix returns the stable prefix byte offset attached to ctx, or 0.
func CachePrefix(ctx context.Context) int {
	n, _ := ctx.Value(cachePrefixKey{}).(int)
	return n
}

type passiveToolsKey struct{}
type passiveToolsVal struct {
	tools     []ai.ToolDef
	webSearch bool
}

// WithPassiveTools attaches the parent call's tool catalog to ctx so child
// stages (such as self-check) keep the identical token-0 tool prefix with
// tool_choice="none" without executing tools.
func WithPassiveTools(ctx context.Context, tools []ai.ToolDef, webSearch bool) context.Context {
	if len(tools) == 0 && !webSearch {
		return ctx
	}
	return context.WithValue(ctx, passiveToolsKey{}, passiveToolsVal{tools: append([]ai.ToolDef(nil), tools...), webSearch: webSearch})
}

// PassiveTools returns any passive tool catalog attached to ctx.
func PassiveTools(ctx context.Context) ([]ai.ToolDef, bool) {
	v, ok := ctx.Value(passiveToolsKey{}).(passiveToolsVal)
	if !ok {
		return nil, false
	}
	return v.tools, v.webSearch
}

type progressKey struct{}

// WithProgress attaches a live multi-turn tool progress callback to ctx so
// channels (Telegram, Web) can display immediate first-round status updates
// while the agent searches memory, reads sources, or consults teammates.
func WithProgress(ctx context.Context, fn ai.ToolProgressFunc) context.Context {
	if fn == nil {
		return ctx
	}
	return context.WithValue(ctx, progressKey{}, fn)
}

// Progress returns the live tool progress callback attached to ctx, or nil.
func Progress(ctx context.Context) ai.ToolProgressFunc {
	fn, _ := ctx.Value(progressKey{}).(ai.ToolProgressFunc)
	return fn
}

type replyStreamKey struct{}

// ReplyStreamFunc receives progressive human-readable preview text for an
// interactive reply while generation is still in flight.
type ReplyStreamFunc func(preview string)

// WithReplyStream attaches a live reply preview listener to ctx. Only the
// primary interactive answer stage (such as Secretary's answer generation)
// streams into this callback; auxiliary calls (JEV, specialists, selfcheck) do not.
func WithReplyStream(ctx context.Context, fn ReplyStreamFunc) context.Context {
	if fn == nil {
		return ctx
	}
	return context.WithValue(ctx, replyStreamKey{}, fn)
}

// ReplyStream returns the live reply preview listener attached to ctx, or nil.
func ReplyStream(ctx context.Context) ReplyStreamFunc {
	fn, _ := ctx.Value(replyStreamKey{}).(ReplyStreamFunc)
	return fn
}
