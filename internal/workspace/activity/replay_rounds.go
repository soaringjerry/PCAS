package activity

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/soaringjerry/PCAS/internal/workspace/roles"
	"github.com/soaringjerry/PCAS/internal/workspace/selfmemory"
)

const replayNodeLimit = 50

type ReplayRoundToolInfo struct {
	Tool        string `json:"tool"`
	Role        string `json:"role"`
	Count       int    `json:"count"`
	OutputBytes int    `json:"outputBytes"`
	DurationMS  int64  `json:"durationMs"`
	Error       bool   `json:"error"`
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
}

// Decode only the fields needed for projection. Arguments, model messages
// and tool output never enter the graph builder.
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
	Tool, Kind, Origin, MemoryOrigin string
	Role, Summary, Error             string
	Count, Round, OutputBytes        int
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

func (t replayToolTrace) info() ReplayRoundToolInfo {
	if replayToolLabels[t.Tool] == "" {
		t.Tool = "unknown"
	}
	if strings.Contains(t.Role, ":") || (!roles.ValidRoleKey(t.Role) && t.Role != "specialist" && t.Role != "shopkeeper") {
		t.Role = ""
	}
	return ReplayRoundToolInfo{t.Tool, t.Role, max(0, t.Count), max(0, t.OutputBytes), max(0, t.DurationMS), t.Error != ""}
}

func (m replayMetadata) replayRounds() ([]ReplayRoundInfo, []replayToolTrace) {
	inputs := map[int]replayRoundInput{}
	for _, source := range [][]replayRoundInput{m.RoundUsages, m.RoundTranscripts} {
		for i, r := range source {
			if r.Round <= 0 {
				r.Round = i + 1
			}
			inputs[r.Round] = r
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
			Tools: []ReplayRoundToolInfo{},
		}
		switch in.ToolsDisabledWhy {
		case "budget_or_limit", "synthesis_retry":
			r.ToolsDisabledWhy = in.ToolsDisabledWhy
		}
		// Both lists follow dispatch order. Only traces carry the hit count.
		batch := traces[in.Round]
		for _, call := range in.ToolCalls {
			call.Round = in.Round
			j := slices.IndexFunc(batch, func(t replayToolTrace) bool { return call.Tool == "" || t.Tool == call.Tool })
			if j >= 0 {
				batch[j].OutputBytes = call.OutputBytes
				batch[j].DurationMS = cmp.Or(call.DurationMS, batch[j].DurationMS)
				batch[j].Role = cmp.Or(call.Role, batch[j].Role)
				batch[j].Error = cmp.Or(call.Error, batch[j].Error)
				call = batch[j]
				batch = slices.Delete(batch, j, j+1)
			} else if call.self() {
				merged = append(merged, call)
			}
			if !call.self() {
				r.Tools = append(r.Tools, call.info())
			}
		}
		for _, call := range batch {
			if !call.self() {
				r.Tools = append(r.Tools, call.info())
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

func (b *ObserveReplayBundle) roundGraph(add func(int, ReplayNode), link func(int, string, string, string, string) string) {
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
			link(stage, previous, id, "round", "")
		}
		for _, tool := range satellites {
			link(stage, tool, id, "append", "")
		}
		phase := "追加查证"
		if i == 0 {
			phase = "决策"
		} else if i == len(b.Rounds)-1 && r.ToolCount == 0 {
			phase = "收口定稿"
		}
		add(stage, ReplayNode{ID: id, Kind: "round", Label: fmt.Sprintf("第 %d 轮 · %s", r.Round, phase),
			Attrs: map[string]int{
				"round": r.Round, "inputTokens": r.InputTokens, "cachedInputTokens": r.CachedInputTokens,
				"cacheWriteTokens": r.CacheWriteTokens, "outputTokens": r.OutputTokens, "appendedBytes": r.AppendedBytes,
				"movingBreakpoint": replayFlag(r.MovingBreakpoint), "durationMs": int(r.DurationMS), "toolCount": r.ToolCount,
			}})
		previous, satellites = id, nil
		for j, t := range r.Tools {
			// Reserve the remaining hubs before spending slots on satellites.
			if len(b.Nodes)+len(b.Rounds)-i-1 >= replayNodeLimit {
				b.Coverage.Omitted["nodes"] += r.ToolCount - j
				break
			}
			tool := fmt.Sprintf("tool-%d-%d", r.Round, j+1)
			label := fmt.Sprintf("%s · %d 条", replayToolLabels[t.Tool], t.Count)
			if t.Error {
				label = replayToolLabels[t.Tool] + " · 失败"
			}
			link(stage, id, tool, "tool", "")
			add(stage, ReplayNode{ID: tool, Kind: "tool", Label: label, Attrs: map[string]int{
				"round": r.Round, "count": t.Count, "outputBytes": t.OutputBytes, "durationMs": int(t.DurationMS), "error": replayFlag(t.Error),
			}})
			satellites = append(satellites, tool)
		}
	}
}
