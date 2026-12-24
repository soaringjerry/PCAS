package activity

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func cacheSample(input string) CacheCall {
	return CacheCall{Ref: CallRef{ID: "sample", Provider: "provider", Model: "model", Stage: "answer", At: time.Unix(100, 0)},
		HasPayload: true, Instructions: "rules", ModelInput: input, InputTokens: 10000, CachedInputTokens: 8200, CacheSavings: .048, Cost: .011}
}

func TestCacheHistoryBreakpointMovesAt25895Bytes(t *testing.T) {
	const history = "本对话历史：\n问：甲\n答：乙\n"
	static := strings.Repeat("x", 25895-len(history)-1) + "\n"
	b := cacheSample(static + history + "现在：上一轮")
	next := history + "问：丙\n答：丁\n"
	c := cacheSample(static + next + "现在：本轮")
	meta := func(h string) json.RawMessage {
		return json.RawMessage(fmt.Sprintf(`{"toolsHash":"same","staticCachePrefixBytes":%d,"historyPrefixBytes":%d,"cachePrefixBytes":%d,
 "pricing":{"inputUsdPerMillion":10,"cacheReadUsdPerMillion":1},
 "breakpoints":{"strategy":"explicit","emitted":[{"role":"bp3","offset":%d}]}}`, len(static), len(static+h), len(static+h), len(static+h)))
	}
	c.RequestMeta, b.RequestMeta = meta(next), meta(history)
	c.CachedInputTokens, c.CacheSavings, c.Cost = 3200, .01, .056
	r := BuildCacheXRay(CacheXRayInput{Current: c, Baseline: &b, BaselineMode: "prev_turn"})
	if r.Causes[0].Code != "history_breakpoint_shifted" || r.CommonPrefixBytes != len(c.Instructions)+25895 || r.Divergence.ByteOffset != r.CommonPrefixBytes || r.Divergence.SegmentID != "history-1" || !r.Breakpoints.StaticReusable || r.Breakpoints.HistoryReusable || len(r.Breakpoints.Emitted) != 1 || r.Breakpoints.Emitted[0].Offset != len(c.Instructions+static+next) {
		t.Fatalf("%+v", r)
	}
	if r.Verdict.WastedUSD == nil || math.Abs(*r.Verdict.WastedUSD-.045) > 1e-8 || r.Rounds[0].CostUSD != c.Cost || r.Verdict.SavedUSD != .01 {
		t.Fatal(r.Verdict)
	}
}

func TestCacheCausesAndLegacySections(t *testing.T) {
	const history = "本对话历史：\n问：甲\n答：乙\n问：丙\n答：丁\n"
	for _, tc := range []struct {
		code   string
		change func(c, b *CacheCall)
	}{
		{"preserved", func(c, b *CacheCall) { c.ModelInput += "a" }},
		{"provider_switch", func(c, b *CacheCall) { c.Ref.Model = "other" }},
		{"tools_changed", func(c, b *CacheCall) {
			c.RequestMeta = []byte(`{"toolsHash":"a"}`)
			b.RequestMeta = []byte(`{"toolsHash":"b"}`)
		}},
		{"system_changed", func(c, b *CacheCall) { c.Instructions += "!" }},
		{"request_framing_changed", func(c, b *CacheCall) {
			c.RequestMeta = []byte(`{"framingHash":"a"}`)
			b.RequestMeta = []byte(`{"framingHash":"b"}`)
		}},
		{"handover_rebuilt", func(c, b *CacheCall) { c.ModelInput = strings.Replace(c.ModelInput, "旧", "新", 1) }},
		{"static_prefix_changed", func(c, b *CacheCall) { c.ModelInput = strings.Replace(c.ModelInput, "规则", "身份", 1) }},
		{"history_window_evicted", func(c, b *CacheCall) { c.ModelInput = strings.Replace(c.ModelInput, "问：甲\n答：乙\n", "", 1) }},
		{"history_rewritten", func(c, b *CacheCall) { c.ModelInput = strings.Replace(c.ModelInput, "甲", "戊", 1) }},
		{"ttl_expired", func(c, b *CacheCall) { c.CachedInputTokens = 0; c.Ref.At = b.Ref.At.Add(time.Hour) }},
		{"below_min_tokens", func(c, b *CacheCall) { c.CachedInputTokens, c.InputTokens = 0, 400 }},
		{"truncated_beyond_limit", func(c, b *CacheCall) { c.ModelInput = c.ModelInput[:6]; c.Truncated = true }},
		{"unknown", func(c, b *CacheCall) { c.CachedInputTokens = 0 }},
	} {
		t.Run(tc.code, func(t *testing.T) {
			b := cacheSample("对助手的要求：规则\n交接说明（旧）\n" + history + "现在：今天")
			c := b
			tc.change(&c, &b)
			r := BuildCacheXRay(CacheXRayInput{Current: c, Baseline: &b})
			if r.Causes[0].Code != tc.code {
				t.Fatalf("%+v", r)
			}
			if tc.code == "preserved" && (r.Verdict.HitRatio != .82 || r.Verdict.Tone != "ok" || r.Segments.Current[3].Role != "bp3" || r.Rounds[0].UncachedTokens != 1800 || r.ToolsEqual != nil) {
				t.Fatal(r)
			}
			if tc.code == "truncated_beyond_limit" && (r.Divergence != nil || r.Status != "partial") {
				t.Fatal(r)
			}
		})
	}
}

func TestCacheDiffRuneOffsetsAndBoundedWindow(t *testing.T) {
	for _, width := range []int{2, 12000} {
		prefix := strings.Repeat("a\n", 15) + strings.Repeat("界", width)
		suffix := strings.Repeat("<", width) + strings.Repeat("\nb", 15)
		c, b := cacheSample(prefix+"中"+suffix), cacheSample(prefix+"丮"+suffix)
		r := BuildCacheXRay(CacheXRayInput{Current: c, Baseline: &b})
		d := r.Divergence
		if r.RawMismatchByte != len(c.Instructions+prefix)+2 || r.CommonPrefixBytes != len(c.Instructions+prefix) || d.ByteOffset != r.CommonPrefixBytes || d.Line != 16 || d.Column != width+1 || d.CharOffset != width+30 {
			t.Fatal(d)
		}
		raw, _ := json.Marshal(d.Window)
		if len(raw) > 4096 || width == 2 && len(d.Window.Curr) != 25 {
			t.Fatal(len(raw), len(d.Window.Curr))
		}
		for _, l := range d.Window.Curr {
			if !utf8.ValidString(l.Text) || l.N == 16 && (l.Mark == nil || []rune(l.Text)[l.Mark[0]] != '中') {
				t.Fatal(l)
			}
		}
	}
}

func TestCacheEvidenceAndSelfCheck(t *testing.T) {
	c := cacheSample("abcdef")
	c.RequestMeta = []byte(`{"cachePrefixBytes":6,"sections":[{"id":"part","label":"custom","role":"bp2","startByte":0,"endByte":6,"cacheable":true}],"roundUsages":[{"round":1,"inputTokens":2000,"cachedInputTokens":500,"cost":0.02,"toolsOffered":false},{"index":2,"inputTokens":4000,"cachedReadTokens":2000,"costUsd":0.01,"movingBreakpoint":true}]}`)
	r := BuildCacheXRay(CacheXRayInput{Current: c})
	if r.Status != "no_baseline" || r.Baseline != nil || r.Segments.Current[1].ID != "part" || len(r.Rounds) != 2 || r.Rounds[0].UncachedTokens != 1500 || *r.Rounds[0].ToolsOffered || !*r.Rounds[1].MovingBreakpoint {
		t.Fatal(r)
	}
	b := c
	c.Ref.Stage = "selfcheck"
	c.ModelInput += "draft"
	r = BuildCacheXRay(CacheXRayInput{Current: c, Baseline: &b, BaselineMode: "selfcheck_answer"})
	if r.Causes[0].Code != "preserved" || !r.Breakpoints.StaticReusable {
		t.Fatal(r)
	}
	b.HasPayload = false
	if BuildCacheXRay(CacheXRayInput{Current: c, Baseline: &b}).Status != "payload_unavailable" {
		t.Fatal("missing payload")
	}
	b = c
	b.RequestMeta = []byte(`{"instructionsTruncated":true}`)
	b.Instructions = "ru"
	r = BuildCacheXRay(CacheXRayInput{Current: c, Baseline: &b})
	if r.Status != "partial" || r.InstructionsEqual != nil || r.Causes[0].Code != "truncated_beyond_limit" {
		t.Fatal(r)
	}
}

func TestCacheUsesRecordedSpansToolAbsenceAndRoundPrices(t *testing.T) {
	c := cacheSample("abcdefghi")
	c.RequestMeta = []byte(`{
 "cacheMetadataVersion":2,"cacheStrategy":"anthropic","toolsHash":"",
 "staticCachePrefixBytes":3,"historyPrefixBytes":6,"cachePrefixBytes":6,
 "sections":[{"key":"anchor_static","start":0,"end":0,"role":"user"},
 {"key":"handover","start":0,"end":3,"role":"user"},
 {"key":"history","start":3,"end":6,"role":"user"},
 {"key":"dynamic","start":6,"end":9,"role":"user"}],
 "breakpoints":[{"key":"static","end":3},{"key":"history","end":6}],
 "pricing":{"inputUsdPerMillion":10,"readFactor":0.1,"writeFactor":1.25},
 "roundUsages":[{"round":1,"inputTokens":2000,"cachedInputTokens":1000,"cacheWriteTokens":100,"costUsd":0.012,"toolsOffered":false}]}`)
	b := c
	b.RequestMeta = []byte(strings.Replace(string(c.RequestMeta), `"toolsHash":""`, `"toolsHash":"prior"`, 1))
	b.Instructions = "previous"
	b.ModelInput = "ABCdefghi"
	c.CachedInputTokens = 3200
	c.CacheWriteTokens = 100
	r := BuildCacheXRay(CacheXRayInput{Current: c, Baseline: &b})
	if r.ToolsEqual == nil || *r.ToolsEqual || r.Divergence.Target != "tools" || r.Causes[0].Code != "tools_changed" || r.Causes[1].Code != "system_changed" || r.Causes[2].Code != "handover_rebuilt" {
		t.Fatal(r)
	}
	if len(r.Segments.Current) != 4 || r.Segments.Current[2].Role != "bp3" || r.Segments.Current[3].Role != "tail" || r.Breakpoints.Emitted[1].Offset != len(c.Instructions)+6 || r.Breakpoints.Strategy != "anthropic" {
		t.Fatal(r)
	}
	if r.Verdict.WastedUSD == nil || math.Abs(*r.Verdict.WastedUSD-.04525) > 1e-8 || r.Rounds[0].UncachedTokens != 900 || r.Rounds[0].CostUSD != .012 {
		t.Fatal(r.Verdict, r.Rounds)
	}
}

func TestCacheRulerSpansAndFractureShareOneByteSpace(t *testing.T) {
	c := cacheSample("甲乙丙")
	c.Instructions = "系统\n"
	c.RequestMeta = []byte(`{"staticCachePrefixBytes":3,"historyPrefixBytes":6,
	"breakpoints":[{"key":"system","end":7},{"key":"static","end":3},{"target":"model_input","offset":6}]}`)
	b := c
	b.ModelInput = "甲乙中"
	for _, system := range []string{c.Instructions, "系甲", ""} {
		b.Instructions = system
		r := BuildCacheXRay(CacheXRayInput{Current: c, Baseline: &b})
		for _, side := range []struct {
			call  CacheCall
			spans []PromptSegment
		}{{c, r.Segments.Current}, {b, r.Segments.Baseline}} {
			end := 0
			for _, s := range side.spans {
				if s.StartByte != end || s.EndByte <= s.StartByte {
					t.Fatal(side.spans)
				}
				end = s.EndByte
			}
			if end != len(side.call.Instructions+side.call.ModelInput) {
				t.Fatal(side.spans)
			}
		}
		bp := r.Breakpoints
		if bp.StaticOffset != 10 || bp.HistoryOffset != 13 || bp.Emitted[0].Offset != 7 || bp.Emitted[1].Offset != 10 || bp.Emitted[2].Offset != 13 {
			t.Fatal(bp)
		}
		d := r.Divergence
		if d == nil || d.ByteOffset != r.CommonPrefixBytes {
			t.Fatal(r)
		}
		if system == c.Instructions {
			if d.Target != "model_input" || d.ByteOffset != 13 || d.CharOffset != 2 || d.Line != 1 || d.Column != 3 || d.SectionLine != 1 || d.SegmentID != r.Segments.Current[3].ID {
				t.Fatal(d)
			}
		} else if d.Target != "instructions" || d.ByteOffset != min(3, len(system)) {
			t.Fatal(d)
		}
	}
}

func TestCacheComparisonRequiresPromptTextOnBothSides(t *testing.T) {
	blocked := CacheCall{
		HasPayload:  true,
		RequestMeta: json.RawMessage(`{"privacyBlocks":[{"stage":"answer","drawer":"vault","reason":"vault_cloud_blocked","count":1}]}`),
	}
	saved := cacheSample("question")
	for _, in := range []CacheXRayInput{
		{Current: blocked, Baseline: &saved},
		{Current: saved, Baseline: &blocked},
		{Current: blocked},
		{Current: CacheCall{HasPayload: true}, Baseline: &saved},
	} {
		r := BuildCacheXRay(in)
		if r.Status != "payload_unavailable" || r.Divergence != nil || r.InstructionsEqual != nil || r.Causes[0].Code != "unknown" {
			t.Fatalf("comparison without prompt text: %+v", r)
		}
		if in.Current.ModelInput == "" && len(r.Segments.Current) != 0 {
			t.Fatalf("unexpected segments: %+v", r.Segments.Current)
		}
	}
}
