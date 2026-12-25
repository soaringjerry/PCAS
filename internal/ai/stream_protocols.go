package ai

import (
	"context"
	"encoding/json"
	"io"
	"math"
	"sort"
	"strings"
)

type openAIChatUsage struct {
	Prompt              int     `json:"prompt_tokens"`
	Completion          int     `json:"completion_tokens"`
	Input               int     `json:"input_tokens"`
	Output              int     `json:"output_tokens"`
	Cost                float64 `json:"cost"`
	PromptCacheHit      int     `json:"prompt_cache_hit_tokens"`
	PromptTokensDetails struct {
		CachedTokens     int `json:"cached_tokens"`
		CacheWriteTokens int `json:"cache_write_tokens"`
	} `json:"prompt_tokens_details"`
	InputTokensDetails struct {
		CachedTokens     int `json:"cached_tokens"`
		CacheWriteTokens int `json:"cache_write_tokens"`
	} `json:"input_tokens_details"`
}

type openAIChatStreamResp struct {
	Choices []struct {
		FinishReason string          `json:"finish_reason"`
		Message      json.RawMessage `json:"message"`
	} `json:"choices"`
	Usage openAIChatUsage `json:"usage"`
}

type openAIToolCallAcc struct {
	id        string
	typ       string
	name      strings.Builder
	arguments strings.Builder
	extra     map[string]json.RawMessage
}

func (r *Registry) callOpenAIChat(ctx context.Context, p Provider, body map[string]any, round int, onDelta TextDeltaFunc, resp *openAIChatStreamResp) error {
	if onDelta == nil {
		return r.call(ctx, p, "/chat/completions", body, resp)
	}
	streamed, err := r.callStreamingJSON(ctx, p, "/chat/completions", body, resp, func(reader io.Reader, key string) error {
		return consumeOpenAIChatSSE(ctx, p.Protocol, key, reader, round, onDelta, resp)
	})
	if err != nil {
		return err
	}
	if !streamed && len(resp.Choices) > 0 {
		var msg struct {
			Content string `json:"content"`
		}
		if json.Unmarshal(resp.Choices[0].Message, &msg) == nil && msg.Content != "" {
			onDelta(TextDelta{Round: round, Reset: true, Delta: msg.Content})
		}
	}
	return nil
}

func consumeOpenAIChatSSE(ctx context.Context, protocol, key string, reader io.Reader, round int, onDelta TextDeltaFunc, out *openAIChatStreamResp) error {
	onDelta(TextDelta{Round: round, Reset: true})

	var contentBuf strings.Builder
	var finishReason string
	sawChoice := false

	var toolCalls []*openAIToolCallAcc
	slotByIndex := map[int]int{}

	extraStrings := map[string]*strings.Builder{}
	extraArrays := map[string][]json.RawMessage{}
	extraRaw := map[string]json.RawMessage{}

	err := readSSEEvents(ctx, reader, func(_, data string) (bool, error) {
		trimmed := strings.TrimSpace(data)
		if trimmed == "" {
			return false, nil
		}
		if trimmed == "[DONE]" {
			return true, nil
		}
		var chunk struct {
			Error   json.RawMessage `json:"error"`
			Choices []struct {
				FinishReason *string                    `json:"finish_reason"`
				Delta        map[string]json.RawMessage `json:"delta"`
			} `json:"choices"`
			Usage *openAIChatUsage `json:"usage"`
		}
		if json.Unmarshal([]byte(trimmed), &chunk) != nil {
			return false, nil
		}
		if len(chunk.Error) > 0 && string(chunk.Error) != "null" {
			if pe := parseSSEErrorEnvelope(protocol, key, []byte(trimmed)); pe != nil {
				return false, pe
			}
		}
		if chunk.Usage != nil {
			mergeOpenAIChatUsage(&out.Usage, *chunk.Usage)
		}
		if len(chunk.Choices) == 0 {
			return false, nil
		}
		sawChoice = true
		ch := chunk.Choices[0]
		if ch.FinishReason != nil && strings.TrimSpace(*ch.FinishReason) != "" {
			finishReason = strings.TrimSpace(*ch.FinishReason)
		}
		for k, rawVal := range ch.Delta {
			if len(rawVal) == 0 || string(rawVal) == "null" {
				continue
			}
			switch k {
			case "role":
			case "content":
				var piece string
				if json.Unmarshal(rawVal, &piece) == nil && piece != "" {
					contentBuf.WriteString(piece)
					onDelta(TextDelta{Round: round, Delta: piece})
				}
			case "tool_calls":
				var deltas []map[string]json.RawMessage
				if json.Unmarshal(rawVal, &deltas) != nil {
					continue
				}
				for pos, tcMap := range deltas {
					idx := pos
					hasIdx := false
					if rawIdx, ok := tcMap["index"]; ok {
						if json.Unmarshal(rawIdx, &idx) == nil {
							hasIdx = true
						}
					}
					var tcID, tcType string
					if rawID, ok := tcMap["id"]; ok {
						_ = json.Unmarshal(rawID, &tcID)
					}
					if rawType, ok := tcMap["type"]; ok {
						_ = json.Unmarshal(rawType, &tcType)
					}
					slot, exists := slotByIndex[idx]
					if !exists || (!hasIdx && tcID != "" && len(toolCalls) > slot && toolCalls[slot].id != "" && toolCalls[slot].id != tcID) ||
						(exists && tcID != "" && toolCalls[slot].id != "" && toolCalls[slot].id != tcID) {
						slot = len(toolCalls)
						toolCalls = append(toolCalls, &openAIToolCallAcc{extra: map[string]json.RawMessage{}})
						slotByIndex[idx] = slot
					}
					acc := toolCalls[slot]
					if tcID != "" {
						acc.id = tcID
					}
					if tcType != "" {
						acc.typ = tcType
					}
					if rawFn, ok := tcMap["function"]; ok {
						var fn struct {
							Name      string `json:"name"`
							Arguments string `json:"arguments"`
						}
						if json.Unmarshal(rawFn, &fn) == nil {
							acc.name.WriteString(fn.Name)
							acc.arguments.WriteString(fn.Arguments)
						}
					}
					for ek, ev := range tcMap {
						switch ek {
						case "index", "id", "type", "function":
						default:
							if len(ev) > 0 && string(ev) != "null" {
								acc.extra[ek] = ev
							}
						}
					}
				}
			default:
				var strVal string
				if json.Unmarshal(rawVal, &strVal) == nil {
					sb := extraStrings[k]
					if sb == nil {
						sb = &strings.Builder{}
						extraStrings[k] = sb
					}
					sb.WriteString(strVal)
					continue
				}
				var arrVal []json.RawMessage
				if json.Unmarshal(rawVal, &arrVal) == nil {
					extraArrays[k] = append(extraArrays[k], arrVal...)
					continue
				}
				extraRaw[k] = rawVal
			}
		}
		return false, nil
	})
	if err != nil {
		return err
	}
	if !sawChoice && contentBuf.Len() == 0 && len(toolCalls) == 0 {
		return nil
	}
	msgMap := map[string]any{
		"role":    "assistant",
		"content": contentBuf.String(),
	}
	for k, sb := range extraStrings {
		msgMap[k] = sb.String()
	}
	for k, arr := range extraArrays {
		msgMap[k] = arr
	}
	for k, raw := range extraRaw {
		msgMap[k] = raw
	}
	if len(toolCalls) > 0 {
		outCalls := make([]map[string]any, 0, len(toolCalls))
		for _, acc := range toolCalls {
			typ := acc.typ
			if typ == "" {
				typ = "function"
			}
			item := map[string]any{
				"id":   acc.id,
				"type": typ,
				"function": map[string]any{
					"name":      acc.name.String(),
					"arguments": acc.arguments.String(),
				},
			}
			for ek, ev := range acc.extra {
				item[ek] = ev
			}
			outCalls = append(outCalls, item)
		}
		msgMap["tool_calls"] = outCalls
	}
	rawMsg, _ := json.Marshal(msgMap)
	out.Choices = []struct {
		FinishReason string          `json:"finish_reason"`
		Message      json.RawMessage `json:"message"`
	}{{
		FinishReason: finishReason,
		Message:      rawMsg,
	}}
	return nil
}

func mergeOpenAIChatUsage(dst *openAIChatUsage, src openAIChatUsage) {
	if v := max(src.Input, src.Prompt); v > 0 {
		dst.Input = max(dst.Input, src.Input)
		dst.Prompt = max(dst.Prompt, src.Prompt)
	}
	if v := max(src.Output, src.Completion); v > 0 {
		dst.Output = max(dst.Output, src.Output)
		dst.Completion = max(dst.Completion, src.Completion)
	}
	dst.PromptCacheHit = max(dst.PromptCacheHit, src.PromptCacheHit)
	dst.PromptTokensDetails.CachedTokens = max(dst.PromptTokensDetails.CachedTokens, src.PromptTokensDetails.CachedTokens)
	dst.PromptTokensDetails.CacheWriteTokens = max(dst.PromptTokensDetails.CacheWriteTokens, src.PromptTokensDetails.CacheWriteTokens)
	dst.InputTokensDetails.CachedTokens = max(dst.InputTokensDetails.CachedTokens, src.InputTokensDetails.CachedTokens)
	dst.InputTokensDetails.CacheWriteTokens = max(dst.InputTokensDetails.CacheWriteTokens, src.InputTokensDetails.CacheWriteTokens)
	if src.Cost > 0 {
		dst.Cost = src.Cost
	}
}

type responsesStreamResp struct {
	IncompleteDetails *struct {
		Reason string `json:"reason"`
	} `json:"incomplete_details"`
	Output []json.RawMessage `json:"output"`
	Usage  struct {
		Input              int     `json:"input_tokens"`
		Output             int     `json:"output_tokens"`
		Cost               float64 `json:"cost"`
		InputTokensDetails struct {
			CachedTokens     int `json:"cached_tokens"`
			CacheWriteTokens int `json:"cache_write_tokens"`
		} `json:"input_tokens_details"`
	} `json:"usage"`
}

func (r *Registry) callResponses(ctx context.Context, p Provider, body map[string]any, round int, onDelta TextDeltaFunc, resp *responsesStreamResp) error {
	if onDelta == nil {
		return r.call(ctx, p, "/responses", body, resp)
	}
	streamed, err := r.callStreamingJSON(ctx, p, "/responses", body, resp, func(reader io.Reader, key string) error {
		return consumeResponsesSSE(ctx, p.Protocol, key, reader, round, onDelta, resp)
	})
	if err != nil {
		return err
	}
	if !streamed {
		var text strings.Builder
		for _, rawItem := range resp.Output {
			var item struct {
				Content []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"content"`
			}
			if json.Unmarshal(rawItem, &item) == nil {
				for _, c := range item.Content {
					if c.Type == "output_text" {
						text.WriteString(c.Text)
					}
				}
			}
		}
		if text.Len() > 0 {
			onDelta(TextDelta{Round: round, Reset: true, Delta: text.String()})
		}
	}
	return nil
}

func consumeResponsesSSE(ctx context.Context, protocol, key string, reader io.Reader, round int, onDelta TextDeltaFunc, out *responsesStreamResp) error {
	onDelta(TextDelta{Round: round, Reset: true})
	var fallbackText strings.Builder
	itemsByIndex := map[int]json.RawMessage{}
	var orderedFallback []json.RawMessage

	err := readSSEEvents(ctx, reader, func(eventName, data string) (bool, error) {
		trimmed := strings.TrimSpace(data)
		if trimmed == "" {
			return false, nil
		}
		if trimmed == "[DONE]" {
			return true, nil
		}
		var ev struct {
			Type        string               `json:"type"`
			Delta       string               `json:"delta"`
			OutputIndex *int                 `json:"output_index"`
			Item        json.RawMessage      `json:"item"`
			Response    *responsesStreamResp `json:"response"`
		}
		if json.Unmarshal([]byte(trimmed), &ev) != nil {
			return false, nil
		}
		typ := ev.Type
		if typ == "" {
			typ = eventName
		}
		switch typ {
		case "response.output_text.delta":
			if ev.Delta != "" {
				fallbackText.WriteString(ev.Delta)
				onDelta(TextDelta{Round: round, Delta: ev.Delta})
			}
		case "response.output_item.done":
			if len(ev.Item) > 0 {
				if ev.OutputIndex != nil {
					itemsByIndex[*ev.OutputIndex] = ev.Item
				} else {
					orderedFallback = append(orderedFallback, ev.Item)
				}
			}
		case "response.completed", "response.incomplete":
			if ev.Response != nil {
				*out = *ev.Response
			}
			return typ == "response.completed", nil
		case "response.failed", "error":
			if pe := parseSSEErrorEnvelope(protocol, key, []byte(trimmed)); pe != nil {
				return false, pe
			}
		}
		return false, nil
	})
	if err != nil {
		return err
	}
	if len(out.Output) == 0 {
		if len(itemsByIndex) > 0 {
			keys := make([]int, 0, len(itemsByIndex))
			for k := range itemsByIndex {
				keys = append(keys, k)
			}
			sort.Ints(keys)
			for _, k := range keys {
				out.Output = append(out.Output, itemsByIndex[k])
			}
		}
		out.Output = append(out.Output, orderedFallback...)
	}
	if len(out.Output) == 0 && fallbackText.Len() > 0 {
		synth, _ := json.Marshal(map[string]any{
			"type": "message",
			"content": []map[string]string{{
				"type": "output_text",
				"text": fallbackText.String(),
			}},
		})
		out.Output = []json.RawMessage{synth}
	}
	return nil
}

type anthropicStreamResp struct {
	StopReason string            `json:"stop_reason"`
	Content    []json.RawMessage `json:"content"`
	Usage      struct {
		Input              int     `json:"input_tokens"`
		Output             int     `json:"output_tokens"`
		Cost               float64 `json:"cost"`
		CacheReadInput     int     `json:"cache_read_input_tokens"`
		CacheCreationInput int     `json:"cache_creation_input_tokens"`
	} `json:"usage"`
}

type anthropicBlockAcc struct {
	base      map[string]any
	typ       string
	text      strings.Builder
	inputJSON strings.Builder
	thinking  strings.Builder
	signature strings.Builder
}

func (r *Registry) callAnthropic(ctx context.Context, p Provider, body map[string]any, round int, onDelta TextDeltaFunc, resp *anthropicStreamResp) error {
	if onDelta == nil {
		return r.call(ctx, p, "/messages", body, resp)
	}
	streamed, err := r.callStreamingJSON(ctx, p, "/messages", body, resp, func(reader io.Reader, key string) error {
		return consumeAnthropicSSE(ctx, key, reader, round, onDelta, resp)
	})
	if err != nil {
		return err
	}
	if !streamed {
		var text strings.Builder
		for _, rawBlock := range resp.Content {
			var c struct {
				Type string `json:"type"`
				Text string `json:"text"`
			}
			if json.Unmarshal(rawBlock, &c) == nil && c.Type == "text" {
				text.WriteString(c.Text)
			}
		}
		if text.Len() > 0 {
			onDelta(TextDelta{Round: round, Reset: true, Delta: text.String()})
		}
	}
	return nil
}

func consumeAnthropicSSE(ctx context.Context, key string, reader io.Reader, round int, onDelta TextDeltaFunc, out *anthropicStreamResp) error {
	onDelta(TextDelta{Round: round, Reset: true})
	blocks := map[int]*anthropicBlockAcc{}

	err := readSSEEvents(ctx, reader, func(eventName, data string) (bool, error) {
		trimmed := strings.TrimSpace(data)
		if trimmed == "" || trimmed == "[DONE]" {
			return trimmed == "[DONE]", nil
		}
		var ev struct {
			Type    string `json:"type"`
			Index   int    `json:"index"`
			Message *struct {
				StopReason string `json:"stop_reason"`
				Usage      struct {
					Input              int     `json:"input_tokens"`
					Output             int     `json:"output_tokens"`
					Cost               float64 `json:"cost"`
					CacheReadInput     int     `json:"cache_read_input_tokens"`
					CacheCreationInput int     `json:"cache_creation_input_tokens"`
				} `json:"usage"`
			} `json:"message"`
			ContentBlock map[string]any `json:"content_block"`
			Delta        *struct {
				Type        string `json:"type"`
				Text        string `json:"text"`
				PartialJSON string `json:"partial_json"`
				Thinking    string `json:"thinking"`
				Signature   string `json:"signature"`
				StopReason  string `json:"stop_reason"`
			} `json:"delta"`
			Usage *struct {
				Input              int     `json:"input_tokens"`
				Output             int     `json:"output_tokens"`
				Cost               float64 `json:"cost"`
				CacheReadInput     int     `json:"cache_read_input_tokens"`
				CacheCreationInput int     `json:"cache_creation_input_tokens"`
			} `json:"usage"`
		}
		if json.Unmarshal([]byte(trimmed), &ev) != nil {
			return false, nil
		}
		typ := ev.Type
		if typ == "" {
			typ = eventName
		}
		switch typ {
		case "message_start":
			if ev.Message != nil {
				if ev.Message.StopReason != "" {
					out.StopReason = ev.Message.StopReason
				}
				u := ev.Message.Usage
				out.Usage.Input = max(out.Usage.Input, u.Input)
				out.Usage.Output = max(out.Usage.Output, u.Output)
				out.Usage.CacheReadInput = max(out.Usage.CacheReadInput, u.CacheReadInput)
				out.Usage.CacheCreationInput = max(out.Usage.CacheCreationInput, u.CacheCreationInput)
				if u.Cost > 0 {
					out.Usage.Cost = u.Cost
				}
			}
		case "content_block_start":
			base := ev.ContentBlock
			if base == nil {
				base = map[string]any{}
			}
			bType, _ := base["type"].(string)
			acc := &anthropicBlockAcc{base: base, typ: bType}
			if initText, ok := base["text"].(string); ok && initText != "" {
				acc.text.WriteString(initText)
				onDelta(TextDelta{Round: round, Delta: initText})
			}
			if initThink, ok := base["thinking"].(string); ok {
				acc.thinking.WriteString(initThink)
			}
			if initSig, ok := base["signature"].(string); ok {
				acc.signature.WriteString(initSig)
			}
			blocks[ev.Index] = acc
		case "content_block_delta":
			if ev.Delta == nil {
				return false, nil
			}
			acc := blocks[ev.Index]
			if acc == nil {
				acc = &anthropicBlockAcc{base: map[string]any{}}
				blocks[ev.Index] = acc
			}
			switch ev.Delta.Type {
			case "text_delta":
				if acc.typ == "" {
					acc.typ = "text"
					acc.base["type"] = "text"
				}
				if ev.Delta.Text != "" {
					acc.text.WriteString(ev.Delta.Text)
					onDelta(TextDelta{Round: round, Delta: ev.Delta.Text})
				}
			case "input_json_delta":
				if acc.typ == "" {
					acc.typ = "tool_use"
					acc.base["type"] = "tool_use"
				}
				acc.inputJSON.WriteString(ev.Delta.PartialJSON)
			case "thinking_delta":
				if acc.typ == "" {
					acc.typ = "thinking"
					acc.base["type"] = "thinking"
				}
				acc.thinking.WriteString(ev.Delta.Thinking)
			case "signature_delta":
				acc.signature.WriteString(ev.Delta.Signature)
			}
		case "message_delta":
			if ev.Delta != nil && ev.Delta.StopReason != "" {
				out.StopReason = ev.Delta.StopReason
			}
			if ev.Usage != nil {
				if ev.Usage.Input > 0 {
					out.Usage.Input = ev.Usage.Input
				}
				if ev.Usage.Output > 0 {
					out.Usage.Output = ev.Usage.Output
				}
				if ev.Usage.CacheReadInput > 0 {
					out.Usage.CacheReadInput = ev.Usage.CacheReadInput
				}
				if ev.Usage.CacheCreationInput > 0 {
					out.Usage.CacheCreationInput = ev.Usage.CacheCreationInput
				}
				if ev.Usage.Cost > 0 {
					out.Usage.Cost = ev.Usage.Cost
				}
			}
		case "message_stop":
			return true, nil
		case "error":
			if pe := parseSSEErrorEnvelope("anthropic", key, []byte(trimmed)); pe != nil {
				return false, pe
			}
		}
		return false, nil
	})
	if err != nil {
		return err
	}
	if len(blocks) > 0 {
		indices := make([]int, 0, len(blocks))
		for idx := range blocks {
			indices = append(indices, idx)
		}
		sort.Ints(indices)
		for _, idx := range indices {
			acc := blocks[idx]
			switch acc.typ {
			case "text":
				acc.base["text"] = acc.text.String()
			case "tool_use":
				if acc.inputJSON.Len() > 0 {
					rawIn := strings.TrimSpace(acc.inputJSON.String())
					var parsed any
					if json.Unmarshal([]byte(rawIn), &parsed) == nil {
						acc.base["input"] = json.RawMessage(rawIn)
					} else {
						acc.base["input"] = map[string]any{}
					}
				} else if _, has := acc.base["input"]; !has {
					acc.base["input"] = map[string]any{}
				}
			case "thinking":
				acc.base["thinking"] = acc.thinking.String()
				if acc.signature.Len() > 0 {
					acc.base["signature"] = acc.signature.String()
				}
			}
			rawBlock, err := json.Marshal(acc.base)
			if err == nil {
				out.Content = append(out.Content, rawBlock)
			}
		}
	}
	return nil
}

func (r *Registry) generateHTTPStreamingResult(ctx context.Context, p Provider, path string, body map[string]any, system, prompt string, image *Image, isOR bool, onDelta TextDeltaFunc) (Result, error) {
	text, finishReason, streamUsage, cacheRead, cacheCreate, err := r.generateHTTPStreaming(ctx, p, path, body, onDelta)
	if err != nil {
		return p.accountWithError(Result{}, system+prompt, image, err), err
	}
	inTok := max(streamUsage.Input, streamUsage.Prompt)
	cachedTok := max(streamUsage.PromptTokensDetails.CachedTokens, streamUsage.InputTokensDetails.CachedTokens, streamUsage.PromptCacheHit)
	cacheWriteTok := max(streamUsage.PromptTokensDetails.CacheWriteTokens, streamUsage.InputTokensDetails.CacheWriteTokens)
	if p.Protocol == "anthropic" {
		cachedTok = max(cachedTok, cacheRead)
		cacheWriteTok = max(cacheWriteTok, max(0, cacheCreate))
		inTok = max(0, streamUsage.Input) + max(0, cachedTok) + cacheWriteTok
	}
	accounted := p.account(Result{
		Text:              text,
		InputTokens:       inTok,
		CachedInputTokens: cachedTok,
		CacheWriteTokens:  cacheWriteTok,
		OutputTokens:      max(streamUsage.Output, streamUsage.Completion),
	}, system+prompt, image)
	if isOR && streamUsage.Cost > 0 && !math.IsNaN(streamUsage.Cost) && !math.IsInf(streamUsage.Cost, 0) {
		accounted.Cost = streamUsage.Cost
		accounted.CostEstimated = false
	}
	if strings.TrimSpace(text) == "" {
		return accounted, noTextError{finishReason}
	}
	return accounted, nil
}

func (r *Registry) generateHTTPStreaming(ctx context.Context, p Provider, path string, body map[string]any, onDelta TextDeltaFunc) (text, finishReason string, usage openAIChatUsage, anthropicCacheRead, anthropicCacheCreate int, err error) {
	switch p.Protocol {
	case "responses":
		var resp responsesStreamResp
		if err := r.callResponses(ctx, p, body, 0, onDelta, &resp); err != nil {
			return "", "", usage, 0, 0, err
		}
		usage.Input = resp.Usage.Input
		usage.Output = resp.Usage.Output
		usage.Cost = resp.Usage.Cost
		usage.InputTokensDetails.CachedTokens = resp.Usage.InputTokensDetails.CachedTokens
		usage.InputTokensDetails.CacheWriteTokens = resp.Usage.InputTokensDetails.CacheWriteTokens
		if resp.IncompleteDetails != nil {
			finishReason = strings.TrimSpace(resp.IncompleteDetails.Reason)
		}
		var sb strings.Builder
		for _, rawItem := range resp.Output {
			var item struct {
				Content []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"content"`
			}
			if json.Unmarshal(rawItem, &item) == nil {
				for _, c := range item.Content {
					if c.Type == "output_text" {
						sb.WriteString(c.Text)
					}
				}
			}
		}
		return sb.String(), finishReason, usage, 0, 0, nil
	case "anthropic":
		var resp anthropicStreamResp
		if err := r.callAnthropic(ctx, p, body, 0, onDelta, &resp); err != nil {
			return "", "", usage, 0, 0, err
		}
		usage.Input = resp.Usage.Input
		usage.Output = resp.Usage.Output
		usage.Cost = resp.Usage.Cost
		finishReason = strings.TrimSpace(resp.StopReason)
		var sb strings.Builder
		for _, rawBlock := range resp.Content {
			var c struct {
				Type string `json:"type"`
				Text string `json:"text"`
			}
			if json.Unmarshal(rawBlock, &c) == nil && c.Type == "text" {
				sb.WriteString(c.Text)
			}
		}
		return sb.String(), finishReason, usage, resp.Usage.CacheReadInput, resp.Usage.CacheCreationInput, nil
	default:
		var resp openAIChatStreamResp
		if err := r.callOpenAIChat(ctx, p, body, 0, onDelta, &resp); err != nil {
			return "", "", usage, 0, 0, err
		}
		usage = resp.Usage
		if len(resp.Choices) > 0 {
			finishReason = strings.TrimSpace(resp.Choices[0].FinishReason)
			var msg struct {
				Content string `json:"content"`
			}
			_ = json.Unmarshal(resp.Choices[0].Message, &msg)
			text = msg.Content
		}
		return text, finishReason, usage, 0, 0, nil
	}
}
