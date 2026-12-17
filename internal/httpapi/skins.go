package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace/skins"
)

type skinSettingsStore interface {
	ActiveSkinSelection(context.Context, memory.Scope) (string, map[string]string, error)
	SaveSkinSelection(context.Context, memory.Scope, string, map[string]string) error
}

type skinSelection struct {
	SkinID         string            `json:"skinId"`
	WorldlineSkins map[string]string `json:"worldlineSkins"`
}

func (s *Server) activeSkin(ctx context.Context, scope memory.Scope) (skins.SkinPack, map[string]string, error) {
	store, ok := s.options.Workspace.(skinSettingsStore)
	if !ok {
		return skins.Default(), map[string]string{}, nil
	}
	id, keys, err := store.ActiveSkinSelection(ctx, scope)
	if errors.Is(err, memory.ErrNotFound) || (err == nil && id == "") {
		return skins.Default(), map[string]string{}, nil
	}
	if err != nil {
		return skins.SkinPack{}, nil, err
	}
	pack, found := s.skins.Get(id)
	if !found || keys == nil {
		keys = map[string]string{}
	}
	return pack, keys, nil
}

func (s *Server) skinRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/workspace/skins", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		if !scope.IsOwner {
			s.fail(w, memory.ErrForbidden)
			return
		}
		pack, keys, err := s.activeSkin(r.Context(), scope)
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"skins": s.skins.List(), "skinId": pack.ID, "worldlineSkins": keys})
	}))
	mux.HandleFunc("PUT /v1/workspace/skins/active", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		if !scope.IsOwner {
			s.fail(w, memory.ErrForbidden)
			return
		}
		var in skinSelection
		if !decode(w, r, &in) {
			return
		}
		pack, ok := s.skins.Get(in.SkinID)
		if !ok {
			s.fail(w, memory.ErrInvalid)
			return
		}
		if in.WorldlineSkins == nil {
			in.WorldlineSkins = map[string]string{}
		}
		for id, key := range in.WorldlineSkins {
			if _, ok := pack.LookupWorldline(key); !ok || !memory.ID(id).Valid() {
				s.fail(w, memory.ErrInvalid)
				return
			}
		}
		store, ok := s.options.Workspace.(skinSettingsStore)
		if !ok {
			s.fail(w, memory.ErrUnavailable)
			return
		}
		if err := store.SaveSkinSelection(r.Context(), scope, pack.ID, in.WorldlineSkins); err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, in)
	}))
	mux.HandleFunc("GET /v1/workspace/skins/{id}/assets/{file}", s.authorize(func(w http.ResponseWriter, r *http.Request, scope memory.Scope) {
		if !scope.IsOwner {
			s.fail(w, memory.ErrForbidden)
			return
		}
		data, kind, ok := s.skins.ReadAsset(r.PathValue("id"), r.PathValue("file"))
		if !ok || http.DetectContentType(data) != kind {
			s.fail(w, memory.ErrNotFound)
			return
		}
		w.Header().Set("Content-Type", kind)
		w.Header().Set("Cache-Control", "public, max-age=3600")
		w.Write(data)
	}))
}

// ServeMux otherwise redirects unescaped dot segments before route validation.
func guardSkinPaths(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/v1/workspace/skins/") && (strings.Contains(r.URL.Path, "..") || strings.Contains(r.URL.Path, "/./") || strings.Contains(r.URL.Path, "//")) {
			http.NotFound(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}
