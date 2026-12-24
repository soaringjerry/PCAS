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
	ID        string `json:"id"`
	StageID   string `json:"stageId"`
	Round     int    `json:"round"`
	Kind      string `json:"kind"`
	Hits      int    `json:"hits"`
	entityKey string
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
	Kind, Origin, Privacy, Label, Alias, EntityKey string
	Score                                          *float64
}

func (r ReplayReference) terminal() bool {
	return r.Privacy == "vault" || r.Privacy == "private" || r.Origin == selfmemory.OriginSystemSelf || r.Kind == selfmemory.OriginSystemSelf
}

func replayLabel(text string) string {
	text = contextbuilder.FoldLongURLs(contextbuilder.HideIdentifiers(text))
	line := strings.Join(strings.Fields(storageNames.ReplaceAllString(text, "[redacted]")), " ")
	if runes := []rune(line); len(runes) > 24 {
		return string(runes[:23]) + "…"
	}
	return line
}

// WithPreview never copies a protected record's text into a graph label.
func (r ReplayReference) WithPreview(text string) ReplayReference {
	switch {
	case r.Privacy == "vault":
		r.Label = "保险箱已拦截"
	case r.terminal():
		r.Label = ""
	default:
		r.Label = replayLabel(text)
	}
	return r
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
	b.Rounds, meta.ToolTraces = meta.replayRounds()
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
	if invalidMeta {
		// No reliable classification for any previews.
		in.References = nil
	}
	in.References = slices.Clone(in.References)
	b.review(prompt.JEV, in.References)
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
	note := func(kind string, round, hits int, entityKey string) {
		if !selfmemory.SelfKind(kind).Valid() {
			kind = selfmemory.OriginSystemSelf
		}
		b.SelfNotes = append(b.SelfNotes, ReplaySelfNote{
			ID:        fmt.Sprintf("self-%d", len(b.SelfNotes)+1),
			StageID:   "guard",
			Round:     round,
			Kind:      kind,
			Hits:      max(0, hits),
			entityKey: entityKey,
		})
	}
	for _, tr := range meta.ToolTraces {
		if tr.self() {
			note(tr.Kind, tr.Round, tr.Count, "")
		}
	}
	for _, ref := range refs {
		if ref.Origin == selfmemory.OriginSystemSelf || ref.Kind == selfmemory.OriginSystemSelf {
			note(ref.Kind, 0, 1, ref.EntityKey)
		} else if ref.Privacy == "vault" || ref.Privacy == "private" {
			counts[ref.Privacy]++
		}
	}
	for _, drawer := range []string{"vault", "private"} {
		if counts[drawer] > 0 {
			b.PrivacyBlocks = append(b.PrivacyBlocks, ReplayPrivacyBlock{"guard-" + drawer, "guard", drawer, drawer, counts[drawer]})
		}
	}
}

func (b *ObserveReplayBundle) review(j *contextbuilder.JEVTrace, refs []ReplayReference) {
	if j == nil || j.Fallback == "skipped" {
		return
	}
	if j.Fallback != "" {
		b.gap("review_fallback")
		return
	}
	// The journal stores references without aliases. Only match candidate
	// descriptions against visible previews, never export raw review lines.
	labels := map[string]string{}
	visible := map[string]int{}
	blocked := map[string]bool{}
	for i, ref := range refs {
		if ref.terminal() {
			blocked[ref.Alias] = true
			continue
		}
		if ref.Label == "" {
			continue
		}
		label := replayLabel(ref.Label)
		if _, exists := visible[label]; exists {
			visible[label] = -1 // a clipped label cannot disambiguate these references
		} else {
			visible[label] = i
		}
		if replayAlias.MatchString(ref.Alias) {
			labels[ref.Alias] = label
		}
	}
	for _, c := range j.Candidates {
		parts := strings.SplitN(c.Line, " | ", 4)
		if len(parts) == 4 && parts[0] == c.ID && labels[c.ID] == "" && !blocked[c.ID] {
			label := replayLabel(parts[3])
			if i, ok := visible[label]; ok && i >= 0 && refs[i].Alias == "" && replayAlias.MatchString(c.ID) {
				refs[i].Alias = c.ID
				labels[c.ID] = label
			}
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
			b.JEVDecisions = append(b.JEVDecisions, ReplayJEVDecision{Alias: alias, Decision: group.decision, Label: labels[alias]})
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
		if i == 3 && (j == nil || j.Fallback == "skipped") {
			status = "skipped"
		}
		if i == 3 && j != nil && j.Fallback != "" && j.Fallback != "skipped" || i == 4 && len(b.Assembly.Segments) == 0 {
			status = "partial"
		}
		b.Stages = append(b.Stages, ReplayStageInfo{s.id, s.label, start, ends[i], ends[i] - start, status})
		start = ends[i]
	}
}

// Prefer named entities and reviewed evidence, then ranked claims and
// sources. Stable ties preserve the retrieval order.
func (b *ObserveReplayBundle) expansion(refs []ReplayReference) []ReplayReference {
	var shown []ReplayReference
	for _, r := range refs {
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
	const limit = 10
	if len(shown) > limit {
		b.Coverage.Omitted["nodes"] += len(shown) - limit
		shown = shown[:limit]
	}
	return shown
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
	link := func(stage int, from, to, via, blocked string) string {
		e := ReplayEdge{ID: "edge-" + from + "-" + to, From: from, To: to, Via: via}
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
	for i, ref := range b.expansion(in.References) {
		n := ReplayNode{ID: fmt.Sprintf("ref-%d", i+1), Kind: "memory", Label: replayLabel(ref.Label), Score: ref.Score}
		via := "vector"
		if ref.Kind == "entity" {
			n.Kind, via = "entity", "hop"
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
		link(1, "origin", n.ID, via, "")
		expanded = append(expanded, n.ID)
	}

	gate := "隐私守门：通过"
	for _, p := range b.PrivacyBlocks {
		if p.Drawer == "vault" {
			gate = "隐私守门：保险箱隔离"
			break
		}
	}
	add(2, ReplayNode{ID: "guard", Kind: "memory", Label: gate})
	if len(expanded) == 0 {
		expanded = []string{"origin"}
	}
	for _, id := range expanded {
		link(2, id, "guard", "hop", "")
	}
	// Withheld vault references and redacted private exports never copy raw text into the bundle.
	for _, p := range b.PrivacyBlocks {
		label := "私人记忆已脱敏"
		if p.Drawer == "vault" {
			label = "保险箱拦截"
		}
		add(2, ReplayNode{ID: p.ID, Kind: "memory", Label: fmt.Sprintf("%s (%d)", label, p.Count), Privacy: p.Drawer, Attrs: map[string]int{"count": p.Count}})
		link(2, "origin", p.ID, "hop", p.Reason)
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
		if len(b.Nodes) >= decisionBudget-len(b.JEVDecisions) {
			b.Coverage.Omitted["nodes"]++
			continue
		}
		fromID := "origin"
		if note.entityKey != "" && entityNodes[note.entityKey] != "" {
			fromID = entityNodes[note.entityKey]
		}
		add(2, ReplayNode{ID: note.ID, Kind: "note", Label: selfNoteLabel(note.Kind), Lane: "self", Attrs: map[string]int{"hits": note.Hits}})
		link(2, fromID, note.ID, "hop", "self_terminal")
	}

	var kept []ReplayJEVDecision
	for _, d := range b.JEVDecisions {
		if len(b.Nodes) >= decisionBudget {
			b.Coverage.Omitted["nodes"]++
			continue
		}
		label := d.Alias
		if d.Label != "" {
			label += " · " + d.Label
		}
		add(3, ReplayNode{ID: d.Alias, Kind: "memory", Label: label, Sieve: d.Decision})
		link(3, "guard", d.Alias, "vector", "")
		events[3] = append(events[3], ReplayEvent{Kind: "sieve", NodeID: d.Alias, Verdict: d.Decision})
		if d.Decision != "dropped" {
			kept = append(kept, d)
		}
	}
	from := "pass"
	if needsPass {
		label := "直通（免筛）"
		if b.Stages[3].Status == "complete" {
			label = "无保留证据"
		}
		add(3, ReplayNode{ID: from, Kind: "memory", Label: label})
		link(3, "guard", from, "hop", "")
	} else {
		from = kept[0].Alias
	}

	sizes := map[string]int{}
	first := map[string]string{}
	for _, s := range b.Assembly.Segments {
		sizes[s.Role] += s.EndByte - s.StartByte
		if first[s.Role] == "" {
			first[s.Role] = s.ID
		}
	}
	layerEdges := map[string]string{}
	for _, layer := range []struct{ id, label string }{
		{"bp1", "BP1 系统与工具"}, {"bp2", "BP2 静态底本"}, {"bp3", "BP3 对话历史"}, {"tail", "Tail 本轮动态"},
	} {
		add(4, ReplayNode{ID: layer.id, Kind: "segment", Label: layer.label, Attrs: map[string]int{"bytes": sizes[layer.id]}})
		layerEdges[layer.id] = link(4, from, layer.id, "assemble", "")
		events[4] = append(events[4], ReplayEvent{Kind: "assemble", NodeID: layer.id, SegmentID: first[layer.id]})
	}
	for i, d := range kept {
		prefix := "vector"
		if strings.HasPrefix(d.Alias, "S") {
			prefix = "sources"
		}
		packet := ReplayEvent{Kind: "assemble", NodeID: d.Alias, Verdict: d.Decision, SegmentID: first["tail"]}
		target := "tail"
		for _, s := range b.Assembly.Segments {
			if strings.HasPrefix(s.ID, prefix) || s.ID == "dynamic" {
				packet.SegmentID, target = s.ID, s.Role
				break
			}
		}
		if i == 0 {
			packet.EdgeID = layerEdges[target]
		} else {
			packet.EdgeID = link(4, d.Alias, target, "assemble", "")
		}
		events[4] = append(events[4], packet)
	}
	b.roundGraph(add, link)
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
