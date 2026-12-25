package modelcall

import (
	"bytes"
	"context"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/prompts"
)

func probeRequest(owner memory.ID, provider ai.Provider, operation, input string) DirectRequest {
	id := memory.NewID()
	return DirectRequest{OwnerID: owner, ExecutionID: id, RootExecutionID: id, Function: "probe", Stage: "probe:" + operation, Provider: provider,
		Operation: operation, Inputs: 1, Bytes: len(input), Estimate: provider.Reserve(input)}
}

func probeResult(p ai.Provider, start time.Time, text string, err error) ai.ProviderTestResult {
	out := ai.ProviderTestResult{ProviderID: p.ID, ProviderName: p.Name, Model: p.Model, Protocol: p.Protocol, LatencyMS: time.Since(start).Milliseconds()}
	if err != nil {
		out.Error = ai.FormatProviderTestError(err)
		return out
	}
	out.OK = true
	out.ReplyPreview = strings.TrimSpace(text)
	if runes := []rune(out.ReplyPreview); len(runes) > 80 {
		out.ReplyPreview = string(runes[:80]) + "…"
	}
	return out
}

// ProbeProvider uses the requested snapshot without role or budget-based rerouting.
func (g *Gateway) ProbeProvider(ctx context.Context, ownerID memory.ID, providerID string) (ai.ProviderTestResult, error) {
	providerID = strings.TrimSpace(providerID)
	if providerID == "" {
		return ai.ProviderTestResult{}, memory.ErrInvalid
	}
	if g.providers == nil {
		return ai.ProviderTestResult{}, memory.ErrUnavailable
	}
	p, ok := g.providers.Get(providerID)
	if !ok {
		return ai.ProviderTestResult{}, memory.ErrNotFound
	}
	if !g.providers.Available(p.ID) {
		out := probeResult(p, time.Now(), "", memory.ErrUnavailable)
		out.Error = "该模型尚未配置可用密钥或登录状态"
		return out, nil
	}
	if p.Transcription {
		return g.probeTranscription(ctx, ownerID, p), nil
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	start := time.Now()
	system := prompts.Must("probe-connectivity-system")
	prompt := prompts.Must("probe-connectivity-user").Text()
	if p.Embedding {
		req := probeRequest(ownerID, p, "embedding", prompt)
		if p.Protocol == "gemini" {
			_, err := g.CallMultimodal(ctx, req, ai.EmbeddingInput{Modality: "text", Text: prompt, Query: true})
			return probeResult(p, start, "", err), nil
		}
		_, err := g.CallEmbedding(ctx, req, []string{prompt})
		return probeResult(p, start, "", err), nil
	}
	if p.Protocol != "codex" && p.Protocol != "siwc" && (p.MaxOutput == 0 || p.MaxOutput > 64) {
		p.MaxOutput = 64
	}
	req := probeRequest(ownerID, p, "text_generation", system.Text()+prompt)
	req.Instructions = system
	if p.Protocol == ai.DecisionProtocol {
		req = probeRequest(ownerID, p, "decision", prompt)
		req.Instructions = prompts.MustSchema("decision-probe").Definition()
	}
	var result ai.Result
	_, err := g.recorded(ctx, req, true, func() (ai.Result, error) {
		var callErr error
		result, callErr = g.generate(ctx, ownerID, p, system.Text(), prompt, ai.GenerationMode{})
		return result, callErr
	})
	return probeResult(p, start, result.Text, err), nil
}

// ProbeDecision requests a complete distribution for a synthetic candidate.
func (g *Gateway) ProbeDecision(ctx context.Context, ownerID memory.ID) ai.DecisionTestResult {
	providers, ok := g.providers.(decisionProviders)
	if !ok {
		return ai.DecisionTestResult{Error: ai.FormatProviderTestError(memory.ErrUnavailable)}
	}
	p, ok := providers.DecisionProvider()
	if !ok {
		return ai.DecisionTestResult{Error: ai.FormatProviderTestError(memory.ErrUnavailable)}
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	start := time.Now()
	input := prompts.Must("probe-decision-input").Text()
	req := probeRequest(ownerID, p, "decision", input)
	req.Instructions = prompts.MustSchema("jev-decision").Definition()
	out := ai.DecisionTestResult{Model: p.Model}
	_, err := g.recorded(ctx, req, true, func() (ai.Result, error) {
		usage, resp, err := g.decide(ctx, p, input)
		if err != nil {
			return usage, err
		}
		answer := resp.Answers["M1"]
		// Keep the settings API's original three-way contract.
		drop, ok := rejectionProbability(answer)
		if !ok {
			return usage, memory.ErrInvalid
		}
		probabilities := map[string]float64{"drop": drop}
		for _, label := range []string{"keep", "open"} {
			value, ok := answer.Probabilities[label]
			if !ok {
				out.Error = "决策接口未返回完整的示例概率"
				return usage, memory.ErrInvalid
			}
			probabilities[label] = value
		}
		if resp.Model != "" {
			out.Model = resp.Model
		}
		out.Choice, out.Probabilities = answer.Choice, probabilities
		if out.Choice != "keep" && out.Choice != "open" {
			out.Choice = "drop"
		}
		return usage, nil
	})
	out.LatencyMS = time.Since(start).Milliseconds()
	if err != nil {
		if out.Error == "" {
			out.Error = ai.FormatProviderTestError(err)
		}
		out.Choice, out.Probabilities = "", nil
		return out
	}
	out.OK = true
	return out
}

func (g *Gateway) ProbeTranscription(ctx context.Context, ownerID memory.ID) (ai.ProviderTestResult, error) {
	registry, ok := g.providers.(interface{ TranscriptionID() string })
	if !ok {
		return ai.ProviderTestResult{}, memory.ErrUnavailable
	}
	p, ok := g.providers.Get(registry.TranscriptionID())
	if !ok || !p.Transcription {
		return ai.ProviderTestResult{Error: "尚未配置或启用语音识别服务"}, nil
	}
	return g.probeTranscription(ctx, ownerID, p), nil
}

func (g *Gateway) probeTranscription(ctx context.Context, ownerID memory.ID, p ai.Provider) ai.ProviderTestResult {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	start := time.Now()
	req := probeRequest(ownerID, p, "transcription", "")
	const seconds = 0.5
	req.Estimate = seconds / 60 * p.AudioPerMinute
	text, _, _, err := g.CallTranscription(ctx, req, bytes.NewReader(ai.SyntheticProbeWAV()), "probe.wav", seconds)
	out := probeResult(p, start, text, err)
	out.Protocol = p.TranscriptionProtocol()
	if err == ErrNotAvailable {
		out.Error = "尚未配置可用的语音识别 API Key"
	}
	if out.OK && out.ReplyPreview == "" {
		out.ReplyPreview = "静音测试音频已正常识别（空文本）"
	}
	return out
}
