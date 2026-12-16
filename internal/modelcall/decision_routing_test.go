package modelcall

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/soaringjerry/PCAS/internal/ai"
	"github.com/soaringjerry/PCAS/internal/prompts"
)

type decisionAccounting struct {
	reserved          float64
	recorded, settled *PaidResult
}

func (a *decisionAccounting) Reserve(_ context.Context, _ Request, estimate float64) (Reservation, error) {
	a.reserved = estimate
	return Reservation{ID: "reservation", Cost: estimate}, nil
}
func (a *decisionAccounting) Record(_ context.Context, _ Request, paid *PaidResult) error {
	a.recorded = paid
	return nil
}
func (a *decisionAccounting) Settle(_ context.Context, _ Request, paid *PaidResult) error {
	a.settled = paid
	return nil
}

func TestDecisionReaderUsesNativeSchemaAndSettlesAgainstOriginalAgent(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/alpha/decisions" || r.Header.Get("Authorization") != "Bearer shared" {
			t.Error("unexpected request")
		}
		io.WriteString(w, `{"answers":{"M1":{"choice":"open","probabilities":{"drop":0,"keep":0.02,"open":0.98}}},"usage":{"input_tokens":493,"output_tokens":75,"cost":0.000020706}}`)
	}))
	defer server.Close()
	reg := &ai.Registry{HTTP: server.Client(), SettingsPath: t.TempDir() + "/model-api.json"}
	if err := os.WriteFile(reg.SettingsPath, []byte(`{"openrouter":{"api_key":"shared"},"decision":{"base_url":"`+server.URL+`/api/v1"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	j := &routingFakeJournal{hint: RoleRoutingHint{RoleKey: "archivist", PreferredProvider: "other"}}
	a := &decisionAccounting{}
	gw := New(reg, a, j, j)
	req := baseGatewayReq("original", "secretary")
	req.Stage = "reader:jev"
	req.Instructions = prompts.Must("jev-sieve")
	req.Schema = prompts.MustSchema("jev-sieve")
	req.ModelInput = `{"query":"receipt","candidates":["M1 | receipt"]}`
	req.ModeFallback = true
	got, err := gw.Call(t.Context(), req)
	if err != nil || got.Provider != "openrouter-decision" || got.Model != "typesafe/jev-1.14" || got.InputTokens != 493 || got.OutputTokens != 75 || got.Cost != 0.000020706 || got.CostEstimated {
		t.Fatal(got, err)
	}
	if j.preparedReq.ProviderID != "original" || j.preparedReq.Routing.ProviderID != got.Provider || len(j.preparedReq.Unsupported) != 0 || j.preparedProv.Protocol != ai.DecisionProtocol {
		t.Fatal(j.preparedReq.Routing, j.preparedReq.Unsupported)
	}
	if a.reserved <= 0 || a.recorded != got || a.settled != got || j.savedResult != got {
		t.Fatal("missing reservation, usage, result or settlement")
	}
}

func TestDecisionRejectsUnrelatedSchemaBeforeReservation(t *testing.T) {
	reg := &ai.Registry{SettingsPath: t.TempDir() + "/settings.json"}
	if _, err := reg.SaveOpenRouterConfig(ai.OpenRouterConfig{APIKey: "test"}); err != nil {
		t.Fatal(err)
	}
	j := &routingFakeJournal{}
	accounting := &decisionAccounting{}
	request := baseGatewayReq("original", "secretary")
	request.Stage = "reader:jev"
	request.Instructions = prompts.Must("jev-sieve")
	request.Schema = prompts.MustSchema("use-groups")
	request.ModeFallback = true
	_, err := New(reg, accounting, j, j).Call(t.Context(), request)
	var capability *ai.CapabilityError
	if !errors.As(err, &capability) || capability.Capability != "output_schema" || accounting.reserved != 0 {
		t.Fatal(err, accounting.reserved)
	}
}
