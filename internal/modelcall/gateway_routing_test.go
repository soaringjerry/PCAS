package modelcall

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/prompts"
	"github.com/soaringjerry/PCAS/internal/worker"
)

type routingFakeProviders struct {
	reg       *ai.Registry
	generated []ai.Provider
}

func (f *routingFakeProviders) Get(id string) (ai.Provider, bool) { return f.reg.Get(id) }
func (f *routingFakeProviders) ExtractionID() string              { return "balanced-default" }
func (f *routingFakeProviders) Available(id string) bool          { return f.reg.Available(id) }
func (f *routingFakeProviders) CheckGeneration(ai.Provider, ai.GenerationMode) error {
	return nil
}
func (f *routingFakeProviders) GenerateProvider(_ context.Context, p ai.Provider, _, _ string, _ ...ai.GenerationMode) (ai.Result, error) {
	f.generated = append(f.generated, p)
	return ai.Result{Text: "ok", InputTokens: 100, OutputTokens: 20}, nil
}
func (f *routingFakeProviders) RoutingPolicy() ai.RoutingPolicy { return f.reg.RoutingPolicy() }
func (f *routingFakeProviders) SelectProvider(req ai.SelectionRequest) ai.SelectionDecision {
	return f.reg.SelectProvider(req)
}

type routingFakeJournal struct {
	hint         RoleRoutingHint
	util         float64
	preparedReq  Request
	preparedProv ai.Provider
	savedResult  *PaidResult
}

func (j *routingFakeJournal) RoleRouting(context.Context, Request) RoleRoutingHint { return j.hint }
func (j *routingFakeJournal) BudgetUtilization(context.Context, memory.ID) float64 { return j.util }
func (j *routingFakeJournal) Load(context.Context, Request) (*PaidResult, error)   { return nil, nil }
func (j *routingFakeJournal) Save(_ context.Context, _ Request, r *PaidResult) error {
	j.savedResult = r
	return nil
}
func (j *routingFakeJournal) Forget(context.Context, Request, *PaidResult) error { return nil }
func (j *routingFakeJournal) Prepare(_ context.Context, req Request, prov ai.Provider) (memory.ID, error) {
	j.preparedReq = req
	j.preparedProv = prov
	return memory.NewID(), nil
}
func (j *routingFakeJournal) Start(context.Context, Request, *PaidResult) error { return nil }
func (j *routingFakeJournal) PreparationFailed(context.Context, Request, memory.ID, error) error {
	return nil
}
func (j *routingFakeJournal) AccountingState(context.Context, Request, *PaidResult, string) error {
	return nil
}
func (j *routingFakeJournal) Reserve(context.Context, Request, float64) (Reservation, error) {
	return Reservation{ID: string(memory.NewID()), Cost: 0.01}, nil
}
func (j *routingFakeJournal) Record(context.Context, Request, *PaidResult) error { return nil }
func (j *routingFakeJournal) Settle(context.Context, Request, *PaidResult) error { return nil }

func newTestRoutingRegistry(t *testing.T, autoEnabled bool) *ai.Registry {
	t.Helper()
	reg := &ai.Registry{
		SettingsPath: filepath.Join(t.TempDir(), "model-settings.json"),
		Config:       ai.Configuration{},
	}
	for _, p := range []ai.PoolProvider{
		{
			ID: "local-free", Name: "Local Qwen", Protocol: "openai", BaseURL: "http://127.0.0.1:11434/v1",
			Model: "qwen2.5:14b", Tier: "local", Local: true, CostMode: "free", Enabled: true,
		},
		{
			ID: "balanced-default", Name: "Balanced Default", Protocol: "openai", BaseURL: "https://bal1.example/v1",
			APIKey: "sk-1", Model: "claude-sonnet-4", Tier: "balanced", InputPrice: 10, OutputPrice: 30, CostMode: "paid", Enabled: true,
		},
		{
			ID: "balanced-sticky", Name: "Balanced Sticky", Protocol: "openai", BaseURL: "https://bal2.example/v1",
			APIKey: "sk-2", Model: "gpt-4.1", Tier: "balanced", InputPrice: 12, OutputPrice: 36, CostMode: "paid", Enabled: true,
		},
		{
			ID: "reason-pro", Name: "Reasoning Pro", Protocol: "openai", BaseURL: "https://reason.example/v1",
			APIKey: "sk-3", Model: "o3-pro", Tier: "reasoning", InputPrice: 40, OutputPrice: 120, CostMode: "paid", Enabled: true,
		},
	} {
		if _, err := reg.SavePoolProvider(p); err != nil {
			t.Fatalf("SavePoolProvider(%s): %v", p.ID, err)
		}
	}
	if _, err := reg.SaveRoutingPolicy(ai.RoutingPolicy{
		AutoEnabled:           autoEnabled,
		BudgetDowngradePct:    80,
		PreferLocalBackground: true,
	}); err != nil {
		t.Fatalf("SaveRoutingPolicy: %v", err)
	}
	return reg
}

func baseGatewayReq(providerID, fn string) Request {
	owner := memory.NewID()
	exec := memory.NewID()
	return Request{
		OwnerID:         owner,
		ExecutionID:     exec,
		RootExecutionID: exec,
		Function:        fn,
		Stage:           "answer",
		ProviderID:      providerID,
		Instructions:    prompts.Must("secretary"),
		Prompt:          json.RawMessage(`{"q":"hello"}`),
	}
}

func TestGatewaySinglePointRoleTierRoutingAndCacheStickiness(t *testing.T) {
	ctx := context.Background()

	// 1. Even with AutoEnabled=false, an explicit role PreferredTier routes through
	//    the single gateway WITHOUT mutating request.ProviderID (keeping bindingHash invariant).
	reg := newTestRoutingRegistry(t, false)
	prov := &routingFakeProviders{reg: reg}
	journal := &routingFakeJournal{
		hint: RoleRoutingHint{
			RoleKey:       "shop:11111111-1111-1111-1111-111111111111",
			PreferredTier: "reasoning",
		},
	}
	gw := New(prov, journal, journal, journal)
	req := baseGatewayReq("balanced-default", "deputy")
	paid, err := gw.Call(ctx, req)
	if err != nil {
		t.Fatalf("Gateway.Call failed: %v", err)
	}
	if paid.Provider != "reason-pro" || journal.preparedProv.ID != "reason-pro" {
		t.Fatalf("expected routed provider reason-pro, got paid=%s prepared=%s", paid.Provider, journal.preparedProv.ID)
	}
	if journal.preparedReq.ProviderID != "balanced-default" {
		t.Fatalf("expected original request.ProviderID to remain unmutated for binding stability, got %q", journal.preparedReq.ProviderID)
	}
	if journal.preparedReq.Routing == nil || !journal.preparedReq.Routing.AutoRouted || journal.preparedReq.Routing.Tier != "reasoning" || journal.preparedReq.Routing.Reason == "" {
		t.Fatalf("expected routing decision recorded on request, got %+v", journal.preparedReq.Routing)
	}

	// 2. With AutoEnabled=false and NO role override, explicit ProviderID is untouched (100% backward compatible).
	journalNoOverride := &routingFakeJournal{hint: RoleRoutingHint{RoleKey: "secretary"}}
	gw2 := New(prov, journalNoOverride, journalNoOverride, journalNoOverride)
	paid2, err := gw2.Call(ctx, baseGatewayReq("balanced-sticky", "secretary"))
	if err != nil {
		t.Fatalf("Gateway.Call no-override failed: %v", err)
	}
	if paid2.Provider != "balanced-sticky" {
		t.Fatalf("expected untouched explicit provider balanced-sticky, got %s", paid2.Provider)
	}
	if journalNoOverride.preparedReq.Routing == nil || journalNoOverride.preparedReq.Routing.AutoRouted {
		t.Fatalf("expected AutoRouted=false when no role override & AutoEnabled=false, got %+v", journalNoOverride.preparedReq.Routing)
	}

	// 3. With AutoEnabled=true and default ExtractionID passed, gateway honors cache stickiness.
	regAuto := newTestRoutingRegistry(t, true)
	provAuto := &routingFakeProviders{reg: regAuto}
	journalSticky := &routingFakeJournal{
		hint: RoleRoutingHint{
			RoleKey:          "secretary",
			PreferredTier:    "balanced",
			StickyProviderID: "balanced-sticky",
		},
	}
	gw3 := New(provAuto, journalSticky, journalSticky, journalSticky)
	paid3, err := gw3.Call(ctx, baseGatewayReq("balanced-default", "secretary"))
	if err != nil {
		t.Fatalf("Gateway.Call sticky failed: %v", err)
	}
	if paid3.Provider != "balanced-sticky" {
		t.Fatalf("expected sticky provider balanced-sticky, got %s", paid3.Provider)
	}
	if journalSticky.preparedReq.Routing == nil || !journalSticky.preparedReq.Routing.StickyUsed {
		t.Fatalf("expected StickyUsed=true, got %+v", journalSticky.preparedReq.Routing)
	}

	// 4. Budget redline (>= 80%) overrides both PreferredTier and StickyProviderID.
	journalBudget := &routingFakeJournal{
		hint: RoleRoutingHint{
			RoleKey:          "deputy",
			PreferredTier:    "reasoning",
			StickyProviderID: "reason-pro",
		},
		util: 0.88,
	}
	gw4 := New(provAuto, journalBudget, journalBudget, journalBudget)
	paid4, err := gw4.Call(ctx, baseGatewayReq("balanced-default", "deputy"))
	if err != nil {
		t.Fatalf("Gateway.Call budget downgrade failed: %v", err)
	}
	if paid4.Provider != "local-free" {
		t.Fatalf("expected budget-downgraded provider local-free, got %s", paid4.Provider)
	}
}

func TestGatewayPreservesRoutineJobPurposeWithoutChangingInteractiveAudits(t *testing.T) {
	reg := newTestRoutingRegistry(t, false)
	journal := &routingFakeJournal{hint: RoleRoutingHint{RoleKey: "archivist", StickyProviderID: "balanced-sticky"}}
	gw := New(&routingFakeProviders{reg: reg}, journal, journal, journal)
	req := baseGatewayReq("", "organize")
	req.Policy = worker.Job{}
	for _, pin := range []string{"reason-pro", ""} {
		if _, err := reg.SaveRoutingPolicy(ai.RoutingPolicy{BackgroundProvider: pin, PreferLocalBackground: true}); err != nil {
			t.Fatal(err)
		}
		want := pin
		if want == "" {
			want = "local-free"
		}
		if paid, err := gw.Call(t.Context(), req); err != nil || paid.Provider != want {
			t.Fatal(paid, err)
		}
	}
	req.Policy = nil
	if paid, err := gw.Call(t.Context(), req); err != nil || paid.Provider != "balanced-default" {
		t.Fatal(paid, err)
	}
}

func TestToolSupportFollowsSearchAndRoleRouting(t *testing.T) {
	reg := newTestRoutingRegistry(t, false)
	reg.Codex = &ai.Codex{}
	reg.Config.Providers = []ai.Provider{{ID: "subscription", Protocol: "codex"}}
	journal := &routingFakeJournal{}
	gateway := New(reg, nil, nil, journal)
	owner := memory.NewID()
	if !gateway.SupportsTools(t.Context(), owner, "secretary", "balanced-default", true) {
		t.Fatal("explicit HTTP provider should support tools")
	}
	if gateway.SupportsTools(t.Context(), owner, "secretary", "auto", true) {
		t.Fatal("only Codex supports search in this pool")
	}
	journal.hint = RoleRoutingHint{RoleKey: "secretary", PreferredProvider: "subscription"}
	if gateway.SupportsTools(t.Context(), owner, "secretary", "balanced-default", true) {
		t.Fatal("role override selects Codex")
	}
}

func TestJEVLocalRoutePreservesAgentBindingAndOtherReaderRouting(t *testing.T) {
	reg := newTestRoutingRegistry(t, false)
	reg.Config.JEVShadowProvider = "jev-local"
	reg.Config.Providers = []ai.Provider{{ID: "jev-local", Model: "adapter", Local: true, CostMode: "free", Protocol: "openai"}}
	journal := &routingFakeJournal{hint: RoleRoutingHint{RoleKey: "archivist", PreferredProvider: "balanced-sticky"}}
	gw := New(reg, journal, journal, journal)
	req := baseGatewayReq("balanced-default", "secretary")
	if _, err := reg.SaveOpenRouterConfig(ai.OpenRouterConfig{APIKey: "shared"}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ stage, instructions, want string }{
		{JEVShadowStage, "jev-sieve", "jev-local"},
		{JEVCanaryStage, "jev-sieve", "jev-local"},
		{"reader:jev", "jev-sieve", "openrouter-decision"},
		{"reader:plan", "jev-sieve", "balanced-sticky"},
		{"reader:jev", "memory-reader", "balanced-sticky"},
	} {
		req.Stage, req.Instructions = tc.stage, prompts.Must(tc.instructions)
		p, err := gw.resolveProvider(t.Context(), &req)
		if err != nil || p.ID != tc.want || req.ProviderID != "balanced-default" || req.Routing.ProviderID != tc.want {
			t.Fatal(tc, p.ID, req.Routing, err)
		}
	}
	off := false
	if _, err := reg.SaveDecisionSettings(ai.DecisionSettings{Enabled: &off}, false); err != nil {
		t.Fatal(err)
	}
	req.Instructions = prompts.Must("jev-sieve")
	for _, stage := range []string{JEVShadowStage, JEVCanaryStage, "reader:jev"} {
		req.Stage = stage
		p, err := gw.resolveProvider(t.Context(), &req)
		want := "jev-local"
		if stage == "reader:jev" {
			want = "balanced-sticky"
		}
		if err != nil || p.ID != want || req.ProviderID != "balanced-default" || req.Routing.ProviderID != want {
			t.Fatal(p.ID, req.Routing, err)
		}
	}
}
