package portal_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	identitypostgres "github.com/oartemiy/synapse/internal/identity/postgres"
	"github.com/oartemiy/synapse/internal/projects"
	projectpostgres "github.com/oartemiy/synapse/internal/projects/postgres"
)

type heldProjectTransaction struct {
	projects.Repository
	ready   chan error
	release chan struct{}
}

func (r heldProjectTransaction) WithLockedProject(ctx context.Context, projectID string, run func(projects.LockedProject, projects.ProjectTransaction) error) error {
	return r.Repository.WithLockedProject(ctx, projectID, func(project projects.LockedProject, tx projects.ProjectTransaction) error {
		err := run(project, tx)
		r.ready <- err
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-r.release:
			return err
		}
	})
}

func TestPageSaveAndRevocation(t *testing.T) {
	pool := testPool(t)
	repo := projectpostgres.NewRepository(pool)
	service := projects.NewWithRepository(repo)
	identities := identitypostgres.NewService(pool, time.Hour)
	owner, err := identities.Register(t.Context(), "owner", password)
	if err != nil {
		t.Fatal(err)
	}
	editor, err := identities.Register(t.Context(), "editor", password)
	if err != nil {
		t.Fatal(err)
	}

	waiterConfig := pool.Config()
	waiterName := "page_wait_" + waiterConfig.ConnConfig.RuntimeParams["search_path"]
	waiterConfig.ConnConfig.RuntimeParams["application_name"] = waiterName
	waiterPool, err := pgxpool.NewWithConfig(t.Context(), waiterConfig)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(waiterPool.Close)
	waitingService := projects.NewWithRepository(projectpostgres.NewRepository(waiterPool))

	for _, tt := range []struct {
		name         string
		saveFirst    bool
		wantSecond   error
		wantContent  string
		wantRevision int64
	}{
		{"revoke before save", false, projects.ErrNotFound, "Original text", 1},
		{"save before revoke", true, nil, "Saved text", 2},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			project, err := service.Create(ctx, owner.Principal(), "Concurrent edits")
			if err != nil {
				t.Fatal(err)
			}
			invitation, err := service.Invite(ctx, owner.Principal(), project.ID, editor.Username, "editor")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := service.AcceptInvitation(ctx, editor.Principal(), invitation.ID); err != nil {
				t.Fatal(err)
			}
			page, err := service.CreatePage(ctx, owner.Principal(), project.ID, projects.PageDraft{Title: "Notes", Content: "Original text"})
			if err != nil {
				t.Fatal(err)
			}

			save := func(s *projects.Service) error {
				return s.UpdatePage(ctx, editor.Principal(), project.ID, page.ID,
					projects.PageDraft{Title: page.Title, Content: "Saved text"},
					&projects.PageVersion{PageID: page.ID, Revision: page.Revision})
			}
			revoke := func(s *projects.Service) error {
				return s.RevokeMembership(ctx, owner.Principal(), project.ID, editor.ID)
			}
			first, second := revoke, save
			if tt.saveFirst {
				first, second = save, revoke
			}
			held := heldProjectTransaction{Repository: repo, ready: make(chan error, 1), release: make(chan struct{})}
			firstDone := make(chan error, 1)
			go func() { firstDone <- first(projects.NewWithRepository(held)) }()
			select {
			case err := <-held.ready:
				if err != nil {
					t.Fatal(err)
				}
			case err := <-firstDone:
				t.Fatalf("first operation finished without holding the project lock: %v", err)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}

			secondDone := make(chan error, 1)
			go func() { secondDone <- second(waitingService) }()
			waitForProjectLock(ctx, t, pool, waiterName, secondDone)
			close(held.release)

			if err := <-firstDone; err != nil {
				t.Fatal(err)
			}
			if err := <-secondDone; !errors.Is(err, tt.wantSecond) {
				t.Fatalf("second operation returned %v, expected %v", err, tt.wantSecond)
			}
			result, err := service.GetPage(ctx, owner.Principal(), page.ID, project.ID)
			if err != nil || result.Content != tt.wantContent || result.Revision != tt.wantRevision {
				t.Fatalf("unexpected saved state: %+v, %v", result, err)
			}
			if _, err := service.GetPage(ctx, editor.Principal(), page.ID, project.ID); !errors.Is(err, projects.ErrNotFound) {
				t.Fatalf("revoked editor could still read: %v", err)
			}
		})
	}
}

func waitForProjectLock(ctx context.Context, t *testing.T, pool *pgxpool.Pool, application string, done <-chan error) {
	t.Helper()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		var waiting bool
		if err := pool.QueryRow(ctx, `SELECT EXISTS (
			SELECT FROM pg_stat_activity
			WHERE application_name = $1 AND cardinality(pg_blocking_pids(pid)) > 0
		)`, application).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting {
			return
		}
		select {
		case err := <-done:
			t.Fatalf("second operation did not wait for the project lock: %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-tick.C:
		}
	}
}
