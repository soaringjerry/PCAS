package ai

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"
)

func TestSharedCooldownChangesStickyRouteUntilExpiry(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	serve, worker := &Registry{SettingsPath: path}, &Registry{SettingsPath: path}
	p, q := Provider{ID: "primary", Search: true}, Provider{ID: "secondary"}
	worker.Config.Providers = []Provider{p, q}
	now := time.Now()
	worker.getRateLimiter().nowFn = func() time.Time { return now }
	until := serve.RecordRateLimit(t.Context(), p, &ProviderError{HTTPStatus: 429, RetryAfter: 2 * time.Minute})
	if !worker.IsProviderCoolingDown(p.ID) || (&Registry{}).IsProviderCoolingDown(p.ID) {
		t.Fatal("wrong cooldown scope")
	}
	if got, err := worker.PrepareBackgroundCall(t.Context(), p); err != nil || !got.Equal(until) {
		t.Fatal(got, err)
	}
	req := SelectionRequest{StickyProviderID: p.ID}
	if got := worker.SelectProvider(req); got.ProviderID != q.ID || got.StickyUsed {
		t.Fatal(got)
	}
	if got := worker.SelectProvider(SelectionRequest{RequireSearch: true}); got.ProviderID != p.ID {
		t.Fatal("lost required capability", got)
	}
	worker.RecordRateLimit(t.Context(), q, &ProviderError{HTTPStatus: 429})
	if got := worker.SelectProvider(req); got.ProviderID != p.ID {
		t.Fatal("all cooling", got)
	}
	if !serve.IsProviderCoolingDown(q.ID) {
		t.Fatal("reverse propagation failed")
	}
	now = until.Add(time.Second)
	if worker.IsProviderCoolingDown(p.ID) || !worker.SelectProvider(req).StickyUsed {
		t.Fatal("cooldown did not expire")
	}
}

func TestInteractiveLeasesAreIndependentAcrossRegistries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	a, b, w := &Registry{SettingsPath: path}, &Registry{SettingsPath: path}, &Registry{SettingsPath: path}
	endA, endB := a.BeginInteractiveCall(t.Context()), b.BeginInteractiveCall(t.Context())
	defer endB()
	endA()
	endA()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel()
	if _, err := w.AcquireBackgroundGate(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("worker ignored live lease", err)
	}
	w.getRateLimiter().nowFn = func() time.Time { return time.Now().Add(time.Minute) }
	if w.getRateLimiter().interactiveActive() {
		t.Fatal("abandoned lease did not expire")
	}
	endB()
	w.getRateLimiter().nowFn = time.Now
	if w.getRateLimiter().interactiveActive() {
		t.Fatal("lease leaked")
	}
}

func TestBackgroundGateQueuesInOrderAndInteractiveBypassesIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &Registry{}
		ctx := t.Context()
		first, err := r.AcquireBackgroundGate(ctx)
		if err != nil {
			t.Fatal(err)
		}
		order := make(chan int, 3)
		for i := range 3 {
			go func() {
				release, err := r.AcquireBackgroundGate(ctx)
				if err != nil {
					t.Error(err)
					return
				}
				order <- i
				release()
			}()
			synctest.Wait()
		}
		if len(order) != 0 {
			t.Fatal("concurrent admission")
		}
		c, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		if _, err := r.AcquireBackgroundGate(c); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
		end := r.BeginInteractiveCall(ctx)
		first()
		synctest.Wait()
		if len(order) != 0 {
			t.Fatal("did not yield to interactive")
		}
		end()
		for i := range 3 {
			if got := <-order; got != i {
				t.Fatal(got, i)
			}
		}
		end = r.BeginInteractiveCall(ctx)
		if _, err := r.AcquireBackgroundGate(ctx); !errors.Is(err, ErrInteractiveBusy) {
			t.Fatal(err)
		}
		end()
		release, err := r.AcquireBackgroundGate(ctx)
		if err != nil {
			t.Fatal(err)
		}
		release()
	})
}

func TestWorkerProcessSharesCooldownAndYieldsToServe(t *testing.T) {
	const key = "PCAS_TEST_SHARED_LIMIT_PATH"
	if path := os.Getenv(key); path != "" {
		worker := &Registry{SettingsPath: path}
		if !worker.IsProviderCoolingDown("primary") {
			t.Fatal("worker missed remote cooldown")
		}
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		defer cancel()
		if _, err := worker.AcquireBackgroundGate(ctx); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal("worker missed active turn", err)
		}
		worker.RecordRateLimit(t.Context(), Provider{ID: "secondary"}, &ProviderError{HTTPStatus: 429})
		return
	}
	serve := &Registry{SettingsPath: filepath.Join(t.TempDir(), "settings.json")}
	end := serve.BeginInteractiveCall(t.Context())
	defer end()
	serve.RecordRateLimit(t.Context(), Provider{ID: "primary"}, &ProviderError{HTTPStatus: 429})
	child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^"+t.Name()+"$")
	child.Env = append(os.Environ(), key+"="+serve.SettingsPath)
	if out, err := child.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if !serve.IsProviderCoolingDown("secondary") {
		t.Fatal("serve missed worker cooldown")
	}
}
