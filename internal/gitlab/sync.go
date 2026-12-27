package gitlab

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/oartemiy/synapse/internal/database"
	db "github.com/oartemiy/synapse/internal/database/sqlc"
)

// Run is the sole writer to GitLab. Work survives restarts in the repository row.
func (s *Service) Run(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		r, err := s.q.NextRepository(ctx, s.scope)
		if err == nil {
			err = s.syncOne(ctx, &r)
			if s.finish(ctx, &r, err) == nil {
				continue
			}
		}
		if !errors.Is(err, pgx.ErrNoRows) && ctx.Err() == nil {
			slog.Error("GitLab reconciliation storage unavailable")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Service) finish(ctx context.Context, r *db.GitlabRepository, err error) error {
	result := db.SyncResultParams{ProjectID: r.ProjectID, Desired: r.Desired, Delay: 60}
	if err != nil {
		result.Problem = "GitLab unavailable"
		result.Delay = min(60, 2<<min(5, r.Failures)+rand.Int32N(3)) //nolint:gosec // retry jitter
		var api *apiError
		switch {
		case errors.As(err, &api):
			result.Problem = api.Error()
			result.Delay = max(result.Delay, int32(min(api.retry, 86400))) //nolint:gosec // bounded HTTP delay
		case errors.Is(err, errConflict), errors.Is(err, errMissing), errors.Is(err, errUncertain):
			result.Problem = err.Error()
		}
	}
	return s.q.SyncResult(ctx, result)
}

type member struct {
	ID    int64
	Level int32 `json:"access_level"`
}

func (s *Service) members(ctx context.Context, path string) (map[int64]int32, error) {
	m := map[int64]int32{}
	for page := 1; ; page++ {
		var rows []member
		if err := s.call(ctx, "GET", fmt.Sprintf("%s?per_page=100&page=%d", path, page), nil, &rows); err != nil {
			return nil, err
		}
		for _, u := range rows {
			m[u.ID] = u.Level
		}
		if len(rows) < 100 {
			return m, nil
		}
	}
}

func (s *Service) syncOne(ctx context.Context, r *db.GitlabRepository) error {
	var bot member
	if err := s.call(ctx, "GET", "/user", nil, &bot); err != nil {
		return err
	}
	if err := s.ensureProject(ctx, r, bot.ID); err != nil {
		return err
	}
	base := projectPath(r.RemoteID.Int64)
	roles, err := s.q.GitLabRoles(ctx, db.GitLabRolesParams{ID: r.ProjectID, Instance: r.Instance, Issuer: r.Issuer})
	if err != nil {
		return err
	}
	wanted := map[int64]int32{}
	for _, role := range roles {
		wanted[role.RemoteID] = role.AccessLevel
	}
	direct, err := s.members(ctx, base+"/members")
	if err != nil {
		return err
	}
	// Revocations take precedence even if another mapping or hook is broken.
	for id, level := range direct {
		target, known := wanted[id]
		if known && target < level {
			if err := s.setRole(ctx, r, id, level, target); err != nil {
				return err
			}
		}
	}
	if err := s.verify(ctx, base, wanted, bot.ID, false); err != nil {
		return err
	}
	if err := s.checkMain(ctx, base); err != nil {
		return err
	}
	if err := s.ensureHook(ctx, r); err != nil {
		return err
	}
	for id, target := range wanted {
		if id != 0 && target > direct[id] {
			if err := s.setRole(ctx, r, id, direct[id], target); err != nil {
				return err
			}
		}
	}
	if err := s.verify(ctx, base, wanted, bot.ID, true); err != nil {
		return err
	}
	if wanted[0] != 0 {
		return errMissing
	}
	return nil
}

func (s *Service) verify(ctx context.Context, base string, wanted map[int64]int32, bot int64, final bool) error {
	actual, err := s.members(ctx, base+"/members/all")
	if err != nil {
		return err
	}
	for id, level := range actual {
		if _, known := wanted[id]; !known && ((id == bot && level == 40) || (id == s.operator && level == 50)) {
			continue
		}
		if level > wanted[id] {
			return errConflict
		}
	}
	if final {
		for id, level := range wanted {
			if id != 0 && actual[id] != level {
				return errConflict
			}
		}
	}
	return nil
}

func (s *Service) setRole(ctx context.Context, r *db.GitlabRepository, id int64, old, level int32) error {
	v, err := s.q.CurrentVersion(ctx, r.ProjectID)
	if err != nil {
		return err
	}
	if v != r.Desired {
		return errConflict
	}
	path := projectPath(r.RemoteID.Int64) + "/members"
	if old == 0 {
		return s.call(ctx, "POST", path, fields{"user_id": id, "access_level": level}, nil)
	}
	path += fmt.Sprintf("/%d", id)
	if level == 0 {
		return s.call(ctx, "DELETE", path, nil, nil)
	}
	return s.call(ctx, "PUT", path, fields{"access_level": level}, nil)
}

// The dedicated GitLab demo uses its default protected main. Reject drift
// before granting access. Downgrades and removals must still be attempted.
func (s *Service) checkMain(ctx context.Context, base string) error {
	var rule struct {
		Force bool     `json:"allow_force_push"`
		Push  []member `json:"push_access_levels"`
	}
	if err := s.call(ctx, "GET", base+"/protected_branches/main", nil, &rule); err != nil {
		return err
	}
	if rule.Force || len(rule.Push) == 0 {
		return errConflict
	}
	for _, entry := range rule.Push {
		if entry.Level != 0 && entry.Level != 40 {
			return errConflict
		}
	}
	return nil
}

func (s *Service) ensureHook(ctx context.Context, r *db.GitlabRepository) error {
	base := projectPath(r.RemoteID.Int64)
	binding := database.FormatID(r.Binding)
	target := r.Issuer + "/hooks/gitlab/" + binding
	type hook struct {
		ID   int64
		URL  string
		Push bool `json:"push_events"`
	}
	var hooks []hook
	if err := s.call(ctx, "GET", base+"/hooks?per_page=100", nil, &hooks); err != nil {
		return err
	}
	var existing int64
	for _, h := range hooks {
		if h.URL != target || existing != 0 {
			return errConflict
		}
		existing = h.ID
		if h.ID == r.HookID.Int64 && h.Push && len(hooks) == 1 {
			return nil
		}
	}
	method, path := "POST", base+"/hooks"
	if existing != 0 {
		method = "PUT"
		path += fmt.Sprintf("/%d", existing)
	}
	var h hook
	if err := s.call(ctx, method, path, fields{"url": target, "push_events": true, "signing_token": s.signingToken(binding)}, &h); err != nil {
		return err
	}
	if h.ID <= 0 {
		return errConflict
	}
	return s.q.SaveHook(ctx, db.SaveHookParams{ProjectID: r.ProjectID, HookID: int8Value(h.ID)})
}
