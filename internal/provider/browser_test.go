package provider

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/oartemiy/synapse/internal/identity"
)

func TestPendingAuthorizationRequiresBrowserBinding(t *testing.T) {
	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/oidc/login", nil)
	token := identity.RandomToken()
	r = WithBrowser(r, token)
	if id := browserID(r.Context()); id != identity.Digest(token) {
		t.Fatal("browser binding must store the token digest")
	}

	r = WithBrowser(r, "")
	store := &storage{} // Missing browser state must be rejected before storage is queried.
	if _, err := store.pending(r.Context(), "request"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("pending returned %v without a browser binding", err)
	}
}
