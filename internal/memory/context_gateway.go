package memory

import (
	"context"
	"slices"
	"strings"
	"sync"
)

// ContextEvent is internal evidence for a single execution. It is never a
// provider message or a public replay object. A layer is a target, not proof
// that the provider received a particular byte range.
type ContextEvent struct {
	// Discard a distinct record with duplicate contents, as opposed to
	// releasing only a second arrival of the same version.
	DuplicateContent bool   `json:"-"`
	Retained         bool   `json:"retained,omitempty"`
	Seq              int    `json:"seq"`
	Action           string `json:"action"`
	Ref              Ref    `json:"ref"`
	ParentRef        Ref    `json:"parentRef,omitzero"`
	Source           string `json:"source,omitempty"`
	Drawer           string `json:"drawer,omitempty"`
	Role             string `json:"role,omitempty"`
	Round            int    `json:"round,omitempty"`
	ToolIndex        int    `json:"toolIndex,omitempty"`
	Layer            string `json:"layer,omitempty"`
	Alias            string `json:"alias,omitempty"`
	Actor            string `json:"actor,omitempty"`
	Reason           string `json:"reason,omitempty"`
	Note             string `json:"note,omitempty"`
}

type contextKey struct{}
type probeKey struct{}

// ContextGateway owns the working set for one turn, including concurrent
// probes. Events retain distinct parents even when the working set coalesces
// multiple arrivals. Blocks survive re-ranking and retries.
type ContextGateway struct {
	mu       sync.Mutex
	local    bool
	states   map[Ref]contextState
	leaves   map[ID]bool
	blocked  map[ID]bool
	observed map[ContextEvent]bool
	log      []ContextEvent
}

type contextState struct {
	active, protectedDependency bool
	drawer, layer               string
	arrivals                    map[ContextEvent]bool
}

func NewContextGateway() *ContextGateway {
	return &ContextGateway{states: make(map[Ref]contextState), leaves: make(map[ID]bool), blocked: make(map[ID]bool)}
}

func WithContextGateway(ctx context.Context, g *ContextGateway) context.Context {
	if g == nil || GatewayFrom(ctx) == g {
		return ctx
	}
	return context.WithValue(ctx, contextKey{}, g)
}

func GatewayFrom(ctx context.Context) *ContextGateway {
	g, _ := ctx.Value(contextKey{}).(*ContextGateway)
	return g
}

// WithProbe attaches the dispatch position before the goroutine starts IO.
// ToolIndex is one-based across the execution, including skipped calls.
func WithProbe(ctx context.Context, round, index int, role string) context.Context {
	if GatewayFrom(ctx) == nil {
		return ctx
	}
	return context.WithValue(ctx, probeKey{}, ContextEvent{Role: role, Round: round, ToolIndex: index})
}

func ProbeFrom(ctx context.Context) ContextEvent {
	e, _ := ctx.Value(probeKey{}).(ContextEvent)
	return e
}

func (g *ContextGateway) SetVaultAllowed(allowed bool) {
	if g == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.local = allowed
	if !allowed {
		for ref, s := range g.states {
			if (s.active || s.protectedDependency) && s.drawer == "vault" {
				g.apply("block", ContextEvent{Ref: ref, Actor: "privacy_guard", Reason: "vault_blocked", Drawer: "vault"})
			}
		}
	}
}

func (g *ContextGateway) Events() []ContextEvent {
	if g == nil {
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.log)
}

func (g *ContextGateway) Active(ref Ref) bool {
	if g == nil {
		return true
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.states[ref].active && !g.blocked[ref.ID]
}

func (g *ContextGateway) CanExpand(ref Ref) bool {
	if g == nil {
		return true
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return !g.leaves[ref.ID] && !g.blocked[ref.ID]
}

func (g *ContextGateway) Admit(e ContextEvent) bool   { return g.transition("admit", e) }
func (g *ContextGateway) Upgrade(e ContextEvent) bool { return g.transition("upgrade", e) }
func (g *ContextGateway) Evict(e ContextEvent) bool   { return g.transition("evict", e) }
func (g *ContextGateway) Block(e ContextEvent) bool   { return g.transition("block", e) }

func (g *ContextGateway) transition(action string, e ContextEvent) bool {
	if g == nil {
		return true
	}
	if e.Ref.ID == "" || e.Ref.Version < 1 || e.Ref.Kind == "" {
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.apply(action, e)
}

func (g *ContextGateway) apply(action string, e ContextEvent) bool {
	if g.blocked[e.Ref.ID] {
		return false
	}
	s := g.states[e.Ref]
	e.Action, e.Seq = action, 0
	if e.Round < 1 {
		e.Round = 1
	}
	if e.Role == "" {
		e.Role = "main"
	}
	e.Note = strings.Join(strings.Fields(e.Note), " ")
	if runes := []rune(e.Note); len(runes) > 120 {
		e.Note = string(runes[:120])
	}
	if s.drawer == "vault" || e.Drawer == "" || s.drawer == "private" && e.Drawer != "vault" {
		e.Drawer = s.drawer
	}
	if e.Layer == "" && e.Action == "evict" && e.Actor == "jev_sieve" {
		e.Layer = "L4a"
	}
	observation := e.Source == "context_dependency" || e.Source == "plan_entity"
	if e.Layer == "" && !observation {
		e.Layer = s.layer
	}
	if e.Source == "self_leaf" || e.Drawer == "system_self" {
		g.leaves[e.Ref.ID] = true
	}
	if e.Drawer == "vault" && !g.local || e.Reason == "vault_blocked" {
		e.Action, e.Actor, e.Reason, e.Drawer, e.Note = "block", "privacy_guard", "vault_blocked", "vault", ""
	}
	accepted := true
	switch e.Action {
	case "admit", "upgrade":
		if e.ParentRef.ID != "" && (e.ParentRef.ID == e.Ref.ID || g.leaves[e.ParentRef.ID] || g.blocked[e.ParentRef.ID]) {
			// A forbidden path must not displace a valid, independent arrival.
			e.Action, e.Actor, e.Reason, e.Note = "block", "privacy_guard", "parent_denied", ""
			accepted = false
		} else if observation {
			// Provenance of a composed segment or a directory suggestion is
			// not an independent copy of the underlying memory in the prompt.
			if g.observed == nil {
				g.observed = make(map[ContextEvent]bool)
			}
			if g.observed[e] {
				return true
			}
			g.observed[e] = true
			s.drawer = e.Drawer
			s.protectedDependency = s.protectedDependency || e.Drawer == "vault"
		} else {
			if s.arrivals == nil {
				s.arrivals = make(map[ContextEvent]bool)
			}
			if s.arrivals[e] && s.active && s.layer == e.Layer {
				return true
			}
			s.arrivals[e] = true
			s.active, s.drawer, s.layer = true, e.Drawer, e.Layer
		}
	case "evict":
		// A redundant copy can be discarded while its original stays resident.
		if !observation && (e.Reason != "duplicate" || e.Actor == "jev_sieve" || e.DuplicateContent) {
			for arrival := range s.arrivals {
				if arrival.ToolIndex != e.ToolIndex {
					continue
				}
				// Dynamic screening cannot remove an independently admitted
				// static anchor, even when both share the same source version.
				if arrival.Layer == "BP2" && arrival.Source == "summary_anchor" && e.Layer != "BP2" &&
					(e.Actor == "jev_sieve" || e.Actor == "budget_trim" && e.Reason == "over_budget") {
					continue
				}
				delete(s.arrivals, arrival)
			}
			s.active = len(s.arrivals) > 0
			s.layer = ""
			for remaining := range s.arrivals {
				if remaining.Layer > s.layer {
					s.layer = remaining.Layer
				}
			}
		}
	case "block":
		g.blocked[e.Ref.ID] = true
		s.active = false
		accepted = false
	}
	if e.Action == "evict" || e.Action == "block" {
		e.Retained = s.active
	}
	g.states[e.Ref] = s
	e.Seq = len(g.log) + 1
	g.log = append(g.log, e)
	return accepted
}

// CloseProbe releases intermediate search results that did not make the
// tool response. Only this dispatch's copy leaves the working set.
func (g *ContextGateway) CloseProbe(probe ContextEvent, returned []Ref) {
	if g == nil || probe.ToolIndex == 0 {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	seen := map[Ref]bool{}
	for _, e := range g.log {
		if e.ToolIndex != probe.ToolIndex || seen[e.Ref] || slices.Contains(returned, e.Ref) {
			continue
		}
		seen[e.Ref] = true
		for arrival := range g.states[e.Ref].arrivals {
			if arrival.ToolIndex == probe.ToolIndex {
				g.apply("evict", ContextEvent{Ref: e.Ref, Round: e.Round, Role: e.Role, ToolIndex: e.ToolIndex, Actor: "reader", Reason: "reader_filtered"})
				break
			}
		}
	}
}

func (g *ContextGateway) RequiresLocal() bool {
	if g == nil {
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, s := range g.states {
		if (s.active || s.protectedDependency) && s.drawer == "vault" {
			return true
		}
	}
	return false
}
