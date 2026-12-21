package portal_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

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

type projectOperation func(*projects.Service) error
type lockCheck func(t *testing.T, ctx context.Context, first, second projectOperation, want error)

// Start the second operation only after the first has its lock, and verify
// that PostgreSQL blocks the second connection before letting the first commit.
func projectLockCheck(t *testing.T, pool *pgxpool.Pool, repo projects.Repository,
	service func(projects.Repository) *projects.Service,
) lockCheck {
	t.Helper()
	waiterConfig := pool.Config()
	waiterName := "lock_wait_" + waiterConfig.ConnConfig.RuntimeParams["search_path"]
	waiterConfig.ConnConfig.RuntimeParams["application_name"] = waiterName
	waiterPool, err := pgxpool.NewWithConfig(t.Context(), waiterConfig)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(waiterPool.Close)
	waitingService := service(projectpostgres.NewRepository(waiterPool))

	return func(t *testing.T, ctx context.Context, first, second projectOperation, want error) {
		t.Helper()
		held := heldProjectTransaction{Repository: repo, ready: make(chan error, 1), release: make(chan struct{})}
		firstDone := make(chan error, 1)
		go func() { firstDone <- first(service(held)) }()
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
		if err := <-secondDone; !errors.Is(err, want) {
			t.Fatalf("second operation returned %v, expected %v", err, want)
		}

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
