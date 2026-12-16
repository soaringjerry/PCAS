package modelcall

import (
	"testing"

	"github.com/soaringjerry/PCAS/internal/ai"
)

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
