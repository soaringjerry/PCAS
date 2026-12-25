package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestIsRateLimitedAndRetryAfterParsing(t *testing.T) {
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)

	if !IsRateLimited(&ProviderError{HTTPStatus: 429}) {
		t.Fatal("HTTP 429 provider error must be rate limited")
	}
	if IsRateLimited(&ProviderError{HTTPStatus: 503}) {
		t.Fatal("HTTP 503 must not be classified as rate limited")
	}
	if !IsRateLimited(&CodexError{Operation: "turn/completed", Category: "responseTooManyFailedAttempts", HTTPStatus: 429}) {
		t.Fatal("Codex HTTP 429 responseTooManyFailedAttempts must be rate limited")
	}
	if IsRateLimited(&CodexError{Operation: "turn/completed", Category: "responseTooManyFailedAttempts", HTTPStatus: 503}) {
		t.Fatal("Codex HTTP 503 responseTooManyFailedAttempts must remain non-rate-limit")
	}
	if !IsRateLimited(&CodexError{Category: "rateLimitExceeded"}) || !IsRateLimited(&CodexError{Category: "usageLimitExceeded"}) {
		t.Fatal("Codex rateLimitExceeded / usageLimitExceeded must be rate limited")
	}
	if got := parseRetryAfter("120", now); got != 120*time.Second {
		t.Fatalf("delta-seconds Retry-After: got %v want 120s", got)
	}
	future := now.Add(95 * time.Second).UTC().Format(http.TimeFormat)
	if got := parseRetryAfter(future, now); got != 95*time.Second {
		t.Fatalf("HTTP-date Retry-After: got %v want 95s", got)
	}
	if got := parseRetryAfter("0", now); got != 0 {
		t.Fatalf("zero Retry-After should be 0, got %v", got)
	}
}

func TestRateLimitDoesNotFabricateUsageOrCost(t *testing.T) {
	for _, protocol := range []string{"openai", "responses", "anthropic"} {
		t.Run(protocol, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Retry-After", "90")
				http.Error(w, "rate limit exceeded", http.StatusTooManyRequests)
			}))
			defer server.Close()
			p := Provider{ID: "fixture", Protocol: protocol, BaseURL: server.URL, InputPerMillion: 10, OutputPerMillion: 40, MaxOutput: 4096}
			r := &Registry{HTTP: server.Client(), Config: Configuration{Providers: []Provider{p}}}
			got, err := r.Generate(context.Background(), p.ID, "系统说明", "这是一段中文测试输入")
			if !IsRateLimited(err) {
				t.Fatalf("expected rate-limit error, got %v", err)
			}
			if RetryAfterDuration(err) != 90*time.Second {
				t.Fatalf("expected Retry-After=90s, got %v", RetryAfterDuration(err))
			}
			if got.InputTokens != 0 || got.OutputTokens != 0 || got.Cost != 0 || got.InputEstimated || got.CostEstimated {
				t.Fatalf("429 rejection fabricated phantom usage/cost: %+v", got)
			}
		})
	}

	embedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "rate limit", http.StatusTooManyRequests)
	}))
	defer embedSrv.Close()
	ep := Provider{ID: "emb", Protocol: "openai", BaseURL: embedSrv.URL, Embedding: true, InputPerMillion: 0.2}
	reg := &Registry{HTTP: embedSrv.Client(), Config: Configuration{Providers: []Provider{ep}}}
	_, usage, err := reg.EmbedProviderUsage(context.Background(), ep, []string{"中文测试文本"})
	if !IsRateLimited(err) || usage.InputTokens != 0 || usage.Cost != 0 || usage.InputEstimated {
		t.Fatalf("429 embedding fabricated phantom usage: %+v err=%v", usage, err)
	}
}

func TestReserveAccuracyForCJKAndOutputBounds(t *testing.T) {
	cjkInput := strings.Repeat("项目进度与每日预算核对", 400) // 4,400 runes, 13,200 UTF-8 bytes
	p := Provider{ID: "api", Protocol: "openai", InputPerMillion: 10, OutputPerMillion: 40, MaxOutput: 4096}

	reserved := p.Reserve(cjkInput)
	// Old formula: (13200+4096)*10 + 4096*40 = 336,800 / 1e6 = 0.3368
	// New formula: (4400+512)*10 + 1024*40 = 90,080 / 1e6 = 0.09008 (>3.7x tighter!)
	if reserved > 0.12 {
		t.Fatalf("Reserve still severely inflated for CJK prompt: got %.6f", reserved)
	}
	fallback := p.account(Result{Text: "简短回复"}, cjkInput, nil)
	if fallback.InputTokens != utf8.RuneCountInString(cjkInput) {
		t.Fatalf("unexpected fallback runes: %d", fallback.InputTokens)
	}
	if fallback.Cost > reserved {
		t.Fatalf("Reserve (%.6f) must still bound fallback account cost (%.6f)", reserved, fallback.Cost)
	}
}

func TestProactiveCodexQuotaGuardAndExponentialCooldown(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 required for fake Codex quota fixture")
	}
	dir := t.TempDir()
	scriptPath := filepath.Join(dir, "fake-codex")
	quotaFile := filepath.Join(dir, "quota.json")
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)

	script := `#!/usr/bin/python3
import sys, json, pathlib, os
qfile = pathlib.Path(os.environ['CODEX_HOME']) / 'quota.json'
for line in sys.stdin:
    m = json.loads(line)
    if 'id' not in m: continue
    method = m.get('method')
    out = {}
    if method == 'account/read':
        out = {'account': {'type': 'chatgpt'}}
    elif method == 'account/rateLimits/read':
        out = json.loads(qfile.read_text())
    print(json.dumps({'id': m['id'], 'result': out}), flush=True)
`
	if err := os.WriteFile(scriptPath, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	writeQuota := func(primaryPct, secondaryPct float64, resetOffset time.Duration, reached string) {
		payload := map[string]any{
			"ordinaryUsageAllowed": reached == "",
			"rateLimits": map[string]any{
				"primary": map[string]any{
					"usedPercent":        primaryPct,
					"windowDurationMins": 300,
					"resetsAt":           now.Add(resetOffset).Unix(),
				},
				"secondary": map[string]any{
					"usedPercent":        secondaryPct,
					"windowDurationMins": 10080,
					"resetsAt":           now.Add(24 * time.Hour).Unix(),
				},
				"rateLimitReachedType": reached,
			},
		}
		b, _ := json.Marshal(payload)
		if err := os.WriteFile(quotaFile, b, 0600); err != nil {
			t.Fatal(err)
		}
	}

	codex, err := NewCodex(scriptPath, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer codex.Close()

	reg := &Registry{
		Codex:            codex,
		BackgroundPacing: true,
		Config:           Configuration{Providers: []Provider{{ID: "chatgpt", Protocol: "codex", Model: "gpt-6.1-sol"}}},
	}
	lim := reg.getRateLimiter()
	lim.jitterMaxSec = 0
	lim.nowFn = func() time.Time { return now }

	p, _ := reg.Get("chatgpt")

	// 1. Healthy headroom (40% primary, 50% secondary): allows background call.
	writeQuota(40, 50, 2*time.Hour, "")
	until, err := reg.PrepareBackgroundCall(context.Background(), p)
	if err != nil || !until.IsZero() {
		t.Fatalf("healthy quota should allow background call: until=%v err=%v", until, err)
	}

	// 2. Proactive headroom guard: primary reaches 88% (above 85% threshold) -> pauses BEFORE sending HTTP!
	now = now.Add(2 * time.Minute)
	writeQuota(88, 50, 10*time.Minute, "")
	until, err = reg.PrepareBackgroundCall(context.Background(), p)
	if err != nil || until.IsZero() {
		t.Fatalf("primary >= 85%% must pause background call proactively: until=%v err=%v", until, err)
	}
	if want := now.Add(10*time.Minute + 10*time.Second); !until.Equal(want) {
		t.Fatalf("expected cooldown aligned to resetsAt+10s (%v), got %v", want, until)
	}

	// 3. Reactive 429 exponential escalation + recovery reset on success.
	now = now.Add(30 * time.Minute)
	writeQuota(20, 20, 4*time.Hour, "")
	u1 := reg.RecordRateLimit(context.Background(), p, &CodexError{Category: "responseTooManyFailedAttempts", HTTPStatus: 429})
	if d := u1.Sub(now); d != 60*time.Second {
		t.Fatalf("1st 429 backoff: got %v want 60s", d)
	}
	u2 := reg.RecordRateLimit(context.Background(), p, &CodexError{Category: "responseTooManyFailedAttempts", HTTPStatus: 429})
	if d := u2.Sub(now); d != 3*time.Minute {
		t.Fatalf("2nd 429 backoff: got %v want 3m", d)
	}
	// While in cooldown, PrepareBackgroundCall immediately returns cooldown without touching network.
	stillCooling, err := reg.PrepareBackgroundCall(context.Background(), p)
	if err != nil || !stillCooling.Equal(u2) {
		t.Fatalf("expected active cooldown %v, got %v err=%v", u2, stillCooling, err)
	}
	// Success clears cooldown and resets streak.
	reg.RecordCallSuccess(p.ID)
	uAfterReset := reg.RecordRateLimit(context.Background(), p, &ProviderError{HTTPStatus: 429, RetryAfter: 150 * time.Second})
	if d := uAfterReset.Sub(now); d != 150*time.Second {
		t.Fatalf("Retry-After should override 60s base backoff after reset: got %v want 150s", d)
	}
}

func TestCodexReloadSubscriptionOnChangeReusesProcessUntilAuthChanges(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 required for Codex reuse fixture")
	}
	dir := t.TempDir()
	authFile := filepath.Join(dir, "auth.json")
	if err := os.WriteFile(authFile, []byte(`{"v":1}`), 0600); err != nil {
		t.Fatal(err)
	}
	scriptPath := filepath.Join(dir, "fake-codex")
	script := `#!/usr/bin/python3
import sys, json, os
pid = str(os.getpid())
for line in sys.stdin:
    m = json.loads(line)
    if 'id' not in m: continue
    method = m.get('method')
    out = {}
    if method == 'account/read': out = {'account': {'type': 'chatgpt'}}
    elif method == 'thread/start': out = {'thread': {'id': 't1'}}
    elif method == 'turn/start': out = {'turn': {'id': 'turn1'}}
    print(json.dumps({'id': m['id'], 'result': out}), flush=True)
    if method == 'turn/start':
        print(json.dumps({'method': 'item/completed', 'params': {'threadId': 't1', 'item': {'type': 'agentMessage', 'text': 'pid:' + pid}}}), flush=True)
        print(json.dumps({'method': 'turn/completed', 'params': {'threadId': 't1', 'turn': {'id': 'turn1', 'status': 'completed'}}}), flush=True)
`
	if err := os.WriteFile(scriptPath, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	codex, err := NewCodex(scriptPath, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer codex.Close()

	reg := &Registry{
		Codex:                      codex,
		ReloadSubscriptionOnChange: true,
		Config:                     Configuration{Providers: []Provider{{ID: "chatgpt", Protocol: "codex", Model: "gpt-6.1-sol"}}},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	r1, err := reg.Generate(ctx, "chatgpt", "sys", "p1")
	if err != nil {
		t.Fatal(err)
	}
	r2, err := reg.Generate(ctx, "chatgpt", "sys", "p2")
	if err != nil {
		t.Fatal(err)
	}
	if r1.Text != r2.Text || !strings.HasPrefix(r1.Text, "pid:") {
		t.Fatalf("expected warm Codex process reuse when auth.json is unchanged: r1=%q r2=%q", r1.Text, r2.Text)
	}

	// Updating auth.json on disk triggers a clean process reload on the next call.
	if err := os.WriteFile(authFile, []byte(`{"v":2,"refreshed":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(authFile, future, future)

	r3, err := reg.Generate(ctx, "chatgpt", "sys", "p3")
	if err != nil {
		t.Fatal(err)
	}
	if r3.Text == r1.Text {
		t.Fatalf("expected Codex restart after auth.json changed, but reused %q", r3.Text)
	}
	if !errors.Is(nil, nil) {
		fmt.Println("unreachable")
	}
}

func TestCodexCreditsAllowanceRespectsToggleAndSpendControl(t *testing.T) {
	now := time.Date(2026, 12, 25, 7, 20, 0, 0, time.UTC)
	rawWithCredits := json.RawMessage(`{
		"ordinaryUsageAllowed": false,
		"rateLimits": {
			"primary": {"usedPercent": 0, "windowDurationMins": 300, "resetsAt": 1798201454},
			"secondary": {"usedPercent": 100, "windowDurationMins": 10080, "resetsAt": 1798322520},
			"credits": {"hasCredits": true, "unlimited": false, "balance": "19106.934"},
			"spendControlReached": false,
			"rateLimitReachedType": "rate_limit_reached"
		}
	}`)
	snap, ok := parseCodexRateLimits(rawWithCredits, now)
	if !ok || !snap.hasCredits || snap.creditsBalance < 19106 || !snap.hasAvailableCredits() {
		t.Fatalf("failed to parse credits from codex rate limits: %+v ok=%v", snap, ok)
	}
	if _, paused := snap.shouldPauseBackground(now, false); !paused {
		t.Fatal("default allowCredits=false must still pause when weekly window is 100%")
	}
	if until, paused := snap.shouldPauseBackground(now, true); paused || !until.IsZero() {
		t.Fatalf("allowCredits=true with positive balance and spendControlReached=false must allow background calls: until=%v paused=%v", until, paused)
	}
	if got := snap.recommendedSpacing(true); got != baseSubscriptionBgSpacing {
		t.Fatalf("expected normal background spacing when using credits, got %v", got)
	}

	rawSpendCap := json.RawMessage(`{
		"ordinaryUsageAllowed": false,
		"rateLimits": {
			"secondary": {"usedPercent": 100, "windowDurationMins": 10080, "resetsAt": 1798322520},
			"credits": {"hasCredits": true, "unlimited": false, "balance": "500"},
			"spendControlReached": true,
			"rateLimitReachedType": "rate_limit_reached"
		}
	}`)
	capSnap, ok := parseCodexRateLimits(rawSpendCap, now)
	if !ok || capSnap.hasAvailableCredits() {
		t.Fatalf("spendControlReached must block credits: %+v", capSnap)
	}
	if _, paused := capSnap.shouldPauseBackground(now, true); !paused {
		t.Fatal("spendControlReached=true must still pause background calls even when allowCredits=true")
	}

	rawEmpty := json.RawMessage(`{
		"ordinaryUsageAllowed": false,
		"rateLimits": {
			"secondary": {"usedPercent": 100, "windowDurationMins": 10080, "resetsAt": 1798322520},
			"credits": {"hasCredits": true, "unlimited": false, "balance": "0"},
			"spendControlReached": false,
			"rateLimitReachedType": "rate_limit_reached"
		}
	}`)
	emptySnap, ok := parseCodexRateLimits(rawEmpty, now)
	if !ok || emptySnap.hasAvailableCredits() {
		t.Fatalf("zero balance must not count as available credits: %+v", emptySnap)
	}
	if _, paused := emptySnap.shouldPauseBackground(now, true); !paused {
		t.Fatal("zero credit balance must still pause background calls")
	}
}
