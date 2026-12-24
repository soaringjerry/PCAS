package activity

import (
	"fmt"
	"slices"
	"strings"

	"github.com/soaringjerry/PCAS/internal/memory"
)

// ReplayMemoryDetail uses replay-local links. Only an item without a
// corresponding animation node can have its own online graph key.
type ReplayMemoryDetail struct {
	Drawer         string   `json:"drawer,omitempty"`
	ID             string   `json:"id"`
	Source         string   `json:"source"`
	Status         string   `json:"status"`
	Kind           string   `json:"kind,omitempty"`
	Label          string   `json:"label,omitempty"`
	Preview        string   `json:"preview,omitempty"`
	NodeID         string   `json:"nodeId,omitempty"`
	GraphKey       string   `json:"graphKey,omitempty"`
	DetailKey      string   `json:"detailKey,omitempty"`
	Via            string   `json:"via,omitempty"`
	ParentID       string   `json:"parentId,omitempty"`
	Alias          string   `json:"alias,omitempty"`
	Decision       string   `json:"decision,omitempty"`
	SegmentID      string   `json:"segmentId,omitempty"`
	InputSegmentID string   `json:"inputSegmentId,omitempty"`
	InputForm      string   `json:"inputForm,omitempty"`
	ReviewPath     string   `json:"reviewPath,omitempty"`
	Score          *float64 `json:"score,omitempty"`
}

// WithGraphKeys returns the owner-only online view without changing the
// portable bundle or increasing the number of animation nodes or events.
func (b ObserveReplayBundle) WithGraphKeys() ObserveReplayBundle {
	if len(b.graphKeys) == 0 && len(b.details) == 0 && len(b.Rounds) == 0 {
		return b
	}
	b.Rounds = slices.Clone(b.Rounds)
	for i, round := range b.Rounds {
		b.Rounds[i].Tools = slices.Clone(round.Tools)
		for j, tool := range round.Tools {
			b.Rounds[i].Tools[j].MemoryIDs = slices.Clone(tool.memoryIDs)
			b.Rounds[i].Tools[j].MemoryLinks = slices.Clone(tool.memoryLinks)
		}
	}
	b.MemoryDetails = slices.Clone(b.details)
	if b.ownerEvents != nil {
		b.ContextEvents = slices.Clone(b.ownerEvents)
		if b.ownerQuery != "" {
			b.Query.Text, b.Query.Redacted = b.ownerQuery, false
		}
	}
	b.Nodes = slices.Clone(b.Nodes)
	// The compact trace resolver reads today's active preview. A changed
	// version must not masquerade as the original evidence in the live view.
	unavailable := map[string]bool{}
	for i, item := range b.MemoryDetails {
		if item.Status == "unavailable" {
			unavailable[item.NodeID], unavailable[item.Alias] = true, true
		} else if item.Status == "visible" && item.NodeID == "" {
			b.MemoryDetails[i].GraphKey = b.graphKeys[item.ID]
		}
	}
	if len(unavailable) > 0 {
		b.JEVDecisions = slices.Clone(b.JEVDecisions)
		for i, d := range b.JEVDecisions {
			if unavailable[d.Alias] {
				b.JEVDecisions[i].Label = ""
			}
		}
	}
	for i := range b.Nodes {
		n := &b.Nodes[i]
		if unavailable[n.ID] {
			n.Label = "原记录不可用"
			continue
		}
		if n.Stage == "expand" && n.Lane == "main" && (n.Privacy == "public" || n.Privacy == "work") {
			n.GraphKey = b.graphKeys[n.ID]
		}
	}
	return b
}

func (r ReplayReference) validGraphKey() bool {
	kind, id, ok := strings.Cut(r.GraphKey, ":")
	if !ok || !memory.ID(id).Valid() || r.terminal() || r.Unavailable {
		return false
	}
	switch r.Kind {
	case "entity":
		return kind == "entity" || kind == "place"
	case "claim", "source":
		return kind == r.Kind
	}
	return false
}

// MissingReference preserves a slot without creating a memory node or
// falling back to an obsolete preview from the model input.
func (in *ReplayInput) MissingReference(source, alias string) {
	in.Incomplete = true
	in.missing = append(in.missing, ReplayReference{Source: source, Alias: alias, Unavailable: true})
}

func (r ReplayReference) detail() ReplayMemoryDetail {
	item := ReplayMemoryDetail{Source: "reference", Status: "unavailable"}
	if r.Source == "plan" || r.Source == "candidate" || r.Source == "tool" {
		item.Source = r.Source
	}
	if replayAlias.MatchString(r.Alias) {
		item.Alias = r.Alias
	}
	ownerPrivate := r.Privacy == "private" && r.DetailKey != "" && r.Origin != "system_self"
	if r.Unavailable || !ownerPrivate && (r.terminal() || r.Privacy != "public" && r.Privacy != "work") {
		return item
	}
	switch r.Kind {
	case "claim", "source", "entity", "chunk", "episode", "summary":
		item.Kind, item.Status = r.Kind, "visible"
		item.Label, item.Preview, item.Score = replayLabel(r.Label), r.preview, r.Score
		item.DetailKey = r.DetailKey
		if ownerPrivate {
			item.Drawer, item.Label = "private", replayLabel(r.preview)
		}
		if item.Alias == "" {
			switch item.Source {
			case "plan", "tool":
				item.ReviewPath = item.Source
			case "reference":
				switch r.ReviewPath {
				case "stable", "direct", "handover", "history", "workspace", "anchor", "evidence", "proof", "heavy", "fallback", "skipped", "budget":
					item.ReviewPath = r.ReviewPath
				}
			}
		}
	}
	return item
}

func (b *ObserveReplayBundle) collectMemoryDetails(in ReplayInput, refs []ReplayReference, routes map[memory.Ref]memory.RecallLink, limit int) {
	// Decisions are already validated and filtered by review. The reader's
	// single free-text rationale cannot be attributed to individual rows.
	decisions := make(map[string]ReplayJEVDecision, len(b.JEVDecisions))
	for _, d := range b.JEVDecisions {
		decisions[d.Alias] = d
	}
	parents := map[memory.Ref]string{}
	visible := map[memory.Ref]bool{}
	for _, r := range refs {
		if r.Source != "candidate" && !r.Unavailable && !r.terminal() && r.RecallRef.ID.Valid() && (r.Privacy == "work" || r.Privacy == "public") {
			visible[r.RecallRef] = true
		}
	}
	seen := map[string]bool{}
	appendItem := func(item ReplayMemoryDetail) string {
		item.ID = fmt.Sprintf("memory-%d", len(b.details)+1)
		seen[item.Alias] = true
		if d, ok := decisions[item.Alias]; ok {
			item.Decision, item.SegmentID = d.Decision, d.SegmentID
		}
		b.details = append(b.details, item)
		return item.ID
	}
	for i, r := range refs {
		item := r.detail()
		if item.ReviewPath == "fallback" && !in.reviewFallback {
			item.ReviewPath = ""
		}
		in.attachPlacement(&item, r, decisions[item.Alias], visible)
		if i < limit {
			item.NodeID = fmt.Sprintf("ref-%d", i+1)
		}
		if l, ok := routes[r.RecallRef]; ok && item.Status == "visible" {
			if l.Via == "vector" {
				item.Via = "vector"
			} else if parent := parents[l.From]; parent != "" {
				item.Via, item.ParentID = "hop", parent
			}
		}
		id := appendItem(item)
		// Store one key per visible memory, under its node ID when drawn by
		// the compact animation and its local row ID otherwise.
		if item.Status == "visible" && r.validGraphKey() {
			if b.graphKeys == nil {
				b.graphKeys = make(map[string]string)
			}
			key := item.NodeID
			if key == "" {
				key = id
			}
			b.graphKeys[key] = r.GraphKey
		}
		if (item.Status == "visible" || len(in.ContextEvents) > 0) && r.RecallRef.ID != "" {
			parents[r.RecallRef] = id
		}
	}
	for _, r := range in.missing {
		appendItem(r.detail())
	}
	unlinked := func(alias string) {
		if !seen[alias] {
			appendItem(ReplayMemoryDetail{Source: "candidate", Status: "unlinked", Alias: alias})
		}
	}
	for _, d := range b.JEVDecisions {
		unlinked(d.Alias)
	}
	for _, alias := range in.candidateAliases {
		unlinked(alias)
	}
	b.projectContext(in, parents, appendItem, decisions)
	b.bindToolMemories(refs, in.ToolReferences, parents, appendItem)
	b.portableContext()
}

// Bind exact versioned reads in dispatch order. Newly discovered items are
// separate from the initial context and must not create recall or JEV edges.
func (b *ObserveReplayBundle) bindToolMemories(initial, refs []ReplayReference, known map[memory.Ref]string, appendItem func(ReplayMemoryDetail) string) {
	if len(b.Rounds) == 0 {
		return
	}
	sources := make(map[memory.Ref]ReplayReference, len(refs))
	for _, r := range refs {
		ref := r.RecallRef
		if r.Source == "tool" && ref.Version > 0 && (ref.Kind == memory.ClaimKind || ref.Kind == memory.SourceKind) &&
			r.validGraphKey() && r.GraphKey == string(ref.Kind)+":"+string(ref.ID) && r.detail().Status == "visible" {
			sources[ref] = r
		}
	}
	// A legacy evidence read names a stable alias only if the actual reader
	// journal, final dependencies and assembled prompt all verify that alias.
	aliases := map[string]string{}
	for _, item := range b.details {
		if item.Alias == "" {
			continue
		}
		_, duplicate := aliases[item.Alias]
		aliases[item.Alias] = ""
		if !duplicate && item.Source == "reference" && item.Status == "visible" && item.SegmentID != "" &&
			(item.Decision == "keep" || item.Decision == "open") &&
			(item.Kind == "claim" && item.Alias[0] == 'M' || item.Kind == "source" && item.Alias[0] == 'S') {
			aliases[item.Alias] = item.ID
		}
	}
	for i := range b.Rounds {
		for j := range b.Rounds[i].Tools {
			tool := &b.Rounds[i].Tools[j]
			if tool.refs != nil {
				// A recorded dispatch with no visible refs is distinct from a
				// legacy dispatch with no evidence of what it accessed.
				tool.memoryIDs = []string{}
				for _, ref := range tool.refs {
					if ref.Version < 1 || !ref.ID.Valid() || ref.Kind != memory.ClaimKind && ref.Kind != memory.SourceKind {
						continue
					}
					id := known[ref]
					if r, ok := sources[ref]; id == "" && ok {
						item := r.detail()
						item.Alias = ""
						id = appendItem(item)
						known[ref] = id
						if b.graphKeys == nil {
							b.graphKeys = make(map[string]string)
						}
						b.graphKeys[id] = r.GraphKey
					}
					if id != "" && !slices.Contains(tool.memoryIDs, id) {
						tool.memoryIDs = append(tool.memoryIDs, id)
					}
				}
			} else if id := aliases[tool.readAlias]; id != "" {
				tool.memoryIDs = []string{id}
			}
			if len(tool.links) > 0 {
				tool.bindMemoryLinks(known, initial, refs)
			}
			tool.refs, tool.links, tool.readAlias = nil, nil, ""
		}
	}
}

// WithPreview never copies a protected record's text into a graph label.
func (r ReplayReference) WithPreview(text string) ReplayReference {
	r.preview = ""
	switch {
	case r.Privacy == "vault":
		r.Label = "保险箱已拦截"
	case r.Privacy == "private" && !r.Unavailable:
		r.Label = ""
		r.preview = replayText(text, 120)
	case r.terminal():
		r.Label = ""
	case r.Unavailable:
		r.Label = "原记录不可用"
	default:
		r.Label = replayLabel(text)
		if r.Privacy == "work" || r.Privacy == "public" {
			r.preview = replayText(clippedReplayID.ReplaceAllLiteralString(text, "[redacted]"), 120)
		}
	}
	return r
}
