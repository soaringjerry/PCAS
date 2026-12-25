package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
)

const (
	// DefaultMaxToolRounds is the default dynamic round ceiling for multi-turn
	// tool-calling loops (e.g. Secretary & Deputy investigation).
	DefaultMaxToolRounds = 6
	// HardMaxToolRounds bounds caller-supplied MaxRounds to prevent runaway loops.
	HardMaxToolRounds = 8
	// MaxToolsPerRound caps parallel tool executions in a single model turn.
	MaxToolsPerRound = 4
	// MaxTotalToolCalls bounds total tool executions across all rounds of a
	// single turn so runaway blind searches cannot explode latency or cost.
	MaxTotalToolCalls = 14
	// MaxCumulativeToolBytes bounds cumulative tool output size fed back into
	// the front-door model's conversation history within one turn.
	MaxCumulativeToolBytes = 28000
	// toolLoopWrapupMargin stops offering new tools when remaining deadline is
	// short so the model always gets a finalization turn to deliver its answer.
	toolLoopWrapupMargin = 18 * time.Second
)

// ToolDef declares one provider-agnostic function tool exposed to the model.
type ToolDef struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

// ToolCall is one concrete function call requested by the model.
type ToolCall struct {
	ID        string
	Name      string
	Arguments json.RawMessage
}

// ToolTrace records one executed tool invocation for live progress, compact
// user collaboration summaries, and Observation Panel auditing.
type ToolTrace struct {
	// Internal journal only. Nil means the executor did not provide a
	// per-invocation source list. Never put references on the progress wire.
	MemoryRefs      []memory.Ref        `json:"-"`
	MemoryLinks     []memory.RecallLink `json:"-"`
	DiaryRefs       []memory.Ref        `json:"-"` // self_read_diary only, never ordinary evidence
	Round           int                 `json:"round"`
	Role            string              `json:"role,omitempty"`
	Tool            string              `json:"tool"`
	Reason          string              `json:"reason,omitempty"`
	Summary         string              `json:"summary,omitempty"`
	Query           string              `json:"query,omitempty"`
	Count           int                 `json:"count,omitempty"`
	StartedOffsetMS int64               `json:"startedOffsetMs,omitempty"`
	DurationMS      int64               `json:"durationMs,omitempty"`
	Error           string              `json:"error,omitempty"`
	ErrorDetail     string              `json:"errorDetail,omitempty"`
}

// ToolProgress notifies callers (Telegram, Web) in real time as a multi-turn
// agentic loop starts calling teammates/tools or finishes a round.
type ToolProgress struct {
	Round    int         `json:"round"`
	Phase    string      `json:"phase"` // "calling" or "done"
	Preamble string      `json:"preamble,omitempty"`
	Calls    []ToolTrace `json:"calls,omitempty"`
}

// ToolExecutor runs one tool call and returns a JSON/text tool result plus its
// structured audit trace.
type ToolExecutor func(ctx context.Context, call ToolCall) (output string, trace ToolTrace)

// ToolProgressFunc receives live multi-turn progress notifications.
type ToolProgressFunc func(ToolProgress)

func (r *Registry) shouldUseToolLoop(p Provider, mode GenerationMode) bool {
	if p.Protocol == "codex" || p.Protocol == "siwc" {
		return false
	}
	if len(mode.Tools) > 0 && mode.Execute != nil && len(mode.Schema) == 0 {
		return true
	}
	return r.shouldUseExternalSearchTool(p, mode)
}

// ToolDirectives supplies the gateway's registered instructions for a tool loop.
type ToolDirectives struct {
	WebSearchTool     ToolDef
	DuplicateNotice   string
	EmptySearchNotice string
	NearLimitNotice   string
}

// WebSearchToolDef builds a fresh parameter map for each invocation.
func WebSearchToolDef(description, query, reason string) ToolDef {
	return ToolDef{
		Name:        webSearchToolName,
		Description: description,
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query":  map[string]any{"type": "string", "description": query},
				"reason": map[string]any{"type": "string", "description": reason},
			},
			"required": []string{"query", "reason"},
		},
	}
}

var toolReasonUUIDRe = regexp.MustCompile(`(?i)[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)

func extractToolReason(args json.RawMessage) string {
	var parsed struct {
		Reason string `json:"reason"`
	}
	if len(args) == 0 || json.Unmarshal(args, &parsed) != nil {
		return ""
	}
	cleaned := strings.TrimSpace(strings.Join(strings.Fields(toolReasonUUIDRe.ReplaceAllString(parsed.Reason, "（标识已隐藏）")), " "))
	if cleaned == "" {
		return ""
	}
	return truncateRunes(cleaned, 120)
}

func normalizeToolCallKey(name string, args json.RawMessage) string {
	trimmed := bytes.TrimSpace(args)
	if len(trimmed) == 0 {
		return name + ":{}"
	}
	// Strip the explanatory "reason" note before deduplication so rewording the
	// note cannot bypass the duplicate-call breaker for identical parameters.
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	var obj map[string]any
	if dec.Decode(&obj) == nil && obj != nil {
		delete(obj, "reason")
		if encoded, err := json.Marshal(obj); err == nil {
			return name + ":" + string(encoded)
		}
	}
	var compact bytes.Buffer
	if json.Compact(&compact, trimmed) == nil {
		return name + ":" + compact.String()
	}
	return name + ":" + string(trimmed)
}

func extractPreviewQuery(args json.RawMessage) string {
	var parsed struct {
		Query    string `json:"query"`
		Q        string `json:"q"`
		Group    string `json:"group"`
		Ref      string `json:"ref"`
		Role     string `json:"role"`
		Question string `json:"question"`
		Project  string `json:"project"`
	}
	_ = json.Unmarshal(args, &parsed)
	for _, v := range []string{parsed.Query, parsed.Q, parsed.Group, parsed.Ref, parsed.Project, parsed.Question, parsed.Role} {
		if s := strings.TrimSpace(v); s != "" {
			return truncateRunes(s, 80)
		}
	}
	return ""
}

func inferRoleFromToolName(name string) string {
	switch {
	case strings.HasPrefix(name, "archivist_"):
		return "archivist"
	case strings.HasPrefix(name, "scout_") || name == webSearchToolName:
		return "scout"
	case strings.HasPrefix(name, "butler_"):
		return "butler"
	case strings.HasPrefix(name, "shopkeeper_"):
		return "shopkeeper"
	case name == "consult_specialist":
		return "specialist"
	default:
		return ""
	}
}

func cleanProgressPreamble(text string) string {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" || strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "```") {
		return ""
	}
	if idx := strings.Index(trimmed, "\n{"); idx > 0 {
		trimmed = strings.TrimSpace(trimmed[:idx])
	}
	return truncateRunes(trimmed, 160)
}

type toolLoopRuntime struct {
	directives      ToolDirectives
	customWebSearch bool
	externalSearch  func(context.Context, string, int) ([]SearchHit, error)
	defs            []ToolDef
	execute         ToolExecutor
	onProgress      ToolProgressFunc
	onTextDelta     TextDeltaFunc
	maxRounds       int
	loopStart       time.Time

	mu              sync.Mutex
	searches        []string
	seenQueries     map[string]bool
	seenCallKeys    map[string]bool
	traces          []ToolTrace
	stagnantRounds  int
	totalToolCalls  int
	cumulativeBytes int
	transcriptBytes int
}

func (r *Registry) newToolLoopRuntime(mode GenerationMode) *toolLoopRuntime {
	defs := make([]ToolDef, 0, len(mode.Tools)+1)
	directives := mode.ToolDirectives
	if directives.DuplicateNotice == "" {
		directives.DuplicateNotice = `{"notice":"duplicate"}`
	}
	hasSearchTool, customWebSearch := false, false
	for _, d := range mode.Tools {
		defs = append(defs, d)
		switch d.Name {
		case webSearchToolName:
			hasSearchTool, customWebSearch = true, true
		case "scout_web_search":
			hasSearchTool = true
		}
	}
	if mode.Search && !hasSearchTool && r.HasExternalWebSearch() {
		search := directives.WebSearchTool
		if search.Name == "" {
			search = WebSearchToolDef("", "", "")
		}
		defs = append(defs, search)
	}
	maxRounds := mode.MaxRounds
	if maxRounds <= 0 {
		if len(mode.Tools) > 0 {
			maxRounds = DefaultMaxToolRounds
		} else {
			maxRounds = maxWebSearchRounds
		}
	}
	if maxRounds > HardMaxToolRounds {
		maxRounds = HardMaxToolRounds
	}
	return &toolLoopRuntime{
		directives:      directives,
		customWebSearch: customWebSearch,
		externalSearch:  mode.ExternalSearch,
		defs:            defs,
		execute:         mode.Execute,
		onProgress:      mode.OnProgress,
		onTextDelta:     mode.OnTextDelta,
		maxRounds:       maxRounds,
		loopStart:       time.Now(),
		seenQueries:     map[string]bool{},
		seenCallKeys:    map[string]bool{},
	}
}

func (rt *toolLoopRuntime) maxBatchSize() int {
	rt.mu.Lock()
	remaining := MaxTotalToolCalls - rt.totalToolCalls
	rt.mu.Unlock()
	if remaining <= 0 {
		return 1
	}
	return min(MaxToolsPerRound, remaining)
}

func (rt *toolLoopRuntime) shouldStopOfferingTools(ctx context.Context, nextRound int) bool {
	if nextRound >= rt.maxRounds {
		return true
	}
	rt.mu.Lock()
	stagnant := rt.stagnantRounds
	totalCalls := rt.totalToolCalls
	cumBytes := rt.cumulativeBytes
	rt.mu.Unlock()
	if stagnant >= 2 {
		return true
	}
	if totalCalls >= MaxTotalToolCalls {
		return true
	}
	if cumBytes >= MaxCumulativeToolBytes {
		return true
	}
	if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) < toolLoopWrapupMargin {
		return true
	}
	return false
}

func traceMadeProgress(tr ToolTrace) bool {
	if tr.Error != "" || tr.Summary == "跳过重复查询" {
		return false
	}
	if tr.Count > 0 {
		return true
	}
	switch tr.Tool {
	case "butler_check_context", "shopkeeper_inspect", "consult_specialist":
		return tr.Summary != ""
	default:
		return false
	}
}

func (rt *toolLoopRuntime) executeBatch(ctx context.Context, round int, preamble string, calls []ToolCall) ([]string, []ToolTrace) {
	if len(calls) > MaxToolsPerRound {
		calls = calls[:MaxToolsPerRound]
	}
	pending := make([]ToolTrace, len(calls))
	for i, c := range calls {
		pending[i] = ToolTrace{
			Round:  round + 1,
			Role:   inferRoleFromToolName(c.Name),
			Tool:   c.Name,
			Reason: extractToolReason(c.Arguments),
			Query:  extractPreviewQuery(c.Arguments),
		}
	}
	if rt.onProgress != nil {
		rt.onProgress(ToolProgress{
			Round:    round + 1,
			Phase:    "calling",
			Preamble: cleanProgressPreamble(preamble),
			Calls:    pending,
		})
	}

	outputs := make([]string, len(calls))
	traces := make([]ToolTrace, len(calls))
	allDuplicate := true
	var dupMu sync.Mutex
	rt.mu.Lock()
	first := len(rt.traces) + 1
	rt.mu.Unlock()

	var wg sync.WaitGroup
	for i, c := range calls {
		callKey := normalizeToolCallKey(c.Name, c.Arguments)
		rt.mu.Lock()
		isDup := rt.seenCallKeys[callKey]
		if !isDup {
			rt.seenCallKeys[callKey] = true
		}
		rt.mu.Unlock()

		if isDup {
			outputs[i] = rt.directives.DuplicateNotice
			traces[i] = ToolTrace{
				Round:   round + 1,
				Role:    inferRoleFromToolName(c.Name),
				Tool:    c.Name,
				Reason:  extractToolReason(c.Arguments),
				Query:   extractPreviewQuery(c.Arguments),
				Summary: "跳过重复查询",
			}
			continue
		}
		dupMu.Lock()
		allDuplicate = false
		dupMu.Unlock()

		wg.Add(1)
		go func(idx int, call ToolCall) {
			defer wg.Done()
			started := time.Now()
			offsetMS := int64(0)
			if !rt.loopStart.IsZero() {
				offsetMS = max(int64(0), started.Sub(rt.loopStart).Milliseconds())
			}
			out, tr := rt.runOne(memory.WithProbe(ctx, round+1, first+idx, inferRoleFromToolName(call.Name)), call)
			tr.Round = round + 1
			if tr.Tool == "" {
				tr.Tool = call.Name
			}
			if tr.Role == "" {
				tr.Role = inferRoleFromToolName(call.Name)
			}
			if tr.Reason == "" {
				tr.Reason = extractToolReason(call.Arguments)
			}
			if tr.StartedOffsetMS == 0 {
				tr.StartedOffsetMS = offsetMS
			}
			if tr.DurationMS == 0 {
				tr.DurationMS = time.Since(started).Milliseconds()
			}
			outputs[idx] = out
			traces[idx] = tr
		}(i, c)
	}
	wg.Wait()

	anyProgress := false
	batchBytes := 0
	for i, tr := range traces {
		batchBytes += len(outputs[i])
		if traceMadeProgress(tr) {
			anyProgress = true
		}
	}
	rt.mu.Lock()
	if allDuplicate || !anyProgress {
		rt.stagnantRounds++
	} else {
		rt.stagnantRounds = 0
	}
	rt.totalToolCalls += len(calls)
	rt.cumulativeBytes += batchBytes
	nearLimit := rt.totalToolCalls >= MaxTotalToolCalls-4 || rt.cumulativeBytes >= (MaxCumulativeToolBytes*3)/4
	stagnant := rt.stagnantRounds
	rt.traces = append(rt.traces, traces...)
	for _, tr := range traces {
		if (tr.Tool == webSearchToolName || tr.Tool == "scout_web_search") && tr.Query != "" {
			if !rt.seenQueries[tr.Query] {
				rt.seenQueries[tr.Query] = true
				rt.searches = append(rt.searches, tr.Query)
			}
		}
	}
	rt.mu.Unlock()

	if len(outputs) > 0 {
		if stagnant == 1 && !allDuplicate {
			outputs[len(outputs)-1] += rt.directives.EmptySearchNotice
		} else if nearLimit {
			outputs[len(outputs)-1] += rt.directives.NearLimitNotice
		}
	}

	if rt.onProgress != nil {
		progress := append([]ToolTrace(nil), traces...)
		for i := range progress {
			progress[i].MemoryLinks = nil
			progress[i].DiaryRefs = nil
		}
		rt.onProgress(ToolProgress{
			Round: round + 1,
			Phase: "done",
			Calls: progress,
		})
	}
	return outputs, traces
}

func (rt *toolLoopRuntime) runOne(ctx context.Context, call ToolCall) (output string, trace ToolTrace) {
	defer func() {
		if rec := recover(); rec != nil {
			output = `{"error":"tool execution panicked"}`
			trace = ToolTrace{
				Role:        inferRoleFromToolName(call.Name),
				Tool:        call.Name,
				Error:       "panic",
				ErrorDetail: fmt.Sprintf("panic: %v", rec),
			}
		}
	}()
	if call.Name == webSearchToolName && (rt.execute == nil || !rt.customWebSearch) {
		q := parseWebSearchQuery(call.Arguments)
		out := rt.executeWebSearchTool(ctx, q)
		return out, ToolTrace{Role: "scout", Tool: webSearchToolName, Query: q, Summary: "联网检索", Count: 1}
	}
	if rt.execute != nil {
		return rt.execute(ctx, call)
	}
	return `{"error":"unsupported tool"}`, ToolTrace{Tool: call.Name, Error: "unsupported_tool"}
}

// generateWithTools runs the unified bounded multi-turn tool-calling loop across
// OpenAI Chat (including Gemini, DeepSeek, OpenRouter, Ollama), OpenAI Responses,
// and Anthropic Messages protocols.
func (r *Registry) generateWithTools(ctx context.Context, p Provider, system, prompt string, mode GenerationMode) (outcome Result, callErr error) {
	if !r.providerAvailable(p) || p.Embedding || p.Transcription || p.Protocol == DecisionProtocol {
		return Result{}, memory.ErrUnavailable
	}
	rt := r.newToolLoopRuntime(mode)
	if len(rt.defs) == 0 {
		return r.generateProviderWithCache(ctx, p, system, prompt, nil, mode)
	}
	// Keep cache hints on the single-shot fallback without re-enabling tools or search.
	cache := GenerationMode{
		CacheKey: mode.CacheKey, CachePrefixBytes: mode.CachePrefixBytes,
		StaticPrefixBytes: mode.StaticPrefixBytes, HistoryPrefixBytes: mode.HistoryPrefixBytes,
		HistoryTurnOffsets: mode.HistoryTurnOffsets, PromptSections: mode.PromptSections,
		LongTTL: mode.LongTTL,
	}
	switch p.Protocol {
	case "anthropic":
		return r.generateAnthropicWithTools(ctx, p, system, prompt, cache, rt)
	case "responses":
		return r.generateResponsesWithTools(ctx, p, system, prompt, cache, rt)
	default:
		return r.generateOpenAIChatWithTools(ctx, p, system, prompt, cache, rt)
	}
}
