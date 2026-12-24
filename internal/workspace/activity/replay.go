package activity

import (
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/contextbuilder"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace/roles"
	"github.com/soaringjerry/PCAS/internal/workspace/selfmemory"
)

type ReplaySummary struct {
	Model             string  `json:"model"`
	Role              string  `json:"role"`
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
	Timing     string `json:"timing"` // Duration only. Event offsets are logical.
}

type ReplayNode struct {
	ID       string         `json:"id"`
	Label    string         `json:"label"`
	Kind     string         `json:"kind"`
	Lane     string         `json:"lane"`
	Stage    string         `json:"stage"`
	Score    *float64       `json:"score,omitempty"`
	Privacy  string         `json:"privacy,omitempty"`
	Sieve    string         `json:"sieve,omitempty"`
	Attrs    map[string]int `json:"attrs,omitempty"`
	Alias    string         `json:"alias,omitempty"`
	GraphKey string         `json:"graphKey,omitempty"`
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
	Basis   string         `json:"basis"`
	Blocked *ReplayBarrier `json:"blocked,omitempty"`
	Weight  *float64       `json:"weight,omitempty"`
}

type ReplayEvent struct {
	T         int64  `json:"t"`
	Stage     string `json:"stage"`
	Kind      string `json:"kind"`
	NodeID    string `json:"nodeId,omitempty"`
	EdgeID    string `json:"edgeId,omitempty"`
	DurMS     int64  `json:"durMs,omitempty"`
	Verdict   string `json:"verdict,omitempty"`
	SegmentID string `json:"segmentId,omitempty"`
}

type ReplayPrivacyBlock struct {
	ID            string `json:"id"`
	StageID       string `json:"stageId"`
	Drawer        string `json:"drawer"`
	Reason        string `json:"reason"`
	Count         int    `json:"count"`
	RecordedCount int    `json:"recordedCount"`
	CurrentCount  int    `json:"currentCount"`
}

type ReplaySelfNote struct {
	ID        string `json:"id"`
	StageID   string `json:"stageId"`
	Round     int    `json:"round"`
	Kind      string `json:"kind"`
	Hits      int    `json:"hits"`
	Source    string `json:"source"`
	HitsKnown bool   `json:"hitsKnown"`
	entityKey string
}

type ReplayJEVDecision struct {
	Alias     string `json:"alias"`
	Decision  string `json:"decision"`
	Label     string `json:"label,omitempty"`
	RefNodeID string `json:"refNodeId,omitempty"`
	SegmentID string `json:"segmentId,omitempty"`
}

type ObserveReplayBundle struct {
	ownerQuery    string
	ContextEvents []ReplayContextEvent `json:"contextEvents,omitempty"`
	ownerEvents   []ReplayContextEvent
	// Keep workspace identities out of normal v1 serialization. Only the
	// authenticated online view can opt in to a copy with live links.
	graphKeys     map[string]string
	details       []ReplayMemoryDetail
	MemoryDetails []ReplayMemoryDetail `json:"memoryDetails,omitempty"`
	Schema        string               `json:"schema"`
	ID            string               `json:"id"`
	CreatedAt     string               `json:"createdAt"`
	Query         struct {
		Text     string `json:"text"`
		Redacted bool   `json:"redacted"`
	} `json:"query"`
	Summary  ReplaySummary     `json:"summary"`
	Rounds   []ReplayRoundInfo `json:"rounds,omitempty"`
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

// ReplayInput excludes run output, action descriptions and blocked previews.
type ReplayInput struct {
	ContextEvents                            []memory.ContextEvent `json:"-"`
	ContextReferences                        []ReplayReference     `json:"-"`
	ID, Query                                string
	At                                       time.Time
	Summary                                  ReplaySummary
	References                               []ReplayReference
	ToolReferences                           []ReplayReference     `json:"-"`
	ToolRefs                                 [][]memory.Ref        `json:"-"`
	ToolLinks                                [][]memory.RecallLink `json:"-"`
	RecallLinks                              []memory.RecallLink   `json:"-"`
	Actions                                  int
	PromptJSON, RequestMeta, ExecutionTiming json.RawMessage
	CacheXRay                                *CacheXRayReport
	Incomplete                               bool
	// Only the positions of verified candidate lines cross the replay boundary.
	candidateSegments map[string]string
	inputMarks        map[memory.Ref][]replayInputMark
	openSources       map[string]bool
	reviewFallback    bool
	missing           []ReplayReference
	candidateAliases  []string
}

type ReplayReference struct {
	ReviewPath                                     string `json:"-"`
	Kind, Origin, Privacy, Label, Alias, EntityKey string
	Score                                          *float64
	GraphKey                                       string     `json:"-"`
	DetailKey                                      string     `json:"-"`
	RecallRef                                      memory.Ref `json:"-"`
	Source                                         string     `json:"-"`
	Unavailable                                    bool       `json:"-"`
	preview                                        string
}

func (r ReplayReference) terminal() bool {
	return r.Privacy == "vault" || r.Privacy == "private" || r.Origin == selfmemory.OriginSystemSelf || r.Kind == selfmemory.OriginSystemSelf
}

func replayLabel(text string) string {
	return replayText(text, 24)
}

func replayText(text string, limit int) string {
	text = contextbuilder.FoldLongURLs(contextbuilder.HideIdentifiers(text))
	line := strings.Join(strings.Fields(storageNames.ReplaceAllString(text, "[redacted]")), " ")
	if runes := []rune(line); len(runes) > limit {
		return string(runes[:limit-1]) + "…"
	}
	return line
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
	PrivacyBlocks    []replayPrivacyBlockInput
	ToolTraces       []replayToolTrace
	RoundUsages      []replayRoundInput
	RoundTranscripts []replayRoundInput
}

var replayAlias = regexp.MustCompile(`^[MS][0-9]+$`)

// A storage preview can end partway through an identifier.
var clippedReplayID = regexp.MustCompile(`(?i)[0-9a-f]{8}-(?:[0-9a-f]{4}-){0,3}[0-9a-f]{0,12}$`)
var storageNames = regexp.MustCompile(`(?i)model_calls|model_call_payloads|model_usage|desk_turns|execution_timings|action_log`)

// LocateCandidates records only the segment containing a unique, complete
// reader line in this turn's input. The same alias in history, an excerpt or
// the user's request is not evidence that a pointer made it into the prompt.
func (in *ReplayInput) LocateCandidates(call CacheCall, review *contextbuilder.JEVTrace) {
	if in.CacheXRay == nil || review == nil || review.Fallback != "" {
		return
	}
	in.candidateSegments = make(map[string]string)
	in.openSources = make(map[string]bool)
	for _, c := range review.Candidates {
		if !replayAlias.MatchString(c.ID) || !strings.HasPrefix(c.Line, c.ID+" | ") {
			continue
		}
		at := strings.Index(call.ModelInput, c.Line)
		if at < 0 || at > 0 && call.ModelInput[at-1] != '\n' || strings.LastIndex(call.ModelInput, c.Line) != at {
			continue
		}
		at += len(call.Instructions)
		for _, s := range in.CacheXRay.Segments.Current {
			if s.Role != "tail" || s.StartByte > at || s.EndByte < at+len(c.Line) {
				continue
			}
			if s.ID == "dynamic" || strings.HasPrefix(s.ID, "vector") || strings.HasPrefix(s.ID, "sources") {
				in.candidateSegments[c.ID] = s.ID
				end := min(s.EndByte-len(call.Instructions), len(call.ModelInput))
				in.openSources[c.ID] = originalFollows(call.ModelInput[:end], at+len(c.Line)-len(call.Instructions), c.ID)
			}
			break
		}
	}
}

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
	if b.Summary.Role == "" && b.Summary.Kind != "" {
		var stage string
		if in.CacheXRay != nil {
			stage = in.CacheXRay.Current.Stage
		}
		b.Summary.Role = roles.FunctionToRoleKey(b.Summary.Kind, stage)
	}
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
	if !invalidMeta && in.ToolRefs != nil {
		for i := range meta.ToolTraces {
			// A mismatched or incomplete journal is not a legacy read.
			meta.ToolTraces[i].Query = ""
			if len(in.ToolRefs) == len(meta.ToolTraces) {
				meta.ToolTraces[i].refs = in.ToolRefs[i]
				if len(in.ToolLinks) == len(in.ToolRefs) && in.ToolRefs[i] != nil && meta.ToolTraces[i].Round > 0 {
					meta.ToolTraces[i].links = in.ToolLinks[i]
				}
			}
		}
	}
	b.Rounds, meta.ToolTraces = meta.replayRounds()
	sensitive := b.contextBarriers(meta, &in)
	b.Query.Text = in.Query
	if b.Query.Text == "" && prompt.JEV != nil {
		b.Query.Text = prompt.JEV.Query
	}
	if invalidMeta || sensitive || b.Query.Text == "" || len(b.PrivacyBlocks) > 0 || storageNames.MatchString(b.Query.Text) {
		b.Query.Text = ""
		b.Query.Redacted = true
	}
	if in.CacheXRay != nil {
		report := *in.CacheXRay
		// A diff can quote the previous turn. Never include excerpts in a
		// privacy-filtered export, even if the current request was already masked.
		if report.Divergence != nil && (invalidMeta || sensitive || len(b.PrivacyBlocks) > 0 || len(b.SelfNotes) > 0) {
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
	if invalidMeta {
		// No reliable classification for any previews.
		in.References = nil
	}
	b.review(prompt.JEV, in.References, in.candidateSegments)
	in.reviewFallback = prompt.JEV != nil && prompt.JEV.Fallback != "" && prompt.JEV.Fallback != "skipped" && !slices.Contains(b.Coverage.Gaps, "invalid_review")
	// A fallback can still have a recorded candidate list, but no verdicts
	// or trustworthy mapping to the answer's references. Retain only aliases.
	if prompt.JEV != nil && !invalidMeta && !slices.Contains(b.Coverage.Gaps, "invalid_review") &&
		len(b.PrivacyBlocks) == 0 && len(b.SelfNotes) == 0 {
		for _, c := range prompt.JEV.Candidates {
			if replayAlias.MatchString(c.ID) && strings.HasPrefix(c.Line, c.ID+" | ") {
				in.candidateAliases = append(in.candidateAliases, c.ID)
			}
		}
	}
	b.chapters(in.ExecutionTiming, prompt.JEV)
	b.graph(in)
	return b
}

func (b *ObserveReplayBundle) gap(code string) {
	b.Coverage.Partial = true
	if !slices.Contains(b.Coverage.Gaps, code) {
		b.Coverage.Gaps = append(b.Coverage.Gaps, code)
	}
}

func (b *ObserveReplayBundle) collectBarriers(meta replayMetadata, refs []ReplayReference) {
	recorded, current := map[string]int{}, map[string]int{}
	for _, block := range meta.PrivacyBlocks {
		drawer := block.Drawer
		if drawer != "vault" && drawer != "private" {
			drawer = block.Reason
		}
		if drawer != "vault" && drawer != "private" {
			b.gap("unknown_privacy")
			drawer = "private"
		}
		recorded[drawer] += max(1, block.Count)
	}
	note := func(kind, source string, round int, hits *int, entityKey string) {
		if !selfmemory.SelfKind(kind).Valid() {
			kind = selfmemory.OriginSystemSelf
		}
		entry := ReplaySelfNote{
			ID:        fmt.Sprintf("self-%d", len(b.SelfNotes)+1),
			StageID:   "guard",
			Round:     round,
			Kind:      kind,
			Source:    source,
			entityKey: entityKey,
		}
		if hits != nil && *hits >= 0 {
			entry.Hits, entry.HitsKnown = *hits, true
		}
		if source == "tool" && slices.ContainsFunc(b.Rounds, func(r ReplayRoundInfo) bool { return r.Round == round }) {
			entry.StageID = "rounds"
		}
		b.SelfNotes = append(b.SelfNotes, entry)
	}
	for _, tr := range meta.ToolTraces {
		if tr.self() {
			note(tr.Kind, "tool", tr.Round, tr.Count, "")
		}
	}
	for _, ref := range refs {
		if ref.Origin == selfmemory.OriginSystemSelf || ref.Kind == selfmemory.OriginSystemSelf {
			source := "reference"
			if ref.EntityKey != "" {
				source = "related"
			}
			note(ref.Kind, source, 0, nil, ref.EntityKey)
		} else if ref.Privacy == "vault" || ref.Privacy == "private" {
			current[ref.Privacy]++
		}
	}
	for _, drawer := range []string{"vault", "private"} {
		if count := recorded[drawer] + current[drawer]; count > 0 {
			// Preserve the v1 total. Current drawer classifications can change
			// after the call and do not describe what was filtered at the time.
			b.PrivacyBlocks = append(b.PrivacyBlocks, ReplayPrivacyBlock{
				ID: "guard-" + drawer, StageID: "guard", Drawer: drawer, Reason: drawer, Count: count,
				RecordedCount: recorded[drawer], CurrentCount: current[drawer],
			})
		}
	}
}

func (b *ObserveReplayBundle) review(j *contextbuilder.JEVTrace, refs []ReplayReference, segments map[string]string) {
	if j == nil || j.Fallback == "skipped" {
		return
	}
	if j.Fallback != "" {
		b.gap("review_fallback")
		return
	}
	// A clipped preview is not an identity. Use only aliases verified against
	// the reader journal. Keep an unlinked decision for a legacy trace.
	labels := map[string]string{}
	blocked := map[string]bool{}
	for _, ref := range refs {
		if ref.terminal() && !(ref.Privacy == "private" && ref.DetailKey != "") {
			blocked[ref.Alias] = true
			continue
		}
		if replayAlias.MatchString(ref.Alias) {
			labels[ref.Alias] = replayLabel(ref.Label)
		}
	}
	// Open aliases also appear in keep. Emit one final decision per alias.
	seen := map[string]bool{}
	for _, group := range []struct {
		decision string
		aliases  []string
	}{{"open", j.Open}, {"keep", j.Keep}, {"dropped", j.Dropped}} {
		for _, alias := range group.aliases {
			if seen[alias] || blocked[alias] {
				continue
			}
			if !replayAlias.MatchString(alias) {
				b.gap("unknown_alias")
				continue
			}
			seen[alias] = true
			if _, linked := labels[alias]; !linked && len(j.Candidates) > 0 {
				b.gap("unlinked_review")
			}
			d := ReplayJEVDecision{Alias: alias, Decision: group.decision, Label: labels[alias]}
			if d.Decision != "dropped" {
				d.SegmentID = segments[alias]
			}
			b.JEVDecisions = append(b.JEVDecisions, d)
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
	type chapter struct{ id, label string }
	steps := []chapter{{"origin", "问题来源"}, {"expand", "记忆展开"}, {"guard", "隐私检查"}, {"sieve", "证据筛选"}, {"assemble", "提示词组装"}}
	if len(b.Rounds) > 0 {
		// One logical slot for assembly and one per model turn.
		ends[4] = prepare + (total-prepare)/int64(1+len(b.Rounds))
		ends = append(ends, total)
		steps = append(steps, chapter{"rounds", "多轮查证"})
	}
	start := int64(0)
	for i, s := range steps {
		status := "complete"
		if i == 3 {
			switch {
			case j != nil && j.Fallback == "skipped":
				status = "skipped"
			case j == nil || j.Fallback != "":
				status = "partial"
			}
		}
		if i == 4 && len(b.Assembly.Segments) == 0 {
			status = "partial"
		}
		timing := "logical"
		if i == 3 && j != nil && j.DurationMS > 0 && j.DurationMS <= prepare {
			timing = "measured"
		}
		b.Stages = append(b.Stages, ReplayStageInfo{s.id, s.label, start, ends[i], ends[i] - start, status, timing})
		start = ends[i]
	}
}

// Recover the recorded paths only when both exact versions are visible.
// A graph relationship at replay time or a matching label proves no hop.
func recordedRoutes(shown []ReplayReference, links []memory.RecallLink) ([]ReplayReference, map[memory.Ref]memory.RecallLink) {
	if len(links) == 0 {
		return shown, nil
	}
	visible := make(map[memory.Ref]*ReplayReference, len(shown))
	for i := range shown {
		r := &shown[i]
		k := r.RecallRef
		if (r.Privacy == "work" || r.Privacy == "public") && r.validGraphKey() &&
			k.Version > 0 && string(k.Kind) == r.Kind && strings.HasSuffix(r.GraphKey, ":"+string(k.ID)) {
			if _, duplicate := visible[k]; duplicate {
				visible[k] = nil
			} else {
				visible[k] = r
			}
		}
	}
	allowed := func(k memory.Ref) bool { return visible[k] != nil }
	routes := make(map[memory.Ref]memory.RecallLink, len(links))
	seen := map[memory.Ref]bool{}
	for _, l := range links {
		if seen[l.To] {
			delete(routes, l.To)
			continue
		}
		seen[l.To] = true
		if l.Visible(allowed) {
			routes[l.To] = l
		}
	}
	// Keep each path together before clipping. A child cannot displace its
	// parent, and a cyclic journal cannot invent an arbitrary starting point.
	ordered := make([]ReplayReference, 0, len(shown))
	added := map[memory.Ref]bool{}
	for _, r := range shown {
		if routes[r.RecallRef].Via != "hop" {
			continue
		}
		var path []memory.Ref
		for k := r.RecallRef; !added[k]; k = routes[k].From {
			if len(path) > len(routes) {
				return shown, nil
			}
			path = append(path, k)
			if routes[k].Via != "hop" {
				break
			}
		}
		for _, k := range slices.Backward(path) {
			ordered = append(ordered, *visible[k])
			added[k] = true
		}
	}
	for _, r := range shown {
		if !added[r.RecallRef] {
			ordered = append(ordered, r)
		}
	}
	return ordered, routes
}

// Prefer named entities and reviewed evidence, then ranked claims and
// sources. Stable ties preserve the retrieval order.
func (b *ObserveReplayBundle) expansion(in ReplayInput) ([]ReplayReference, map[memory.Ref]memory.RecallLink) {
	var shown []ReplayReference
	for _, r := range in.References {
		if !r.terminal() {
			shown = append(shown, r)
		}
	}
	priority := func(r ReplayReference) int {
		switch {
		case r.Label == "":
			return 0
		case r.Kind == "entity":
			return 4
		case replayAlias.MatchString(r.Alias):
			return 3
		case r.Kind == "source" || r.Kind == "claim":
			return 2
		default:
			return 1
		}
	}
	slices.SortStableFunc(shown, func(a, c ReplayReference) int {
		if order := cmp.Compare(priority(c), priority(a)); order != 0 {
			return order
		}
		if a.Score != nil && c.Score != nil {
			return cmp.Compare(*c.Score, *a.Score)
		}
		if a.Score != nil {
			return -1
		}
		if c.Score != nil {
			return 1
		}
		return 0
	})
	shown, routes := recordedRoutes(shown, in.RecallLinks)
	const limit = 10
	b.collectMemoryDetails(in, shown, routes, limit)
	if len(shown) > limit {
		b.Coverage.Omitted["nodes"] += len(shown) - limit
		shown = shown[:limit]
	}
	return shown, routes
}

func (b *ObserveReplayBundle) graph(in ReplayInput) {
	events := make([][]ReplayEvent, len(b.Stages))
	add := func(stage int, n ReplayNode) {
		n.Stage = b.Stages[stage].ID
		if n.Lane == "" {
			n.Lane = "main"
		}
		b.Nodes = append(b.Nodes, n)
		events[stage] = append(events[stage], ReplayEvent{Kind: "node_on", NodeID: n.ID})
	}
	link := func(stage int, from, to, via, basis, blocked string) string {
		e := ReplayEdge{ID: "edge-" + from + "-" + to, From: from, To: to, Via: via, Basis: basis}
		kind := "edge_run"
		if blocked != "" {
			e.Blocked = &ReplayBarrier{Reason: blocked}
			kind = "edge_block"
		}
		b.Edges = append(b.Edges, e)
		events[stage] = append(events[stage], ReplayEvent{Kind: kind, EdgeID: e.ID})
		return e.ID
	}
	attrs := map[string]int{}
	roundNodes := len(b.Rounds)
	for _, r := range b.Rounds {
		attrs["toolCalls"] += r.ToolCount
		roundNodes += r.ToolCount
	}
	if in.Actions > 0 {
		attrs["actions"] = in.Actions
	}
	label := "本次请求"
	if !b.Query.Redacted {
		label += " · " + replayLabel(b.Query.Text)
	}
	add(0, ReplayNode{ID: "origin", Kind: "origin", Label: label, Attrs: attrs})
	var expanded []string
	entityNodes := map[string]string{}
	refNodes := map[string]string{}
	shown, routes := b.expansion(in)
	activated := map[memory.Ref]string{}
	for i, ref := range shown {
		n := ReplayNode{ID: fmt.Sprintf("ref-%d", i+1), Kind: "memory", Label: replayLabel(ref.Label), Score: ref.Score}
		if replayAlias.MatchString(ref.Alias) {
			n.Alias = ref.Alias
			refNodes[ref.Alias] = n.ID
		}
		if ref.Kind == "entity" {
			n.Kind = "entity"
			if ref.EntityKey != "" {
				entityNodes[ref.EntityKey] = n.ID
			}
		}
		if ref.Privacy == "work" || ref.Privacy == "public" {
			n.Privacy = ref.Privacy
		}
		if n.Label == "" {
			n.Label = fmt.Sprintf("召回条目 %d", i+1)
			if replayAlias.MatchString(ref.Alias) {
				n.Label = ref.Alias
			}
		}
		add(1, n)
		parent, via := "origin", "hop"
		if route, ok := routes[ref.RecallRef]; ok {
			via = route.Via
			if via == "hop" {
				parent = activated[route.From]
			}
		}
		link(1, parent, n.ID, via, "recorded", "")
		activated[ref.RecallRef] = n.ID
		expanded = append(expanded, n.ID)
	}

	gate := "隐私检查"
	for _, p := range b.PrivacyBlocks {
		if p.Drawer == "vault" {
			gate = "保险箱隔离"
			break
		}
	}
	add(2, ReplayNode{ID: "guard", Kind: "memory", Label: gate})
	if len(expanded) == 0 {
		expanded = []string{"origin"}
	}
	for _, id := range expanded {
		link(2, id, "guard", "hop", "logical", "")
	}
	// Withheld vault references and redacted private exports never copy raw text into the bundle.
	for _, p := range b.PrivacyBlocks {
		label := "私人记忆已脱敏"
		if p.Drawer == "vault" {
			label = "保险箱隔离"
			if p.RecordedCount > 0 && p.CurrentCount == 0 {
				label = "保险箱拦截"
			}
		}
		add(2, ReplayNode{ID: p.ID, Kind: "memory", Label: fmt.Sprintf("%s (%d)", label, p.Count), Privacy: p.Drawer, Attrs: map[string]int{
			"count": p.Count, "recordedCount": p.RecordedCount, "currentCount": p.CurrentCount,
		}})
		link(2, "origin", p.ID, "hop", "logical", p.Reason)
	}
	// Reserve space for the four cache layers and at least one sieve node.
	reserve := min(roundNodes, replayNodeLimit-len(b.Nodes)-5-min(len(b.SelfNotes), 1))
	beforeAssembly := replayNodeLimit - 4 - reserve
	needsPass := len(b.JEVDecisions) == 0 || b.JEVDecisions[0].Decision == "dropped" // kept decisions come first
	decisionBudget := beforeAssembly
	if needsPass {
		decisionBudget--
	}
	for _, note := range b.SelfNotes {
		if note.StageID == "rounds" {
			continue
		}
		if len(b.Nodes) >= decisionBudget-len(b.JEVDecisions) {
			b.Coverage.Omitted["nodes"]++
			continue
		}
		fromID := "origin"
		basis := "recorded"
		if note.Source == "related" {
			basis = "related"
			if entityNodes[note.entityKey] == "" {
				b.Coverage.Omitted["nodes"]++
				continue
			}
			fromID = entityNodes[note.entityKey]
		}
		add(2, note.node())
		link(2, fromID, note.ID, "hop", basis, "self_terminal")
	}

	for i := range b.JEVDecisions {
		d := &b.JEVDecisions[i]
		d.RefNodeID = refNodes[d.Alias]
		if len(b.Nodes) >= decisionBudget {
			b.Coverage.Omitted["nodes"]++
			continue
		}
		label := d.Alias
		if d.Label != "" {
			label += " · " + d.Label
		}
		add(3, ReplayNode{ID: d.Alias, Kind: "memory", Label: label, Sieve: d.Decision, Alias: d.Alias})
		if d.RefNodeID != "" {
			link(3, d.RefNodeID, d.Alias, "hop", "recorded", "")
		} else {
			link(3, "guard", d.Alias, "hop", "logical", "")
		}
		events[3] = append(events[3], ReplayEvent{Kind: "sieve", NodeID: d.Alias, Verdict: d.Decision})
	}
	from := "guard"
	if needsPass {
		from = "pass"
		label := "直通（免筛）"
		if b.Stages[3].Status == "complete" {
			label = "无保留证据"
		} else if b.Stages[3].Status == "partial" {
			label = "无筛选记录"
			if slices.Contains(b.Coverage.Gaps, "review_fallback") {
				label = "筛选回退"
			}
		}
		add(3, ReplayNode{ID: from, Kind: "memory", Label: label})
		link(3, "guard", from, "hop", "logical", "")
	}

	sizes := map[string]int{}
	first := map[string]string{}
	for _, s := range b.Assembly.Segments {
		sizes[s.Role] += s.EndByte - s.StartByte
		if first[s.Role] == "" {
			first[s.Role] = s.ID
		}
	}
	for _, layer := range []struct{ id, label string }{
		{"bp1", "BP1 系统与工具"}, {"bp2", "BP2 静态底本"}, {"bp3", "BP3 对话历史"}, {"tail", "Tail 本轮动态"},
	} {
		add(4, ReplayNode{ID: layer.id, Kind: "segment", Label: layer.label, Attrs: map[string]int{"bytes": sizes[layer.id]}})
		if sizes[layer.id] > 0 {
			link(4, from, layer.id, "assemble", "logical", "")
		}
		events[4] = append(events[4], ReplayEvent{Kind: "assemble", NodeID: layer.id, SegmentID: first[layer.id]})
	}
	for _, d := range b.JEVDecisions {
		if d.SegmentID == "" || !slices.ContainsFunc(b.Nodes, func(n ReplayNode) bool { return n.ID == d.Alias }) {
			continue
		}
		edgeID := link(4, d.Alias, "tail", "assemble", "recorded", "")
		events[4] = append(events[4], ReplayEvent{Kind: "assemble", NodeID: d.Alias, Verdict: d.Decision, SegmentID: d.SegmentID, EdgeID: edgeID})
	}
	b.roundGraph(add, link)
	if count := b.Coverage.Omitted["nodes"]; count > 0 {
		b.gap("node_limit")
		attrs["overflow"] = count
	}
	for i, group := range events {
		stage := b.Stages[i]
		for k, e := range group {
			e.Stage = stage.ID
			e.T = stage.StartMS + stage.DurationMS*int64(k)/int64(len(group))
			e.DurMS = stage.DurationMS / int64(len(group))
			b.Events = append(b.Events, e)
		}
	}
}

func (note ReplaySelfNote) node() ReplayNode {
	label := selfNoteLabel(note.Kind)
	switch note.Source {
	case "tool":
		label += " · 本轮调用"
	case "related":
		label += " · 当前关联"
	default:
		label += " · 已记录引用"
	}
	return ReplayNode{ID: note.ID, Kind: "note", Label: label, Lane: "self", Attrs: map[string]int{
		"hits": note.Hits, "hitsKnown": replayFlag(note.HitsKnown), "round": note.Round,
		"fromTool": replayFlag(note.Source == "tool"), "related": replayFlag(note.Source == "related"),
	}}
}

func selfNoteLabel(kind string) string {
	switch selfmemory.SelfKind(kind) {
	case selfmemory.SharedExperience:
		return "助手日记 · 共同经历"
	case selfmemory.FeedbackTaste:
		return "助手日记 · 改稿口味"
	case selfmemory.IndependentView:
		return "助手日记 · 独立观点"
	case selfmemory.DreamJournal:
		return "助手日记 · 夜间自省"
	case selfmemory.CuriosityNote:
		return "助手日记 · 逛街见闻"
	default:
		return "助手日记"
	}
}
