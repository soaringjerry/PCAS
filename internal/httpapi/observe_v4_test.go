package httpapi

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/activity"
)

type observeWorkspace struct {
	workspace.API
	owner             memory.ID
	call, usage, base string
}

func (o observeWorkspace) ModelCallCacheXRay(_ context.Context, scope memory.Scope, id, compare string) (activity.CacheXRayReport, error) {
	if scope.OwnerID != o.owner || id != o.call || compare != "" && compare != o.base {
		return activity.CacheXRayReport{}, memory.ErrNotFound
	}
	in := activity.CacheXRayInput{Current: activity.CacheCall{Ref: activity.CallRef{ID: id}}}
	if compare != "" {
		in.BaselineMode = "manual"
		in.Baseline = &activity.CacheCall{Ref: activity.CallRef{ID: compare}}
	}
	return activity.BuildCacheXRay(in), nil
}
func (o observeWorkspace) UsageCallReplay(_ context.Context, scope memory.Scope, id string) (activity.ObserveReplayBundle, error) {
	if scope.OwnerID != o.owner || id != o.usage {
		return activity.ObserveReplayBundle{}, memory.ErrNotFound
	}
	return activity.BuildReplayBundle(activity.ReplayInput{ID: id, References: []activity.ReplayReference{
		{Kind: "entity", Privacy: "work", GraphKey: "entity:" + o.base},
		{Kind: "claim", Privacy: "private", GraphKey: "claim:" + o.call},
	}}), nil
}

func (o observeWorkspace) UsageReplayGuard(_ context.Context, scope memory.Scope, id, drawer string) (activity.ReplayGuard, error) {
	if scope.OwnerID != o.owner || id != o.usage {
		return activity.ReplayGuard{}, memory.ErrNotFound
	}
	return activity.ReplayGuard{Drawer: drawer, RecordedCount: 1, Items: []activity.ReplayGuardItem{
		{Source: "recorded", Kind: "source", DetailKey: strings.Repeat("a", 32)},
	}}, nil
}

func (o observeWorkspace) UsageReplayMemory(_ context.Context, scope memory.Scope, id string, req activity.ReplayRecordRequest) (activity.ReplayRecord, error) {
	if scope.OwnerID != o.owner || id != o.usage || req.DetailKey != strings.Repeat("a", 32) {
		return activity.ReplayRecord{}, memory.ErrNotFound
	}
	if !req.Reveal {
		return activity.ReplayRecord{}, memory.ErrForbidden
	}
	return activity.ReplayRecord{Drawer: "vault", Kind: "source", Version: 2, Text: "Synthetic evidence"}, nil
}

func TestObserveIndividualRecordRequiresOwnerAndExplicitProtectedRead(t *testing.T) {
	o := observeWorkspace{owner: memory.NewID(), usage: string(memory.NewID())}
	owner := memory.Scope{OwnerID: o.owner, PrincipalID: "owner", IsOwner: true}
	guest := owner
	guest.IsOwner = false
	foreign := owner
	foreign.OwnerID = memory.NewID()
	path := "/v1/workspace/usage/calls/" + o.usage + "/replay/"
	reveal := `{"detailKey":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","reveal":true}`
	for _, tc := range []struct {
		method, route, body string
		scope               memory.Scope
		code                int
	}{
		{"GET", "guard/vault", "", owner, 200},
		{"GET", "guard/public", "", owner, 400},
		{"GET", "guard/private", "", guest, 403},
		{"GET", "guard/vault", "", foreign, 404},
		{"POST", "memory", reveal, owner, 200},
		{"POST", "memory", reveal, guest, 403},
		{"POST", "memory", reveal, foreign, 404},
		{"POST", "memory", `{"detailKey":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`, owner, 403},
		{"POST", "memory", `{"detailKey":"memory-1","reveal":true}`, owner, 400},
		{"POST", "memory", `{"detailKey":"` + string(o.owner) + `","reveal":true}`, owner, 400},
		{"POST", "memory", `{"detailKey":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","reveal":true}`, owner, 404},
	} {
		server := New(nil, nil, staticAuth{tc.scope}, nil, slog.Default(), Options{Workspace: o})
		req := httptest.NewRequest(tc.method, path+tc.route, strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		server.ServeHTTP(w, req)
		if w.Code != tc.code || w.Header().Get("Cache-Control") != "no-store" ||
			strings.Contains(w.Body.String(), "Synthetic evidence") != (tc.code == 200 && tc.method == "POST") {
			t.Fatal(tc.route, tc.code, w.Code, w.Body.String())
		}
	}
}

func TestObserveReportsValidateOwnerAndCallIdentity(t *testing.T) {
	o := observeWorkspace{owner: memory.NewID(), call: string(memory.NewID()), base: string(memory.NewID()), usage: string(memory.NewID())}
	owner := memory.Scope{OwnerID: o.owner, PrincipalID: "owner", IsOwner: true}
	foreign := owner
	foreign.OwnerID = memory.NewID()
	guest := owner
	guest.IsOwner = false
	cache := "/v1/workspace/model-calls/" + o.call + "/cache-xray"
	replay := "/v1/workspace/usage/calls/" + o.usage + "/replay"
	for _, tc := range []struct {
		path   string
		scope  memory.Scope
		code   int
		schema string
	}{
		{cache, owner, 200, "pcas.cache-xray/v1"},
		{cache + "?compareTo=" + o.base, owner, 200, "pcas.cache-xray/v1"},
		{replay, owner, 200, "coyume.replay/v1"},
		{replay + "?graph=0", owner, 200, "coyume.replay/v1"},
		{replay + "?graph=1", owner, 200, "coyume.replay/v1"},
		{replay + "?graph=1", guest, 403, ""},
		{replay + "?graph=1", foreign, 404, ""},
		{cache + "?compareTo=" + strings.ToUpper(o.call), owner, 400, ""},
		{cache + "?compareTo=bad", owner, 400, ""},
		{strings.Replace(cache, o.call, "bad", 1), owner, 400, ""},
		{strings.Replace(replay, o.usage, "bad", 1), owner, 400, ""},
		{cache, guest, 403, ""}, {replay, guest, 403, ""},
		{cache, foreign, 404, ""}, {replay, foreign, 404, ""},
		{cache + "?compareTo=" + o.usage, owner, 404, ""},
		{strings.Replace(replay, o.usage, o.call, 1), owner, 404, ""},
	} {
		server := New(nil, nil, staticAuth{tc.scope}, nil, slog.Default(), Options{Workspace: o})
		w := httptest.NewRecorder()
		server.ServeHTTP(w, httptest.NewRequest("GET", tc.path, nil))
		var out struct {
			Schema, BaselineMode string
			Baseline             *activity.CallRef
		}
		if w.Code != tc.code || w.Header().Get("Cache-Control") != "no-store" || json.Unmarshal(w.Body.Bytes(), &out) != nil || out.Schema != tc.schema {
			t.Fatalf("%s: %d %s", tc.path, w.Code, w.Body.String())
		}
		if tc.code == 200 && strings.Contains(tc.path, "compareTo") && (out.BaselineMode != "manual" || out.Baseline == nil || out.Baseline.ID != o.base) {
			t.Fatal("manual comparison not forwarded")
		}
		if strings.HasPrefix(tc.path, replay) {
			online := tc.code == 200 && strings.HasSuffix(tc.path, "?graph=1")
			if strings.Contains(w.Body.String(), `"graphKey":"entity:`+o.base+`"`) != online ||
				strings.Contains(w.Body.String(), `"memoryDetails":[`) != online ||
				strings.Contains(w.Body.String(), o.call) || !online && strings.Contains(w.Body.String(), o.base) {
				t.Fatal("unexpected graph key projection", tc.path)
			}
		}
	}
}
