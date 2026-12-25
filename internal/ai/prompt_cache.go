package ai

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"strings"
	"unicode/utf8"
)

const minCachePrefixBytes = 1024

// PromptCacheKey scopes routing to the owner and the exact system bytes sent
// to the provider. A self-check can have a different audit identity.
func PromptCacheKey(ownerID, systemInstructions string) string {
	if strings.TrimSpace(ownerID) == "" || strings.TrimSpace(systemInstructions) == "" {
		return ""
	}
	system := sha256.Sum256([]byte(systemInstructions))
	key := sha256.Sum256([]byte(ownerID + "\x00" + hex.EncodeToString(system[:])))
	return "pcas:v1:" + hex.EncodeToString(key[:12])
}

type openRouterSessionIDKey struct{}

func withOpenRouterSessionID(ctx context.Context, key string) context.Context {
	if strings.TrimSpace(key) == "" {
		return ctx
	}
	return context.WithValue(ctx, openRouterSessionIDKey{}, key)
}

func openRouterSessionID(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	v, _ := ctx.Value(openRouterSessionIDKey{}).(string)
	return v
}

func isOfficialOpenAIURL(raw string) bool {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return true
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == "api.openai.com" || strings.HasSuffix(host, ".api.openai.com")
}

func isGoogleGeminiOpenAIURL(raw string) bool {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return strings.EqualFold(u.Hostname(), "generativelanguage.googleapis.com")
}

func supportsOpenAIExtendedRetention(model string) bool {
	m := strings.ToLower(strings.TrimSpace(model))
	return strings.HasPrefix(m, "gpt-5") || strings.HasPrefix(m, "gpt-4.1")
}

func isPromptCacheRetentionRejected(err error) bool {
	var pe *ProviderError
	if !errors.As(err, &pe) || pe.HTTPStatus != http.StatusBadRequest {
		return false
	}
	low := strings.ToLower(pe.Code + " " + pe.Message)
	return strings.Contains(low, "prompt_cache_retention")
}

func (p Provider) setPromptCacheKey(body map[string]any, key string) {
	if key != "" && (p.Protocol == "openai" || p.Protocol == "responses") && isOfficialOpenAIURL(p.BaseURL) {
		body["prompt_cache_key"] = key
		if supportsOpenAIExtendedRetention(p.Model) {
			body["prompt_cache_retention"] = "24h"
		}
	}
}

func anthropicLongTTLEnabled() bool {
	return strings.EqualFold(strings.TrimSpace(os.Getenv("PCAS_ANTHROPIC_CACHE_TTL")), "1h")
}

func estimatedToolDefsBytes(defs []ToolDef) int {
	if len(defs) == 0 {
		return 0
	}
	data, _ := json.Marshal(defs)
	return len(data)
}

// The tool catalog precedes the system block in the cached prefix.
func shouldCacheSystemBlock(system string, defs []ToolDef) bool {
	return len(system) > 0 && (len(system) >= 2048 || len(system)+estimatedToolDefsBytes(defs) >= 2048)
}

func cachedTextBlock(text string) map[string]any {
	return cachedTextBlockWithTTL(text, false)
}

func cachedTextBlockWithTTL(text string, longTTL bool) map[string]any {
	cc := map[string]string{"type": "ephemeral"}
	if longTTL {
		cc["ttl"] = "1h"
	}
	return map[string]any{
		"type":          "text",
		"text":          text,
		"cache_control": cc,
	}
}

func openRouterUserContent(prompt string, cachePrefixBytes int, image *Image) any {
	return openRouterUserContentTTL(prompt, cachePrefixBytes, image, false)
}

func openRouterUserContentTTL(prompt string, cachePrefixBytes int, image *Image, longTTL bool) any {
	if image == nil {
		return cacheableUserContent(prompt, cachePrefixBytes, nil, longTTL)
	}
	return cacheableUserContent(prompt, cachePrefixBytes, map[string]any{
		"type":      "image_url",
		"image_url": map[string]string{"url": image.DataURL()},
	}, longTTL)
}

func anthropicUserContent(prompt string, cachePrefixBytes int, image *Image) any {
	return anthropicUserContentTTL(prompt, cachePrefixBytes, image, false)
}

func anthropicUserContentTTL(prompt string, cachePrefixBytes int, image *Image, longTTL bool) any {
	if image == nil {
		return cacheableUserContent(prompt, cachePrefixBytes, nil, longTTL)
	}
	return cacheableUserContent(prompt, cachePrefixBytes, map[string]any{
		"type": "image",
		"source": map[string]string{
			"type":       "base64",
			"media_type": image.MediaType,
			"data":       strings.TrimPrefix(image.DataURL(), "data:"+image.MediaType+";base64,"),
		},
	}, longTTL)
}

func cacheableUserContent(prompt string, split int, imageBlock map[string]any, longTTL bool) any {
	canSplit := split > 0 && split < len(prompt) && utf8.ValidString(prompt[:split])
	if !canSplit && imageBlock == nil {
		return prompt
	}
	blocks := make([]any, 0, 3)
	if canSplit {
		blocks = append(blocks, cachedTextBlockWithTTL(prompt[:split], longTTL), map[string]any{"type": "text", "text": prompt[split:]})
	} else {
		blocks = append(blocks, map[string]string{"type": "text", "text": prompt})
	}
	if imageBlock != nil {
		blocks = append(blocks, imageBlock)
	}
	return blocks
}

// Anthropic can move one marker after the system, static and history markers.
// Keep the previous map so advancing never scans assistant messages.
type toolCacheBreakpoint struct {
	previous  map[string]any
	plainText string
}

func (b *toolCacheBreakpoint) markAnthropic(result map[string]any) {
	delete(b.previous, "cache_control")
	result["cache_control"] = map[string]string{"type": "ephemeral"}
	b.previous = result
}

func (b *toolCacheBreakpoint) markOpenRouter(message map[string]any, text string) {
	if b.previous != nil {
		b.previous["content"] = b.plainText
	}
	message["content"] = []any{cachedTextBlock(text)}
	b.previous, b.plainText = message, text
}

// cachePricingFactors returns the input-rate multiplier for cached reads and
// cache writes. Anthropic discounts cache reads by 90% (0.10x) and charges
// 1.25x for cache creation; OpenAI/Responses/Codex discount cached reads by 75%
// (0.25x) with 1.0x writes.
func (p Provider) cachePricingFactors() (readFactor, writeFactor float64) {
	if p.Protocol == "anthropic" || (isOpenRouterURL(p.BaseURL) && isAnthropicModel(p.Model)) {
		return 0.10, 1.25
	}
	return 0.25, 1.0
}

func (p Provider) account(result Result, input string, image *Image) Result {
	if result.InputTokens < 0 {
		result.InputTokens = 0
	}
	if result.OutputTokens < 0 {
		result.OutputTokens = 0
	}
	if result.CachedInputTokens < 0 {
		result.CachedInputTokens = 0
	}
	if result.CacheWriteTokens < 0 {
		result.CacheWriteTokens = 0
	}
	if result.InputTokens == 0 {
		result.InputTokens = len([]rune(input))
		if image != nil {
			result.InputTokens += len(image.DataURL())
		}
		result.InputEstimated = true
	}
	if result.OutputTokens == 0 {
		result.OutputTokens = len([]rune(result.Text))
		result.OutputEstimated = true
	}
	if result.CachedInputTokens > result.InputTokens {
		result.CachedInputTokens = result.InputTokens
	}
	remaining := result.InputTokens - result.CachedInputTokens
	if result.CacheWriteTokens > remaining {
		result.CacheWriteTokens = remaining
	}
	uncached := result.InputTokens - result.CachedInputTokens - result.CacheWriteTokens
	in, out, estimate := p.accountingRates()
	readFactor, writeFactor := p.cachePricingFactors()
	inputWeighted := float64(uncached)*in + float64(result.CachedInputTokens)*in*readFactor + float64(result.CacheWriteTokens)*in*writeFactor
	savings := (float64(result.InputTokens)*in - inputWeighted) / 1e6
	if savings < 0 {
		savings = 0
	}
	result.CacheSavings = savings
	result.Cost = (inputWeighted + float64(result.OutputTokens)*out) / 1e6
	result.CostEstimated = estimate || in+out > 0 && (result.InputEstimated || result.OutputEstimated)
	return result
}

func (p Provider) accountWithError(result Result, input string, image *Image, err error) Result {
	// An upstream rate-limit rejection (HTTP 429 / quota limit) that returned
	// zero usage was rejected before inference: do not fabricate phantom token
	// counts or cost in model_usage.
	if err != nil && (IsRateLimited(err) || isPreInferenceError(err)) && result.InputTokens == 0 && result.OutputTokens == 0 {
		result.Cost = 0
		result.CacheSavings = 0
		result.InputEstimated = false
		result.OutputEstimated = false
		result.CostEstimated = false
		return result
	}
	return p.account(result, input, image)
}
