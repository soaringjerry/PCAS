package siwc

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestGenerateCachesModelCatalogPerSessionAndInvalidatesOnSelect(t *testing.T) {
	f, m := newFixture(t)
	signIn(t, f, m, "")
	ctx := context.Background()

	if err := m.Select(ctx, "oaiapp_registration", "first", false, false); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Generate(ctx, "", "sys", "p1"); err != nil {
		t.Fatalf("first generate: %v", err)
	}
	if _, err := m.Generate(ctx, "", "sys", "p2"); err != nil {
		t.Fatalf("second generate: %v", err)
	}
	f.mu.Lock()
	afterTwo := f.catalogs
	f.mu.Unlock()
	if afterTwo != 1 {
		t.Fatalf("expected 1 /models fetch across two calls, got %d", afterTwo)
	}

	// Select invalidates the cached catalog so the next call re-checks /models.
	if err := m.Select(ctx, "oaiapp_registration", "second", false, false); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Generate(ctx, "", "sys", "p3"); err != nil {
		t.Fatalf("third generate after select: %v", err)
	}
	f.mu.Lock()
	afterSelect := f.catalogs
	f.mu.Unlock()
	if afterSelect != 2 {
		t.Fatalf("expected /models refetch after Select, got %d", afterSelect)
	}
}

func TestCatalogTimeoutFailsFastAsPreInferenceError(t *testing.T) {
	f, m := newFixture(t)
	signIn(t, f, m, "")
	ctx := context.Background()
	if err := m.Select(ctx, "oaiapp_registration", "first", false, false); err != nil {
		t.Fatal(err)
	}

	unblock := make(chan struct{})
	t.Cleanup(func() { close(unblock) })
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-unblock:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(slow.Close)

	m.api = slow.URL + "/v1"
	m.metaTimeout = 80 * time.Millisecond

	start := time.Now()
	_, err := m.Generate(ctx, "", "sys", "prompt")
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("expected timeout error from stalled /models endpoint")
	}
	if elapsed > 2*time.Second {
		t.Fatalf("expected fast metadata timeout, waited %v", elapsed)
	}
	var preErr *PreInferenceError
	if !errors.As(err, &preErr) || !preErr.PreInference() {
		t.Fatalf("expected PreInferenceError, got %T: %v", err, err)
	}
	f.mu.Lock()
	responses := f.responses
	f.mu.Unlock()
	if responses != 0 {
		t.Fatalf("expected /responses never called after /models timeout, got %d", responses)
	}
}
