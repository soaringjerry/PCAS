package activity

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace/roles"
	"github.com/soaringjerry/PCAS/internal/workspace/selfmemory"
)

const replayNodeLimit = 50

type ReplayRoundToolInfo struct {
	MemoryIDs       []string               `json:"memoryIds,omitzero"`
	MemoryLinks     []ReplayToolMemoryLink `json:"memoryLinks,omitempty"`
	links           []memory.RecallLink
	memoryLinks     []ReplayToolMemoryLink
	refs            []memory.Ref
	readAlias       string
	memoryIDs       []string
	Tool            string `json:"tool"`
	Role            string `json:"role"`
	Count           int    `json:"count"`
	OutputBytes     int    `json:"outputBytes"`
	DurationMS      int64  `json:"durationMs"`
	Error           bool   `json:"error"`
	Source          string `json:"source"`
	CountKnown      bool   `json:"countKnown"`
	OutputKnown     bool   `json:"outputKnown"`
	StartedOffsetMS *int64 `json:"startedOffsetMs,omitempty"`
}

type ReplayRoundInfo struct {
	Round             int                   `json:"round"`
	ToolsOffered      bool                  `json:"toolsOffered"`
	ToolsDisabledWhy  string                `json:"toolsDisabledWhy"`
	MovingBreakpoint  bool                  `json:"movingBreakpoint"`
	AppendedBytes     int                   `json:"appendedBytes"`
	InputTokens       int                   `json:"inputTokens"`
	CachedInputTokens int                   `json:"cachedInputTokens"`
	CacheWriteTokens  int                   `json:"cacheWriteTokens"`
	OutputTokens      int                   `json:"outputTokens"`
	CostUSD           float64               `json:"costUsd"`
	DurationMS        int64                 `json:"durationMs"`
	ToolCount         int                   `json:"toolCount"`
	Tools             []ReplayRoundToolInfo `json:"tools"`
	transcript        bool
}

// Arguments, model messages and tool output never enter the graph builder.
type replayRoundInput struct {
	Round, InputTokens, CachedInputTokens, CacheWriteTokens, OutputTokens int
	ToolsOffered, MovingBreakpoint                                        bool
	ToolsDisabledWhy                                                      string
	AppendedBytes                                                         int
	CostUSD                                                               float64
	DurationMS                                                            int64
	ToolCalls                                                             []replayToolTrace
}

type replayToolTrace struct {
	refs                             []memory.Ref
	links                            []memory.RecallLink
	Query                            string
	Tool, Kind, Origin, MemoryOrigin string
	Role, Error                      string
	Count, OutputBytes               *int
	StartedOffsetMS                  *int64
	Round                            int
	DurationMS                       int64
}

func (t replayToolTrace) self() bool {
	return t.Tool == "self_read_diary" || t.Origin == selfmemory.OriginSystemSelf ||
		t.MemoryOrigin == selfmemory.OriginSystemSelf || t.Kind == selfmemory.OriginSystemSelf
}

// Only catalog names can cross the offline boundary. A provider may return
// arbitrary text even in a tool name or role.
var replayToolLabels = map[string]string{
	"archivist_read_persona": "查画像", "archivist_read_evidence": "查原文",
	"archivist_search_memories": "查档案", "archivist_browse_group": "查分组",
	"archivist_search_sources": "搜资料", "archivist_scan_sources": "查来源",
	"archivist_investigate_graph": "查图谱", "archivist_deep_research": "深查档案",
	"scout_check_gmail": "查邮件", "scout_check_x": "查动态", "scout_web_search": "搜网页",
	"web_search": "搜网页", "scout_fetch_webpage": "读网页", "butler_check_schedule": "查日程",
	"butler_check_context": "查现场", "shopkeeper_inspect": "查项目", "consult_specialist": "调线程",
	"unknown": "工具",
}

func (t replayToolTrace) info(source string) ReplayRoundToolInfo {
	if replayToolLabels[t.Tool] == "" {
		t.Tool = "unknown"
	}
	if strings.Contains(t.Role, ":") || (!roles.ValidRoleKey(t.Role) && t.Role != "specialist" && t.Role != "shopkeeper") {
		t.Role = ""
	}
	info := ReplayRoundToolInfo{Tool: t.Tool, Role: t.Role, DurationMS: max(0, t.DurationMS), Error: t.Error != "", Source: source}
	if !info.Error && t.Tool != "unknown" && source != "transcript" {
		info.refs = t.refs
		if t.Tool == "archivist_search_memories" || t.Tool == "archivist_deep_research" {
			info.links = t.links
		}
		// This tool records exactly the requested alias in Query. Do not
		// match search text, failed reads or duplicate notices to memories.
		if t.refs == nil && t.Tool == "archivist_read_evidence" && t.Count != nil && *t.Count > 0 {
			if alias := strings.ToUpper(strings.TrimSpace(t.Query)); replayAlias.MatchString(alias) {
				info.readAlias = alias
			}
		}
	}
	if t.Count != nil && *t.Count >= 0 {
		info.Count, info.CountKnown = *t.Count, true
	}
	if t.OutputBytes != nil && *t.OutputBytes >= 0 {
		info.OutputBytes, info.OutputKnown = *t.OutputBytes, true
	}
	if t.StartedOffsetMS != nil && *t.StartedOffsetMS >= 0 {
		info.StartedOffsetMS = t.StartedOffsetMS
	}
	return info
}

func (m replayMetadata) replayRounds() ([]ReplayRoundInfo, []replayToolTrace) {
	inputs := map[int]replayRoundInput{}
	transcripts := map[int]bool{}
	for kind, source := range [][]replayRoundInput{m.RoundUsages, m.RoundTranscripts} {
		for i, r := range source {
			if r.Round <= 0 {
				r.Round = i + 1
			}
			inputs[r.Round] = r
			transcripts[r.Round] = kind == 1
		}
	}
	traces := map[int][]replayToolTrace{}
	for _, t := range m.ToolTraces {
		t.Round = max(1, t.Round)
		traces[t.Round] = append(traces[t.Round], t)
		if _, ok := inputs[t.Round]; !ok && !t.self() {
			inputs[t.Round] = replayRoundInput{Round: t.Round, ToolsOffered: true}
		}
	}
	var rounds []ReplayRoundInfo
	merged := slices.Clone(m.ToolTraces)
	for _, n := range slices.Sorted(maps.Keys(inputs)) {
		in := inputs[n]
		r := ReplayRoundInfo{
			Round: in.Round, ToolsOffered: in.ToolsOffered, MovingBreakpoint: in.MovingBreakpoint,
			InputTokens: in.InputTokens, CachedInputTokens: in.CachedInputTokens, CacheWriteTokens: in.CacheWriteTokens,
			OutputTokens: in.OutputTokens, CostUSD: in.CostUSD, DurationMS: in.DurationMS, AppendedBytes: in.AppendedBytes,
			Tools:      []ReplayRoundToolInfo{},
			transcript: transcripts[in.Round],
		}
		switch in.ToolsDisabledWhy {
		case "budget_or_limit", "synthesis_retry":
			r.ToolsDisabledWhy = in.ToolsDisabledWhy
		}
		// Both lists follow dispatch order. Only traces carry the hit count.
		batch := traces[in.Round]
		// A partial or reordered transcript can shift a same-name dispatch.
		// Never transfer its discovery path to a guessed position.
		if len(in.ToolCalls) > 0 && !slices.EqualFunc(in.ToolCalls, batch, func(a, b replayToolTrace) bool { return a.Tool == b.Tool }) {
			for i := range batch {
				batch[i].links = nil
			}
		}
		for _, call := range in.ToolCalls {
			call.Round = in.Round
			source := "transcript"
			j := slices.IndexFunc(batch, func(t replayToolTrace) bool { return call.Tool != "" && t.Tool == call.Tool })
			if j >= 0 {
				source = "both"
				batch[j].OutputBytes = cmp.Or(call.OutputBytes, batch[j].OutputBytes)
				batch[j].Count = cmp.Or(batch[j].Count, call.Count)
				batch[j].StartedOffsetMS = cmp.Or(batch[j].StartedOffsetMS, call.StartedOffsetMS)
				batch[j].DurationMS = cmp.Or(call.DurationMS, batch[j].DurationMS)
				batch[j].Role = cmp.Or(call.Role, batch[j].Role)
				batch[j].Error = cmp.Or(call.Error, batch[j].Error)
				call = batch[j]
				batch = slices.Delete(batch, j, j+1)
			} else if call.self() {
				merged = append(merged, call)
			}
			if !call.self() {
				r.Tools = append(r.Tools, call.info(source))
			}
		}
		for _, call := range batch {
			if !call.self() {
				r.Tools = append(r.Tools, call.info("trace"))
			}
		}
		r.ToolCount = len(r.Tools)
		rounds = append(rounds, r)
	}
	if len(rounds) == 1 && rounds[0].ToolCount == 0 {
		rounds = nil
	}
	return rounds, merged
}

func replayFlag(v bool) int {
	if v {
		return 1
	}
	return 0
}

func (b *ObserveReplayBundle) roundGraph(add func(int, ReplayNode), link func(int, string, string, string, string, string) string) {
	const stage = 5
	previous := "tail"
	var satellites []string
	for i, r := range b.Rounds {
		if len(b.Nodes) >= replayNodeLimit {
			b.Coverage.Omitted["nodes"] += 1 + r.ToolCount
			continue
		}
		id := fmt.Sprintf("round-%d", r.Round)
		if len(satellites) == 0 {
			link(stage, previous, id, "round", "logical", "")
		}
		for _, tool := range satellites {
			link(stage, tool, id, "append", "recorded", "")
		}
		phase := "模型调用"
		if r.ToolCount > 0 || slices.ContainsFunc(b.SelfNotes, func(n ReplaySelfNote) bool { return n.Source == "tool" && n.Round == r.Round }) {
			phase = "工具调用"
		} else if r.ToolsDisabledWhy == "synthesis_retry" {
			phase = "重新汇总"
		}
		add(stage, ReplayNode{ID: id, Kind: "round", Label: fmt.Sprintf("第 %d 轮 · %s", r.Round, phase),
			Attrs: map[string]int{
				"round": r.Round, "inputTokens": r.InputTokens, "cachedInputTokens": r.CachedInputTokens,
				"cacheWriteTokens": r.CacheWriteTokens, "outputTokens": r.OutputTokens, "appendedBytes": r.AppendedBytes,
				"movingBreakpoint": replayFlag(r.MovingBreakpoint), "durationMs": int(r.DurationMS), "toolCount": r.ToolCount,
			}})
		previous, satellites = id, nil
		for _, note := range b.SelfNotes {
			if note.StageID != "rounds" || note.Round != r.Round {
				continue
			}
			if len(b.Nodes)+len(b.Rounds)-i-1 >= replayNodeLimit {
				b.Coverage.Omitted["nodes"]++
				continue
			}
			link(stage, id, note.ID, "tool", "recorded", "self_terminal")
			add(stage, note.node())
		}
		for j, t := range r.Tools {
			// Reserve the remaining hubs before spending slots on satellites.
			if len(b.Nodes)+len(b.Rounds)-i-1 >= replayNodeLimit {
				b.Coverage.Omitted["nodes"] += r.ToolCount - j
				break
			}
			tool := fmt.Sprintf("tool-%d-%d", r.Round, j+1)
			label := replayToolLabels[t.Tool]
			if t.Error {
				label += " · 失败"
			} else if t.CountKnown {
				label += fmt.Sprintf(" · %d 条", t.Count)
			}
			link(stage, id, tool, "tool", "recorded", "")
			add(stage, ReplayNode{ID: tool, Kind: "tool", Label: label, Attrs: map[string]int{
				"round": r.Round, "count": t.Count, "outputBytes": t.OutputBytes, "durationMs": int(t.DurationMS), "error": replayFlag(t.Error),
				"toolIndex": j + 1, "countKnown": replayFlag(t.CountKnown), "outputKnown": replayFlag(t.OutputKnown),
			}})
			// Traces show dispatch. The recorded response message and the next
			// model turn together support a return edge, even for an error.
			if t.Source != "trace" && t.OutputKnown && i+1 < len(b.Rounds) && b.Rounds[i+1].transcript && b.Rounds[i+1].Round == r.Round+1 {
				satellites = append(satellites, tool)
			}
		}
	}
}
