package httpapi

import (
	"net/http"
	"strconv"

	"github.com/soaringjerry/PCAS/internal/memory"
	v "github.com/soaringjerry/PCAS/internal/workspace/versioning"
)

func (s *Server) versionRoutes(mux *http.ServeMux) {
	api, ok := s.options.Workspace.(v.API)
	if !ok {
		return
	}
	type handler func(http.ResponseWriter, *http.Request, memory.Scope, v.ObjectKind, string)
	register := func(pattern string, h handler) {
		mux.HandleFunc(pattern, s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
			if !scope.IsOwner {
				s.fail(w, memory.ErrForbidden)
				return
			}
			k, id := v.ObjectKind(r.PathValue("kind")), r.PathValue("id")
			if k == "" && id == "" {
				k, id = v.ObjectKind(r.URL.Query().Get("kind")), r.URL.Query().Get("id")
			}
			if (k == v.GlobalHandover || k == v.SelfState) && id == "self" {
				id = string(scope.OwnerID)
			}
			if k != "" && !k.Valid() || id != "" && !memory.ID(id).Valid() || (k == v.GlobalHandover || k == v.SelfState) && id != "" && id != string(scope.OwnerID) {
				s.fail(w, memory.ErrInvalid)
				return
			}
			h(w, r, scope, k, id)
		}))
	}
	result := func(w http.ResponseWriter, value any, err error) {
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, value)
	}
	const path = "/v1/workspace/versions/{kind}/{id}"
	register("GET "+path, func(w http.ResponseWriter, r *http.Request, scope memory.Scope, k v.ObjectKind, id string) {
		limit := 50
		if r.URL.Query().Has("limit") {
			n, err := strconv.Atoi(r.URL.Query().Get("limit"))
			if err != nil || n < 1 || n > 500 {
				s.fail(w, memory.ErrInvalid)
				return
			}
			limit = n
		}
		entries, err := api.ListVersions(r.Context(), scope, k, id, limit)
		result(w, map[string]any{"items": entries}, err)
	})
	register("GET "+path+"/diff", func(w http.ResponseWriter, r *http.Request, scope memory.Scope, k v.ObjectKind, id string) {
		a, errA := strconv.Atoi(r.URL.Query().Get("from"))
		b, errB := strconv.Atoi(r.URL.Query().Get("to"))
		if errA != nil || errB != nil || a < 1 || b < 1 {
			s.fail(w, memory.ErrInvalid)
			return
		}
		changes, err := api.CompareVersions(r.Context(), scope, k, id, a, b)
		result(w, map[string]any{"fromVersion": a, "toVersion": b, "changes": changes}, err)
	})
	register("POST "+path+"/restore", func(w http.ResponseWriter, r *http.Request, scope memory.Scope, k v.ObjectKind, id string) {
		var in struct {
			Version int    `json:"version"`
			Reason  string `json:"reason"`
		}
		if !decode(w, r, &in) {
			return
		}
		if in.Version < 1 {
			s.fail(w, memory.ErrInvalid)
			return
		}
		entry, err := api.RestoreVersion(r.Context(), scope, k, id, in.Version, in.Reason)
		result(w, entry, err)
	})
	register("GET /v1/workspace/conflicts", func(w http.ResponseWriter, r *http.Request, scope memory.Scope, k v.ObjectKind, id string) {
		state := r.URL.Query().Get("state")
		if state == "" {
			state = "open"
		}
		items, err := api.ListConflicts(r.Context(), scope, k, id, state)
		result(w, map[string]any{"items": items}, err)
	})
	register("POST /v1/workspace/conflicts/{id}/resolve", func(w http.ResponseWriter, r *http.Request, scope memory.Scope, _ v.ObjectKind, id string) {
		var in struct {
			Choice     string  `json:"choice"`
			CustomText *string `json:"customText"`
		}
		if !decode(w, r, &in) {
			return
		}
		if in.Choice != "current" && in.Choice != "incoming" && in.Choice != "custom" || in.Choice == "custom" && in.CustomText == nil {
			s.fail(w, memory.ErrInvalid)
			return
		}
		text := ""
		if in.CustomText != nil {
			text = *in.CustomText
		}
		c, err := api.ResolveConflict(r.Context(), scope, id, in.Choice, text)
		result(w, c, err)
	})
}
