package teamtools

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/contextbuilder"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/roles"
)

var uuidRe = regexp.MustCompile(`(?i)[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)

func hideUUIDs(s string) string {
	return uuidRe.ReplaceAllString(s, "（标识已隐藏）")
}

// Session executes team specialist tools for one turn/run, safely registering
// newly discovered memories (M*) and sources (S*) back into the turn's aliases
// and dependency list so final citations stay clickable and permission-verified.
type Session struct {
	*sessionState
	reads []memory.Ref // Private to one dispatch, even for concurrent tools.
	links []memory.RecallLink
}

type sessionState struct {
	cfg SessionConfig

	mu                sync.Mutex
	memByKey          map[string]string
	srcByKey          map[string]string
	consultCount      int
	findings          []string
	archiveGeneration uint64
	emptyArchives     []map[string]bool
	emptyMemories     map[string]int
}

// NewSession constructs a thread-safe tool execution session for one turn/run.
func NewSession(cfg SessionConfig) *Session {
	if cfg.Location == nil {
		cfg.Location = time.UTC
	}
	if cfg.Sent == nil {
		cfg.Sent = map[string]workspace.Memory{}
	}
	if cfg.Sources == nil {
		cfg.Sources = map[string]workspace.DeskSourceItem{}
	}
	memByKey := make(map[string]string, len(cfg.Sent))
	for alias, m := range cfg.Sent {
		if m.ID != "" {
			memByKey[fmt.Sprintf("%s@%d", m.ID, m.Version)] = alias
		}
	}
	srcByKey := make(map[string]string, len(cfg.Sources))
	for alias, s := range cfg.Sources {
		if s.SourceID != "" {
			srcByKey[fmt.Sprintf("%s@%d", s.SourceID, s.SourceVersion)] = alias
		}
	}
	return &Session{sessionState: &sessionState{
		cfg:      cfg,
		memByKey: memByKey,
		srcByKey: srcByKey,
	}}
}

// Use the local scan's literal OR terms. A different order or a subset is
// covered, but a new order number, synonym or broader substring may find data.
func archiveTerms(query string) []string {
	var terms []string
	for _, word := range strings.Fields(strings.ToLower(query)) {
		if word == "or" || word == "and" {
			continue
		}
		if strings.Contains(word, ":") {
			return nil // operators do not have identical meanings across tools
		}
		if word = strings.Trim(word, `"'()`); word != "" {
			terms = append(terms, word)
		}
	}
	return terms
}

func (s *Session) recordEmptyArchive(queries []string, generation uint64) {
	terms := archiveTerms(strings.Join(queries, " "))
	// ScanSourcesForAgent examines at most eight literal terms.
	if len(terms) == 0 || len(terms) > 8 {
		return
	}
	covered := make(map[string]bool, len(terms))
	for _, term := range terms {
		// A short term alone may match even when the combined scan did not.
		if len(terms) > 1 && len(term) < 4 {
			continue
		}
		covered[term] = true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if generation == s.archiveGeneration {
		s.emptyArchives = append(s.emptyArchives, covered)
	}
}

func (s *Session) archiveAlreadyEmpty(query string) bool {
	terms := archiveTerms(query)
	if len(terms) == 0 {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, covered := range s.emptyArchives {
		if !slices.ContainsFunc(terms, func(term string) bool { return !covered[term] }) {
			return true
		}
	}
	return false
}

// Semantic recall depends on the entire query and candidate budget.
func (s *Session) memoryAlreadyEmpty(query string, limit int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return query != "" && s.emptyMemories[query] >= limit
}

func (s *Session) recordEmptyMemory(query string, limit int, generation uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if generation == s.archiveGeneration {
		if s.emptyMemories == nil {
			s.emptyMemories = map[string]int{}
		}
		s.emptyMemories[query] = max(limit, s.emptyMemories[query])
	}
}

func (s *Session) invalidateArchive() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.archiveGeneration++
	s.emptyArchives = nil
	s.emptyMemories = nil
}

// Execute dispatches one tool call to the corresponding named team specialist.
func (s *Session) Execute(ctx context.Context, call ai.ToolCall) (string, ai.ToolTrace) {
	// Share the alias registry and its lock, never the invocation's read set.
	s = &Session{sessionState: s.sessionState, reads: []memory.Ref{}}
	var out string
	var tr ai.ToolTrace
	switch call.Name {
	case "archivist_read_persona":
		out, tr = s.execReadPersona(ctx)
	case "archivist_read_evidence":
		out, tr = s.execArchivistReadEvidence(ctx, call.Arguments)
	case "archivist_search_memories":
		out, tr = s.execArchivistSearchMemories(ctx, call.Arguments)
	case "archivist_browse_group":
		out, tr = s.execArchivistBrowseGroup(ctx, call.Arguments)
	case "archivist_search_sources":
		out, tr = s.execArchivistSearchSources(ctx, call.Arguments)
	case "archivist_scan_sources":
		out, tr = s.execArchivistScanSources(ctx, call.Arguments)
	case "archivist_deep_research":
		out, tr = s.execArchivistDeepResearch(ctx, call.Arguments)
	case "archivist_investigate_graph":
		out, tr = s.execArchivistInvestigateGraph(ctx, call.Arguments)
	case "self_read_diary":
		out, tr = s.execSelfReadDiary(ctx, call.Arguments)
	case "scout_check_x":
		out, tr = s.execScoutCheckX(ctx, call.Arguments)
	case "scout_check_gmail":
		out, tr = s.execScoutCheckGmail(ctx, call.Arguments)
	case "scout_web_search":
		out, tr = s.execScoutWebSearch(ctx, call.Arguments)
	case "scout_fetch_webpage":
		out, tr = s.execScoutFetchWebpage(ctx, call.Arguments)
	case "butler_check_schedule":
		out, tr = s.execButlerCheckSchedule(ctx, call.Arguments)
	case "butler_check_context":
		out, tr = s.execButlerCheckContext(ctx)
	case "shopkeeper_inspect":
		out, tr = s.execShopkeeperInspect(ctx, call.Arguments)
	case "consult_specialist":
		out, tr = s.execConsultSpecialist(ctx, call.Arguments)
	default:
		out = marshalToolJSON(map[string]any{"error": "unsupported tool"})
		tr = ai.ToolTrace{
			Tool:        call.Name,
			Error:       "unsupported_tool",
			ErrorDetail: "未注册的工具名：" + clipRunes(call.Name, 64),
		}
	}
	if tr.Reason == "" {
		tr.Reason = extractCallReason(call.Arguments)
	}
	if tr.Error == "" && strings.TrimSpace(out) != "" {
		if call.Name != "self_read_diary" {
			tr.MemoryRefs, tr.MemoryLinks = s.reads, s.links
		}
		s.recordFinding(tr, out)
	}
	return out, tr
}

func extractCallReason(rawArgs json.RawMessage) string {
	var parsed struct {
		Reason string `json:"reason"`
	}
	if len(rawArgs) == 0 || json.Unmarshal(rawArgs, &parsed) != nil {
		return ""
	}
	cleaned := strings.TrimSpace(strings.Join(strings.Fields(hideUUIDs(parsed.Reason)), " "))
	if cleaned == "" {
		return ""
	}
	return clipRunes(cleaned, 120)
}

func formatToolErrorDetail(err error) string {
	if err == nil {
		return ""
	}
	msg := strings.TrimSpace(hideUUIDs(err.Error()))
	msg = strings.Join(strings.Fields(msg), " ")
	return clipRunes(msg, 240)
}

func (s *Session) failTrace(ctx context.Context, trace *ai.ToolTrace, code string, err error) {
	trace.Error = code
	if err != nil {
		trace.ErrorDetail = formatToolErrorDetail(err)
		slog.WarnContext(ctx, "teamtool execution failed",
			"tool", trace.Tool,
			"role", trace.Role,
			"error_code", code,
			"error", trace.ErrorDetail,
		)
	}
}

func (s *Session) recordFinding(tr ai.ToolTrace, out string) {
	role := roleDisplayName(tr.Role)
	header := fmt.Sprintf("[%s·%s] %s", role, tr.Tool, strings.TrimSpace(tr.Summary))
	body := clipRunes(strings.TrimSpace(out), 900)
	entry := header + "\n" + body
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.findings) < 16 {
		s.findings = append(s.findings, entry)
	}
}

// FindingsContext returns a bounded read-only digest of all tool outputs
// gathered during this session so self-check audits remain grounded in facts
// discovered during multi-turn investigation without invalidating prompt caches.
func (s *Session) FindingsContext() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.findings) == 0 {
		return ""
	}
	return clipRunes(strings.Join(s.findings, "\n\n"), 6000)
}

func (s *Session) recordRead(ref memory.Ref) {
	if s.reads != nil && ref.ID.Valid() && ref.Version > 0 &&
		(ref.Kind == memory.ClaimKind || ref.Kind == memory.SourceKind) && !slices.Contains(s.reads, ref) {
		s.reads = append(s.reads, ref)
	}
}

func (s *Session) registerMemory(m workspace.Memory) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	ref := memory.Ref{ID: memory.ID(m.ID), Version: m.Version, Kind: memory.ClaimKind}
	s.recordRead(ref)
	key := fmt.Sprintf("%s@%d", m.ID, m.Version)
	if alias, ok := s.memByKey[key]; ok {
		return alias
	}
	alias := contextbuilder.PreferredAlias("M", m.ShortID, s.cfg.Sent)
	s.cfg.Sent[alias] = m
	s.memByKey[key] = alias
	if s.cfg.Dependencies != nil {
		if !slices.Contains(*s.cfg.Dependencies, ref) {
			*s.cfg.Dependencies = append(*s.cfg.Dependencies, ref)
		}
	}
	return alias
}

func (s *Session) registerSource(src SourceDetail) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	ref := memory.Ref{ID: memory.ID(src.ID), Version: src.Version, Kind: memory.SourceKind}
	s.recordRead(ref)
	key := fmt.Sprintf("%s@%d", src.ID, src.Version)
	if alias, ok := s.srcByKey[key]; ok {
		item := s.cfg.Sources[alias]
		if item.Connector == "" {
			item.Connector = src.Connector
		}
		if item.Label == "" {
			item.Label = src.Title
		}
		s.cfg.Sources[alias] = item
		return alias
	}
	alias := contextbuilder.PreferredAlias("S", src.ShortID, s.cfg.Sources)
	at := src.RecordedAt
	if src.ExpressedAt != nil {
		at = *src.ExpressedAt
	}
	stamp := at.UTC().Format(time.RFC3339)
	excerpt := clipRunes(contextbuilder.FoldLongURLs(hideUUIDs(src.Body)), 600)
	s.cfg.Sources[alias] = workspace.DeskSourceItem{
		ShortID:       src.ShortID,
		ShortCode:     memory.FormatPointer(memory.SourceKind, src.ShortID),
		Kind:          "source",
		Connector:     src.Connector,
		Label:         src.Title,
		MemoryID:      src.ID,
		Version:       src.Version,
		Text:          excerpt,
		SourceID:      src.ID,
		SourceVersion: src.Version,
		At:            &stamp,
	}
	s.srcByKey[key] = alias
	if s.cfg.Dependencies != nil && memory.ID(src.ID).Valid() {
		if !slices.Contains(*s.cfg.Dependencies, ref) {
			*s.cfg.Dependencies = append(*s.cfg.Dependencies, ref)
		}
	}
	return alias
}

func (s *Session) lookupMemory(alias string) (workspace.Memory, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.cfg.Sent[strings.ToUpper(strings.TrimSpace(alias))]
	return m, ok
}

func (s *Session) lookupSource(alias string) (workspace.DeskSourceItem, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	src, ok := s.cfg.Sources[strings.ToUpper(strings.TrimSpace(alias))]
	return src, ok
}

func (s *Session) resolveGroup(raw string) (key, name string, ok bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", "", false
	}
	upper := strings.ToUpper(raw)
	for i, g := range s.cfg.Index {
		if upper == fmt.Sprintf("G%d", i+1) || raw == g.Key {
			return g.Key, g.Name, true
		}
	}
	lower := strings.ToLower(raw)
	for _, g := range s.cfg.Index {
		if strings.ToLower(strings.TrimSpace(g.Name)) == lower {
			return g.Key, g.Name, true
		}
	}
	for _, g := range s.cfg.Index {
		if strings.Contains(strings.ToLower(g.Name), lower) || strings.Contains(lower, strings.ToLower(g.Name)) {
			return g.Key, g.Name, true
		}
	}
	return "", "", false
}

func (s *Session) resolveProject(raw string) (workspace.Item, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return workspace.Item{}, false
	}
	upper := strings.ToUpper(raw)
	for i, p := range s.cfg.Projects {
		if upper == fmt.Sprintf("P%d", i+1) || raw == p.ID {
			return p, true
		}
	}
	lower := strings.ToLower(raw)
	for _, p := range s.cfg.Projects {
		if strings.ToLower(strings.TrimSpace(p.Title)) == lower {
			return p, true
		}
	}
	for _, p := range s.cfg.Projects {
		if strings.Contains(strings.ToLower(p.Title), lower) {
			return p, true
		}
	}
	return workspace.Item{}, false
}

func (s *Session) formatDate(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.In(s.cfg.Location).Format("2006-01-02 15:04")
}

func formatSourceBody(body, query string, maxRunes int) (string, bool) {
	cleaned := contextbuilder.FoldLongURLs(hideUUIDs(strings.TrimSpace(body)))
	runes := []rune(cleaned)
	if len(runes) <= maxRunes {
		return cleaned, false
	}
	q := strings.ToLower(strings.TrimSpace(query))
	if q != "" {
		lowerBody := strings.ToLower(cleaned)
		for _, tok := range strings.Fields(q) {
			if idx := strings.Index(lowerBody, tok); idx >= 0 {
				runePos := len([]rune(cleaned[:idx]))
				start := max(0, runePos-maxRunes/3)
				end := min(len(runes), start+maxRunes)
				prefix := ""
				if start > 0 {
					prefix = "…（前略）\n"
				}
				suffix := ""
				if end < len(runes) {
					suffix = "\n…（后略）"
				}
				return prefix + string(runes[start:end]) + suffix, true
			}
		}
	}
	headLen := maxRunes * 3 / 4
	tailLen := maxRunes - headLen
	return string(runes[:headLen]) + "\n…（中间省略，可用 query 参数定位特定关键词）…\n" + string(runes[len(runes)-tailLen:]), true
}

func clipRunes(s string, maxRunes int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= maxRunes {
		return string(r)
	}
	return string(r[:maxRunes]) + "…"
}

func shrinkJSONValue(v any, maxSlice, maxRunes int) any {
	switch x := v.(type) {
	case string:
		return clipRunes(x, maxRunes)
	case []any:
		limit := min(len(x), maxSlice)
		out := make([]any, limit)
		for i := 0; i < limit; i++ {
			out[i] = shrinkJSONValue(x[i], maxSlice, maxRunes)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[k] = shrinkJSONValue(val, maxSlice, maxRunes)
		}
		return out
	default:
		return v
	}
}

func marshalToolJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return `{"error":"marshal_failed"}`
	}
	if len(b) <= MaxToolOutputBytes {
		return string(b)
	}
	var generic any
	if json.Unmarshal(b, &generic) == nil {
		for _, budget := range []struct{ slice, runes int }{
			{16, 600}, {10, 320}, {6, 180}, {4, 96}, {2, 48}, {1, 24},
		} {
			shrunk := shrinkJSONValue(generic, budget.slice, budget.runes)
			if m, ok := shrunk.(map[string]any); ok {
				m["clipped"] = true
			}
			if candidate, err := json.Marshal(shrunk); err == nil && len(candidate) <= MaxToolOutputBytes {
				return string(candidate)
			}
		}
	}
	fallback, _ := json.Marshal(map[string]any{
		"clipped": true,
		"preview": clipRunes(string(b), MaxToolOutputBytes/4),
	})
	return string(fallback)
}

func memorySourceLabel(m workspace.Memory) string {
	for _, src := range m.Sources {
		if lbl := strings.TrimSpace(src.Label); lbl != "" {
			return lbl
		}
	}
	return ""
}

func roleDisplayName(roleKey string) string {
	if roleKey == "shopkeeper" || strings.HasPrefix(roleKey, "shop:") {
		return "项目专职线"
	}
	name, _, _ := roles.ResolveBadge(roleKey, nil)
	return name
}
