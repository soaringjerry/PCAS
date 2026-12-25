package activity

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/soaringjerry/PCAS/internal/memory"
)

// ReplayContextEvent has no storage identities. Note is available only in
// the online owner view. No caller may copy arbitrary request metadata here.
type ReplayContextEvent struct {
	Seq       int    `json:"seq"`
	Action    string `json:"action"`
	MemoryID  string `json:"memoryId"`
	ParentID  string `json:"parentId,omitempty"`
	Source    string `json:"source,omitempty"`
	Drawer    string `json:"drawer,omitempty"`
	Role      string `json:"role,omitempty"`
	Round     int    `json:"round,omitempty"`
	ToolIndex int    `json:"toolIndex,omitempty"`
	Layer     string `json:"layer,omitempty"`
	Actor     string `json:"actor,omitempty"`
	Reason    string `json:"reason,omitempty"`
	Alias     string `json:"alias,omitempty"`
	Note      string `json:"note,omitempty"`
	Retained  bool   `json:"retained,omitempty"`
}

func (in *ReplayInput) ReadContextEvents() {
	var meta struct {
		ContextEvents  []memory.ContextEvent
		ContextVersion int
	}
	if len(in.RequestMeta) == 0 {
		return
	}
	if json.Unmarshal(in.RequestMeta, &meta) != nil {
		in.Incomplete = true
		return
	}
	for i, e := range meta.ContextEvents {
		if e.Seq != i+1 || !e.Ref.ID.Valid() || e.Ref.Version < 1 || e.Ref.Kind == "" ||
			e.ParentRef != (memory.Ref{}) && (!e.ParentRef.ID.Valid() || e.ParentRef.Version < 1) ||
			!slices.Contains([]string{"admit", "upgrade", "evict", "block"}, e.Action) {
			in.Incomplete = true
			return
		}
	}
	in.ContextEvents = meta.ContextEvents
	if in.ContextEvents == nil && meta.ContextVersion == 1 {
		in.ContextEvents = []memory.ContextEvent{}
	}
}

func (b *ObserveReplayBundle) contextBarriers(meta replayMetadata, in *ReplayInput) bool {
	if len(in.ContextEvents) == 0 {
		b.collectBarriers(meta, in.References)
		return false
	}
	// Today's drawer is relevant to display permissions, never proof that
	// this model call was blocked. Only an actual denial gets a red stop.
	if !storageNames.MatchString(in.Query) {
		b.ownerQuery = in.Query
	}
	blocked := 0
	anchorSelfLeaves := map[memory.Ref]bool{}
	sensitive := false
	protected := map[memory.Ref]string{}
	for _, e := range in.ContextEvents {
		if e.Action == "block" && e.Reason == "vault_blocked" {
			blocked++
		}
		if e.Drawer == "private" || e.Drawer == "vault" || e.Drawer == "system_self" || e.Source == "self_leaf" {
			sensitive = true
			protected[e.Ref] = e.Drawer
			if e.Source == "self_leaf" || e.Drawer == "system_self" {
				protected[e.Ref] = "system_self"
				if e.Action == "admit" && e.ToolIndex == 0 {
					anchorSelfLeaves[e.Ref] = true
				}
			}
		}
	}
	for _, group := range [][]ReplayReference{in.References, in.ToolReferences, in.ContextReferences} {
		for i := range group {
			r := &group[i]
			if drawer := protected[r.RecallRef]; drawer != "" && !r.terminal() {
				if drawer == "system_self" {
					r.Origin = drawer
					r.Unavailable = true
				} else {
					r.Privacy = drawer
				}
				r.GraphKey, r.Label = "", ""
				if drawer != "private" {
					r.preview, r.DetailKey = "", ""
				}
			}
			if r.terminal() {
				sensitive = true
			}
		}
	}
	b.collectBarriers(meta, nil)
	for i, p := range b.PrivacyBlocks {
		if p.Drawer == "vault" {
			b.PrivacyBlocks[i].Count = max(p.Count, blocked)
			b.PrivacyBlocks[i].RecordedCount = max(p.RecordedCount, blocked)
			blocked = 0
		}
	}
	if blocked > 0 {
		b.PrivacyBlocks = append(b.PrivacyBlocks, ReplayPrivacyBlock{ID: "guard-vault", Drawer: "vault", StageID: "guard", Reason: "vault", Count: blocked, RecordedCount: blocked})
	}
	if len(anchorSelfLeaves) > 0 && !slices.ContainsFunc(b.SelfNotes, func(n ReplaySelfNote) bool { return n.StageID == "guard" }) {
		b.SelfNotes = append(b.SelfNotes, ReplaySelfNote{
			ID:        fmt.Sprintf("self-%d", len(b.SelfNotes)+1),
			StageID:   "guard",
			Kind:      "system_self",
			Source:    "related",
			Hits:      len(anchorSelfLeaves),
			HitsKnown: true,
		})
	}
	return sensitive
}

func enum(value string, allowed ...string) string {
	if slices.Contains(allowed, value) {
		return value
	}
	return ""
}

func contextProjection(e memory.ContextEvent, id, parent, drawer string) ReplayContextEvent {
	out := ReplayContextEvent{
		Seq: e.Seq, MemoryID: id, ParentID: parent, Action: e.Action, Round: e.Round, ToolIndex: e.ToolIndex, Retained: e.Retained,
		Source: enum(e.Source, "vector_seed", "graph_hop", "summary_anchor", "self_leaf", "agent_probe", "jev_open", "retrieval", "context_dependency", "plan_entity"),
		Layer:  enum(e.Layer, "BP2", "L4a", "L4b"),
		Actor:  enum(e.Actor, "privacy_guard", "budget_trim", "jev_sieve", "reader"),
		Role:   enum(e.Role, "main", "reader", "archivist", "scout", "butler", "specialist", "secretary", "shopkeeper", "self", "assistant", "memory", "librarian", "investigator"),
		Reason: enum(e.Reason, "vault_blocked", "mcp_denied", "low_relevance", "outdated", "duplicate", "over_budget", "jev_filtered", "reader_filtered", "source_unavailable", "parent_denied"),
		Drawer: enum(drawer, "work", "public", "vault", "private", "system_self"),
	}
	if replayAlias.MatchString(e.Alias) {
		out.Alias = e.Alias
	}
	return out
}

// Use versioned receipts to share a station across first recall, candidate
// elimination, and any later probe. Unavailable versions get an empty slot.
func (b *ObserveReplayBundle) projectContext(in ReplayInput, known map[memory.Ref]string, appendItem func(ReplayMemoryDetail) string, decisions map[string]ReplayJEVDecision) {
	if len(in.ContextEvents) == 0 {
		return
	}
	byRef := map[memory.Ref]ReplayReference{}
	drawers := map[memory.Ref]string{}
	visible := map[memory.Ref]bool{}
	for _, group := range [][]ReplayReference{in.References, in.ToolReferences, in.ContextReferences} {
		for _, r := range group {
			ref := r.RecallRef
			if !ref.ID.Valid() {
				continue
			}
			byRef[ref] = r
			drawers[ref] = r.Privacy
			if r.Source == "reference" && !r.Unavailable && r.Privacy != "vault" {
				visible[ref] = true
			}
		}
	}
	for _, e := range in.ContextEvents {
		if e.Drawer == "vault" || e.Drawer == "system_self" || e.Source == "self_leaf" || drawers[e.Ref] == "" {
			drawers[e.Ref] = e.Drawer
		}
		if e.Source == "self_leaf" || e.Drawer == "system_self" {
			drawers[e.Ref] = "system_self"
		}
	}
	index := map[string]int{}
	for i, d := range b.details {
		index[d.ID] = i
	}
	ensure := func(ref memory.Ref) string {
		if ref.ID == "" {
			return ""
		}
		r := byRef[ref]
		if id := known[ref]; id != "" {
			return id
		}
		d := ReplayMemoryDetail{Status: "unavailable", Source: "reference"}
		if r.RecallRef == ref {
			d = r.detail()
			if d.Drawer == "private" {
				in.attachPlacement(&d, r, decisions[d.Alias], visible)
			}
		}
		d.Drawer = drawers[ref]
		if d.Drawer == "vault" || d.Drawer == "system_self" {
			d = ReplayMemoryDetail{Status: "unavailable", Source: "reference", Drawer: d.Drawer}
		}
		id := appendItem(d)
		known[ref], index[id] = id, len(b.details)-1
		if d.Status == "visible" && r.validGraphKey() {
			if b.graphKeys == nil {
				b.graphKeys = map[string]string{}
			}
			b.graphKeys[id] = r.GraphKey
		}
		return id
	}
	for _, e := range in.ContextEvents {
		parent := ensure(e.ParentRef)
		id := ensure(e.Ref)
		item := &b.details[index[id]]
		item.Drawer = drawers[e.Ref]
		event := contextProjection(e, id, parent, item.Drawer)
		if item.Status == "visible" {
			switch {
			case e.ToolIndex > 0:
			case e.Source == "vector_seed" && item.Via == "":
				item.Via = "vector"
			case e.Source == "graph_hop" && parent != "" && item.Via == "":
				item.Via, item.ParentID = "hop", parent
			}
			if item.Alias == "" && event.Alias != "" {
				if d, ok := decisions[event.Alias]; ok {
					item.Alias, item.Decision, item.SegmentID = event.Alias, d.Decision, d.SegmentID
				}
			}
		}
		b.ContextEvents = append(b.ContextEvents, event)
		if item.Status == "visible" && item.Drawer != "vault" && item.Drawer != "system_self" {
			event.Note = replayText(e.Note, 120)
		}
		b.ownerEvents = append(b.ownerEvents, event)
	}
}

func (b *ObserveReplayBundle) portableContext() {
	if len(b.ContextEvents) == 0 {
		return
	}
	for i, r := range b.Rounds {
		for j, t := range r.Tools {
			b.Rounds[i].Tools[j].MemoryIDs = slices.Clone(t.memoryIDs)
			b.Rounds[i].Tools[j].MemoryLinks = slices.Clone(t.memoryLinks)
		}
	}
	// Explicit allowlist. Never reuse the owner detail struct by value: future
	// fields may contain previews or online selectors.
	for _, d := range b.details {
		b.MemoryDetails = append(b.MemoryDetails, ReplayMemoryDetail{ID: d.ID, Drawer: d.Drawer, Status: d.Status, Kind: d.Kind, Source: d.Source,
			Alias: d.Alias, Decision: d.Decision, Via: d.Via, ParentID: d.ParentID, NodeID: d.NodeID, SegmentID: d.SegmentID, InputForm: d.InputForm, InputSegmentID: d.InputSegmentID, ReviewPath: d.ReviewPath})
	}
}
