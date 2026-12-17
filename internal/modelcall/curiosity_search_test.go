package modelcall

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/soaringjerry/PCAS/internal/ai"
)

type discoveryProviders struct{ *ai.Registry }

func (p discoveryProviders) WebSearchProvider(_ context.Context, target ai.SearchTarget, _ string, _ int) ([]ai.SearchHit, error) {
	return []ai.SearchHit{{URL: "https://example.org/" + target.Provider().Model}}, nil
}

func TestCuriositySearchExcludesLocalAndPostOnlyProviders(t *testing.T) {
	r := discoveryProviders{&ai.Registry{SettingsPath: filepath.Join(t.TempDir(), "search.json")}}
	for _, cfg := range []ai.SearchConfig{
		{Provider: "exa", BaseURL: "https://example.org/post", Enabled: true, APIKey: "test"},
		{Provider: "searxng", BaseURL: "http://localhost", Local: true, Enabled: true},
		{Provider: "brave", BaseURL: "https://example.org/search", Enabled: true, APIKey: "test"},
	} {
		if _, err := r.UpsertSearchProvider(cfg); err != nil {
			t.Fatal(err)
		}
	}
	journal := &searchJournal{}
	gw := New(r, nil, nil, nil).WithDirectCalls(r, journal)
	hits, err := gw.CallWebSearch(t.Context(), "owner", "exec", "root", "curiosity", "language", 3)
	if err != nil || len(hits) != 1 || hits[0].URL != "https://example.org/brave" || journal.count.Load() != 1 {
		t.Fatal(hits, err)
	}
}
