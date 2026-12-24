package reader

import (
	"slices"
	"sync"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
)

// Readers run concurrently, can overlap across groups, and can finish after
// the task's deadline. Close the set of admissions at the same cutoff as the
// result channel. Never let a late page change the preparation of the answer.
type readerPages struct {
	mu     sync.Mutex
	g      *memory.ContextGateway
	closed bool
	prior  map[memory.Ref]bool
	order  []memory.Ref
}

func readerRef(m workspace.Memory) memory.Ref {
	return memory.Ref{ID: memory.ID(m.ID), Kind: memory.ClaimKind, Version: m.Version}
}

func (p *readerPages) admit(ms []workspace.Memory) []workspace.Memory {
	if p.g == nil {
		return ms
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(ms), func(m workspace.Memory) bool {
		ref := readerRef(m)
		if _, known := p.prior[ref]; !known {
			p.prior[ref] = p.g.Active(ref)
			p.order = append(p.order, ref)
		}
		e := memory.ContextEvent{Ref: ref, Role: "reader", Source: "retrieval", Drawer: m.PrivacyDrawer, Note: "重档分组查阅"}
		if !p.prior[ref] {
			e.Layer = "L4a"
		}
		return !p.g.Admit(e)
	})
}

func (p *readerPages) finish(picked []workspace.Memory) {
	if p.g == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closed = true
	selected := map[memory.Ref]bool{}
	for _, m := range picked {
		selected[readerRef(m)] = true
	}
	for _, ref := range p.order {
		if !selected[ref] && p.g.Active(ref) {
			e := memory.ContextEvent{Ref: ref, Role: "reader", Actor: "reader", Reason: "reader_filtered", Note: "重档未选用"}
			if p.prior[ref] {
				e.Reason, e.Note = "duplicate", "重档未追加，保留先前输入"
			}
			p.g.Evict(e)
		}
	}
}
