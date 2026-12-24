package httpapi

import (
	"context"
	"net/http"
	"os"

	"github.com/soaringjerry/PCAS/internal/mcp"
	"github.com/soaringjerry/PCAS/internal/memory"
)

type MCPStore interface {
	mcp.Store
	CreateMCPKey(context.Context, memory.Scope, mcp.KeyInput) (mcp.Key, string, error)
	ListMCPKeys(context.Context, memory.Scope) ([]mcp.Key, error)
	RevokeMCPKey(context.Context, memory.Scope, string) error
}

func (s *Server) mcpRoutes(mux *http.ServeMux) {
	store := s.options.MCP
	if store == nil {
		return
	}
	server := mcp.Server{Store: store}
	mux.Handle("POST /mcp", server.HTTP(os.Getenv("PCAS_MCP_ALLOW_NON_LOOPBACK") == "1"))
	manage := s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		if !scope.IsOwner {
			s.fail(w, memory.ErrForbidden)
			return
		}
		switch r.Method {
		case "GET", "HEAD":
			keys, err := store.ListMCPKeys(r.Context(), scope)
			if err != nil {
				s.fail(w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"keys": keys})
		case "POST":
			var in mcp.KeyInput
			if !decode(w, r, &in) {
				return
			}
			key, token, err := store.CreateMCPKey(r.Context(), scope, in)
			if err != nil {
				s.fail(w, err)
				return
			}
			writeJSON(w, http.StatusCreated, map[string]any{"key": key, "token": token})
		case "DELETE":
			if err := store.RevokeMCPKey(r.Context(), scope, r.PathValue("id")); err != nil {
				s.fail(w, err)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		}
	})
	mux.HandleFunc("GET /v1/workspace/mcp-keys", manage)
	mux.HandleFunc("POST /v1/workspace/mcp-keys", manage)
	mux.HandleFunc("DELETE /v1/workspace/mcp-keys/{id}", manage)
}
