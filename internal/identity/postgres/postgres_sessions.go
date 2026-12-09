package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/oartemiy/synapse/internal/acl"
	"github.com/oartemiy/synapse/internal/database"
	db "github.com/oartemiy/synapse/internal/database/sqlc"
	"github.com/oartemiy/synapse/internal/identity"
)

type postgresSessions struct {
	pool    *pgxpool.Pool
	queries *db.Queries
}

var _ identity.SessionRepository = (*postgresSessions)(nil)

func (r *postgresSessions) Rotate(ctx context.Context, previousDigest, newDigest, userID string, expiresAt time.Time) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		queries := r.queries.WithTx(tx)
		if previousDigest != "" {
			if err := queries.DeleteSession(ctx, previousDigest); err != nil {
				return err
			}
		}
		return queries.StartSession(ctx, db.StartSessionParams{
			ID: newDigest, UserID: database.ParseID(userID), ExpiresAt: database.Timestamp(expiresAt),
		})
	})
}

func (r *postgresSessions) Find(ctx context.Context, digest string) (identity.Session, error) {
	row, err := r.queries.Session(ctx, digest)
	if errors.Is(err, pgx.ErrNoRows) {
		return identity.Session{}, identity.ErrSessionNotFound
	}
	if err != nil {
		return identity.Session{}, err
	}
	return identity.Session{
		User: identity.User{ID: database.FormatID(row.UserID), Username: row.Username, Role: acl.Role(row.Role)},
		ID:   digest, AuthenticatedAt: row.AuthenticatedAt.Time,
	}, nil
}

func (r *postgresSessions) Delete(ctx context.Context, digest string) error {
	return r.queries.DeleteSession(ctx, digest)
}

func (r *postgresSessions) Purge(ctx context.Context) error {
	return r.queries.PurgeSessions(ctx)
}
