package portal_test

import (
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	identitypostgres "github.com/oartemiy/synapse/internal/identity/postgres"
	"github.com/oartemiy/synapse/internal/projects"
	projectpostgres "github.com/oartemiy/synapse/internal/projects/postgres"
)

func TestRepositoryTransactionRollback(t *testing.T) {
	ctx := t.Context()
	pool := testPool(t)
	identities := identitypostgres.NewService(pool, time.Hour)

	owner, err := identities.Register(ctx, "probe_owner", password)
	if err != nil {
		t.Fatal(err)
	}
	recipient, err := identities.Register(ctx, "probe_recipient", password)
	if err != nil {
		t.Fatal(err)
	}

	assertRejectedWrite := func(t *testing.T, err error) {
		t.Helper()
		var failure *pgconn.PgError
		if !errors.As(err, &failure) || failure.Code != "23514" {
			t.Fatalf("expected the test constraint to reject the write, got %v", err)
		}
	}

	t.Run("session insertion failure keeps the previous session", func(t *testing.T) {
		old, err := identities.Login(ctx, owner.Username, password, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, "ALTER TABLE sessions ADD CONSTRAINT deny_new_session CHECK (false) NOT VALID"); err != nil {
			t.Fatal(err)
		}
		_, err = identities.Login(ctx, owner.Username, password, old)
		assertRejectedWrite(t, err)
		active, err := identities.Session(ctx, old)
		if err != nil || active.User.ID != owner.ID {
			t.Fatalf("previous session was lost: %v", err)
		}
	})

	t.Run("membership insertion failure keeps the invitation", func(t *testing.T) {
		service := projects.NewWithRepository(projectpostgres.NewRepository(pool))
		project, err := service.Create(ctx, owner.Principal(), "Transaction test")
		if err != nil {
			t.Fatal(err)
		}
		invitation, err := service.Invite(ctx, owner.Principal(), project.ID, recipient.Username, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, "ALTER TABLE project_memberships ADD CONSTRAINT deny_membership CHECK (false) NOT VALID"); err != nil {
			t.Fatal(err)
		}
		_, err = service.AcceptInvitation(ctx, recipient.Principal(), invitation.ID)
		assertRejectedWrite(t, err)

		pending, err := service.ListInvitations(ctx, recipient.Principal())
		if err != nil || len(pending) != 1 || pending[0].ID != invitation.ID {
			t.Fatalf("pending invitation was lost: %v, %v", pending, err)
		}
		if _, err := service.Get(ctx, recipient.Principal(), project.ID); !errors.Is(err, projects.ErrNotFound) {
			t.Fatalf("recipient should still lack project access: %v", err)
		}
	})
}
