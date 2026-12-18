package activity

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"
)

type CallRef struct {
	ID       string    `json:"id"`
	UsageID  string    `json:"usageId,omitempty"`
	Label    string    `json:"label"`
	Provider string    `json:"provider"`
	Model    string    `json:"model"`
	At       time.Time `json:"at"`
	Role     string    `json:"role,omitempty"`
	Stage    string    `json:"stage,omitempty"`
}

type PromptSegment struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	Role      string `json:"role"`
	StartByte int    `json:"startByte"`
	EndByte   int    `json:"endByte"`
	Cacheable bool   `json:"cacheable"`
}

type BreakpointInfo struct {
	Key    string `json:"key,omitempty"`
	End    int    `json:"end,omitempty"`
	ID     string `json:"id,omitempty"`
	Role   string `json:"role,omitempty"`
	Target string `json:"target,omitempty"`
	Offset int    `json:"offset"`
	Label  string `json:"label,omitempty"`
}

type CacheBreakpoints struct {
	StaticReusable  bool             `json:"staticReusable"`
	HistoryReusable bool             `json:"historyReusable"`
	StaticOffset    int              `json:"staticOffset"`
	HistoryOffset   int              `json:"historyOffset"`
	Strategy        string           `json:"strategy"`
	Emitted         []BreakpointInfo `json:"emitted"`
}

type DiffLine struct {
	N    int     `json:"n"`
	Text string  `json:"text"`
	Mark *[2]int `json:"mark,omitempty"`
}

// ByteOffset equals CommonPrefixBytes on the instructions + model input
// ruler. CharOffset, Line and Column are relative to Target for the diff.
type CacheDivergence struct {
	ByteOffset   int    `json:"byteOffset"`
	CharOffset   int    `json:"charOffset"`
	Target       string `json:"target"`
	SegmentID    string `json:"segmentId"`
	SegmentLabel string `json:"segmentLabel"`
	Line         int    `json:"line"`
	Column       int    `json:"column"`
	SectionLine  int    `json:"sectionLine"`
	Window       struct {
		Prev []DiffLine `json:"prev"`
		Curr []DiffLine `json:"curr"`
	} `json:"window"`
}

type CacheCauseItem struct {
	Code       string `json:"code"`
	Confidence string `json:"confidence"`
	Label      string `json:"label"`
	Detail     string `json:"detail"`
	FixHint    string `json:"fixHint"`
}

type CacheVerdict struct {
	Tone      string   `json:"tone"`
	HitRatio  float64  `json:"hitRatio"`
	SavedUSD  float64  `json:"savedUsd"`
	WastedUSD *float64 `json:"wastedUsd"`
	DeltaUSD  float64  `json:"deltaUsd"`
	Text      string   `json:"text"`
}

type CacheRound struct {
	Index            int     `json:"index"`
	Label            string  `json:"label"`
	InputTokens      int     `json:"inputTokens"`
	CachedReadTokens int     `json:"cachedReadTokens"`
	CacheWriteTokens int     `json:"cacheWriteTokens"`
	UncachedTokens   int     `json:"uncachedTokens"`
	CostUSD          float64 `json:"costUsd"`
	ToolsOffered     *bool   `json:"toolsOffered,omitempty"`
	MovingBreakpoint *bool   `json:"movingBreakpoint,omitempty"`
}

type CacheXRayReport struct {
	Schema       string    `json:"schema"`
	Status       string    `json:"status"`
	BaselineMode string    `json:"baselineMode"`
	Current      CallRef   `json:"current"`
	Baseline     *CallRef  `json:"baseline"`
	Candidates   []CallRef `json:"candidates"`
	Segments     struct {
		Current  []PromptSegment `json:"current"`
		Baseline []PromptSegment `json:"baseline"`
	} `json:"segments"`
	CommonPrefixBytes int              `json:"commonPrefixBytes"`
	RawMismatchByte   int              `json:"rawMismatchByte"`
	ToolsEqual        *bool            `json:"toolsEqual"`
	InstructionsEqual *bool            `json:"instructionsEqual"`
	Breakpoints       CacheBreakpoints `json:"breakpoints"`
	Divergence        *CacheDivergence `json:"divergence"`
	Causes            []CacheCauseItem `json:"causes"`
	Verdict           CacheVerdict     `json:"verdict"`
	Rounds            []CacheRound     `json:"rounds"`
}

// CacheCall contains only the recorded request and settled usage. No response
// body or provider credentials are needed to compare two calls.
type CacheCall struct {
	Ref                                                            CallRef
	Function, Instructions, ModelInput                             string
	HasPayload, Truncated                                          bool
	RequestMeta                                                    json.RawMessage
	InputTokens, CachedInputTokens, CacheWriteTokens, OutputTokens int
	Cost, CacheSavings                                             float64
}

type CacheXRayInput struct {
	Current      CacheCall
	Baseline     *CacheCall
	BaselineMode string
	Candidates   []CallRef
}

type cacheMeta struct {
	PrivacyBlocks                                                []json.RawMessage
	ToolsHash                                                    *string
	ProviderProtocol, ProviderRoute, SchemaHash, SystemHash      string
	RequestFramingHash, FramingHash, CacheStrategy               string
	StaticCachePrefixBytes, HistoryPrefixBytes, CachePrefixBytes int
	InstructionsBytes, InputBytes                                int
	InstructionsTruncated, InputTruncated, Truncated             bool
	MinCacheTokens, CacheTTLSeconds                              int
	Sections                                                     []struct {
		PromptSegment
		Key        string
		Start, End int
	}
	Breakpoints json.RawMessage
	Pricing     struct {
		InputUSDPerMillion                              float64
		ReadFactor, WriteFactor, CacheReadUSDPerMillion *float64
	}
	RoundUsages []struct {
		CacheRound
		Round, CachedInputTokens int
		Cost                     float64
	}
}

type cachePrompt struct {
	CacheCall
	meta            cacheMeta
	segments        []PromptSegment
	static, history int
}

func (p cachePrompt) rounds() []CacheRound {
	var rounds []CacheRound
	for i, r := range p.meta.RoundUsages {
		v := r.CacheRound
		if v.Index == 0 {
			v.Index = max(r.Round, i+1)
		}
		if v.Label == "" {
			v.Label = fmt.Sprintf("第 %d 轮", v.Index)
		}
		if v.CachedReadTokens == 0 {
			v.CachedReadTokens = r.CachedInputTokens
		}
		if v.CostUSD == 0 {
			v.CostUSD = r.Cost
		}
		v.UncachedTokens = max(0, v.InputTokens-v.CachedReadTokens-v.CacheWriteTokens)
		rounds = append(rounds, v)
	}
	if len(rounds) == 0 {
		rounds = []CacheRound{{Index: 1, Label: "合计", InputTokens: p.InputTokens, CachedReadTokens: p.CachedInputTokens,
			CacheWriteTokens: p.CacheWriteTokens, UncachedTokens: max(0, p.InputTokens-p.CachedInputTokens-p.CacheWriteTokens), CostUSD: p.Cost}}
	}
	return rounds
}

// Privacy blocks can have a metadata row without any prompt text.
func (c CacheCall) hasPrompt() bool {
	return c.HasPayload && (c.Instructions != "" || c.ModelInput != "")
}

func BuildCacheXRay(in CacheXRayInput) CacheXRayReport {
	c := parseCachePrompt(in.Current)
	r := CacheXRayReport{Schema: "pcas.cache-xray/v1", Status: "complete", BaselineMode: in.BaselineMode,
		Current: c.Ref, Candidates: append([]CallRef{}, in.Candidates[:min(12, len(in.Candidates))]...), Rounds: c.rounds()}
	if r.BaselineMode == "" {
		r.BaselineMode = "same_role"
	}
	r.Segments.Current = c.rulerSegments()
	r.Segments.Baseline = []PromptSegment{}
	r.Breakpoints = c.breakpoints()
	r.Verdict.SavedUSD = c.CacheSavings
	if c.InputTokens > 0 {
		r.Verdict.HitRatio = min(1, float64(c.CachedInputTokens)/float64(c.InputTokens))
	}
	var b cachePrompt
	if in.Baseline != nil {
		b = parseCachePrompt(*in.Baseline)
		r.Baseline = &b.Ref
		r.Segments.Baseline = b.rulerSegments()
		r.Verdict.DeltaUSD = c.Cost - b.Cost
	}
	switch {
	case !c.hasPrompt() || r.Baseline != nil && !b.hasPrompt():
		r.Status = "payload_unavailable"
	case r.Baseline == nil:
		r.Status = "no_baseline"
	default:
		r.compare(c, b)
		if r.Divergence != nil && (len(c.meta.PrivacyBlocks) > 0 || len(b.meta.PrivacyBlocks) > 0) {
			r.Divergence.Window.Curr, r.Divergence.Window.Prev = []DiffLine{}, []DiffLine{}
		}
	}
	if len(r.Causes) == 0 {
		r.cause("unknown", "likely")
	}
	r.describe()
	return r
}

func (r *CacheXRayReport) compare(c, b cachePrompt) {
	if c.Truncated || b.Truncated {
		r.Status = "partial"
	}
	if c.Ref.Provider != b.Ref.Provider || c.Ref.Model != b.Ref.Model {
		r.cause("provider_switch", "certain")
	}
	if c.meta.ToolsHash != nil && b.meta.ToolsHash != nil {
		same := *c.meta.ToolsHash == *b.meta.ToolsHash
		r.ToolsEqual = &same
		if !same {
			r.cause("tools_changed", "certain")
			// Only hashes are captured. Never present a hash difference as tool text.
			r.Divergence = divergence("tools", "", "", 0, PromptSegment{ID: "tools", Label: "工具清单"})
		}
	}
	same := c.Instructions == b.Instructions
	instRaw, instSafe := prefixBytes(c.Instructions, b.Instructions)
	instUnknown := c.meta.InstructionsTruncated && instRaw == len(c.Instructions) || b.meta.InstructionsTruncated && instRaw == len(b.Instructions)
	if c.meta.SystemHash != "" && b.meta.SystemHash != "" && instUnknown && c.meta.SystemHash == b.meta.SystemHash {
		same, instUnknown = true, false
	}
	if !instUnknown {
		r.InstructionsEqual = &same
		if !same {
			r.cause("system_changed", "certain")
			if r.Divergence == nil {
				r.Divergence = divergence("instructions", c.Instructions, b.Instructions, instSafe, PromptSegment{ID: "system", Label: "系统提示词"})
			}
		}
	}
	changed := func(a, b string) bool { return a != "" && b != "" && a != b }
	if changed(c.meta.RequestFramingHash, b.meta.RequestFramingHash) || changed(c.meta.FramingHash, b.meta.FramingHash) ||
		changed(c.meta.SchemaHash, b.meta.SchemaHash) || changed(c.meta.ProviderProtocol, b.meta.ProviderProtocol) ||
		changed(c.meta.ProviderRoute, b.meta.ProviderRoute) || changed(c.meta.CacheStrategy, b.meta.CacheStrategy) {
		r.cause("request_framing_changed", "certain")
	}
	raw, n := prefixBytes(c.ModelInput, b.ModelInput)
	switch {
	case r.ToolsEqual != nil && !*r.ToolsEqual:
		// Tools precede the captured text. Their hash has no byte span.
	case instUnknown || !same:
		r.RawMismatchByte, r.CommonPrefixBytes = instRaw, instSafe
	default:
		r.RawMismatchByte, r.CommonPrefixBytes = len(c.Instructions)+raw, len(c.Instructions)+n
	}
	beyond := c.meta.InputTruncated && raw == len(c.ModelInput) || b.meta.InputTruncated && raw == len(b.ModelInput)
	differs := !beyond && c.ModelInput != b.ModelInput
	seg := c.segmentAt(n)
	if differs && !instUnknown && r.Divergence == nil {
		r.Divergence = divergence("model_input", c.ModelInput, b.ModelInput, n, seg)
		r.Divergence.ByteOffset = r.CommonPrefixBytes
	}
	framed := len(r.Causes) == 0 && !instUnknown
	r.Breakpoints.StaticReusable = framed && c.static > 0 && c.static == b.static && n >= c.static
	r.Breakpoints.HistoryReusable = framed && c.history > 0 && c.history == b.history && n >= c.history
	// Appending a turn preserves the old bytes but moves the emitted history
	// breakpoint. A self-check intentionally extends its answer's exact input.
	shifted := c.history != b.history && min(c.history, b.history) > 0 && n >= min(c.history, b.history) && r.BaselineMode != "selfcheck_answer"
	switch {
	case differs && (strings.HasPrefix(seg.ID, "handover") || strings.HasPrefix(b.segmentAt(n).ID, "handover") || seg.ID == "deadlines"):
		r.cause("handover_rebuilt", "likely")
	case differs && (n < min(c.static, b.static) || seg.Role == "bp2" && n < c.static):
		r.cause("static_prefix_changed", "certain")
	case !beyond && shifted:
		r.cause("history_breakpoint_shifted", "certain")
	case differs && (seg.Role == "bp3" || n < min(c.history, b.history)) && !(r.BaselineMode == "selfcheck_answer" && n == len(b.ModelInput)):
		if historyEvicted(c, b) {
			r.cause("history_window_evicted", "likely")
		} else {
			r.cause("history_rewritten", "certain")
		}
	}
	if c.CachedInputTokens == 0 && c.InputTokens > 0 {
		threshold := c.meta.MinCacheTokens
		if threshold <= 0 {
			threshold = 1024
		}
		if c.InputTokens < threshold {
			r.cause("below_min_tokens", "likely")
		}
		ttl := c.meta.CacheTTLSeconds
		if ttl <= 0 {
			ttl = 300
		}
		if framed && !b.Ref.At.IsZero() && c.Ref.At.Sub(b.Ref.At).Seconds() >= float64(ttl) && (n > 0 || c.Instructions != "") {
			r.cause("ttl_expired", "likely")
		}
	}
	if beyond || instUnknown {
		r.cause("truncated_beyond_limit", "certain")
	}
	if len(r.Causes) == 0 && c.CachedInputTokens > 0 {
		r.cause("preserved", "certain")
	}
	if len(r.Causes) > 0 && r.Causes[0].Code != "preserved" && !beyond && !instUnknown {
		r.Verdict.WastedUSD = missEstimate(c, b)
	}
}

// Estimate the price of the additional reads at the baseline's hit ratio.
// The observed savings already include any write surcharge. Never adjust them.
func missEstimate(c, b cachePrompt) *float64 {
	if b.InputTokens <= 0 || c.InputTokens <= 0 {
		return nil
	}
	expected := float64(c.InputTokens) * float64(b.CachedInputTokens) / float64(b.InputTokens)
	if b.CachedInputTokens == 0 && b.CacheWriteTokens > 0 {
		expected = float64(min(c.InputTokens, b.CacheWriteTokens))
	}
	missed := min(float64(c.InputTokens), expected) - float64(c.CachedInputTokens)
	if missed <= 0 {
		return nil
	}
	p := c.meta.Pricing
	input := p.InputUSDPerMillion
	var discount float64
	switch {
	case p.CacheReadUSDPerMillion != nil:
		discount = (input - *p.CacheReadUSDPerMillion) / 1e6
	case p.ReadFactor != nil:
		discount = input * (1 - *p.ReadFactor) / 1e6
	case c.CachedInputTokens > 0 && c.CacheSavings > 0:
		discount = c.CacheSavings / float64(c.CachedInputTokens)
	case c.Ref.Provider == b.Ref.Provider && c.Ref.Model == b.Ref.Model && b.CachedInputTokens > 0:
		discount = b.CacheSavings / float64(b.CachedInputTokens)
	}
	cost := missed * discount
	if p.WriteFactor != nil && p.ReadFactor != nil {
		cost += min(missed, float64(c.CacheWriteTokens)) * input * (*p.WriteFactor - 1) / 1e6
	}
	if cost <= 0 || math.IsInf(cost, 0) || math.IsNaN(cost) {
		return nil
	}
	return &cost
}

var causeText = map[string][3]string{
	"provider_switch":            {"模型或通道切换", "两次调用使用的模型或服务通道不同。", "尽量让连续请求使用同一模型和通道。"},
	"tools_changed":              {"工具清单变化", "工具定义的指纹不同，后续前缀无法完整复用。", "保持工具定义和顺序稳定。"},
	"system_changed":             {"系统提示词变化", "两次调用的系统指令不同。", "将本轮变化的信息放到输入末尾。"},
	"request_framing_changed":    {"请求格式变化", "请求封装或缓存策略发生变化。", "核对消息结构与缓存策略。"},
	"handover_rebuilt":           {"交接摘要更新", "交接或期限段发生变化。", "检查交接更新是否必要。"},
	"static_prefix_changed":      {"固定前缀变化", "固定段在断点前出现差异。", "检查身份、规则和常驻目录的顺序。"},
	"history_window_evicted":     {"早期对话移出窗口", "原来的后续对话移到了历史开头。", "检查历史窗口容量和裁剪时机。"},
	"history_breakpoint_shifted": {"历史断点随对话漂移", "原有前缀一致，但历史断点位置改变。", "保留稳定的固定段断点。"},
	"history_rewritten":          {"对话历史改写", "已记录的历史内容发生变化。", "检查历史修订、撤销和脱敏。"},
	"below_min_tokens":           {"输入可能太短", "输入量低于估计的缓存门槛。", "核对模型的最低缓存长度。"},
	"ttl_expired":                {"缓存可能已过期", "两次调用间隔超过估计的缓存有效期。", "核对服务商的缓存有效期。"},
	"truncated_beyond_limit":     {"记录已截断", "已保存的内容不足以确认后续差异。", "查看完整记录后再判断。"},
	"preserved":                  {"缓存已复用", "服务商报告了缓存读取。", "保持当前前缀布局。"},
	"unknown":                    {"证据不足", "现有记录无法确定缓存变化的原因。", "检查调用记录和对比基准。"},
}

func (r *CacheXRayReport) cause(code, confidence string) {
	s := causeText[code]
	r.Causes = append(r.Causes, CacheCauseItem{code, confidence, s[0], s[1], s[2]})
}

func (r *CacheXRayReport) describe() {
	v := &r.Verdict
	v.Tone = "warn"
	cause := r.Causes[0]
	switch {
	case r.Status == "no_baseline":
		v.Text = "没有可对比的历史调用"
	case r.Status == "payload_unavailable":
		v.Text = "缺少请求记录，无法比较缓存前缀"
	case cause.Code == "preserved":
		v.Tone = "ok"
		v.Text = fmt.Sprintf("跨轮缓存命中 %.0f%% · 省 $%.3f", v.HitRatio*100, v.SavedUSD)
	default:
		v.Text = cause.Label
		if cause.Confidence == "certain" && cause.Code != "truncated_beyond_limit" {
			v.Tone = "bad"
		}
		switch cause.Code {
		case "system_changed", "static_prefix_changed", "handover_rebuilt", "history_window_evicted", "history_breakpoint_shifted", "history_rewritten":
			if d := r.Divergence; d != nil {
				v.Text = fmt.Sprintf("前缀在第 %d 字节（%s）处分歧 · %s", d.ByteOffset, d.SegmentLabel, cause.Label)
			}
		}
		if v.WastedUSD != nil {
			v.Text += fmt.Sprintf(" · 多花约 $%.3f", *v.WastedUSD)
		}
	}
}

// CallLabel distinguishes the stages a person can select for comparison.
func CallLabel(function, stage string) string {
	switch stage {
	case "answer":
		if function == "secretary" {
			return "秘书答复"
		}
		if function == "deputy" {
			return "副手答复"
		}
	case "selfcheck":
		return "答复自查"
	case "reader":
		return "记忆检索"
	}
	if function == stage {
		return function
	}
	return function + " · " + stage
}
