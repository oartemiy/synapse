package postgres

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/oartemiy/synapse/internal/acl"
	"github.com/oartemiy/synapse/internal/database"
	db "github.com/oartemiy/synapse/internal/database/sqlc"
	"github.com/oartemiy/synapse/internal/identity"
)

type postgresUsers struct {
	queries *db.Queries
}

var _ identity.UserRepository = (*postgresUsers)(nil)

func (r *postgresUsers) Create(ctx context.Context, username, passwordHash string, role acl.Role) (identity.User, error) {
	row, err := r.queries.CreateUser(ctx, db.CreateUserParams{
		Username: username, PasswordHash: passwordHash, Role: string(role),
	})
	var conflict *pgconn.PgError
	if errors.As(err, &conflict) && conflict.Code == "23505" {
		return identity.User{}, identity.ErrDuplicate
	}
	return identity.User{ID: database.FormatID(row.ID), Username: row.Username, Role: acl.Role(row.Role)}, err
}

func (r *postgresUsers) Credentials(ctx context.Context, username string) (identity.Credentials, error) {
	row, err := r.queries.Credentials(ctx, username)
	if errors.Is(err, pgx.ErrNoRows) {
		return identity.Credentials{}, identity.ErrUserNotFound
	}
	return identity.Credentials{UserID: database.FormatID(row.ID), PasswordHash: row.PasswordHash}, err
}
