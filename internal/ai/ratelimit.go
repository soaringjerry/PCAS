package ai

import (
	"context"
	"encoding/json"
	"log/slog"
	"math/rand/v2"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sync/semaphore"
)

const (
	// Proactive Codex background quota thresholds. Reserving 15% of the 5-hour
	// window and 8% of the weekly window keeps interactive secretary/deputy
	// turns responsive and stops background bursts from driving into 429s.
	codexBgPrimaryPausePct    = 85
	codexBgSecondaryPausePct  = 92
	codexBgPrimarySlowPct     = 60
	codexBgPrimaryVerySlowPct = 75
	codexBgSecondarySlowPct   = 70
	codexBgSecondaryHighPct   = 80

	codexLimitsCacheTTL     = 60 * time.Second
	codexLimitsReadTimeout  = 3 * time.Second
	rateLimitMinCooldown    = 60 * time.Second
	rateLimitMaxCooldown    = 30 * time.Minute
	rateLimitHardCapBackoff = 45 * time.Minute

	baseSubscriptionBgSpacing = 4 * time.Second
	baseAPIBgSpacing          = 500 * time.Millisecond
	mediumQuotaBgSpacing      = 12 * time.Second
	highQuotaBgSpacing        = 25 * time.Second
	post429ElevatedSpacing    = 15 * time.Second
)

type codexWindowLimit struct {
	UsedPercent        float64 `json:"usedPercent"`
	WindowDurationMins int     `json:"windowDurationMins"`
	ResetsAt           int64   `json:"resetsAt"`
}

type codexCreditsLimit struct {
	HasCredits bool            `json:"hasCredits"`
	Unlimited  bool            `json:"unlimited"`
	Balance    json.RawMessage `json:"balance"`
}

type codexRateLimitsPayload struct {
	OrdinaryUsageAllowed *bool `json:"ordinaryUsageAllowed"`
	RateLimits           *struct {
		Primary              *codexWindowLimit  `json:"primary"`
		Secondary            *codexWindowLimit  `json:"secondary"`
		Credits              *codexCreditsLimit `json:"credits"`
		SpendControlReached  bool               `json:"spendControlReached"`
		RateLimitReachedType string             `json:"rateLimitReachedType"`
	} `json:"rateLimits"`
}

type codexQuotaSnapshot struct {
	checkedAt           time.Time
	valid               bool
	primaryUsedPct      float64
	primaryResetsAt     time.Time
	secondaryUsedPct    float64
	secondaryResetsAt   time.Time
	hasCredits          bool
	creditsUnlimited    bool
	creditsBalance      float64
	spendControlReached bool
	rateLimitReached    bool
	ordinaryDisallowed  bool
}

type providerLimitState struct {
	cooldownUntil   time.Time
	consecutive429  int
	lastCallAt      time.Time
	elevatedSpacing time.Duration
}

type rateLimiter struct {
	path         string
	warn         sync.Once
	active       atomic.Int64
	gate         *semaphore.Weighted
	mu           sync.Mutex
	providers    map[string]*providerLimitState
	codexQuota   codexQuotaSnapshot
	nowFn        func() time.Time
	jitterMaxSec int
}

func newRateLimiter() *rateLimiter {
	return &rateLimiter{
		gate:         semaphore.NewWeighted(1),
		providers:    map[string]*providerLimitState{},
		nowFn:        time.Now,
		jitterMaxSec: 15,
	}
}

func (r *Registry) getRateLimiter() *rateLimiter {
	// Settings writes preview routes while holding settingsMu.
	r.limiterOnce.Do(func() {
		r.limiter = newRateLimiter()
		if r.SettingsPath != "" {
			path := filepath.Join(filepath.Dir(r.SettingsPath), "rate-limit-state.json")
			if filepath.Clean(r.SettingsPath) != path && filepath.Clean(r.SettingsPath) != path+".lock" {
				r.limiter.path = path
			}
		}
	})
	return r.limiter
}

func (l *rateLimiter) now() time.Time {
	if l.nowFn != nil {
		return l.nowFn()
	}
	return time.Now()
}

func (l *rateLimiter) stateLocked(providerID string) *providerLimitState {
	st := l.providers[providerID]
	if st == nil {
		st = &providerLimitState{}
		l.providers[providerID] = st
	}
	return st
}

func (l *rateLimiter) jitter() time.Duration {
	if l.jitterMaxSec <= 0 {
		return 0
	}
	return time.Duration(rand.IntN(l.jitterMaxSec)+1) * time.Second
}

func parseCreditsBalance(raw json.RawMessage) float64 {
	if len(raw) == 0 {
		return 0
	}
	var num float64
	if json.Unmarshal(raw, &num) == nil && num > 0 {
		return num
	}
	var str string
	if json.Unmarshal(raw, &str) == nil {
		if v, err := strconv.ParseFloat(strings.TrimSpace(str), 64); err == nil && v > 0 {
			return v
		}
	}
	return 0
}

func parseCodexRateLimits(raw json.RawMessage, now time.Time) (codexQuotaSnapshot, bool) {
	var p codexRateLimitsPayload
	if len(raw) == 0 || json.Unmarshal(raw, &p) != nil || p.RateLimits == nil {
		return codexQuotaSnapshot{}, false
	}
	snap := codexQuotaSnapshot{
		checkedAt:           now,
		valid:               true,
		spendControlReached: p.RateLimits.SpendControlReached,
		rateLimitReached:    p.RateLimits.RateLimitReachedType != "",
	}
	if p.OrdinaryUsageAllowed != nil && !*p.OrdinaryUsageAllowed {
		snap.ordinaryDisallowed = true
	}
	if p.RateLimits.Primary != nil {
		snap.primaryUsedPct = p.RateLimits.Primary.UsedPercent
		if p.RateLimits.Primary.ResetsAt > 0 {
			snap.primaryResetsAt = time.Unix(p.RateLimits.Primary.ResetsAt, 0)
		}
	}
	if p.RateLimits.Secondary != nil {
		snap.secondaryUsedPct = p.RateLimits.Secondary.UsedPercent
		if p.RateLimits.Secondary.ResetsAt > 0 {
			snap.secondaryResetsAt = time.Unix(p.RateLimits.Secondary.ResetsAt, 0)
		}
	}
	if p.RateLimits.Credits != nil {
		snap.hasCredits = p.RateLimits.Credits.HasCredits
		snap.creditsUnlimited = p.RateLimits.Credits.Unlimited
		snap.creditsBalance = parseCreditsBalance(p.RateLimits.Credits.Balance)
	}
	return snap, true
}

func (s codexQuotaSnapshot) hasAvailableCredits() bool {
	if s.spendControlReached {
		return false
	}
	return s.creditsUnlimited || (s.hasCredits && s.creditsBalance > 0)
}

func (s codexQuotaSnapshot) shouldPauseBackground(now time.Time, allowCredits bool) (time.Time, bool) {
	if !s.valid {
		return time.Time{}, false
	}
	if allowCredits && s.hasAvailableCredits() {
		return time.Time{}, false
	}
	var resetAt time.Time
	paused := false
	if s.spendControlReached {
		paused = true
	}
	if s.primaryUsedPct >= codexBgPrimaryPausePct {
		paused = true
		if s.primaryResetsAt.After(now) {
			resetAt = s.primaryResetsAt
		}
	}
	if s.secondaryUsedPct >= codexBgSecondaryPausePct {
		paused = true
		if s.secondaryResetsAt.After(resetAt) {
			resetAt = s.secondaryResetsAt
		}
	}
	if s.rateLimitReached || (s.ordinaryDisallowed && (s.primaryUsedPct >= 100 || s.secondaryUsedPct >= 100)) {
		paused = true
		if resetAt.IsZero() && s.primaryResetsAt.After(now) {
			resetAt = s.primaryResetsAt
		}
		if resetAt.IsZero() && s.secondaryResetsAt.After(now) {
			resetAt = s.secondaryResetsAt
		}
	}
	if !paused {
		return time.Time{}, false
	}
	// Bound re-check interval to [60s, 30m] so manual reset credits or quota
	// recovery are noticed promptly without hammering the upstream service.
	until := now.Add(5 * time.Minute)
	if resetAt.After(now) {
		until = resetAt.Add(10 * time.Second)
	}
	if until.Before(now.Add(rateLimitMinCooldown)) {
		until = now.Add(rateLimitMinCooldown)
	}
	if until.After(now.Add(rateLimitMaxCooldown)) {
		until = now.Add(rateLimitMaxCooldown)
	}
	return until, true
}

func (s codexQuotaSnapshot) recommendedSpacing(allowCredits bool) time.Duration {
	if !s.valid {
		return baseSubscriptionBgSpacing
	}
	if allowCredits && s.hasAvailableCredits() && (s.primaryUsedPct >= codexBgPrimaryPausePct || s.secondaryUsedPct >= codexBgSecondaryPausePct) {
		return baseSubscriptionBgSpacing
	}
	if s.primaryUsedPct >= codexBgPrimaryVerySlowPct || s.secondaryUsedPct >= codexBgSecondaryHighPct {
		return highQuotaBgSpacing
	}
	if s.primaryUsedPct >= codexBgPrimarySlowPct || s.secondaryUsedPct >= codexBgSecondarySlowPct {
		return mediumQuotaBgSpacing
	}
	return baseSubscriptionBgSpacing
}

func (r *Registry) allowCodexCredits() bool {
	if r == nil {
		return false
	}
	settings, err := r.readSettings()
	if err != nil {
		return false
	}
	return routingPolicyFromSettings(settings).AllowCodexCredits
}

func (r *Registry) clearCodexCooldowns(providers []Provider) {
	if r == nil {
		return
	}
	lim := r.getRateLimiter()
	codexIDs := []string{}
	for _, p := range providers {
		if p.Protocol == "codex" {
			codexIDs = append(codexIDs, p.ID)
		}
	}
	if len(codexIDs) == 0 {
		return
	}
	lim.mu.Lock()
	for _, id := range codexIDs {
		if st := lim.providers[id]; st != nil {
			st.cooldownUntil = time.Time{}
			st.consecutive429 = 0
		}
	}
	lim.codexQuota = codexQuotaSnapshot{}
	lim.mu.Unlock()
	lim.updateShared(func(s sharedLimits) {
		for _, id := range codexIDs {
			delete(s.Cooldowns, id)
		}
	})
}

func (r *Registry) refreshCodexQuota(ctx context.Context, force bool) codexQuotaSnapshot {
	lim := r.getRateLimiter()
	now := lim.now()
	lim.mu.Lock()
	cached := lim.codexQuota
	lim.mu.Unlock()
	if !force && cached.valid && now.Sub(cached.checkedAt) < codexLimitsCacheTTL {
		return cached
	}
	if r.Codex == nil {
		return codexQuotaSnapshot{}
	}
	readCtx, cancel := context.WithTimeout(ctx, codexLimitsReadTimeout)
	defer cancel()
	raw, err := r.Codex.Limits(readCtx)
	if err != nil {
		return codexQuotaSnapshot{}
	}
	snap, ok := parseCodexRateLimits(raw, lim.now())
	if !ok {
		return codexQuotaSnapshot{}
	}
	lim.mu.Lock()
	lim.codexQuota = snap
	lim.mu.Unlock()
	return snap
}

// PrepareBackgroundCall checks provider rate-limit cooldowns and proactive
// subscription quota headroom before a background job calls the model.
// When cooldownUntil is non-zero, the caller should defer the job without
// sending a request or burning retry attempts.
func (r *Registry) PrepareBackgroundCall(ctx context.Context, p Provider) (time.Time, error) {
	if r == nil {
		return time.Time{}, nil
	}
	lim := r.getRateLimiter()
	now := lim.now()

	state, _ := lim.readShared()
	if p.Protocol == "codex" && r.allowCodexCredits() && !state.Cooldowns[p.ID].After(now) {
		lim.mu.Lock()
		if st := lim.providers[p.ID]; st != nil && st.consecutive429 == 0 {
			st.cooldownUntil = time.Time{}
		}
		lim.mu.Unlock()
	}
	if until := lim.cooldown(p.ID, state); until.After(now) {
		return until, nil
	}
	lim.mu.Lock()
	st := lim.stateLocked(p.ID)
	lastCallAt := st.lastCallAt
	elevated := st.elevatedSpacing
	lim.mu.Unlock()

	if !r.BackgroundPacing {
		return time.Time{}, nil
	}

	var spacing time.Duration
	switch p.Protocol {
	case "codex":
		if r.ReloadSubscriptionOnChange && r.Codex != nil {
			r.Codex.RefreshAuthIfChanged()
		}
		allowCredits := r.allowCodexCredits()
		snap := r.refreshCodexQuota(ctx, false)
		if until, pause := snap.shouldPauseBackground(lim.now(), allowCredits); pause {
			until = until.Add(lim.jitter())
			lim.mu.Lock()
			st := lim.stateLocked(p.ID)
			if until.After(st.cooldownUntil) {
				st.cooldownUntil = until
			}
			lim.mu.Unlock()
			lim.updateShared(func(s sharedLimits) {
				if until.After(s.Cooldowns[p.ID]) {
					s.Cooldowns[p.ID] = until
				}
			})
			slog.InfoContext(ctx, "background calls paused to preserve subscription quota headroom",
				"provider", p.ID,
				"primary_used_pct", snap.primaryUsedPct,
				"secondary_used_pct", snap.secondaryUsedPct,
				"has_credits", snap.hasCredits,
				"credits_balance", snap.creditsBalance,
				"allow_codex_credits", allowCredits,
				"resume_at", until.UTC().Format(time.RFC3339))
			return until, nil
		}
		spacing = snap.recommendedSpacing(allowCredits)
	case "siwc":
		spacing = baseSubscriptionBgSpacing
	default:
		spacing = baseAPIBgSpacing
	}

	if elevated > spacing {
		spacing = elevated
	}
	if !lastCallAt.IsZero() && spacing > 0 {
		wait := spacing - lim.now().Sub(lastCallAt)
		if wait > 0 {
			timer := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				timer.Stop()
				return time.Time{}, ctx.Err()
			case <-timer.C:
			}
		}
	}
	// A turn or a remote 429 may have arrived during the pacing wait.
	if lim.interactiveActive() {
		return time.Time{}, ErrInteractiveBusy
	}
	state, _ = lim.readShared()
	if until := lim.cooldown(p.ID, state); until.After(lim.now()) {
		return until, nil
	}
	lim.mu.Lock()
	lim.stateLocked(p.ID).lastCallAt = lim.now()
	lim.mu.Unlock()
	return time.Time{}, nil
}

// RecordCallSuccess clears active rate-limit backoff for providerID and
// gradually relaxes elevated background spacing after clean completions.
func (r *Registry) RecordCallSuccess(providerID string) {
	if r == nil || providerID == "" {
		return
	}
	lim := r.getRateLimiter()
	now := lim.now()
	lim.mu.Lock()
	st := lim.stateLocked(providerID)
	previous := st.cooldownUntil
	st.consecutive429 = 0
	st.cooldownUntil = time.Time{}
	st.lastCallAt = now
	if st.elevatedSpacing > 0 {
		st.elevatedSpacing = st.elevatedSpacing * 3 / 4
		if st.elevatedSpacing < 2*time.Second {
			st.elevatedSpacing = 0
		}
	}
	lim.mu.Unlock()
	if previous.After(now) {
		lim.updateShared(func(s sharedLimits) {
			if s.Cooldowns[providerID].Equal(previous) {
				delete(s.Cooldowns, providerID)
			}
		})
	}
}

// RecordRateLimit trips the per-provider circuit breaker with exponential
// backoff (respecting Retry-After and Codex resetsAt when available) and
// returns the recommended cooldown deadline.
func (r *Registry) RecordRateLimit(ctx context.Context, p Provider, callErr error) time.Time {
	lim := r.getRateLimiter()
	now := lim.now()

	lim.mu.Lock()
	st := lim.stateLocked(p.ID)
	st.consecutive429++
	streak := st.consecutive429
	if st.elevatedSpacing < post429ElevatedSpacing {
		st.elevatedSpacing = post429ElevatedSpacing
	}
	lim.mu.Unlock()

	schedule := [...]time.Duration{
		60 * time.Second,
		3 * time.Minute,
		8 * time.Minute,
		20 * time.Minute,
		45 * time.Minute,
	}
	backoff := schedule[min(streak-1, len(schedule)-1)]
	if retryAfter := RetryAfterDuration(callErr); retryAfter > backoff {
		backoff = min(retryAfter, rateLimitHardCapBackoff)
	}
	until := now.Add(backoff + lim.jitter())

	if p.Protocol == "codex" && r.Codex != nil && ctx.Err() == nil {
		snap := r.refreshCodexQuota(ctx, true)
		if quotaUntil, pause := snap.shouldPauseBackground(lim.now(), r.allowCodexCredits()); pause && quotaUntil.After(until) {
			until = quotaUntil.Add(lim.jitter())
		}
	}

	lim.mu.Lock()
	st = lim.stateLocked(p.ID)
	if until.After(st.cooldownUntil) {
		st.cooldownUntil = until
	}
	finalUntil := st.cooldownUntil
	lim.mu.Unlock()

	lim.updateShared(func(s sharedLimits) {
		if shared := s.Cooldowns[p.ID]; shared.After(finalUntil) {
			finalUntil = shared
		} else {
			s.Cooldowns[p.ID] = finalUntil
		}
	})

	slog.WarnContext(ctx, "provider rate-limited, cooling down background traffic",
		"provider", p.ID,
		"consecutive_429", streak,
		"cooldown_until", finalUntil.UTC().Format(time.RFC3339))
	return finalUntil
}
