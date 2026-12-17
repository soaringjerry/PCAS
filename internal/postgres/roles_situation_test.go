package postgres

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/httpapi"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/postgres/usagelog"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/orders"
	"github.com/soaringjerry/PCAS/internal/workspace/roles"
)

type multiTokenAuth struct {
	tokens map[string]memory.Scope
}

func (a multiTokenAuth) Authenticate(r *http.Request) (memory.Scope, bool) {
	tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	s, ok := a.tokens[tok]
	return s, ok
}

func TestRolesAndSituationPersistenceIsolationHTTPAndSecretaryAnchor(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	scopeA := owner()
	scopeB := owner()
	ownerA := scopeA.OwnerID

	// Create a project ("shop") for ownerA so shopkeeper appears in roster.
	st := workspaceCommand(t, store, scopeA, workspace.Command{
		Type: "addProject",
		Name: "CS101 编译器作业",
	})
	if len(st.Projects) != 1 {
		t.Fatalf("expected 1 project, got %d", len(st.Projects))
	}
	projID := st.Projects[0].ID

	// Record cached model usage to verify 7-day role cache metrics.
	if err := store.RecordUsage(ctx, usagelog.ModelUsage{
		OwnerID:           ownerA,
		ID:                memory.NewID(),
		At:                time.Now().UTC(),
		Purpose:           "secretary",
		AgentID:           "openai-api",
		Model:             "gpt-6.1-sol",
		InputTokens:       20000,
		CachedInputTokens: 16000,
		CacheWriteTokens:  1000,
		OutputTokens:      500,
		Cost:              0.08,
		CacheSavings:      0.12,
	}); err != nil {
		t.Fatalf("RecordUsage: %v", err)
	}

	// Verify HTTP routes GET/PUT /v1/workspace/roles and /v1/workspace/situation.
	auth := multiTokenAuth{tokens: map[string]memory.Scope{"tokenA": scopeA, "tokenB": scopeB}}
	srv := httpapi.New(store, store, auth, store.Ping, slog.New(slog.NewTextHandler(io.Discard, nil)), httpapi.Options{Workspace: store})

	// Customize front-door secretary via HTTP PUT.
	req := httptest.NewRequest("PUT", "/v1/workspace/roles/secretary", strings.NewReader(`{"customName":"知微","customTitle":"私人总管","badgeColor":"#1d4ed8","standingRules":["回答先给结论","金额一律带单位"],"preferredTier":"balanced"}`))
	req.Header.Set("Authorization", "Bearer tokenA")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT role secretary status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Customize project shopkeeper via HTTP PUT.
	req = httptest.NewRequest("PUT", "/v1/workspace/roles/shop:"+projID, strings.NewReader(`{"customName":"编译老掌柜","standingRules":["每次提交附测试用例"]}`))
	req.Header.Set("Authorization", "Bearer tokenA")
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT role shop status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Read full roster for ownerA.
	req = httptest.NewRequest("GET", "/v1/workspace/roles", nil)
	req.Header.Set("Authorization", "Bearer tokenA")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET roles status=%d body=%s", rec.Code, rec.Body.String())
	}
	var roster roles.RosterResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &roster); err != nil {
		t.Fatalf("unmarshal roster: %v", err)
	}
	if roster.FrontDoor.Name != "知微" || len(roster.FrontDoor.StandingRules) != 2 {
		t.Fatalf("unexpected front door: %+v", roster.FrontDoor)
	}
	if roster.FrontDoor.Stats7d.Calls != 1 || roster.FrontDoor.Stats7d.CachedInputTokens != 16000 || roster.FrontDoor.Stats7d.CacheHitRatePct != 80 {
		t.Fatalf("unexpected cache stats: %+v", roster.FrontDoor.Stats7d)
	}
	if len(roster.Shopkeepers) != 1 || roster.Shopkeepers[0].Name != "编译老掌柜" {
		t.Fatalf("unexpected shopkeepers: %+v", roster.Shopkeepers)
	}

	// Cross-owner isolation: ownerB must NOT see ownerA's custom names or projects.
	req = httptest.NewRequest("GET", "/v1/workspace/roles", nil)
	req.Header.Set("Authorization", "Bearer tokenB")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	var rosterB roles.RosterResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &rosterB); err != nil {
		t.Fatal(err)
	}
	if rosterB.FrontDoor.Name != "小澄" || rosterB.FrontDoor.Name == "知微" || len(rosterB.Shopkeepers) != 0 {
		t.Fatalf("cross-owner leakage detected: %+v", rosterB)
	}

	// Situational awareness pins via HTTP PUT & GET.
	req = httptest.NewRequest("PUT", "/v1/workspace/situation", strings.NewReader(`{"identitySummary":"CS 研究生，常用 Go/TS","locationPin":"悉尼大学图书馆 3F","focusPin":"赶 CS101 作业与 PCAS 升级"}`))
	req.Header.Set("Authorization", "Bearer tokenA")
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT situation status=%d body=%s", rec.Code, rec.Body.String())
	}
	var sit roles.Situation
	if err := json.Unmarshal(rec.Body.Bytes(), &sit); err != nil {
		t.Fatal(err)
	}
	if !sit.Who.Pinned || !sit.Where.Pinned || !sit.What.Pinned || sit.Where.Summary != "悉尼大学图书馆 3F" {
		t.Fatalf("unexpected situation: %+v", sit)
	}
	if sit.Cache.L1.Hash == "" || sit.Cache.L2.Hash == "" || sit.Cache.L3.Hash == "" {
		t.Fatalf("missing 3-layer cache hashes: %+v", sit.Cache)
	}

	// Verify Secretary turn actually receives the pinned situational anchor and standing rules!
	var capturedBody string
	secretaryModel(t, store, func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		capturedBody = string(b)
		secretaryModelReply(w, `{"reply":"明白，已在图书馆为你记下。","used":[],"links":[],"show":[],"remember":false,"missingKeyInfo":false,"actions":[],"ask":null}`)
	})
	if _, err := store.DeskTurn(ctx, scopeA, workspace.DeskTurnRequest{
		RequestID: string(memory.NewID()),
		Text:      "我现在在哪里？",
		ThingID:   &projID,
	}); err != nil {
		t.Fatalf("DeskTurn: %v", err)
	}
	if !strings.Contains(capturedBody, "悉尼大学图书馆 3F") || !strings.Contains(capturedBody, "每次提交附测试用例") || !strings.Contains(capturedBody, "回答先给结论") {
		t.Fatalf("secretary prompt did not receive situational anchor and standing rules; got: %s", capturedBody)
	}

	// Verify Deputy/Shopkeeper run ALSO receives the owner's pinned situational anchor and shopkeeper standing rules!
	deputyCaptured := ""
	secretaryModel(t, store, func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		deputyCaptured = string(b)
		secretaryModelReply(w, "副手已完成方案起草。")
	})
	workspaceCommand(t, store, scopeA, workspace.Command{
		Type:    "requestRun",
		ThingID: projID,
		AgentID: "model",
		Kind:    "plan",
		Prompt:  "列出下一步测试计划",
	})
	if err := store.RunDeputyOnce(ctx); err != nil {
		t.Fatalf("RunDeputyOnce: %v", err)
	}
	if !strings.Contains(deputyCaptured, "悉尼大学图书馆 3F") || !strings.Contains(deputyCaptured, "每次提交附测试用例") {
		t.Fatalf("deputy prompt did not receive situational anchor and shopkeeper rules; got: %s", deputyCaptured)
	}

	// Concurrency stress test on role profile upserts.
	var wg sync.WaitGroup
	errs := make(chan error, 12)
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			u, _ := roles.ValidateUpdate("deputy", roles.UpdateInput{
				CustomName:    "并发执笔",
				BadgeColor:    "#7c3aed",
				StandingRules: []string{"规则A", "规则B"},
			})
			if err := store.UpsertRoleProfile(ctx, scopeA, u); err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Fatalf("concurrent upsert error: %v", e)
	}
}

func TestSingleGatewayRoleTierRoutingAndCacheStickinessEndToEnd(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	scope := owner()

	var balancedHits, reasonHits int
	balancedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		balancedHits++
		secretaryModelReply(w, `{"reply":"来自均衡模型","used":[],"links":[],"show":[],"remember":false,"missingKeyInfo":false,"actions":[],"ask":null}`)
	}))
	defer balancedSrv.Close()
	reasonSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reasonHits++
		secretaryModelReply(w, `{"reply":"来自高阶推理模型","used":[],"links":[],"show":[],"remember":false,"missingKeyInfo":false,"actions":[],"ask":null}`)
	}))
	defer reasonSrv.Close()

	reg := &ai.Registry{
		HTTP: balancedSrv.Client(),
		Config: ai.Configuration{
			Extraction: "balanced-main",
			Providers: []ai.Provider{
				{ID: "balanced-main", Name: "Balanced Main", Protocol: "openai", BaseURL: balancedSrv.URL, Model: "claude-sonnet-4", Tier: "balanced", MaxOutput: 4096, InputPerMillion: 10, OutputPerMillion: 30},
				{ID: "reason-pro", Name: "Reason Pro", Protocol: "openai", BaseURL: reasonSrv.URL, Model: "o3-pro", Tier: "reasoning", MaxOutput: 4096, InputPerMillion: 40, OutputPerMillion: 120},
			},
		},
	}
	store.SetModels(reg)
	workspaceCommand(t, store, scope, workspace.Command{
		Type: "addProject",
		Name: "路由验证门店",
	})

	// Pin secretary role preferredTier = "reasoning" via role_profiles.
	upd, err := roles.ValidateUpdate("secretary", roles.UpdateInput{
		CustomName:    "阿序",
		BadgeColor:    "#2563eb",
		PreferredTier: "reasoning",
	})
	if err != nil {
		t.Fatalf("ValidateUpdate: %v", err)
	}
	if err := store.UpsertRoleProfile(ctx, scope, upd); err != nil {
		t.Fatalf("UpsertRoleProfile: %v", err)
	}

	// Turn 1: should route through the single gateway to reason-pro (non-sticky first hit).
	if _, err := store.DeskTurn(ctx, scope, workspace.DeskTurnRequest{
		RequestID: string(memory.NewID()),
		Text:      "第一轮测试路由",
	}); err != nil {
		t.Fatalf("DeskTurn 1: %v", err)
	}
	// Turn 2: should stick to reason-pro with routingSticky=true!
	if _, err := store.DeskTurn(ctx, scope, workspace.DeskTurnRequest{
		RequestID: string(memory.NewID()),
		Text:      "第二轮测试缓存粘性",
	}); err != nil {
		t.Fatalf("DeskTurn 2: %v", err)
	}

	if balancedHits != 0 || reasonHits != 2 {
		t.Fatalf("expected balancedHits=0 reasonHits=2, got balanced=%d reason=%d", balancedHits, reasonHits)
	}

	// Verify /v1/workspace/orders exposes routingTier, routingReason, and routingSticky!
	auth := multiTokenAuth{tokens: map[string]memory.Scope{"tok": scope}}
	srv := httpapi.New(store, store, auth, store.Ping, slog.New(slog.NewTextHandler(io.Discard, nil)), httpapi.Options{Workspace: store, Models: reg})
	req := httptest.NewRequest(http.MethodGet, "/v1/workspace/orders?limit=10", nil)
	req.Header.Set("Authorization", "Bearer tok")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /v1/workspace/orders status=%d body=%s", rec.Code, rec.Body.String())
	}
	var resp orders.Response
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Orders) < 2 {
		t.Fatalf("expected at least 2 orders, got %d", len(resp.Orders))
	}
	// Orders are newest-first: resp.Orders[0] is Turn 2 (sticky), resp.Orders[1] is Turn 1 (first tier match).
	var foundSticky, foundReason bool
	for _, ord := range resp.Orders {
		for _, hop := range ord.Hops {
			if hop.Model == "o3-pro" && hop.RoutingTier == "reasoning" && hop.RoutingReason != "" {
				foundReason = true
				if hop.RoutingSticky {
					foundSticky = true
				}
			}
		}
	}
	if !foundReason || !foundSticky {
		t.Fatalf("expected orders to expose routingTier=reasoning, routingReason, and routingSticky=true; got %+v", resp.Orders)
	}
}
