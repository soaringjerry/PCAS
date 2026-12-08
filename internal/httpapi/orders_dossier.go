package httpapi

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace/dossier"
	"github.com/soaringjerry/PCAS/internal/workspace/orders"
)

type ordersAndDossierStore interface {
	OrdersData(context.Context, memory.Scope, int) (orders.RawData, error)
	ShopsData(context.Context, memory.Scope) (orders.RawShopsData, error)
	ItemDossierData(context.Context, memory.Scope, string) (dossier.RawDossierData, *time.Location, error)
}

func (s *Server) ordersAndDossierRoutes(mux *http.ServeMux) {
	store, ok := s.options.Workspace.(ordersAndDossierStore)
	if !ok {
		return
	}

	mux.HandleFunc("GET /v1/workspace/orders", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		if !scope.IsOwner {
			s.fail(w, memory.ErrForbidden)
			return
		}
		limit := 30
		if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
			n, err := strconv.Atoi(rawLimit)
			if err != nil || n < 1 || n > 100 {
				s.fail(w, memory.ErrInvalid)
				return
			}
			limit = n
		}
		filter := orders.Filter{
			Status:  strings.TrimSpace(r.URL.Query().Get("status")),
			ShopID:  strings.TrimSpace(r.URL.Query().Get("shopId")),
			RoleKey: strings.TrimSpace(r.URL.Query().Get("role")),
			Limit:   limit,
		}
		raw, err := store.OrdersData(r.Context(), scope, limit)
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, orders.BuildOrders(raw, filter))
	}))

	mux.HandleFunc("GET /v1/workspace/shops", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		if !scope.IsOwner {
			s.fail(w, memory.ErrForbidden)
			return
		}
		raw, err := store.ShopsData(r.Context(), scope)
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, orders.BuildShops(raw))
	}))

	mux.HandleFunc("GET /v1/workspace/items/{id}/dossier", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		if !scope.IsOwner {
			s.fail(w, memory.ErrForbidden)
			return
		}
		itemID := strings.TrimSpace(r.PathValue("id"))
		if !memory.ID(itemID).Valid() {
			s.fail(w, memory.ErrInvalid)
			return
		}
		raw, loc, err := store.ItemDossierData(r.Context(), scope, itemID)
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, dossier.BuildDossier(raw, loc, time.Now()))
	}))
}
