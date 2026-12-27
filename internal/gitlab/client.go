// Package gitlab reconciles a single dedicated namespace with portal membership.
package gitlab

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/oartemiy/synapse/internal/database"
	db "github.com/oartemiy/synapse/internal/database/sqlc"
)

type Service struct {
	q          *db.Queries
	scope      db.NextRepositoryParams
	operator   int64
	token, key string
	http       *http.Client
}

func New(pool *pgxpool.Pool, instance, issuer string) (*Service, error) {
	ns, err := strconv.ParseInt(os.Getenv("SYNAPSE_GITLAB_NAMESPACE_ID"), 10, 64)
	token, key := os.Getenv("SYNAPSE_GITLAB_TOKEN"), os.Getenv("SYNAPSE_GITLAB_HOOK_KEY")
	if err != nil || ns <= 0 || len(token) < 16 || len(key) < 32 {
		return nil, errors.New("missing GitLab namespace or credentials")
	}
	operator, err := strconv.ParseInt(os.Getenv("SYNAPSE_GITLAB_OPERATOR_ID"), 10, 64)
	if err != nil || operator <= 0 {
		return nil, errors.New("missing trusted GitLab group owner ID")
	}
	return &Service{operator: operator, q: db.New(pool), scope: db.NextRepositoryParams{Instance: instance, Issuer: issuer, NamespaceID: ns}, token: token, key: key,
		http: &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

type fields map[string]any
type apiError struct {
	code  int
	retry int
}

func (e *apiError) Error() string { return "GitLab HTTP " + strconv.Itoa(e.code) }
func (s *Service) call(ctx context.Context, method, path string, data fields, out any) error {
	var body io.Reader
	if data != nil {
		b, err := json.Marshal(data)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, s.scope.Instance+"/api/v4"+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("PRIVATE-TOKEN", s.token)
	if data != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := s.http.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		retry, _ := strconv.Atoi(resp.Header.Get("Retry-After"))
		return &apiError{resp.StatusCode, retry}
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(out)
}

type project struct {
	ID                      int64
	Creator                 int64 `json:"creator_id"`
	Namespace               struct{ ID int64 }
	Description, Visibility string
	Path                    string            `json:"path_with_namespace"`
	Shared                  []json.RawMessage `json:"shared_with_groups"`
}

func projectPath(id int64) string    { return "/projects/" + strconv.FormatInt(id, 10) }
func int8Value(id int64) pgtype.Int8 { return pgtype.Int8{Int64: id, Valid: true} }

var errConflict = errors.New("check repository identity, visibility and inherited permissions")
var errMissing = errors.New("account mapping required")
var errUncertain = errors.New("creation unconfirmed: check service account projects")

func (s *Service) valid(p *project) bool {
	return p.ID > 0 && p.Namespace.ID == s.scope.NamespaceID && p.Visibility == "private" && len(p.Shared) == 0
}

func (s *Service) ensureProject(ctx context.Context, r *db.GitlabRepository, creator int64) error {
	var p project
	if r.RemoteID.Valid {
		if err := s.call(ctx, "GET", projectPath(r.RemoteID.Int64), nil, &p); err != nil {
			return err
		}
		if p.ID != r.RemoteID.Int64 || !s.valid(&p) {
			return errConflict
		}
		return nil
	}
	name := "p-" + database.FormatID(r.Binding)
	marker := "synapse:" + name
	if !r.Attempted {
		n, err := s.q.MarkAttempt(ctx, r.ProjectID)
		if err != nil {
			return err
		}
		if n != 1 {
			return errUncertain
		}
		if err := s.call(ctx, "POST", "/projects", fields{"name": name, "path": name, "namespace_id": r.NamespaceID, "visibility": "private", "description": marker, "initialize_with_readme": true, "forking_access_level": "disabled", "builds_access_level": "disabled"}, &p); err != nil {
			return err
		}
	} else {
		var group struct {
			Path string `json:"full_path"`
		}
		if err := s.call(ctx, "GET", fmt.Sprintf("/groups/%d", r.NamespaceID), nil, &group); err != nil {
			return err
		}
		if err := s.call(ctx, "GET", "/projects/"+url.PathEscape(group.Path+"/"+name), nil, &p); err != nil {
			return errUncertain
		}
	}
	if !s.valid(&p) || p.Creator != creator || p.Description != marker || !strings.HasSuffix(p.Path, "/"+name) {
		return errConflict
	}
	r.RemoteID = int8Value(p.ID)
	n, err := s.q.SaveRemote(ctx, db.SaveRemoteParams{ProjectID: r.ProjectID, RemoteID: r.RemoteID})
	if err != nil {
		return err
	}
	if n != 1 {
		return errConflict
	}
	return nil
}

type Status struct {
	Ready     bool       `json:"ready"`
	Problem   string     `json:"problem,omitempty"`
	Revoking  string     `json:"revoking,omitempty"`
	CheckedAt *time.Time `json:"checked_at,omitempty"`
	Link      string     `json:"link"`
}

func (s *Service) Request(ctx context.Context, id, owner string) error {
	n, err := s.q.RequestRepository(ctx, db.RequestRepositoryParams{ID: database.ParseID(id), Instance: s.scope.Instance, Issuer: s.scope.Issuer, NamespaceID: s.scope.NamespaceID, OwnerID: database.ParseID(owner)})
	if err != nil {
		return err
	}
	if n != 1 {
		return errConflict
	}
	return nil
}

func (s *Service) lookup(ctx context.Context, id string) (db.RepositoryStatusRow, error) {
	r, err := s.q.RepositoryStatus(ctx, database.ParseID(id))
	if err == nil && (r.Instance != s.scope.Instance || r.Issuer != s.scope.Issuer || r.NamespaceID != s.scope.NamespaceID) {
		return r, errConflict
	}
	return r, err
}

func (s *Service) Status(ctx context.Context, id string, owner bool) (*Status, error) {
	r, err := s.lookup(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	st := &Status{Ready: r.Applied == r.Desired && r.Problem == "", Link: r.Issuer + "/projects/" + id + "/gitlab"}
	if owner {
		st.Problem = r.Problem
		st.Revoking = r.Revoking
		if r.CheckedAt.Valid {
			st.CheckedAt = &r.CheckedAt.Time
		}
	}
	return st, nil
}

func (s *Service) Open(ctx context.Context, id string) (string, error) {
	r, err := s.lookup(ctx, id)
	if err != nil {
		return "", err
	}
	if !r.RemoteID.Valid {
		return "", errUncertain
	}
	var p project
	if err := s.call(ctx, "GET", projectPath(r.RemoteID.Int64), nil, &p); err != nil {
		return "", err
	}
	if !s.valid(&p) || p.ID != r.RemoteID.Int64 || p.Path == "" || strings.ContainsAny(p.Path, "?#\\\r\n") {
		return "", errConflict
	}
	return s.scope.Instance + "/" + p.Path, nil
}
