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
	return activity.BuildReplayBundle(activity.ReplayInput{ID: id}), nil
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
	}
}
