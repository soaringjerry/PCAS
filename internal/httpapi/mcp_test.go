package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/soaringjerry/PCAS/internal/mcp"
	"github.com/soaringjerry/PCAS/internal/memory"
)

type keyFixture struct{ MCPStore }

func (keyFixture) ListMCPKeys(context.Context, memory.Scope) ([]mcp.Key, error) {
	return []mcp.Key{}, nil
}
func (keyFixture) AuthenticateMCPKey(context.Context, string) (mcp.Key, error) {
	return mcp.Key{OwnerID: memory.NewID()}, nil
}
func TestMCPRoutesSeparateOwnerAndKeyAuthentication(t *testing.T) {
	for _, owner := range []bool{true, false} {
		scope := memory.Scope{OwnerID: memory.NewID(), IsOwner: owner, PrincipalID: "test"}
		s := Server{auth: staticAuth{scope}, options: Options{MCP: keyFixture{}}}
		mux := http.NewServeMux()
		s.mcpRoutes(mux)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", "/v1/workspace/mcp-keys", nil))
		if (owner && w.Code != 200) || (!owner && w.Code != 403) {
			t.Fatal(w.Code)
		}
		s.auth = nil
		r := httptest.NewRequest("POST", "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
		r.RemoteAddr = "127.0.0.1:1234"
		r.Header.Set("Authorization", "Bearer "+mcp.Prefix+"fixture")
		w = httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != 200 || !strings.Contains(w.Body.String(), "result") {
			t.Fatal(w.Code)
		}
	}
}
