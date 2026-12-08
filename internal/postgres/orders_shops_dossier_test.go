package postgres

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/httpapi"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/dossier"
	"github.com/soaringjerry/PCAS/internal/workspace/orders"
)

func TestOrdersShopsAndSixElementDossierEndToEndAndIsolation(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	scopeA := owner()
	scopeB := owner()

	// Create a project ("shop") and a task inside it, plus run a secretary turn and a deputy run.
	st := workspaceCommand(t, store, scopeA, workspace.Command{Type: "addProject", Name: "分布式系统课程"})
	projID := st.Projects[0].ID

	srvModel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), "我是谁") || strings.Contains(string(body), "拆一下实验步骤") {
			w.Header().Set("Content-Type", "application/json")
			// Return a real OpenAI response with cached_tokens to verify full cache propagation into orders!
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"reply\":\"好的，已建好实验任务并开始拆解步骤。\",\"used\":[],\"links\":[],\"show\":[],\"remember\":false,\"missingKeyInfo\":false,\"actions\":[{\"op\":\"create_task\",\"title\":\"Raft 共识实验\",\"due\":null,\"remind\":null,\"project\":\"P1\",\"notes\":\"需要压测\",\"owedTo\":null,\"waitingFor\":null,\"urgent\":true}],\"ask\":null}"}}],"usage":{"prompt_tokens":12000,"completion_tokens":200,"prompt_tokens_details":{"cached_tokens":9600}}}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"1. 实现 Leader Election\n2. 压测网络分区恢复"}}],"usage":{"prompt_tokens":8000,"completion_tokens":300,"prompt_tokens_details":{"cached_tokens":6400}}}`))
	}))
	t.Cleanup(srvModel.Close)
	store.SetModels(&ai.Registry{
		HTTP: srvModel.Client(),
		Config: ai.Configuration{
			Extraction: "model",
			Providers: []ai.Provider{{
				ID: "model", Name: "Paid Test Model", Protocol: "openai", BaseURL: srvModel.URL,
				Model: "gpt-6.1-sol", MaxOutput: 512, InputPerMillion: 10, OutputPerMillion: 20,
			}},
		},
	})

	turnResp, err := store.DeskTurn(ctx, scopeA, workspace.DeskTurnRequest{
		RequestID: string(memory.NewID()),
		Text:      "帮我建一个分布式系统的 Raft 共识实验任务，拆一下实验步骤",
	})
	if err != nil {
		t.Fatalf("DeskTurn: %v", err)
	}
	if len(turnResp.Turn.Receipts) == 0 || turnResp.Turn.Receipts[0].ThingID == nil {
		t.Fatalf("expected created task receipt, got %+v", turnResp.Turn.Receipts)
	}
	taskID := *turnResp.Turn.Receipts[0].ThingID

	// Kick off a deputy run on the created task and execute it.
	workspaceCommand(t, store, scopeA, workspace.Command{
		Type:    "requestRun",
		ThingID: taskID,
		AgentID: "model",
		Kind:    "plan",
		Prompt:  "为 Raft 实验制定分步计划",
	})
	if err := store.RunDeputyOnce(ctx); err != nil {
		t.Fatalf("RunDeputyOnce: %v", err)
	}

	auth := multiTokenAuth{tokens: map[string]memory.Scope{"tokenA": scopeA, "tokenB": scopeB}}
	srv := httpapi.New(store, store, auth, store.Ping, slog.New(slog.NewTextHandler(io.Discard, nil)), httpapi.Options{Workspace: store})

	// 1. GET /v1/workspace/orders
	req := httptest.NewRequest("GET", "/v1/workspace/orders?limit=20", nil)
	req.Header.Set("Authorization", "Bearer tokenA")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET orders status=%d body=%s", rec.Code, rec.Body.String())
	}
	var ordRes orders.Response
	if err := json.Unmarshal(rec.Body.Bytes(), &ordRes); err != nil {
		t.Fatalf("decode orders: %v", err)
	}
	if len(ordRes.Orders) < 2 {
		t.Fatalf("expected >=2 orders (turn + deputy run), got %d", len(ordRes.Orders))
	}
	if ordRes.Summary.OverallCacheHitRatePct < 70 || ordRes.Summary.TotalCacheSavings <= 0 {
		t.Fatalf("expected real prompt cache hit rate & savings in orders summary, got %+v", ordRes.Summary)
	}
	foundPayloadHop := false
	for _, o := range ordRes.Orders {
		for _, h := range o.Hops {
			if h.CallID != "" && h.HasPayload {
				foundPayloadHop = true
			}
		}
	}
	if !foundPayloadHop {
		t.Fatalf("expected at least one order logistics hop linked to model_call_payloads")
	}

	// 2. GET /v1/workspace/shops
	req = httptest.NewRequest("GET", "/v1/workspace/shops", nil)
	req.Header.Set("Authorization", "Bearer tokenA")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET shops status=%d body=%s", rec.Code, rec.Body.String())
	}
	var shopRes orders.ShopsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &shopRes); err != nil {
		t.Fatalf("decode shops: %v", err)
	}
	if shopRes.TotalShops != 1 || len(shopRes.Areas) != 1 || shopRes.Areas[0].Shops[0].ID != projID || shopRes.Areas[0].Shops[0].OpenTasks != 1 {
		t.Fatalf("unexpected shops response: %+v", shopRes)
	}

	// 3. GET /v1/workspace/items/{id}/dossier
	req = httptest.NewRequest("GET", "/v1/workspace/items/"+taskID+"/dossier", nil)
	req.Header.Set("Authorization", "Bearer tokenA")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET dossier status=%d body=%s", rec.Code, rec.Body.String())
	}
	var dos dossier.TaskDossier
	if err := json.Unmarshal(rec.Body.Bytes(), &dos); err != nil {
		t.Fatalf("decode dossier: %v", err)
	}
	if dos.Title != "Raft 共识实验" || dos.Where.ShopID != projID || !dos.When.Urgent {
		t.Fatalf("unexpected dossier core fields: %+v", dos)
	}
	if !strings.Contains(dos.Origin.TurnQuestion, "Raft 共识实验") {
		t.Fatalf("expected origin turn question captured, got %+v", dos.Origin)
	}
	if len(dos.Journey) < 2 {
		t.Fatalf("expected action + run/call steps in journey, got %+v", dos.Journey)
	}

	// 4. Cross-owner isolation & invalid UUID check.
	req = httptest.NewRequest("GET", "/v1/workspace/items/"+taskID+"/dossier", nil)
	req.Header.Set("Authorization", "Bearer tokenB")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for cross-owner dossier access, got %d", rec.Code)
	}

	req = httptest.NewRequest("GET", "/v1/workspace/items/not-a-uuid/dossier", nil)
	req.Header.Set("Authorization", "Bearer tokenA")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid UUID dossier access, got %d", rec.Code)
	}
}
