package httpapi

import (
	"sync"
	"time"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace/teamtools"
)

const deskProgressTTL = 5 * time.Minute

type deskProgressEntry struct {
	OwnerID   memory.ID      `json:"-"`
	RequestID string         `json:"requestId"`
	Active    bool           `json:"active"`
	Round     int            `json:"round"`
	Status    string         `json:"status,omitempty"`
	Steps     []ai.ToolTrace `json:"steps,omitempty"`
	UpdatedAt time.Time      `json:"updatedAt"`
}

type deskProgressHub struct {
	mu      sync.Mutex
	entries map[string]*deskProgressEntry
}

func newDeskProgressHub() *deskProgressHub {
	return &deskProgressHub{entries: map[string]*deskProgressEntry{}}
}

func (h *deskProgressHub) Start(ownerID memory.ID, requestID string) {
	if h == nil || requestID == "" {
		return
	}
	now := time.Now().UTC()
	h.mu.Lock()
	defer h.mu.Unlock()
	h.pruneLocked(now)
	h.entries[requestID] = &deskProgressEntry{
		OwnerID:   ownerID,
		RequestID: requestID,
		Active:    true,
		UpdatedAt: now,
	}
}

func (h *deskProgressHub) Update(ownerID memory.ID, requestID string, p ai.ToolProgress) {
	if h == nil || requestID == "" {
		return
	}
	now := time.Now().UTC()
	h.mu.Lock()
	defer h.mu.Unlock()
	entry, ok := h.entries[requestID]
	if !ok {
		entry = &deskProgressEntry{
			OwnerID:   ownerID,
			RequestID: requestID,
			Active:    true,
		}
		h.entries[requestID] = entry
	}
	if entry.OwnerID != ownerID {
		return
	}
	if p.Round > entry.Round {
		entry.Round = p.Round
	}
	switch p.Phase {
	case "calling":
		if status := teamtools.FormatProgressStatus(p); status != "" {
			entry.Status = status
		}
	case "done":
		if len(p.Calls) > 0 {
			entry.Steps = append(entry.Steps, p.Calls...)
		}
	}
	entry.UpdatedAt = now
}

func (h *deskProgressHub) Finish(requestID string) {
	if h == nil || requestID == "" {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if entry, ok := h.entries[requestID]; ok {
		entry.Active = false
		entry.UpdatedAt = time.Now().UTC()
	}
}

func (h *deskProgressHub) Get(ownerID memory.ID, requestID string) (deskProgressEntry, bool) {
	if h == nil || requestID == "" {
		return deskProgressEntry{}, false
	}
	now := time.Now().UTC()
	h.mu.Lock()
	defer h.mu.Unlock()
	h.pruneLocked(now)
	entry, ok := h.entries[requestID]
	if !ok || entry.OwnerID != ownerID {
		return deskProgressEntry{}, false
	}
	out := *entry
	if len(entry.Steps) > 0 {
		out.Steps = append([]ai.ToolTrace(nil), entry.Steps...)
	}
	return out, true
}

func (h *deskProgressHub) pruneLocked(now time.Time) {
	for id, entry := range h.entries {
		if !entry.Active && now.Sub(entry.UpdatedAt) > deskProgressTTL {
			delete(h.entries, id)
		} else if now.Sub(entry.UpdatedAt) > 15*time.Minute {
			delete(h.entries, id)
		}
	}
}
