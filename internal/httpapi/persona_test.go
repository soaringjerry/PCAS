package httpapi

import (
	"context"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace"
	"github.com/soaringjerry/PCAS/internal/workspace/persona"
)

type personaAPI struct {
	workspace.API
	err   error
	calls int
}

func (p *personaAPI) GetPersona(context.Context, memory.Scope) (persona.PersonaView, error) {
	p.calls++
	return persona.PersonaView{Ready: true}, nil
}
func (p *personaAPI) RefreshPersona(context.Context, memory.Scope) (persona.PersonaView, error) {
	p.calls++
	return persona.PersonaView{Model: "updated"}, p.err
}

func TestPersonaRoutesRequireOwnerAndReportRefreshLimits(t *testing.T) {
	auth := &scopedAuth{memory.Scope{OwnerID: memory.NewID(), PrincipalID: "test"}}
	api := &personaAPI{}
	h := New(nil, nil, auth, nil, slog.Default(), Options{Workspace: api})
	request := func(method string, want int, body string) {
		t.Helper()
		path := "/v1/workspace/persona"
		if method == "POST" {
			path += "/refresh"
		}
		r := httptest.NewRequest(method, path, nil)
		r.Header.Set("Authorization", "Bearer test")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want || !strings.Contains(w.Body.String(), body) {
			t.Fatal(w.Code, w.Body)
		}
	}
	request("GET", 403, "")
	request("POST", 403, "")
	if api.calls != 0 {
		t.Fatal("unauthorized read")
	}
	auth.scope.IsOwner = true
	request("GET", 200, `"ready":true`)
	request("POST", 200, "updated")
	for err, status := range map[error]int{persona.ErrPersonaAIUnavailable: 503, persona.ErrPersonaRunInFlight: 409, persona.ErrPersonaRateLimited: 429} {
		api.err = err
		request("POST", status, "error")
	}
}
