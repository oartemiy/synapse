package gitlab

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	db "github.com/oartemiy/synapse/internal/database/sqlc"
)

func TestEffectiveMembership(t *testing.T) {
	ctx := context.Background()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("PRIVATE-TOKEN") != "test" {
			t.Error("missing authorization")
		}
		switch r.URL.Path {
		case "/api/v4/projects/1/members/all":
			_, _ = fmt.Fprint(w, `[{"id":2,"access_level":40},{"id":3,"access_level":30}]`)
		case "/api/v4/projects/2/members/all":
			http.Redirect(w, r, "/unexpected", http.StatusFound)
		default:
			t.Error("unexpected request")
		}
	}))
	defer server.Close()
	s := Service{scope: db.NextRepositoryParams{Instance: server.URL}, token: "test",
		http: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	for _, v := range []struct {
		role int32
		ok   bool
	}{{30, true}, {20, false}, {0, false}} {
		if (s.verify(ctx, "/projects/1", map[int64]int32{3: v.role}, 2, true) == nil) != v.ok {
			t.Errorf("unexpected access for %d", v.role)
		}
	}
	if s.verify(ctx, "/projects/2", nil, 2, true) == nil {
		t.Fatal("accepted redirected API response")
	}
}

func TestSignedHook(t *testing.T) {
	s := Service{key: "demo"}
	body := []byte("payload")
	for _, age := range []time.Duration{0, 10 * time.Minute} {
		stamp := strconv.FormatInt(time.Now().Add(-age).Unix(), 10)
		h := http.Header{}
		h.Set("Webhook-Id", "one")
		h.Set("Webhook-Timestamp", stamp)
		h.Set("Webhook-Signature", "v1,"+base64.StdEncoding.EncodeToString(mac(mac([]byte(s.key), []byte("a")), []byte("one."+stamp+".payload"))))
		if s.authentic("a", h, body) != (age == 0) || s.authentic("b", h, body) || s.authentic("a", h, []byte("changed")) {
			t.Fatal("hook acceptance mismatch")
		}
	}
}
