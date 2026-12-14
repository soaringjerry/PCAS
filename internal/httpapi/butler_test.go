package httpapi

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/soaringjerry/PCAS/internal/connectors"
	"github.com/soaringjerry/PCAS/internal/memory"
)

func TestButlerRoutesRequireOwnerAndSenderConsentCookie(t *testing.T) {
	auth := &scopedAuth{memory.Scope{OwnerID: memory.NewID(), PrincipalID: "test"}}
	sender := connectors.NewGoogleSenderManager(filepath.Join(t.TempDir(), "sender.json"))
	h := New(nil, nil, auth, nil, slog.Default(), Options{GoogleSender: sender, PublicURL: "https://example.org"})
	request := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer test")
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if strings.Contains(w.Body.String(), "private-secret") {
			t.Fatal("leaked credential")
		}
		return w
	}
	for _, path := range []string{senderBase + "/status", butlerBase} {
		if w := request("GET", path, ""); w.Code != 403 {
			t.Fatal(path, w.Code)
		}
	}
	auth.scope.IsOwner = true
	if w := request("PUT", senderBase+"/config", `{"clientId":"id","clientSecret":"private-secret"}`); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	w := request("POST", senderBase+"/auth-url", "")
	if w.Code != http.StatusOK || len(w.Result().Cookies()) != 1 {
		t.Fatal(w.Code, w.Body)
	}
	cookie := w.Result().Cookies()[0]
	if !cookie.HttpOnly || !cookie.Secure || cookie.Path != senderCallback {
		t.Fatal("missing cookie binding")
	}
	if w = request("GET", senderCallback+"?state="+cookie.Value+"&code=test", ""); w.Code != 403 {
		t.Fatal(w.Code)
	}
}
