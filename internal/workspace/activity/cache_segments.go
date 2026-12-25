package activity

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"
)

// These headings follow observePrompt.ts. Positions are offsets into the
// original field, including whitespace, never the rendered or trimmed text.
var promptHeadings = []struct {
	id, label string
	prefixes  []string
}{
	{"rules", "L1 身份与规则", []string{"身份与角色锚点", "对助手的要求"}},
	{"handover", "L2a 交接与期限", []string{"项目交接说明", "交接说明（", "期限和固定安排"}},
	{"structured", "L2b 结构化目录", []string{"分组目录", "本轮关联标签与实体"}},
	{"workspace", "工作区事项", []string{"用户所在城市：", "项目列表：", "未完成任务：", "想法：", "当前范围里的文档", "本对话的事项：", "事项：", "改写基准文档", "当前文档：", "导办台之前的讨论：", "交接时效：", "期限状态："}},
	{"history", "L3 本对话历史", []string{"本对话历史：", "最近对话"}},
	{"vector", "L4a 向量记忆", []string{"本轮候选细粒度分组", "这几组没来得及看：", "补充记忆：", "召回的记忆", "相关记忆（", "已召回记忆"}},
	{"sources", "L4b 原文参考", []string{"相关原话", "记忆的来源上下文：", "交接说明依据", "本轮工具查证到的补充资料"}},
	{"request", "L4c 本轮问题", []string{"此刻现场锚点", "THIS：", "现在：", "上轮话题承接：", "这句话：", "本次请求：", "本轮附件", "用户请求：", "用户说："}},
}

func heading(line string, cached bool) (string, string) {
	line = strings.TrimLeft(line, "#【[ \t\r\n　")
	if cached && strings.HasPrefix(line, "相关记忆（") {
		return "rules", "L1 身份与规则"
	}
	for _, h := range promptHeadings {
		for _, prefix := range h.prefixes {
			if strings.HasPrefix(line, prefix) {
				return h.id, h.label
			}
		}
	}
	return "", ""
}

func legacySections(c CacheCall, cut int) []PromptSegment {
	input := c.ModelInput
	if input == "" {
		return nil
	}
	generic := PromptSegment{ID: "json-0", Label: "任务输入", EndByte: len(input)}
	trimmed := strings.TrimSpace(input)
	if c.Function == "embedding" || c.Function == "query_embedding" || c.Instructions == "" && strings.HasPrefix(trimmed, "[0] ") {
		generic.ID, generic.Label = "embed-0", "向量化文本"
		return []PromptSegment{generic}
	}
	if (strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[")) && json.Valid([]byte(input)) {
		return []PromptSegment{generic}
	}
	var out []PromptSegment
	var last string
	found := false
	pos := 0
	for line := range strings.SplitAfterSeq(input, "\n") {
		id, label := heading(line, pos < cut)
		if id != "" {
			found = true
		} else if last == "" {
			id, label = "workspace", "工作区事项"
		}
		if id != "" && id != last {
			if len(out) > 0 {
				out[len(out)-1].EndByte = pos
			}
			out = append(out, PromptSegment{ID: fmt.Sprintf("%s-%d", id, len(out)), Label: label, StartByte: pos, EndByte: len(input)})
			last = id
		}
		pos += len(line)
	}
	if !found {
		return []PromptSegment{generic}
	}
	return out
}

var sectionLabels = map[string]string{
	"anchor_static": "L1 身份与角色锚点", "owner_rules": "L1 助手规则", "handover": "L2a 交接说明", "deadlines": "L2a 期限和固定安排",
	"directory": "L2b 分组目录", "history": "L3 本对话历史", "snapshot": "L4 工作区事项", "dynamic": "L4 本轮上下文", "request": "L4c 本轮问题",
}

// The v2 writer records user spans as key/start/end. Empty spans represent
// optional sections, not a failure to capture the remaining positions.
func recordedSections(m *cacheMeta, input string) []PromptSegment {
	var sections []PromptSegment
	seen := map[string]bool{"system": true}
	end := 0
	for _, raw := range m.Sections {
		s := raw.PromptSegment
		if raw.Key != "" {
			s.ID, s.StartByte, s.EndByte = raw.Key, raw.Start, raw.End
			if label := sectionLabels[s.ID]; label != "" {
				s.Label = label
			}
		}
		if s.ID == "system" || s.StartByte == s.EndByte {
			continue
		}
		if s.ID == "" || seen[s.ID] || s.StartByte < end || s.EndByte < s.StartByte || s.EndByte > len(input) ||
			safeOffset(input, s.StartByte) != s.StartByte || safeOffset(input, s.EndByte) != s.EndByte {
			return nil
		}
		if s.StartByte > end {
			sections = append(sections, PromptSegment{ID: fmt.Sprintf("input-%d", end), Label: "其他输入", StartByte: end, EndByte: s.StartByte})
		}
		sections = append(sections, s)
		seen[s.ID] = true
		end = s.EndByte
	}
	if len(sections) > 0 && end < len(input) {
		sections = append(sections, PromptSegment{ID: fmt.Sprintf("input-%d", end), Label: "其他输入", StartByte: end, EndByte: len(input)})
	}
	return sections
}

func parseCachePrompt(c CacheCall) cachePrompt {
	p := cachePrompt{CacheCall: c, segments: []PromptSegment{}}
	if !c.HasPayload {
		return p
	}
	m := &p.meta
	// Ignore unsupported metadata fields on historical calls. Offsets and
	// sections are validated against the actual captured text below.
	if len(c.RequestMeta) > 0 {
		_ = json.Unmarshal(c.RequestMeta, m)
	}
	m.InstructionsTruncated = m.InstructionsTruncated || m.InstructionsBytes > len(c.Instructions)
	m.InputTruncated = m.InputTruncated || m.InputBytes > len(c.ModelInput) ||
		(c.Truncated || m.Truncated) && m.InputBytes == 0 && !m.InstructionsTruncated
	p.Truncated = m.InstructionsTruncated || m.InputTruncated
	p.static = max(0, m.StaticCachePrefixBytes)
	p.history = max(0, m.HistoryPrefixBytes)
	cut := max(p.static, p.history, m.CachePrefixBytes)
	if c.Instructions != "" {
		p.segments = append(p.segments, PromptSegment{"system", "系统提示词", "bp1", 0, len(c.Instructions), true})
	}
	sections := recordedSections(m, c.ModelInput)
	if len(sections) == 0 {
		sections = legacySections(c, cut)
	}
	for _, s := range sections {
		if s.Role == "bp3" || strings.HasPrefix(s.ID, "history") {
			if p.static == 0 {
				p.static = s.StartByte
			}
			if p.history == 0 {
				p.history = s.EndByte
				if m.CachePrefixBytes > s.StartByte {
					p.history = m.CachePrefixBytes
				}
			}
		}
	}
	if p.history == 0 && m.CachePrefixBytes > p.static && p.static > 0 {
		p.history = m.CachePrefixBytes
	}
	if p.static == 0 && p.history == 0 {
		p.static = max(0, m.CachePrefixBytes)
	}
	// A legacy span may straddle a recorded cut. Preserve every byte while
	// keeping the dynamic suffix out of the cacheable range.
	for _, s := range sections {
		for _, offset := range []int{p.static, p.history} {
			if offset > s.StartByte && offset < s.EndByte && safeOffset(c.ModelInput, offset) == offset {
				first := s
				first.EndByte = offset
				first.Role, first.Cacheable = "bp2", true
				if offset == p.history {
					first.Role = "bp3"
				}
				p.segments = append(p.segments, first)
				s.StartByte = offset
				s.ID = fmt.Sprintf("%s-%d", s.ID, offset)
				s.Role = ""
			}
		}
		if s.Role != "bp1" && s.Role != "bp2" && s.Role != "bp3" && s.Role != "tail" {
			switch {
			case s.StartByte < p.static:
				s.Role = "bp2"
			case s.StartByte < p.history:
				s.Role = "bp3"
			case cut == 0 && (strings.HasPrefix(s.ID, "rules") || strings.HasPrefix(s.ID, "structured") || strings.HasPrefix(s.ID, "handover")):
				s.Role = "bp2"
				p.static = s.EndByte
			default:
				s.Role = "tail"
			}
			s.Cacheable = s.Role != "tail"
		}
		if s.Label == "" {
			s.Label = s.ID
		}
		p.segments = append(p.segments, s)
	}
	return p
}

// Keep field-relative spans for slicing captured text. Only the wire report
// uses a single ruler, with instructions immediately before the model input.
func (p cachePrompt) rulerSegments() []PromptSegment {
	spans := append([]PromptSegment{}, p.segments...)
	for i := range spans {
		if spans[i].ID != "system" {
			spans[i].StartByte += len(p.Instructions)
			spans[i].EndByte += len(p.Instructions)
		}
	}
	return spans
}

func (p cachePrompt) breakpoints() CacheBreakpoints {
	bp := CacheBreakpoints{Strategy: p.meta.CacheStrategy, StaticOffset: p.static, HistoryOffset: p.history}
	if bp.StaticOffset > 0 {
		bp.StaticOffset += len(p.Instructions)
	}
	if bp.HistoryOffset > 0 {
		bp.HistoryOffset += len(p.Instructions)
	}
	raw := p.meta.Breakpoints
	if len(raw) > 0 {
		if raw[0] == '[' {
			_ = json.Unmarshal(raw, &bp.Emitted)
		} else {
			var recorded CacheBreakpoints
			if json.Unmarshal(raw, &recorded) == nil {
				bp.Emitted = recorded.Emitted
				if recorded.Strategy != "" {
					bp.Strategy = recorded.Strategy
				}
			}
		}
	}
	for i := range bp.Emitted {
		point := &bp.Emitted[i]
		if point.End > 0 {
			point.Offset = point.End
		}
		switch point.Key {
		case "system":
			point.Role, point.Label, point.Target = "bp1", "系统提示词", "instructions"
		case "static":
			point.Role, point.Label, point.Target = "bp2", "固定前缀", "model_input"
		case "history":
			point.Role, point.Label, point.Target = "bp3", "对话历史", "model_input"
		}
		if point.Target == "model_input" || point.Target == "" && (point.Role == "bp2" || point.Role == "bp3") {
			point.Offset += len(p.Instructions)
		}
	}
	if bp.Strategy == "" {
		bp.Strategy = "legacy"
	}
	if bp.Emitted == nil {
		bp.Emitted = []BreakpointInfo{}
	}
	return bp
}

func (p cachePrompt) segmentAt(offset int) PromptSegment {
	for _, s := range p.segments {
		if s.ID != "system" && s.StartByte <= offset && (offset < s.EndByte || offset == s.EndByte && offset == len(p.ModelInput)) {
			return s
		}
	}
	return PromptSegment{ID: "input", Label: "任务输入", Role: "tail"}
}

func historyEvicted(c, b cachePrompt) bool {
	turns := func(p cachePrompt) string {
		for _, s := range p.segments {
			if s.Role == "bp3" {
				_, body, _ := strings.Cut(p.ModelInput[s.StartByte:s.EndByte], "\n")
				return strings.TrimSpace(body)
			}
		}
		return ""
	}
	old, now := turns(b), turns(c)
	first, _, _ := strings.Cut(now, "\n")
	return first != "" && !strings.HasPrefix(old, first) && strings.Contains("\n"+old+"\n", "\n"+first+"\n")
}

func safeOffset(text string, n int) int {
	n = min(len(text), max(0, n))
	for n > 0 && n < len(text) && !utf8.RuneStart(text[n]) {
		n--
	}
	return n
}

func prefixBytes(a, b string) (int, int) {
	i := 0
	for i < min(len(a), len(b)) && a[i] == b[i] {
		i++
	}
	return i, safeOffset(a, i)
}

func divergence(target, c, b string, n int, s PromptSegment) *CacheDivergence {
	prefix := c[:n]
	d := &CacheDivergence{Target: target, ByteOffset: n, CharOffset: utf8.RuneCountInString(prefix), SegmentID: s.ID, SegmentLabel: s.Label,
		Line: 1 + strings.Count(prefix, "\n"), Column: 1 + utf8.RuneCountInString(prefix[strings.LastIndexByte(prefix, '\n')+1:]),
		SectionLine: 1 + strings.Count(prefix[s.StartByte:], "\n")}
	d.Window.Prev, d.Window.Curr = []DiffLine{}, []DiffLine{}
	if target != "tools" {
		d.Window.Prev = diffLines(b, n, d.Line)
		d.Window.Curr = diffLines(c, n, d.Line)
	}
	return d
}

// Reserve half of 4 KiB per side, including JSON escaping and line metadata.
// Clip a long center line around the differing rune before adding neighbors.
func diffLines(text string, n, line int) []DiffLine {
	left := strings.LastIndexByte(text[:n], '\n') + 1
	right := len(text)
	if i := strings.IndexByte(text[n:], '\n'); i >= 0 {
		right = n + i
	}
	center := DiffLine{N: line}
	const budget = 2020
	var used int
	for span := 960; ; span /= 2 {
		start := safeOffset(text, max(left, n-span))
		end := safeOffset(text, min(right, n+span))
		center.Text = text[start:end]
		mark := utf8.RuneCountInString(text[start:n])
		center.Mark = &[2]int{mark, min(mark+1, utf8.RuneCountInString(center.Text))}
		encoded, _ := json.Marshal(center)
		used = len(encoded) + 2
		if used <= budget {
			break
		}
	}
	out := []DiffLine{center}
	add := func(l DiffLine, before bool) bool {
		if len(l.Text)+used >= budget {
			return false
		}
		encoded, _ := json.Marshal(l)
		if used+len(encoded)+1 > budget {
			return false
		}
		used += len(encoded) + 1
		if before {
			out = append([]DiffLine{l}, out...)
		} else {
			out = append(out, l)
		}
		return true
	}
	for i := 1; i <= 12; i++ {
		if left > 0 {
			a := strings.LastIndexByte(text[:left-1], '\n') + 1
			if add(DiffLine{N: line - i, Text: text[a : left-1]}, true) {
				left = a
			} else {
				left = 0
			}
		}
		if right < len(text) {
			end := len(text)
			if pos := strings.IndexByte(text[right+1:], '\n'); pos >= 0 {
				end = right + 1 + pos
			}
			if add(DiffLine{N: line + i, Text: text[right+1 : end]}, false) {
				right = end
			} else {
				right = len(text)
			}
		}
	}
	return out
}
