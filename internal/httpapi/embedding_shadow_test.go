package httpapi

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/retrieval"
)

type embeddingShadowFixture struct {
	retrieval.ShadowStore
	status retrieval.ShadowStatus
}

func (s *embeddingShadowFixture) EmbeddingStatus(context.Context, memory.Scope) (retrieval.ShadowStatus, error) {
	return s.status, nil
}
func (s *embeddingShadowFixture) StartEmbeddingShadow(_ context.Context, _ memory.Scope, model string) error {
	s.status.ShadowModel = model
	return nil
}
func (s *embeddingShadowFixture) CutoverEmbeddingShadow(_ context.Context, _ memory.Scope, target, model string) error {
	s.status.ActiveStore = target
	s.status.ActiveModel = model
	return nil
}

func TestOwnerControlsEmbeddingShadowAndMustWaitForCoverage(t *testing.T) {
	store := &embeddingShadowFixture{status: retrieval.ShadowStatus{ActiveStore: "legacy"}}
	reg := &ai.Registry{Config: ai.Configuration{Providers: []ai.Provider{{ID: "shadow", Protocol: "gemini", Embedding: true, Model: "example"}}}}
	for _, tc := range []struct {
		owner, ready        bool
		method, route, body string
		want                int
	}{
		{false, false, "GET", "", "", 403},
		{false, false, "POST", "/start", "{}", 403},
		{false, false, "POST", "/cutover", `{"target":"legacy"}`, 403},
		{true, false, "GET", "", "", 200},
		{true, false, "POST", "/start", `{"providerId":"shadow"}`, 202},
		{true, false, "POST", "/cutover", `{"target":"halfvec3072"}`, 409},
		{true, true, "POST", "/cutover", `{"target":"halfvec3072"}`, 200},
		{true, false, "POST", "/cutover", `{"target":"legacy"}`, 200},
	} {
		store.status.Ready = tc.ready
		auth := staticAuth{scope: memory.Scope{OwnerID: memory.NewID(), IsOwner: tc.owner, PrincipalID: "user"}}
		h := New(nil, nil, auth, nil, nil, Options{Models: reg, EmbeddingShadow: store})
		req := httptest.NewRequest(tc.method, "/v1/models/embeddings/shadow"+tc.route, strings.NewReader(tc.body))
		req.Header.Set("Authorization", "Bearer test")
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != tc.want {
			t.Fatal(tc, w.Code, w.Body.String())
		}
		if tc.ready && store.status.ActiveModel != "shadow:example" {
			t.Fatal(store.status)
		}
	}
	if store.status.ActiveStore != "legacy" || store.status.ActiveModel != "" {
		t.Fatal(store.status)
	}
}
