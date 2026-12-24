package ai

import (
	"strings"
	"time"
	"unicode/utf8"
)

// RoundToolCall pairs a dispatched call with the actual message sent back,
// including any duplicate, empty-search or near-limit notice.
type RoundToolCall struct {
	ID                 string `json:"id"`
	Tool               string `json:"tool"`
	Role               string `json:"role"`
	Arguments          string `json:"arguments"`
	ArgumentsTruncated bool   `json:"argumentsTruncated,omitempty"`
	Reason             string `json:"reason"`
	Query              string `json:"query"`
	Output             string `json:"output"`
	OutputBytes        int    `json:"outputBytes"`
	Truncated          bool   `json:"truncated"`
	DurationMS         int64  `json:"durationMs"`
	Summary            string `json:"summary"`
	Error              string `json:"error"`
	ErrorDetail        string `json:"errorDetail"`
}

// RoundTranscript captures the request state and visible model response.
// DurationMS measures the model turn. Each tool has its own duration.
type RoundTranscript struct {
	Round              int             `json:"round"`
	ToolsOffered       bool            `json:"toolsOffered"`
	ToolsDisabledWhy   string          `json:"toolsDisabledWhy"`
	MovingBreakpoint   bool            `json:"movingBreakpoint"`
	AppendedBytes      int             `json:"appendedBytes"`
	InputTokens        int             `json:"inputTokens"`
	CachedInputTokens  int             `json:"cachedInputTokens"`
	CacheWriteTokens   int             `json:"cacheWriteTokens"`
	OutputTokens       int             `json:"outputTokens"`
	CostUSD            float64         `json:"costUsd"`
	DurationMS         int64           `json:"durationMs"`
	FinishReason       string          `json:"finishReason"`
	SynthesisRetry     bool            `json:"synthesisRetry"`
	AssistantText      string          `json:"assistantText"`
	AssistantTruncated bool            `json:"assistantTruncated"`
	ToolCalls          []RoundToolCall `json:"toolCalls"`
}

const (
	transcriptTextLimit     = 128 * 1024
	transcriptMessageLimit  = 16 * 1024
	transcriptArgumentLimit = 4096
)

func clipUTF8Bytes(s string, limit int) (string, bool) {
	end := min(len(s), max(0, limit))
	for end > 0 && end < len(s) && !utf8.RuneStart(s[end]) {
		end--
	}
	// PostgreSQL jsonb rejects NUL. Keep malformed tool output out of
	// the journal without modifying the conversation sent to the provider.
	text := strings.ToValidUTF8(s[:end], "�")
	text = strings.ReplaceAll(text, "\x00", "�")
	if len(text) > limit {
		return clipUTF8Bytes(text, limit)
	}
	return text, end < len(s)
}

// Reserve room for the disabled reason even if earlier messages exhaust
// the budget. One extra turn can follow the final turn for synthesis.
func (rt *toolLoopRuntime) captureText(text string, limit int) (string, bool) {
	const reserved = (HardMaxToolRounds + 2) * len("budget_or_limit")
	s, clipped := clipUTF8Bytes(text, min(limit, transcriptTextLimit-reserved-rt.transcriptBytes))
	rt.transcriptBytes += len(s)
	if clipped {
		s = strings.Clone(s)
	}
	return s, clipped
}

func (rt *toolLoopRuntime) captureRound(total *Result, start time.Time, retry bool, finish, text string) *RoundTranscript {
	u := total.RoundUsages[len(total.RoundUsages)-1]
	entry := RoundTranscript{
		Round: u.Round, ToolsOffered: u.ToolsOffered, MovingBreakpoint: u.MovingBreakpoint,
		AppendedBytes: rt.cumulativeBytes, SynthesisRetry: retry,
		InputTokens: u.InputTokens, CachedInputTokens: u.CachedInputTokens, CacheWriteTokens: u.CacheWriteTokens,
		OutputTokens: u.OutputTokens, CostUSD: u.CostUSD, DurationMS: time.Since(start).Milliseconds(),
		ToolCalls: []RoundToolCall{},
	}
	if !u.ToolsOffered {
		entry.ToolsDisabledWhy = "budget_or_limit"
		if retry {
			entry.ToolsDisabledWhy = "synthesis_retry"
		}
	}
	entry.FinishReason, _ = rt.captureText(finish, transcriptTextLimit)
	entry.AssistantText, entry.AssistantTruncated = rt.captureText(text, transcriptMessageLimit)
	total.RoundTranscripts = append(total.RoundTranscripts, entry)
	return &total.RoundTranscripts[len(total.RoundTranscripts)-1]
}

func (rt *toolLoopRuntime) captureBatch(entry *RoundTranscript, calls []ToolCall, outputs []string, traces []ToolTrace) {
	field := func(text string) string {
		s, _ := rt.captureText(text, transcriptTextLimit)
		return s
	}
	for i, tr := range traces {
		call := calls[i]
		item := RoundToolCall{
			ID: field(call.ID), Tool: field(call.Name), Role: field(tr.Role),
			Reason: field(tr.Reason), Query: field(tr.Query), Summary: field(tr.Summary),
			Error: field(tr.Error), ErrorDetail: field(tr.ErrorDetail),
			DurationMS: tr.DurationMS, OutputBytes: len(outputs[i]),
		}
		item.Arguments, item.ArgumentsTruncated = rt.captureText(string(call.Arguments), transcriptArgumentLimit)
		item.Output, item.Truncated = rt.captureText(outputs[i], transcriptMessageLimit)
		entry.ToolCalls = append(entry.ToolCalls, item)
	}
}
