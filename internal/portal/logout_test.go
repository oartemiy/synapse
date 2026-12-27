package portal

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/oartemiy/synapse/internal/config"
	"github.com/oartemiy/synapse/internal/gitlab"
)

func TestLogoutStages(t *testing.T) {
	p := handler{cfg: config.Config{OverleafURL: "https://o.example", GitLabURL: "https://g.example"}, gitlab: &gitlab.Service{}, secure: true}
	start := httptest.NewRecorder()
	p.startLogout(start, "logout", 300)
	first := start.Result().Cookies()[0]
	if !first.Secure || !first.HttpOnly || first.MaxAge != 300 || first.SameSite != http.SameSiteLaxMode {
		t.Fatal("ticket attributes")
	}
	visit := func(c *http.Cookie, next http.HandlerFunc, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequestWithContext(t.Context(), "GET", "/", http.NoBody)
		r.AddCookie(c)
		w := httptest.NewRecorder()
		next(w, r)
		if w.Code != want {
			t.Fatalf("status %d", w.Code)
		}
		return w
	}
	visit(first, p.finishGitLabLogout, 303)
	a := visit(first, p.continueLogout, 200)
	if !strings.Contains(a.Body.String(), p.cfg.OverleafURL+"/auth/synapse/end") || !strings.Contains(a.Header().Get("Content-Security-Policy"), "form-action "+p.cfg.OverleafURL) {
		t.Fatal("wrong Overleaf origin")
	}
	visit(first, p.continueLogout, 303)
	second := a.Result().Cookies()[1]
	b := visit(second, p.finishGitLabLogout, 200)
	if !strings.Contains(b.Body.String(), p.cfg.GitLabURL+"/-/synapse-logout") {
		t.Fatal("wrong GitLab origin")
	}
	visit(second, p.finishGitLabLogout, 303)
}
