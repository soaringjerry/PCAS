package ai

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/url"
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

func (p Provider) setPromptCacheKey(body map[string]any, key string) {
	if key != "" && (p.Protocol == "openai" || p.Protocol == "responses") && isOfficialOpenAIURL(p.BaseURL) {
		body["prompt_cache_key"] = key
	}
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
	return map[string]any{
		"type":          "text",
		"text":          text,
		"cache_control": map[string]string{"type": "ephemeral"},
	}
}

func openRouterUserContent(prompt string, cachePrefixBytes int, image *Image) any {
	if image == nil {
		return cacheableUserContent(prompt, cachePrefixBytes, nil)
	}
	return cacheableUserContent(prompt, cachePrefixBytes, map[string]any{
		"type":      "image_url",
		"image_url": map[string]string{"url": image.DataURL()},
	})
}

func anthropicUserContent(prompt string, cachePrefixBytes int, image *Image) any {
	if image == nil {
		return cacheableUserContent(prompt, cachePrefixBytes, nil)
	}
	return cacheableUserContent(prompt, cachePrefixBytes, map[string]any{
		"type": "image",
		"source": map[string]string{
			"type":       "base64",
			"media_type": image.MediaType,
			"data":       strings.TrimPrefix(image.DataURL(), "data:"+image.MediaType+";base64,"),
		},
	})
}

func cacheableUserContent(prompt string, split int, imageBlock map[string]any) any {
	canSplit := split > 0 && split < len(prompt) && utf8.ValidString(prompt[:split])
	if !canSplit && imageBlock == nil {
		return prompt
	}
	blocks := make([]any, 0, 3)
	if canSplit {
		blocks = append(blocks, cachedTextBlock(prompt[:split]), map[string]any{"type": "text", "text": prompt[split:]})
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
