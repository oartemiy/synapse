package gitlab

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oartemiy/synapse/internal/database"
	db "github.com/oartemiy/synapse/internal/database/sqlc"
)

func mac(key, data []byte) []byte {
	h := hmac.New(sha256.New, key)
	h.Write(data)
	return h.Sum(nil)
}

func (s *Service) signingToken(binding string) string {
	return "whsec_" + base64.StdEncoding.EncodeToString(mac([]byte(s.key), []byte(binding)))
}

var messageID = regexp.MustCompile("^[A-Za-z0-9_-]{1,128}$")

func (s *Service) authentic(binding string, h http.Header, body []byte) bool {
	id, stamp := h.Get("Webhook-Id"), h.Get("Webhook-Timestamp")
	ts, err := strconv.ParseInt(stamp, 10, 64)
	if err != nil || !messageID.MatchString(id) || time.Since(time.Unix(ts, 0)).Abs() > 5*time.Minute {
		return false
	}
	key := mac([]byte(s.key), []byte(binding))
	expected := mac(key, append([]byte(id+"."+stamp+"."), body...))
	for _, sig := range strings.Fields(h.Get("Webhook-Signature")) {
		if v, ok := strings.CutPrefix(sig, "v1,"); ok {
			raw, err := base64.StdEncoding.DecodeString(v)
			if err == nil && hmac.Equal(expected, raw) {
				return true
			}
		}
	}
	return false
}

func textValue(v string) pgtype.Text { return pgtype.Text{String: v, Valid: true} }
func (s *Service) Push(w http.ResponseWriter, r *http.Request) {
	binding := r.PathValue("binding")
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 2<<20))
	if err != nil {
		w.WriteHeader(413)
		return
	}
	if !database.ParseID(binding).Valid || !s.authentic(binding, r.Header, b) {
		w.WriteHeader(403)
		return
	}
	var event struct {
		Kind               string `json:"object_kind"`
		User               int64  `json:"user_id"`
		Project            int64  `json:"project_id"`
		Ref, Before, After string
	}
	if json.Unmarshal(b, &event) != nil || event.Kind != "push" || r.Header.Get("X-Gitlab-Event") != "Push Hook" || event.User <= 0 || event.Project <= 0 || !strings.HasPrefix(event.Ref, "refs/heads/") || len(event.Ref) > 1024 || strings.ContainsRune(event.Ref, 0) {
		w.WriteHeader(400)
		return
	}
	label := event.Ref
	if event.After == strings.Repeat("0", 40) {
		label += " (deleted)"
	} else if event.Before == strings.Repeat("0", 40) {
		label += " (created)"
	}
	arg := db.RecordPushParams{Binding: database.ParseID(binding), RemoteID: int8Value(event.Project), GitlabActor: int8Value(event.User), GitlabRef: textValue(label), Delivery: textValue(r.Header.Get("Webhook-Id")), Instance: s.scope.Instance, Issuer: s.scope.Issuer}
	n, err := s.q.RecordPush(r.Context(), arg)
	if err == nil && n == 0 {
		var known bool
		known, err = s.q.KnownDelivery(r.Context(), db.KnownDeliveryParams{Binding: arg.Binding, GitlabID: arg.RemoteID, Delivery: arg.Delivery, Instance: arg.Instance, Issuer: arg.Issuer})
		if err == nil && !known {
			w.WriteHeader(404)
			return
		}
	}
	if err != nil {
		w.WriteHeader(503)
		return
	}
	w.WriteHeader(204)
}
