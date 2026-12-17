package ai

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/soaringjerry/PCAS/internal/ai/siwc"
)

const interactiveLease = 30 * time.Second

var ErrInteractiveBusy = errors.New("interactive_busy")

// Each live request owns a separate expiring lease. A crashed process cannot
// strand the worker, and overlapping releases cannot clear another request.
type sharedLimits struct {
	Cooldowns   map[string]time.Time `json:"cooldownUntil"`
	Interactive map[string]time.Time `json:"interactiveActiveUntil"`
}

func (l *rateLimiter) readShared() (sharedLimits, error) {
	var state sharedLimits
	if l.path == "" {
		return state, nil
	}
	data, err := os.ReadFile(l.path)
	if errors.Is(err, os.ErrNotExist) {
		return state, nil
	}
	if err != nil {
		return state, err
	}
	// An unreadable snapshot must not permanently disable future updates.
	if err = json.Unmarshal(data, &state); err != nil {
		l.warn.Do(func() { slog.Warn("invalid shared model rate limits, using local state") })
		return sharedLimits{}, nil
	}
	return state, nil
}

// Readers see an atomic snapshot. Only writers take the adjacent advisory
// lock. Coordination is best effort if the volume is temporarily unavailable.
func (l *rateLimiter) updateShared(change func(sharedLimits)) {
	if l.path == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	err := os.MkdirAll(filepath.Dir(l.path), 0700)
	if err == nil {
		err = siwc.WithFileLock(ctx, l.path+".lock", func() error {
			state, err := l.readShared()
			if err != nil {
				return err
			}
			now := l.now()
			if state.Cooldowns == nil {
				state.Cooldowns = make(map[string]time.Time)
			}
			if state.Interactive == nil {
				state.Interactive = make(map[string]time.Time)
			}
			for _, entries := range []map[string]time.Time{state.Cooldowns, state.Interactive} {
				for id, until := range entries {
					if !until.After(now) {
						delete(entries, id)
					}
				}
			}
			change(state)
			return writePrivateJSON(l.path, state)
		})
	}
	if err != nil {
		l.warn.Do(func() { slog.Warn("shared model rate limits unavailable, using local state") })
	}
}

func (l *rateLimiter) cooldown(id string, state sharedLimits) time.Time {
	l.mu.Lock()
	defer l.mu.Unlock()
	until := state.Cooldowns[id]
	if local := l.providers[id]; local != nil && local.cooldownUntil.After(until) {
		until = local.cooldownUntil
	}
	return until
}

func (r *Registry) IsProviderCoolingDown(providerID string) bool {
	if r == nil {
		return false
	}
	l := r.getRateLimiter()
	state, _ := l.readShared()
	return l.cooldown(providerID, state).After(l.now())
}

// BeginInteractiveCall never acquires the worker semaphore.
func (r *Registry) BeginInteractiveCall(ctx context.Context) func() {
	if r == nil {
		return func() {}
	}
	l := r.getRateLimiter()
	l.active.Add(1)
	if l.path == "" {
		return sync.OnceFunc(func() { l.active.Add(-1) })
	}
	id := rand.Text()
	renew := func() { l.updateShared(func(s sharedLimits) { s.Interactive[id] = l.now().Add(interactiveLease) }) }
	renew()
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(interactiveLease / 3)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-stop:
				return
			case <-ticker.C:
				renew()
			}
		}
	}()
	return sync.OnceFunc(func() {
		close(stop)
		<-done
		l.active.Add(-1)
		l.updateShared(func(s sharedLimits) { delete(s.Interactive, id) })
	})
}

func (l *rateLimiter) interactiveActive() bool {
	if l.active.Load() > 0 {
		return true
	}
	state, _ := l.readShared()
	now := l.now()
	for _, until := range state.Interactive {
		if until.After(now) {
			return true
		}
	}
	return false
}

// AcquireBackgroundGate admits one generation at a time in FIFO order.
func (r *Registry) AcquireBackgroundGate(ctx context.Context) (func(), error) {
	if r == nil {
		return func() {}, nil
	}
	l := r.getRateLimiter()
	if err := l.gate.Acquire(ctx, 1); err != nil {
		return nil, err
	}
	release := sync.OnceFunc(func() { l.gate.Release(1) })
	if l.interactiveActive() {
		timer := time.NewTimer(5 * time.Second)
		defer timer.Stop()
		poll := time.NewTicker(100 * time.Millisecond)
		defer poll.Stop()
		for {
			select {
			case <-ctx.Done():
				release()
				return nil, ctx.Err()
			case <-timer.C:
				release()
				return nil, ErrInteractiveBusy
			case <-poll.C:
				if !l.interactiveActive() {
					return release, nil
				}
			}
		}
	}
	return release, nil
}
