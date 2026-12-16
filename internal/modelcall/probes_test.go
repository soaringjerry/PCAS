package modelcall

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/soaringjerry/PCAS/internal/ai"
)

func probeGateway(reg *ai.Registry) *Gateway {
	j := &routingFakeJournal{}
	return New(reg, j, j, j).WithDirectCalls(reg, &directFixture{})
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func jsonResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestProviderConnectivityProbe(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Authorization") == "Bearer bad-key" {
			return jsonResponse(http.StatusUnauthorized, `{"error":"invalid key"}`), nil
		}
		return jsonResponse(http.StatusOK, `{"choices":[{"message":{"content":"OK from probe"}}],"usage":{"prompt_tokens":8,"completion_tokens":3}}`), nil
	})}

	settingsPath := filepath.Join(t.TempDir(), "model-settings.json")
	reg := &ai.Registry{SettingsPath: settingsPath, HTTP: client}

	if _, err := reg.SavePoolProvider(ai.PoolProvider{
		ID: "gemini-test", Name: "Google Gemini", Protocol: "openai", BaseURL: "https://probe.example.test",
		APIKey: "good-key", Model: "gemini-2.5-flash", Tier: "balanced", Local: true, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	journal := &directFixture{}
	res, err := probeGateway(reg).WithDirectCalls(reg, journal).ProbeProvider(context.Background(), "owner", "gemini-test")
	if journal.begun.Instructions.Name() != "probe-connectivity-system" {
		t.Errorf("unexpected connectivity instructions: %q", journal.begun.Instructions.Name())
	}
	if err != nil || !res.OK || res.ReplyPreview != "OK from probe" || res.Model != "gemini-2.5-flash" {
		t.Fatalf("expected successful probe, got %+v err=%v", res, err)
	}

	if _, err := reg.SavePoolProvider(ai.PoolProvider{
		ID: "gemini-bad", Name: "Bad Gemini", Protocol: "openai", BaseURL: "https://probe.example.test",
		APIKey: "bad-key", Model: "gemini-2.5-flash", Tier: "balanced", Local: true, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	badRes, err := probeGateway(reg).ProbeProvider(context.Background(), "owner", "gemini-bad")
	if err != nil || badRes.OK || !strings.Contains(badRes.Error, "401") || strings.Contains(badRes.Error, "bad-key") {
		t.Fatalf("expected clean 401 probe diagnostic without secret leak, got %+v err=%v", badRes, err)
	}

	if _, err := probeGateway(reg).ProbeProvider(context.Background(), "owner", "does-not-exist"); err == nil {
		t.Fatal("expected error for unknown provider ID")
	}
}
func TestTranscriptionConnectivityProbeAndRedaction(t *testing.T) {
	statusCode := 200
	respBody := `{"text":""}`
	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		var body map[string]any
		_ = json.NewDecoder(req.Body).Decode(&body)
		audioObj, _ := body["input_audio"].(map[string]any)
		if audioObj["format"] != "wav" {
			t.Errorf("probe expected wav format, got %v", audioObj["format"])
		}
		raw, err := base64.StdEncoding.DecodeString(audioObj["data"].(string))
		if err != nil || len(raw) < 44 || string(raw[:4]) != "RIFF" {
			t.Errorf("probe did not send valid RIFF WAV payload")
		}
		return jsonResponse(statusCode, respBody), nil
	})}

	r := &ai.Registry{SettingsPath: filepath.Join(t.TempDir(), "model-api.json"), HTTP: client}
	if res, err := probeGateway(r).ProbeTranscription(context.Background(), "owner"); err != nil || res.OK || res.Error == "" {
		t.Fatalf("unconfigured probe should fail cleanly, got %+v err=%v", res, err)
	}

	if _, err := r.SaveTranscriptionConfig(ai.TranscriptionConfig{
		Provider:       "openrouter",
		BaseURL:        ai.DefaultOpenRouterBaseURL,
		APIKey:         "sk-or-v1-SUPER-SECRET-KEY",
		Model:          "qwen/qwen-audio-3.1-asr-flash",
		AudioPerMinute: 0.0015,
		CostMode:       "paid",
		Enabled:        true,
	}); err != nil {
		t.Fatalf("save: %v", err)
	}

	res, err := probeGateway(r).ProbeTranscription(context.Background(), "owner")
	if err != nil || !res.OK || res.Protocol != "openrouter_json" || res.Model != "qwen/qwen-audio-3.1-asr-flash" {
		t.Fatalf("expected ok probe on empty silence text, got %+v err=%v", res, err)
	}

	statusCode = 401
	respBody = `{"error":{"message":"invalid key sk-or-v1-SUPER-SECRET-KEY"}}`
	res, err = probeGateway(r).ProbeTranscription(context.Background(), "owner")
	if err != nil || res.OK || strings.Contains(res.Error, "SUPER-SECRET-KEY") {
		t.Fatalf("expected failed probe with secret redacted, got %+v err=%v", res, err)
	}

	statusCode = 400
	respBody = `{"error":{"message":"ASR_RESPONSE_HAVE_NO_WORDS"}}`
	res, err = probeGateway(r).ProbeTranscription(t.Context(), "owner")
	if err != nil || !res.OK {
		t.Fatal(res, err)
	}
	statusCode = 404
	respBody = `{"error":{"message":"ZDR violation (guardrail): sk-or-v1-SUPER-SECRET-KEY"}}`
	res, err = probeGateway(r).ProbeTranscription(t.Context(), "owner")
	if err != nil || res.OK || !strings.Contains(res.Error, "ZDR") || strings.Contains(res.Error, "sk-or-v1") {
		t.Fatal(res, err)
	}
}

func TestDecisionProbeRejectsIncompleteDistributionAndRecordsUsage(t *testing.T) {
	reg := &ai.Registry{SettingsPath: t.TempDir() + "/settings.json", HTTP: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return jsonResponse(200, `{"answers":{"M1":{"choice":"keep","probabilities":{"drop":0.1,"keep":0.9}}},"usage":{"input_tokens":20,"output_tokens":0,"cost":0.0005}}`), nil
	})}}
	if _, err := reg.SaveOpenRouterConfig(ai.OpenRouterConfig{APIKey: "test"}); err != nil {
		t.Fatal(err)
	}
	journal := &directFixture{}
	result := probeGateway(reg).WithDirectCalls(reg, journal).ProbeDecision(t.Context(), "owner")
	if journal.begun.Instructions.Name() != "jev-decision" {
		t.Errorf("unexpected decision instructions: %q", journal.begun.Instructions.Name())
	}
	if result.OK || result.Error == "" || result.Probabilities != nil || journal.finished == nil || journal.usage.Cost != 0.0005 || journal.usage.DurationMS == nil {
		t.Fatal(result, journal.finished, journal.usage)
	}
}
