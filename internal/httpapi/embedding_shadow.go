package httpapi

import (
	"net/http"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/retrieval"
)

func (s *Server) embeddingShadowRoutes(mux *http.ServeMux) {
	const path = "/v1/models/embeddings/shadow"
	for _, route := range []string{"GET " + path, "POST " + path + "/start", "POST " + path + "/cutover"} {
		mux.HandleFunc(route, s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
			if !scope.IsOwner {
				s.fail(w, memory.ErrForbidden)
				return
			}
			service := retrieval.ShadowService{Store: s.options.EmbeddingShadow, Models: s.options.Models, Gateway: s.options.Gateway}
			if service.Store == nil {
				s.fail(w, memory.ErrUnavailable)
				return
			}
			ctx := r.Context()
			status := http.StatusOK
			switch route {
			case "POST " + path + "/start":
				var input struct {
					ProviderID string `json:"providerId"`
				}
				if r.ContentLength != 0 && !decode(w, r, &input) {
					return
				}
				if err := service.Start(ctx, scope, input.ProviderID); err != nil {
					s.fail(w, err)
					return
				}
				status = http.StatusAccepted
			case "POST " + path + "/cutover":
				var input struct {
					Target string `json:"target"`
				}
				if !decode(w, r, &input) {
					return
				}
				if err := service.Cutover(ctx, scope, input.Target); err != nil {
					s.fail(w, err)
					return
				}
			}
			result, err := service.Store.EmbeddingStatus(ctx, scope)
			if err != nil {
				s.fail(w, err)
				return
			}
			writeJSON(w, status, result)
		}))
	}
}
