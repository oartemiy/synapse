package identity

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/oartemiy/synapse/internal/acl"
	"github.com/oartemiy/synapse/internal/database"
	db "github.com/oartemiy/synapse/internal/database/sqlc"
)

type postgresUsers struct {
	queries *db.Queries
}

var _ UserRepository = (*postgresUsers)(nil)

func (r *postgresUsers) Create(ctx context.Context, username, passwordHash string, role acl.Role) (User, error) {
	row, err := r.queries.CreateUser(ctx, db.CreateUserParams{
		Username: username, PasswordHash: passwordHash, Role: string(role),
	})
	var conflict *pgconn.PgError
	if errors.As(err, &conflict) && conflict.Code == "23505" {
		return User{}, ErrDuplicate
	}
	return User{ID: database.FormatUserID(row.ID), Username: row.Username, Role: acl.Role(row.Role)}, err
}

func (r *postgresUsers) Credentials(ctx context.Context, username string) (Credentials, error) {
	row, err := r.queries.Credentials(ctx, username)
	if errors.Is(err, pgx.ErrNoRows) {
		return Credentials{}, ErrUserNotFound
	}
	return Credentials{UserID: database.FormatUserID(row.ID), PasswordHash: row.PasswordHash}, err
}
