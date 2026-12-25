package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
)

func TestModelAccountEndpointsCRUDConflictDiscoveryAndOwnerBoundary(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{
					{"id": "llama-3.3-70b"},
					{"id": "bge-m3-embedding"},
				},
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer upstream.Close()

	reg := &ai.Registry{
		SettingsPath: filepath.Join(t.TempDir(), "model-api.json"),
		HTTP:         &http.Client{},
	}
	ownerID := memory.NewID()
	ownerHandler := New(&sourceStub{}, nil, scopedAuth{memory.Scope{OwnerID: ownerID, PrincipalID: "owner", IsOwner: true}}, func(context.Context) error { return nil }, slog.New(slog.NewTextHandler(io.Discard, nil)), Options{Models: reg})
	guestHandler := New(&sourceStub{}, nil, scopedAuth{memory.Scope{OwnerID: ownerID, PrincipalID: "guest", IsOwner: false}}, func(context.Context) error { return nil }, slog.New(slog.NewTextHandler(io.Discard, nil)), Options{Models: reg})

	doReq := func(h http.Handler, method, path string, body any) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
		}
		req := httptest.NewRequest(method, path, &buf)
		req.Header.Set("Authorization", "Bearer test")
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// Non-owner must receive 403 on all account endpoints.
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/v1/models/accounts"},
		{http.MethodPost, "/v1/models/accounts"},
		{http.MethodDelete, "/v1/models/accounts/my-ollama"},
		{http.MethodGet, "/v1/models/accounts/my-ollama/models"},
	} {
		if rec := doReq(guestHandler, tc.method, tc.path, map[string]any{}); rec.Code != http.StatusForbidden {
			t.Fatalf("guest %s %s = %d, want 403", tc.method, tc.path, rec.Code)
		}
	}

	// Create local Tier-3 account.
	rec := doReq(ownerHandler, http.MethodPost, "/v1/models/accounts", map[string]any{
		"id":       "my-ollama",
		"name":     "本地 Ollama",
		"kind":     "local",
		"base_url": upstream.URL + "/v1",
		"api_key":  "SECRET_ACC_TOKEN",
		"local":    true,
		"enabled":  true,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /v1/models/accounts = %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "SECRET_ACC_TOKEN") || strings.Contains(rec.Body.String(), "api_key") {
		t.Fatalf("account credential leaked in response: %s", rec.Body.String())
	}

	// Discover models from Tier-3 account.
	rec = doReq(ownerHandler, http.MethodGet, "/v1/models/accounts/my-ollama/models?modality=embedding", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET discovery = %d: %s", rec.Code, rec.Body.String())
	}
	var disc ai.AccountModelsResult
	if err := json.Unmarshal(rec.Body.Bytes(), &disc); err != nil || len(disc.Models) != 1 || disc.Models[0].ID != "bge-m3-embedding" {
		t.Fatalf("unexpected discovery response: err=%v body=%s", err, rec.Body.String())
	}

	// Attach a Tier-2 embedding model to my-ollama.
	rec = doReq(ownerHandler, http.MethodPost, "/v1/models/pool", map[string]any{
		"id":         "local-bge",
		"account_id": "my-ollama",
		"modality":   "embedding",
		"name":       "本地 BGE-M3",
		"model":      "bge-m3-embedding",
		"enabled":    true,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /v1/models/pool = %d: %s", rec.Code, rec.Body.String())
	}

	// Delete without cascade returns 409 Conflict with dependent_models.
	rec = doReq(ownerHandler, http.MethodDelete, "/v1/models/accounts/my-ollama", nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("DELETE without cascade = %d, want 409: %s", rec.Code, rec.Body.String())
	}

	// Delete with cascade=1 succeeds and removes dependent model.
	rec = doReq(ownerHandler, http.MethodDelete, "/v1/models/accounts/my-ollama?cascade=1", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE with cascade=1 = %d: %s", rec.Code, rec.Body.String())
	}
	if _, ok := reg.Get("local-bge"); ok {
		t.Fatalf("dependent model local-bge was not removed on cascade delete")
	}
}
