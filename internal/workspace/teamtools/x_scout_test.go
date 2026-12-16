package teamtools

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/connectors"
	"github.com/soaringjerry/PCAS/internal/memory"
)

func TestScoutXFiltersKeywordAndStreamAndRegistersDependencies(t *testing.T) {
	st := &fakeToolsStore{searchSrc: []SourceDetail{
		{ID: string(memory.NewID()), Connector: "x", Title: "X 点赞 (@alice): running", Body: "running"},
		{ID: string(memory.NewID()), Connector: "x", Title: "X 收藏 (@bob): coffee", Body: "coffee"},
		{ID: string(memory.NewID()), Connector: "gmail", Title: "X 收藏 (@other): running", Body: "running"},
		{ID: string(memory.NewID()), Connector: "x", Title: "X 收藏 (@lee): running", Body: strings.Repeat("running", 200), Role: "x_reference", Version: 1},
	}}
	var deps []memory.Ref
	sess := NewSession(SessionConfig{Deps: Dependencies{Store: st, X: connectors.NewXManager(filepath.Join(t.TempDir(), "state"))}, Dependencies: &deps})
	if !slices.ContainsFunc(sess.Tools(), func(d ai.ToolDef) bool {
		return d.Name == "scout_check_x" && slices.Contains(d.Parameters["required"].([]string), "reason")
	}) {
		t.Fatal("X tool unavailable")
	}
	out, tr := sess.Execute(t.Context(), ai.ToolCall{Name: "scout_check_x", Arguments: json.RawMessage(`{"reason":"核对收藏","type":"bookmarks","query":"running"}`)})
	if !json.Valid([]byte(out)) || tr.Count != 1 || tr.Reason != "核对收藏" || !strings.Contains(out, "x_reference") || !strings.Contains(out, "S1") || len(deps) != 1 || string(deps[0].ID) != st.searchSrc[3].ID {
		t.Fatal(tr, out, deps)
	}
}

type xScoutTransport struct{ calls int }

func (tr *xScoutTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	tr.calls++
	body := `{"data":{"id":"7","username":"alice"}}`
	switch r.URL.Path {
	case "/2/users/7/liked_tweets":
		body = `{"data":[{"id":"5","author_id":"9","text":"hidden content"}]}`
	case "/2/users":
		body = `{"data":[{"id":"9","username":"bob","name":"Bob"}]}`
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
}

type xRestrictedStore struct{ fakeToolsStore }

func (st *xRestrictedStore) IngestConnectorRecord(_ context.Context, _ memory.Scope, c string, r connectors.Record) (memory.IngestResult, error) {
	if c != "x" {
		return memory.IngestResult{}, memory.ErrInvalid
	}
	st.ingested = append(st.ingested, r)
	return memory.IngestResult{}, nil
}

func TestScoutXLiveSyncNeverReturnsUnfilteredPosts(t *testing.T) {
	scope := memory.Scope{OwnerID: memory.NewID(), PrincipalID: "owner", IsOwner: true}
	m := connectors.NewXManager(filepath.Join(t.TempDir(), "state"))
	tr := &xScoutTransport{}
	m.HTTP = &http.Client{Transport: tr}
	if err := m.SaveConfig(t.Context(), string(scope.OwnerID), connectors.XConfigInput{AccessToken: "private"}); err != nil {
		t.Fatal(err)
	}
	st := &xRestrictedStore{}
	sess := NewSession(SessionConfig{Scope: scope, Deps: Dependencies{Store: st, X: m}})
	out, trace := sess.Execute(t.Context(), ai.ToolCall{Name: "scout_check_x", Arguments: json.RawMessage(`{"type":"likes","sync_now":true}`)})
	if tr.calls != 3 || len(st.ingested) != 1 || st.ingested[0].Role != "x_reference" || trace.Count != 0 || strings.Contains(out, "hidden content") {
		t.Fatal(trace, out, tr.calls)
	}
}
