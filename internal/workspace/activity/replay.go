package activity

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/contextbuilder"
	"github.com/soaringjerry/PCAS/internal/workspace/selfmemory"
)

type ReplaySummary struct {
	Kind              string  `json:"kind"`
	Status            string  `json:"status"`
	DurationMS        int64   `json:"durationMs"`
	CostUSD           float64 `json:"costUsd"`
	InputTokens       int     `json:"inputTokens"`
	CachedInputTokens int     `json:"cachedInputTokens"`
	OutputTokens      int     `json:"outputTokens"`
	Currency          string  `json:"currency"`
}

type ReplayStageInfo struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	StartMS    int64  `json:"startMs"`
	EndMS      int64  `json:"endMs"`
	DurationMS int64  `json:"durationMs"`
	Status     string `json:"status"`
}

type ReplayNode struct {
	ID      string         `json:"id"`
	Label   string         `json:"label"`
	Kind    string         `json:"kind"`
	Lane    string         `json:"lane"`
	Stage   string         `json:"stage"`
	Score   *float64       `json:"score,omitempty"`
	Privacy string         `json:"privacy,omitempty"`
	Sieve   string         `json:"sieve,omitempty"`
	Attrs   map[string]int `json:"attrs,omitempty"`
}

type ReplayBarrier struct {
	Reason string `json:"reason"`
	Rule   string `json:"rule,omitempty"`
}

type ReplayEdge struct {
	ID      string         `json:"id"`
	From    string         `json:"from"`
	To      string         `json:"to"`
	Via     string         `json:"via"`
	Blocked *ReplayBarrier `json:"blocked,omitempty"`
	Weight  *float64       `json:"weight,omitempty"`
}

type ReplayEvent struct {
	T         int64  `json:"t"`
	Kind      string `json:"kind"`
	NodeID    string `json:"nodeId,omitempty"`
	EdgeID    string `json:"edgeId,omitempty"`
	DurMS     int64  `json:"durMs,omitempty"`
	Verdict   string `json:"verdict,omitempty"`
	SegmentID string `json:"segmentId,omitempty"`
}

type ReplayPrivacyBlock struct {
	ID      string `json:"id"`
	StageID string `json:"stageId"`
	Drawer  string `json:"drawer"`
	Reason  string `json:"reason"`
	Count   int    `json:"count"`
}

type ReplaySelfNote struct {
	ID      string `json:"id"`
	StageID string `json:"stageId"`
	Round   int    `json:"round"`
	Kind    string `json:"kind"`
	Hits    int    `json:"hits"`
}

type ReplayJEVDecision struct {
	Alias    string `json:"alias"`
	Decision string `json:"decision"`
	Label    string `json:"label,omitempty"`
}

type ObserveReplayBundle struct {
	Schema    string `json:"schema"`
	ID        string `json:"id"`
	CreatedAt string `json:"createdAt"`
	Query     struct {
		Text     string `json:"text"`
		Redacted bool   `json:"redacted"`
	} `json:"query"`
	Summary  ReplaySummary     `json:"summary"`
	Stages   []ReplayStageInfo `json:"stages"`
	Nodes    []ReplayNode      `json:"nodes"`
	Edges    []ReplayEdge      `json:"edges"`
	Events   []ReplayEvent     `json:"events"`
	Assembly struct {
		TotalBytes int             `json:"totalBytes"`
		Segments   []PromptSegment `json:"segments"`
	} `json:"assembly"`
	PrivacyBlocks []ReplayPrivacyBlock `json:"privacyBlocks"`
	SelfNotes     []ReplaySelfNote     `json:"selfNotes"`
	JEVDecisions  []ReplayJEVDecision  `json:"jevDecisions"`
	CacheXRay     *CacheXRayReport     `json:"cacheXRay"`
	Coverage      struct {
		Partial bool           `json:"partial"`
		Gaps    []string       `json:"gaps"`
		Omitted map[string]int `json:"omitted"`
	} `json:"coverage"`
}

// ReplayInput deliberately excludes reference previews, run output and action
// descriptions. The graph needs only the kinds and counts of those records.
type ReplayInput struct {
	ID, Query                                string
	At                                       time.Time
	Summary                                  ReplaySummary
	References                               []ReplayReference
	Actions                                  int
	PromptJSON, RequestMeta, ExecutionTiming json.RawMessage
	CacheXRay                                *CacheXRayReport
	Incomplete                               bool
}

type ReplayReference struct {
	Kind, Origin, Privacy string
	Score                 *float64
}

type replayPrivacyBlockInput struct {
	ID      string `json:"id"`
	Stage   string `json:"stage"`
	StageID string `json:"stageId"`
	Drawer  string `json:"drawer"`
	Reason  string `json:"reason"`
	Count   int    `json:"count"`
}

type replayMetadata struct {
	PrivacyBlocks []replayPrivacyBlockInput
	ToolTraces    []struct {
		Tool, Kind, Origin, MemoryOrigin string
		Count, Round                     int
	}
}

var replayAlias = regexp.MustCompile(`^[MS][0-9]+$`)
var storageNames = regexp.MustCompile(`(?i)model_calls|model_call_payloads|model_usage|desk_turns|execution_timings|action_log`)

// MarshalJSON also covers provider-defined names and labels inside the
// embedded report. The fixed replacement cannot introduce JSON syntax.
func (b ObserveReplayBundle) MarshalJSON() ([]byte, error) {
	type wire ObserveReplayBundle
	raw, err := json.Marshal(wire(b))
	if err != nil {
		return nil, err
	}
	return storageNames.ReplaceAllLiteral(raw, []byte("[redacted]")), nil
}

func BuildReplayBundle(in ReplayInput) ObserveReplayBundle {
	key := sha256.Sum256([]byte(in.ID))
	b := ObserveReplayBundle{Schema: "coyume.replay/v1", ID: fmt.Sprintf("%x", key[:16]), CreatedAt: in.At.UTC().Format(time.RFC3339Nano),
		Summary: in.Summary, Edges: []ReplayEdge{}, Events: []ReplayEvent{}, PrivacyBlocks: []ReplayPrivacyBlock{}, SelfNotes: []ReplaySelfNote{}, JEVDecisions: []ReplayJEVDecision{}}
	b.Summary.Currency = "USD"
	b.Coverage.Gaps = []string{}
	b.Coverage.Omitted = map[string]int{}
	b.Assembly.Segments = []PromptSegment{}
	if in.Incomplete {
		b.gap("incomplete_trace")
	}
	var prompt struct{ JEV *contextbuilder.JEVTrace }
	if len(in.PromptJSON) > 0 && json.Unmarshal(in.PromptJSON, &prompt) != nil {
		b.gap("invalid_review")
	}
	var meta replayMetadata
	invalidMeta := len(in.RequestMeta) > 0 && json.Unmarshal(in.RequestMeta, &meta) != nil
	if invalidMeta {
		b.gap("invalid_metadata")
	}
	b.collectBarriers(meta, in.References)
	b.Query.Text = in.Query
	if b.Query.Text == "" && prompt.JEV != nil {
		b.Query.Text = prompt.JEV.Query
	}
	if invalidMeta || b.Query.Text == "" || len(b.PrivacyBlocks) > 0 || storageNames.MatchString(b.Query.Text) {
		b.Query.Text = ""
		b.Query.Redacted = true
	}
	if in.CacheXRay != nil {
		report := *in.CacheXRay
		// A diff can quote the previous turn. Never include excerpts in a
		// privacy-filtered export, even if the current request was already masked.
		if report.Divergence != nil && (invalidMeta || len(b.PrivacyBlocks) > 0 || len(b.SelfNotes) > 0) {
			d := *report.Divergence
			d.Window.Curr, d.Window.Prev = []DiffLine{}, []DiffLine{}
			report.Divergence = &d
		}
		b.CacheXRay = &report
		b.Assembly.Segments = append(b.Assembly.Segments, report.Segments.Current...)
		for _, s := range b.Assembly.Segments {
			b.Assembly.TotalBytes += s.EndByte - s.StartByte
		}
		if report.Status != "complete" {
			b.gap(report.Status)
		}
	} else {
		b.gap("missing_call")
	}
	b.review(prompt.JEV)
	b.chapters(in.ExecutionTiming, prompt.JEV)
	b.graph(in, len(meta.ToolTraces))
	return b
}

func (b *ObserveReplayBundle) gap(code string) {
	b.Coverage.Partial = true
	if !slices.Contains(b.Coverage.Gaps, code) {
		b.Coverage.Gaps = append(b.Coverage.Gaps, code)
	}
}

func (b *ObserveReplayBundle) collectBarriers(meta replayMetadata, refs []ReplayReference) {
	counts := map[string]int{}
	for _, block := range meta.PrivacyBlocks {
		drawer := block.Drawer
		if drawer != "vault" && drawer != "private" {
			drawer = block.Reason
		}
		if drawer != "vault" && drawer != "private" {
			b.gap("unknown_privacy")
			drawer = "private"
		}
		counts[drawer] += max(1, block.Count)
	}
	note := func(kind string, round, hits int) {
		if !selfmemory.SelfKind(kind).Valid() {
			kind = selfmemory.OriginSystemSelf
		}
		b.SelfNotes = append(b.SelfNotes, ReplaySelfNote{fmt.Sprintf("self-%d", len(b.SelfNotes)+1), "guard", round, kind, max(0, hits)})
	}
	for _, tr := range meta.ToolTraces {
		if tr.Tool == "self_read_diary" || tr.Origin == selfmemory.OriginSystemSelf || tr.MemoryOrigin == selfmemory.OriginSystemSelf || tr.Kind == selfmemory.OriginSystemSelf {
			note(tr.Kind, tr.Round, tr.Count)
		}
	}
	for _, ref := range refs {
		if ref.Privacy == "vault" || ref.Privacy == "private" {
			counts[ref.Privacy]++
		} else if ref.Origin == selfmemory.OriginSystemSelf || ref.Kind == selfmemory.OriginSystemSelf {
			note(ref.Kind, 0, 1)
		}
	}
	for _, drawer := range []string{"vault", "private"} {
		if counts[drawer] > 0 {
			b.PrivacyBlocks = append(b.PrivacyBlocks, ReplayPrivacyBlock{"guard-" + drawer, "guard", drawer, drawer, counts[drawer]})
		}
	}
}

func (b *ObserveReplayBundle) review(j *contextbuilder.JEVTrace) {
	if j == nil {
		return
	}
	if j.Fallback != "" {
		b.gap("review_fallback")
		return
	}
	// Open aliases also appear in keep. Emit one final decision per alias.
	seen := map[string]bool{}
	for _, group := range []struct {
		decision string
		aliases  []string
	}{{"open", j.Open}, {"keep", j.Keep}, {"dropped", j.Dropped}} {
		for _, alias := range group.aliases {
			if seen[alias] {
				continue
			}
			if !replayAlias.MatchString(alias) {
				b.gap("unknown_alias")
				continue
			}
			seen[alias] = true
			b.JEVDecisions = append(b.JEVDecisions, ReplayJEVDecision{Alias: alias, Decision: group.decision})
		}
	}
}

// Chapter times are logical subdivisions. Use measured preparation and
// review times where present. Do not report invented durations as call usage.
func (b *ObserveReplayBundle) chapters(raw json.RawMessage, j *contextbuilder.JEVTrace) {
	var timing struct{ TotalMS, PrepareMS int64 }
	if len(raw) > 0 && json.Unmarshal(raw, &timing) != nil {
		b.gap("invalid_timing")
	}
	total := timing.TotalMS
	if total <= 0 {
		total = b.Summary.DurationMS
	}
	if total <= 0 {
		b.gap("missing_timing")
		total = 5000
	}
	prepare := timing.PrepareMS
	if prepare <= 0 || prepare >= total {
		prepare = total * 4 / 5
	}
	sieve := prepare / 4
	if j != nil && j.DurationMS > 0 {
		sieve = min(prepare, j.DurationMS)
	}
	before := prepare - sieve
	ends := []int64{before / 4, before * 3 / 4, before, prepare, total}
	start := int64(0)
	for i, s := range []struct{ id, label string }{{"origin", "问题来源"}, {"expand", "记忆展开"}, {"guard", "隐私检查"}, {"sieve", "证据筛选"}, {"assemble", "提示词组装"}} {
		status := "complete"
		if i == 3 && j == nil {
			status = "skipped"
		}
		if i == 3 && j != nil && j.Fallback != "" || i == 4 && len(b.Assembly.Segments) == 0 {
			status = "partial"
		}
		b.Stages = append(b.Stages, ReplayStageInfo{s.id, s.label, start, ends[i], ends[i] - start, status})
		start = ends[i]
	}
}

func (b *ObserveReplayBundle) graph(in ReplayInput, toolCount int) {
	const limit = 50
	events := make([][]ReplayEvent, len(b.Stages))
	add := func(stage int, n ReplayNode, via, blocked string) bool {
		if len(b.Nodes) >= limit {
			b.Coverage.Omitted["nodes"]++
			return false
		}
		n.Stage = b.Stages[stage].ID
		if n.Lane == "" {
			n.Lane = "main"
		}
		b.Nodes = append(b.Nodes, n)
		events[stage] = append(events[stage], ReplayEvent{Kind: "node_on", NodeID: n.ID})
		if via != "" {
			e := ReplayEdge{ID: "edge-" + n.ID, From: "origin", To: n.ID, Via: via}
			kind := "edge_run"
			if blocked != "" {
				e.Blocked = &ReplayBarrier{Reason: blocked}
				kind = "edge_block"
			}
			b.Edges = append(b.Edges, e)
			events[stage] = append(events[stage], ReplayEvent{Kind: kind, EdgeID: e.ID})
		}
		return true
	}
	attrs := map[string]int{}
	if toolCount > 0 {
		attrs["toolCalls"] = toolCount
	}
	if in.Actions > 0 {
		attrs["actions"] = in.Actions
	}
	add(0, ReplayNode{ID: "origin", Kind: "origin", Label: "本次请求", Attrs: attrs}, "", "")
	for _, p := range b.PrivacyBlocks {
		add(2, ReplayNode{ID: p.ID, Kind: "memory", Label: "已拦截", Privacy: p.Drawer, Attrs: map[string]int{"count": p.Count}}, "hop", p.Reason)
	}
	for _, note := range b.SelfNotes {
		add(2, ReplayNode{ID: note.ID, Kind: "note", Label: "助手日记", Lane: "self", Attrs: map[string]int{"hits": note.Hits}}, "hop", "self_terminal")
	}
	var packets []ReplayEvent
	for _, d := range b.JEVDecisions {
		if !add(1, ReplayNode{ID: d.Alias, Kind: "memory", Label: d.Alias, Sieve: d.Decision}, "vector", "") {
			continue
		}
		events[3] = append(events[3], ReplayEvent{Kind: "sieve", NodeID: d.Alias, Verdict: d.Decision})
		if d.Decision != "dropped" {
			packet := ReplayEvent{Kind: "assemble", NodeID: d.Alias, Verdict: d.Decision}
			prefix := "vector"
			if strings.HasPrefix(d.Alias, "S") {
				prefix = "sources"
			}
			for _, s := range b.Assembly.Segments {
				if strings.HasPrefix(s.ID, prefix) || s.ID == "dynamic" {
					packet.SegmentID = s.ID
					break
				}
			}
			packets = append(packets, packet)
		}
	}
	segmentNodes := map[string]string{}
	for i, s := range b.Assembly.Segments {
		id := fmt.Sprintf("segment-%d", i+1)
		if add(4, ReplayNode{ID: id, Kind: "segment", Label: s.Label, Attrs: map[string]int{"bytes": s.EndByte - s.StartByte}}, "assemble", "") {
			segmentNodes[s.ID] = id
			events[4] = append(events[4], ReplayEvent{Kind: "assemble", NodeID: id, SegmentID: s.ID})
		}
	}
	for _, packet := range packets {
		if target := segmentNodes[packet.SegmentID]; target != "" {
			e := ReplayEdge{ID: "packet-" + packet.NodeID, From: packet.NodeID, To: target, Via: "assemble"}
			b.Edges = append(b.Edges, e)
			events[4] = append(events[4], ReplayEvent{Kind: "edge_run", EdgeID: e.ID})
			packet.EdgeID = e.ID
		}
		events[4] = append(events[4], packet)
	}
	for i, r := range in.References {
		if r.Origin == selfmemory.OriginSystemSelf || r.Kind == selfmemory.OriginSystemSelf || r.Privacy == "vault" || r.Privacy == "private" {
			continue
		}
		n := ReplayNode{ID: fmt.Sprintf("ref-%d", i+1), Kind: "memory", Label: "记忆", Score: r.Score}
		if r.Privacy == "work" || r.Privacy == "public" {
			n.Privacy = r.Privacy
		}
		via := "vector"
		if r.Kind == "entity" {
			n.Kind, n.Label, via = "entity", "实体", "hop"
		}
		add(1, n, via, "")
	}
	if count := b.Coverage.Omitted["nodes"]; count > 0 {
		b.gap("node_limit")
		attrs["overflow"] = count
	}
	for i, group := range events {
		stage := b.Stages[i]
		for k, e := range group {
			e.T = stage.StartMS + stage.DurationMS*int64(k)/int64(len(group))
			e.DurMS = stage.DurationMS / int64(len(group))
			b.Events = append(b.Events, e)
		}
	}
}
