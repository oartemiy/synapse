package portal_test

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/oartemiy/synapse/internal/database"
	"github.com/oartemiy/synapse/internal/gitlab"
)

func TestGitLabDeliveryAndQueue(t *testing.T) {
	ctx := t.Context()
	pool := isolatedTestPool(t)
	if err := database.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SYNAPSE_GITLAB_NAMESPACE_ID", "17")
	t.Setenv("SYNAPSE_GITLAB_OPERATOR_ID", "1")
	t.Setenv("SYNAPSE_GITLAB_TOKEN", strings.Repeat("a", 32))
	key := strings.Repeat("b", 32)
	t.Setenv("SYNAPSE_GITLAB_HOOK_KEY", key)
	gl, err := gitlab.New(pool, "https://git.example.org", "https://portal.example.org")
	if err != nil {
		t.Fatal(err)
	}
	var owner, id, binding string
	if err = pool.QueryRow(ctx, `WITH u AS (INSERT INTO users(username,password_hash) VALUES('owner','x') RETURNING id)
 INSERT INTO projects(name,owner_id) SELECT 'test',id FROM u RETURNING replace(owner_id::text,'-',''),replace(id::text,'-','')`).Scan(&owner, &id); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err = gl.Request(ctx, id, owner); err != nil {
			t.Fatal(err)
		}
	}
	if err = pool.QueryRow(ctx, "UPDATE gitlab_repositories SET remote_id=123 RETURNING replace(binding::text,'-','')").Scan(&binding); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `INSERT INTO users(username,password_hash) VALUES ('reader','x');
 INSERT INTO project_memberships SELECT p.id,u.id,'viewer' FROM projects p,users u WHERE u.username='reader';
 UPDATE project_memberships SET role='editor';
 DELETE FROM project_memberships`); err != nil {
		t.Fatal(err)
	}
	st, err := gl.Status(ctx, id, true)
	if err != nil || st.Ready || st.Revoking != "reader" {
		t.Fatalf("pending revoke: %+v %v", st, err)
	}
	sign := func(secret []byte, data string) []byte {
		h := hmac.New(sha256.New, secret)
		h.Write([]byte(data))
		return h.Sum(nil)
	}
	send := func(project int, secret string, want int) {
		body := fmt.Sprintf(`{"object_kind":"push","project_id":%d,"user_id":43,"ref":"refs/heads/test","commits":[]}`, project)
		req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/", strings.NewReader(body))
		req.SetPathValue("binding", binding)
		stamp := strconv.FormatInt(time.Now().Unix(), 10)
		req.Header.Set("Webhook-Id", "message")
		req.Header.Set("Webhook-Timestamp", stamp)
		req.Header.Set("X-Gitlab-Event", "Push Hook")
		req.Header.Set("Webhook-Signature", "v1,"+base64.StdEncoding.EncodeToString(sign(sign([]byte(secret), binding), "message."+stamp+"."+body)))
		rec := httptest.NewRecorder()
		gl.Push(rec, req)
		if rec.Code != want {
			t.Fatalf("delivery got %d want %d", rec.Code, want)
		}
	}
	send(123, "wrong", 403)
	send(124, key, 404)
	send(123, key, 204)
	send(123, key, 204)
	var count int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM project_events WHERE kind='gitlab.push' AND actor_id IS NULL AND gitlab_actor=43").Scan(&count); err != nil || count != 1 {
		t.Fatalf("delivery count %d %v", count, err)
	}
}
