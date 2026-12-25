package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/connectors"
	"github.com/soaringjerry/PCAS/internal/memory"
)

// DiscoveredModel is a normalized model entry returned from a Tier-3 account's
// live catalog or curated fallback list.
type DiscoveredModel struct {
	ID                  string  `json:"id"`
	Name                string  `json:"name"`
	Description         string  `json:"description,omitempty"`
	Modality            string  `json:"modality"` // chat, embedding, transcription, decision
	Protocol            string  `json:"protocol,omitempty"`
	Tier                string  `json:"tier,omitempty"`
	Vision              bool    `json:"vision,omitempty"`
	Reasoning           bool    `json:"reasoning,omitempty"`
	Search              bool    `json:"search,omitempty"`
	Free                bool    `json:"free,omitempty"`
	ContextLength       int     `json:"context_length,omitempty"`
	Dimensions          int     `json:"dimensions,omitempty"`
	InputUSDPerMillion  float64 `json:"input_usd_per_million,omitempty"`
	OutputUSDPerMillion float64 `json:"output_usd_per_million,omitempty"`
	AudioUSDPerMinute   float64 `json:"audio_usd_per_minute,omitempty"`
	Recommended         bool    `json:"recommended,omitempty"`
}

// AccountModelsResult reports discovered models for one Tier-3 account.
type AccountModelsResult struct {
	AccountID string            `json:"account_id"`
	Source    string            `json:"source"` // live, catalog, curated
	Warning   string            `json:"warning,omitempty"`
	Models    []DiscoveredModel `json:"models"`
}

func (r *Registry) discoveryHTTPClient(local bool) *http.Client {
	if r != nil && r.HTTP != nil && r.HTTP.Transport != nil {
		clone := *r.HTTP
		clone.Timeout = 8 * time.Second
		return &clone
	}
	return connectors.GuardedHTTPClient(8*time.Second, local)
}

func guessModalityFromModelID(id string) string {
	lower := strings.ToLower(strings.TrimSpace(id))
	switch {
	case strings.Contains(lower, "embedding"),
		strings.Contains(lower, "embed"),
		strings.Contains(lower, "bge-"),
		strings.Contains(lower, "e5-"),
		strings.Contains(lower, "gte-"),
		strings.Contains(lower, "text-embedding"):
		return ModalityEmbedding
	case strings.Contains(lower, "whisper"),
		strings.Contains(lower, "transcribe"),
		strings.Contains(lower, "-asr"),
		strings.Contains(lower, "asr-"),
		strings.Contains(lower, "sensevoice"),
		strings.Contains(lower, "paraformer"),
		strings.Contains(lower, "speech-to-text"):
		return ModalityTranscription
	case strings.Contains(lower, "jev-"),
		strings.Contains(lower, "decider"),
		strings.Contains(lower, "-decision"):
		return ModalityDecision
	default:
		return ModalityChat
	}
}

func guessTierFromModelID(id string, local bool) string {
	if local {
		return "local"
	}
	lower := strings.ToLower(id)
	switch {
	case strings.Contains(lower, "mini"), strings.Contains(lower, "flash"), strings.Contains(lower, "haiku"), strings.Contains(lower, "nano"), strings.Contains(lower, "lite"), strings.Contains(lower, "8b"), strings.Contains(lower, "7b"):
		return "fast"
	case strings.Contains(lower, "pro"), strings.Contains(lower, "opus"), strings.Contains(lower, "o1"), strings.Contains(lower, "o3"), strings.Contains(lower, "r1"), strings.Contains(lower, "reason"), strings.Contains(lower, "thinking"):
		return "reasoning"
	default:
		return "balanced"
	}
}

func guessVisionFromModelID(id string) bool {
	lower := strings.ToLower(id)
	for _, token := range []string{"gpt-4o", "gpt-5", "gpt-6", "claude-3", "claude-4", "claude-sonnet", "claude-opus", "claude-haiku", "gemini", "vl", "vision", "pixtral", "qwen2.5-vl", "qwen3-vl", "llama-4"} {
		if strings.Contains(lower, token) {
			return true
		}
	}
	return false
}

// DiscoverAccountModels returns available models for a Tier-3 provider account,
// querying live upstream model endpoints when supported and falling back to
// curated suggestions without blocking manual model entry.
func (r *Registry) DiscoverAccountModels(ctx context.Context, accountID, modality, query string, limit int) (AccountModelsResult, error) {
	if r == nil {
		return AccountModelsResult{}, memory.ErrUnavailable
	}
	if limit <= 0 || limit > 120 {
		limit = 80
	}
	modality = strings.ToLower(strings.TrimSpace(modality))
	if modality == "all" {
		modality = ""
	}
	settings, _ := r.readSettings()
	acc, ok := r.resolveAccount(settings, accountID)
	if !ok {
		return AccountModelsResult{}, memory.ErrNotFound
	}

	var res AccountModelsResult
	res.AccountID = acc.ID
	switch acc.Kind {
	case AccountCodex:
		res = r.discoverCodexModels(ctx, acc.ID)
	case AccountSIWC:
		res = r.discoverSIWCModels(ctx, acc.ID)
	case AccountOpenRouter:
		res = r.discoverOpenRouterModels(ctx, acc.ID, modality, query, limit)
	case "gemini":
		res = r.discoverGeminiModels(ctx, acc)
	case "anthropic":
		res = r.discoverAnthropicModels(ctx, acc)
	default:
		res = r.discoverOpenAICompatModels(ctx, acc)
	}
	res.Models = filterDiscoveredModels(res.Models, modality, query, limit)
	return res, nil
}

func filterDiscoveredModels(items []DiscoveredModel, modality, query string, limit int) []DiscoveredModel {
	q := strings.ToLower(strings.TrimSpace(query))
	seen := map[string]bool{}
	out := make([]DiscoveredModel, 0, min(len(items), limit))
	for _, it := range items {
		id := strings.TrimSpace(it.ID)
		if id == "" {
			continue
		}
		key := strings.ToLower(id) + "|" + it.Modality
		if seen[key] {
			continue
		}
		seen[key] = true
		if modality != "" && it.Modality != modality {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(it.ID+" "+it.Name+" "+it.Description), q) {
			continue
		}
		out = append(out, it)
		if len(out) >= limit {
			break
		}
	}
	return out
}

func (r *Registry) discoverCodexModels(ctx context.Context, accountID string) AccountModelsResult {
	res := AccountModelsResult{AccountID: accountID, Source: "live"}
	if r.Codex == nil {
		res.Source = "curated"
		res.Warning = "Codex 订阅未启用"
		return res
	}
	callCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	raw, err := r.Codex.Models(callCtx)
	if err != nil {
		res.Source = "curated"
		res.Warning = "暂未拉取到 Codex 在线模型列表（请确认已登录 ChatGPT），下方提供常用模型或手动输入"
		res.Models = curatedCodexModels()
		return res
	}
	parsed := parseCodexModelsPayload(raw)
	if len(parsed) == 0 {
		res.Source = "curated"
		res.Warning = "Codex 未返回模型清单，已提供常用参考模型，也可手动输入"
		res.Models = curatedCodexModels()
		return res
	}
	res.Models = parsed
	return res
}

func curatedCodexModels() []DiscoveredModel {
	return []DiscoveredModel{
		{ID: "gpt-6.1-sol", Name: "GPT-6.1 Sol", Modality: ModalityChat, Protocol: "codex", Tier: "balanced", Vision: true, Search: true, Recommended: true},
		{ID: "gpt-5.4", Name: "GPT-5.4", Modality: ModalityChat, Protocol: "codex", Tier: "reasoning", Vision: true, Reasoning: true, Search: true},
		{ID: "gpt-5.4-mini", Name: "GPT-5.4 Mini", Modality: ModalityChat, Protocol: "codex", Tier: "fast", Vision: true, Search: true},
	}
}

func parseCodexModelsPayload(raw json.RawMessage) []DiscoveredModel {
	type rawModel struct {
		ID            string `json:"id"`
		Slug          string `json:"slug"`
		Model         string `json:"model"`
		DisplayName   string `json:"displayName"`
		Name          string `json:"name"`
		Description   string `json:"description"`
		Hidden        bool   `json:"hidden"`
		IsDefault     bool   `json:"isDefault"`
		ContextWindow int    `json:"contextWindow"`
	}
	var list []rawModel
	var wrapped struct {
		Data   []rawModel `json:"data"`
		Models []rawModel `json:"models"`
		Items  []rawModel `json:"items"`
	}
	if json.Unmarshal(raw, &wrapped) == nil {
		switch {
		case len(wrapped.Data) > 0:
			list = wrapped.Data
		case len(wrapped.Models) > 0:
			list = wrapped.Models
		case len(wrapped.Items) > 0:
			list = wrapped.Items
		}
	}
	if len(list) == 0 {
		_ = json.Unmarshal(raw, &list)
	}
	out := make([]DiscoveredModel, 0, len(list))
	for _, m := range list {
		if m.Hidden {
			continue
		}
		id := firstNonEmpty(m.Model, m.Slug, m.ID)
		if id == "" {
			continue
		}
		name := firstNonEmpty(m.DisplayName, m.Name, id)
		out = append(out, DiscoveredModel{
			ID:            id,
			Name:          name,
			Description:   strings.TrimSpace(m.Description),
			Modality:      ModalityChat,
			Protocol:      "codex",
			Tier:          guessTierFromModelID(id, false),
			Vision:        true,
			Reasoning:     strings.Contains(strings.ToLower(id), "pro") || strings.Contains(strings.ToLower(id), "o3"),
			Search:        true,
			ContextLength: m.ContextWindow,
			Recommended:   m.IsDefault,
		})
	}
	return out
}

func (r *Registry) discoverSIWCModels(ctx context.Context, accountID string) AccountModelsResult {
	res := AccountModelsResult{AccountID: accountID, Source: "live"}
	if r.ChatGPT == nil {
		res.Source = "curated"
		res.Warning = "ChatGPT 官方套餐授权未启用"
		return res
	}
	callCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	models, err := r.ChatGPT.Models(callCtx)
	if err != nil || len(models) == 0 {
		res.Source = "curated"
		res.Warning = "暂未拉取到官方套餐可用模型，请确认已开启套餐授权或手动填写"
		res.Models = []DiscoveredModel{
			{ID: "gpt-6.1-sol", Name: "GPT-6.1 Sol", Modality: ModalityChat, Protocol: "siwc", Tier: "balanced", Vision: true, Recommended: true},
		}
		return res
	}
	for _, m := range models {
		res.Models = append(res.Models, DiscoveredModel{
			ID:       m.Slug,
			Name:     firstNonEmpty(m.Name, m.Slug),
			Modality: ModalityChat,
			Protocol: "siwc",
			Tier:     guessTierFromModelID(m.Slug, false),
			Vision:   true,
		})
	}
	return res
}

func (r *Registry) discoverOpenRouterModels(ctx context.Context, accountID, modality, query string, limit int) AccountModelsResult {
	res := AccountModelsResult{AccountID: accountID, Source: "catalog"}
	if modality == ModalityDecision {
		res.Source = "curated"
		res.Models = curatedDecisionModels()
		return res
	}
	kinds := []string{modality}
	if modality == "" {
		kinds = []string{ModalityChat, ModalityEmbedding, ModalityTranscription}
	}
	for _, k := range kinds {
		perLimit := limit
		if modality == "" && k != ModalityChat {
			perLimit = 20
		}
		cat, err := r.OpenRouterCatalog(ctx, k, query, perLimit)
		if err != nil {
			res.Warning = "拉取 OpenRouter 在线目录失败，可稍后重试或手动输入模型 ID"
			continue
		}
		for _, it := range cat.Items {
			mod := normalizeModality(it.Kind)
			proto := "openai"
			if mod == ModalityChat && strings.HasPrefix(strings.ToLower(it.ID), "anthropic/") {
				proto = "anthropic"
			}
			res.Models = append(res.Models, DiscoveredModel{
				ID:                  it.ID,
				Name:                it.Name,
				Description:         it.Description,
				Modality:            mod,
				Protocol:            proto,
				Tier:                it.Tier,
				Vision:              it.Vision,
				Reasoning:           it.Reasoning,
				Search:              it.Search,
				Free:                it.Free,
				ContextLength:       it.ContextLength,
				InputUSDPerMillion:  it.InputUSDPer1M,
				OutputUSDPerMillion: it.OutputUSDPer1M,
				AudioUSDPerMinute:   it.AudioUSDPerMin,
				Recommended:         it.Recommended,
			})
		}
	}
	if modality == "" {
		res.Models = append(res.Models, curatedDecisionModels()...)
	}
	return res
}

func curatedDecisionModels() []DiscoveredModel {
	return []DiscoveredModel{
		{ID: DefaultDecisionModel, Name: "JEV 1.14（推荐）", Modality: ModalityDecision, Protocol: DecisionProtocol, InputUSDPerMillion: DefaultDecisionInputPrice, Recommended: true},
		{ID: "typesafe/jev-1.13", Name: "JEV 1.13", Modality: ModalityDecision, Protocol: DecisionProtocol, InputUSDPerMillion: 0.042},
		{ID: "perplexity/pplx-decider-v1.3:free", Name: "Perplexity Decider v1.3（免费）", Modality: ModalityDecision, Protocol: DecisionProtocol, Free: true},
		{ID: "google/gemini-decision-1", Name: "Gemini Decision 1", Modality: ModalityDecision, Protocol: DecisionProtocol, InputUSDPerMillion: 0.05},
		{ID: "openai/gpt-6-luna-decisions", Name: "GPT-6 Luna Decisions", Modality: ModalityDecision, Protocol: DecisionProtocol, InputUSDPerMillion: 0.05},
		{ID: "liquid/d1-ultra", Name: "Liquid D1 Ultra", Modality: ModalityDecision, Protocol: DecisionProtocol, InputUSDPerMillion: 0.05},
	}
}

func (r *Registry) discoverGeminiModels(ctx context.Context, acc ProviderAccount) AccountModelsResult {
	res := AccountModelsResult{AccountID: acc.ID, Source: "live"}
	curated := []DiscoveredModel{
		{ID: "gemini-embedding-2-preview", Name: "Gemini Embedding 2（3072 维多模态）", Description: "支持文字/图片/音频/PDF 统一 3072 维向量", Modality: ModalityEmbedding, Protocol: "gemini", Dimensions: GeminiDimensions, InputUSDPerMillion: 0.15, Recommended: true},
		{ID: "gemini-2.5-pro", Name: "Gemini 2.5 Pro", Modality: ModalityChat, Protocol: "openai", Tier: "reasoning", Vision: true, Reasoning: true, InputUSDPerMillion: 1.25, OutputUSDPerMillion: 10},
		{ID: "gemini-2.5-flash", Name: "Gemini 2.5 Flash", Modality: ModalityChat, Protocol: "openai", Tier: "fast", Vision: true, InputUSDPerMillion: 0.15, OutputUSDPerMillion: 0.6, Recommended: true},
	}
	if acc.APIKey == "" {
		res.Source = "curated"
		res.Models = curated
		return res
	}
	endpoint := strings.TrimRight(acc.BaseURL, "/") + "/models?pageSize=100"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		res.Source = "curated"
		res.Models = curated
		return res
	}
	req.Header.Set("x-goog-api-key", acc.APIKey)
	resp, err := r.discoveryHTTPClient(acc.Local).Do(req)
	if err != nil {
		res.Source = "curated"
		res.Warning = "拉取 Gemini 在线模型失败，已提供常用模型参考"
		res.Models = curated
		return res
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		res.Source = "curated"
		res.Warning = fmt.Sprintf("Gemini 接口返回 HTTP %d，已提供常用模型参考", resp.StatusCode)
		res.Models = curated
		return res
	}
	var payload struct {
		Models []struct {
			Name                       string   `json:"name"`
			DisplayName                string   `json:"displayName"`
			Description                string   `json:"description"`
			InputTokenLimit            int      `json:"inputTokenLimit"`
			SupportedGenerationMethods []string `json:"supportedGenerationMethods"`
		} `json:"models"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&payload) != nil || len(payload.Models) == 0 {
		res.Source = "curated"
		res.Models = curated
		return res
	}
	for _, m := range payload.Models {
		id := strings.TrimPrefix(strings.TrimSpace(m.Name), "models/")
		if id == "" {
			continue
		}
		isEmbed := false
		isChat := false
		for _, meth := range m.SupportedGenerationMethods {
			if meth == "embedContent" || meth == "batchEmbedContents" {
				isEmbed = true
			}
			if meth == "generateContent" {
				isChat = true
			}
		}
		if isEmbed {
			dims := 0
			if strings.Contains(strings.ToLower(id), "embedding-2") {
				dims = GeminiDimensions
			}
			res.Models = append(res.Models, DiscoveredModel{
				ID:                 id,
				Name:               firstNonEmpty(m.DisplayName, id),
				Description:        strings.TrimSpace(m.Description),
				Modality:           ModalityEmbedding,
				Protocol:           "gemini",
				Dimensions:         dims,
				InputUSDPerMillion: 0.15,
				Recommended:        dims == GeminiDimensions,
			})
		} else if isChat {
			res.Models = append(res.Models, DiscoveredModel{
				ID:            id,
				Name:          firstNonEmpty(m.DisplayName, id),
				Description:   strings.TrimSpace(m.Description),
				Modality:      ModalityChat,
				Protocol:      "openai",
				Tier:          guessTierFromModelID(id, false),
				Vision:        true,
				ContextLength: m.InputTokenLimit,
			})
		}
	}
	if len(res.Models) == 0 {
		res.Source = "curated"
		res.Models = curated
	}
	return res
}

func (r *Registry) discoverAnthropicModels(ctx context.Context, acc ProviderAccount) AccountModelsResult {
	res := AccountModelsResult{AccountID: acc.ID, Source: "live"}
	curated := []DiscoveredModel{
		{ID: "claude-sonnet-4-5", Name: "Claude Sonnet 4.5", Modality: ModalityChat, Protocol: "anthropic", Tier: "balanced", Vision: true, InputUSDPerMillion: 3, OutputUSDPerMillion: 15, Recommended: true},
		{ID: "claude-opus-4-1", Name: "Claude Opus 4.1", Modality: ModalityChat, Protocol: "anthropic", Tier: "reasoning", Vision: true, Reasoning: true, InputUSDPerMillion: 15, OutputUSDPerMillion: 75},
		{ID: "claude-haiku-4-5", Name: "Claude Haiku 4.5", Modality: ModalityChat, Protocol: "anthropic", Tier: "fast", Vision: true, InputUSDPerMillion: 0.8, OutputUSDPerMillion: 4},
	}
	endpoint := strings.TrimRight(acc.BaseURL, "/")
	if !strings.HasSuffix(strings.ToLower(endpoint), "/v1") {
		endpoint += "/v1"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"/models", nil)
	if err != nil {
		res.Source = "curated"
		res.Models = curated
		return res
	}
	if acc.APIKey != "" {
		req.Header.Set("x-api-key", acc.APIKey)
	}
	req.Header.Set("anthropic-version", "2023-06-01")
	resp, err := r.discoveryHTTPClient(acc.Local).Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		if resp != nil {
			resp.Body.Close()
		}
		res.Source = "curated"
		res.Warning = "未能拉取远端 Anthropic 模型列表，已提供常用模型，也可手填"
		res.Models = curated
		return res
	}
	defer resp.Body.Close()
	var payload struct {
		Data []struct {
			ID          string `json:"id"`
			DisplayName string `json:"display_name"`
		} `json:"data"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&payload) != nil || len(payload.Data) == 0 {
		res.Source = "curated"
		res.Models = curated
		return res
	}
	for _, m := range payload.Data {
		if strings.TrimSpace(m.ID) == "" {
			continue
		}
		res.Models = append(res.Models, DiscoveredModel{
			ID:       m.ID,
			Name:     firstNonEmpty(m.DisplayName, m.ID),
			Modality: ModalityChat,
			Protocol: "anthropic",
			Tier:     guessTierFromModelID(m.ID, acc.Local),
			Vision:   true,
		})
	}
	return res
}

func (r *Registry) discoverOpenAICompatModels(ctx context.Context, acc ProviderAccount) AccountModelsResult {
	res := AccountModelsResult{AccountID: acc.ID, Source: "live"}
	client := r.discoveryHTTPClient(acc.Local)
	endpoint := strings.TrimRight(acc.BaseURL, "/") + "/models"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err == nil {
		if acc.APIKey != "" {
			req.Header.Set("Authorization", "Bearer "+acc.APIKey)
		}
		if resp, doErr := client.Do(req); doErr == nil {
			defer resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				var payload struct {
					Data []struct {
						ID      string `json:"id"`
						OwnedBy string `json:"owned_by"`
					} `json:"data"`
				}
				if json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&payload) == nil && len(payload.Data) > 0 {
					sort.Slice(payload.Data, func(i, j int) bool { return payload.Data[i].ID < payload.Data[j].ID })
					for _, m := range payload.Data {
						id := strings.TrimSpace(m.ID)
						if id == "" {
							continue
						}
						mod := guessModalityFromModelID(id)
						proto := acc.DefaultProtocol
						if mod == ModalityEmbedding || mod == ModalityTranscription {
							proto = "openai"
						} else if mod == ModalityDecision {
							proto = DecisionProtocol
						}
						res.Models = append(res.Models, DiscoveredModel{
							ID:          id,
							Name:        id,
							Description: strings.TrimSpace(m.OwnedBy),
							Modality:    mod,
							Protocol:    proto,
							Tier:        guessTierFromModelID(id, acc.Local),
							Vision:      mod == ModalityChat && guessVisionFromModelID(id),
							Free:        acc.Local || strings.HasSuffix(strings.ToLower(id), ":free"),
						})
					}
					return res
				}
			}
		}
	}

	// Fallback for local Ollama endpoints (/api/tags) when /v1/models is absent.
	if acc.Local {
		if u, parseErr := url.Parse(acc.BaseURL); parseErr == nil && u.Host != "" {
			ollamaURL := fmt.Sprintf("%s://%s/api/tags", u.Scheme, u.Host)
			if oreq, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, ollamaURL, nil); reqErr == nil {
				if oresp, doErr := client.Do(oreq); doErr == nil {
					defer oresp.Body.Close()
					if oresp.StatusCode == http.StatusOK {
						var tags struct {
							Models []struct {
								Name string `json:"name"`
							} `json:"models"`
						}
						if json.NewDecoder(io.LimitReader(oresp.Body, 2<<20)).Decode(&tags) == nil && len(tags.Models) > 0 {
							for _, m := range tags.Models {
								id := strings.TrimSpace(m.Name)
								if id == "" {
									continue
								}
								mod := guessModalityFromModelID(id)
								res.Models = append(res.Models, DiscoveredModel{
									ID:       id,
									Name:     id,
									Modality: mod,
									Protocol: "openai",
									Tier:     "local",
									Vision:   mod == ModalityChat && guessVisionFromModelID(id),
									Free:     true,
								})
							}
							return res
						}
					}
				}
			}
		}
	}

	res.Source = "curated"
	res.Warning = "该供应商未开放 /models 列表或暂时不可达，可直接手动输入模型 ID"
	return res
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}
