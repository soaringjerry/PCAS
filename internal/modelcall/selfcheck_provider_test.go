package modelcall

import (
	"testing"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/prompts"
)

func TestHasIndependentAuditor(t *testing.T) {
	draft := ai.Provider{ID: "gpt-primary", Protocol: "openai", Model: "gpt-5"}
	gemini := ai.Provider{ID: "gemini-fast", Protocol: "openai", Model: "google/gemini-2.5-flash", Tier: "fast"}
	sameVendor := ai.Provider{ID: "gpt-fast", Protocol: "openai", Model: "gpt-mini", Tier: "fast"}
	local := ai.Provider{ID: "lan", Protocol: "openai", BaseURL: "http://model.lan/v1"}
	disabled := gemini
	disabled.Disabled = true
	for _, tc := range []struct {
		name        string
		other       ai.Provider
		pin         string
		vault, want bool
	}{
		{"only draft", ai.Provider{}, "", false, false},
		{"another vendor", gemini, "", false, true},
		{"same vendor fallback", sameVendor, "", false, false},
		{"same vendor pin", sameVendor, sameVendor.ID, false, true},
		{"missing pin", sameVendor, "missing", false, false},
		{"disabled pin", disabled, disabled.ID, false, false},
		{"remote pin with vault", gemini, gemini.ID, true, false},
		{"LAN with vault", local, "", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reg := &ai.Registry{Config: ai.Configuration{Extraction: draft.ID, Providers: []ai.Provider{draft}}}
			if tc.other.ID != "" {
				reg.Config.Providers = append(reg.Config.Providers, tc.other)
			}
			j := &routingFakeJournal{hint: RoleRoutingHint{PreferredProvider: tc.pin, SameExecutionProviderID: draft.ID}}
			g := New(reg, j, j, j)
			owner := memory.NewID()
			for _, primary := range []string{draft.ID, ""} {
				if got := g.HasIndependentAuditor(t.Context(), owner, primary, tc.vault); got != tc.want {
					t.Errorf("primary %q: got %t, want %t", primary, got, tc.want)
				}
			}
		})
	}
}

func TestSelfcheckReusesAvailableDraftProviderOnlyForSharedPrefixes(t *testing.T) {
	reg := newTestRoutingRegistry(t, true)
	reg.Config.Providers = append(reg.Config.Providers, ai.Provider{ID: "disabled", Protocol: "openai", Disabled: true})
	for _, tc := range []struct {
		stage, draft, pin string
		prefix            int
		want              string
		sticky            bool
	}{
		{"selfcheck", "balanced-sticky", "", 5, "balanced-sticky", true},
		{"selfcheck:review", "balanced-sticky", "", 5, "balanced-sticky", true},
		{"selfcheck", "balanced-sticky", "reason-pro", 5, "reason-pro", false},
		{"selfcheck", "balanced-sticky", "", 0, "local-free", false},
		{"selfcheck", "disabled", "", 5, "local-free", false},
		{"selfcheck", "missing", "", 5, "local-free", false},
		{"audit", "balanced-sticky", "", 5, "local-free", false},
	} {
		j := &routingFakeJournal{hint: RoleRoutingHint{RoleKey: "auditor", SameExecutionProviderID: tc.draft, PreferredProvider: tc.pin}}
		g := New(&routingFakeProviders{reg: reg}, j, j, j)
		req := baseGatewayReq("balanced-default", "secretary")
		req.Stage, req.CachePrefixBytes = tc.stage, tc.prefix
		paid, err := g.Call(t.Context(), req)
		route := j.preparedReq.Routing
		if err != nil || paid.Provider != tc.want || route == nil || route.RoleKey != "auditor" || !route.AutoRouted || route.ProviderID != tc.want || route.StickyUsed != tc.sticky || j.preparedReq.ProviderID != req.ProviderID {
			t.Errorf("%+v: route=%+v paid=%+v err=%v", tc, route, paid, err)
		}
	}
}

func TestGatewaySharesPromptCacheKeyWithSelfcheck(t *testing.T) {
	for _, role := range []string{"secretary", "deputy"} {
		t.Run(role, func(t *testing.T) {
			req := generationRequest()
			req.Function = role
			req.Instructions = prompts.Must(role)
			want := ai.PromptCacheKey(string(req.OwnerID), req.Instructions.Text())
			for _, stage := range []string{"answer", "selfcheck"} {
				req.Stage = stage
				if stage == "selfcheck" {
					req.Instructions = prompts.SharedPrefix(role+"-selfcheck", role)
					req.ModelInput += " extra context"
				}
				f := &generationFixture{provider: ai.Provider{ID: "default", Protocol: "openai"}}
				if _, err := New(f, f, f, f).Call(t.Context(), req); err != nil {
					t.Fatal(err)
				}
				if want == "" || f.mode.CacheKey != want {
					t.Errorf("%s cache key %q, want %q", stage, f.mode.CacheKey, want)
				}
			}
		})
	}
}

func TestAuditorCheckRoutesIndependentlyOfAnswerBinding(t *testing.T) {
	reg := newTestRoutingRegistry(t, false)
	for _, p := range []ai.PoolProvider{
		{ID: "gpt-fast", Name: "Fast GPT", Protocol: "openai", Model: "gpt-mini", Tier: "fast", BaseURL: "https://one.example/v1", APIKey: "test", Enabled: true, CostMode: "paid", InputPrice: 1, OutputPrice: 2},
		{ID: "claude-fast", Name: "Fast Claude", Protocol: "openai", Model: "claude-haiku", Tier: "fast", BaseURL: "https://two.example/v1", APIKey: "test", Enabled: true, CostMode: "paid", InputPrice: 2, OutputPrice: 3},
	} {
		if _, err := reg.SavePoolProvider(p); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		draft, pin, tier, want string
		vault                  bool
	}{
		{"", "", "", "gpt-fast", false},
		{"balanced-sticky", "", "", "claude-fast", false},
		{"balanced-sticky", "balanced-sticky", "", "balanced-sticky", false},
		{"balanced-default", "", "reasoning", "reason-pro", false},
		{"balanced-default", "gpt-fast", "", "local-free", true},
	} {
		j := &routingFakeJournal{hint: RoleRoutingHint{SameExecutionProviderID: tc.draft, PreferredProvider: tc.pin, PreferredTier: tc.tier}}
		g := New(&routingFakeProviders{reg: reg}, j, j, j)
		req := baseGatewayReq("balanced-default", "secretary")
		req.Stage, req.RequireLocal = "auditor_check", tc.vault
		paid, err := g.Call(t.Context(), req)
		route := j.preparedReq.Routing
		if err != nil || paid.Provider != tc.want || route == nil || route.RoleKey != "auditor" || j.preparedReq.ProviderID != req.ProviderID {
			t.Errorf("%+v: route=%+v paid=%+v err=%v", tc, route, paid, err)
		}
	}
}
