package identity

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/oartemiy/synapse/internal/acl"
	"github.com/oartemiy/synapse/internal/database"
	db "github.com/oartemiy/synapse/internal/database/sqlc"
)

type postgresSessions struct {
	pool    *pgxpool.Pool
	queries *db.Queries
}

var _ SessionRepository = (*postgresSessions)(nil)

func (r *postgresSessions) Rotate(ctx context.Context, previousDigest, newDigest, userID string, expiresAt time.Time) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		queries := r.queries.WithTx(tx)
		if previousDigest != "" {
			if err := queries.DeleteSession(ctx, previousDigest); err != nil {
				return err
			}
		}
		return queries.StartSession(ctx, db.StartSessionParams{
			ID: newDigest, UserID: database.ParseUserID(userID), ExpiresAt: database.Timestamp(expiresAt),
		})
	})
}

func (r *postgresSessions) Find(ctx context.Context, digest string) (Session, error) {
	row, err := r.queries.Session(ctx, digest)
	if errors.Is(err, pgx.ErrNoRows) {
		return Session{}, ErrSessionNotFound
	}
	if err != nil {
		return Session{}, err
	}
	return Session{
		User: User{ID: database.FormatUserID(row.UserID), Username: row.Username, Role: acl.Role(row.Role)},
		ID:   digest, AuthenticatedAt: row.AuthenticatedAt.Time,
	}, nil
}

func (r *postgresSessions) Delete(ctx context.Context, digest string) error {
	return r.queries.DeleteSession(ctx, digest)
}

func (r *postgresSessions) Purge(ctx context.Context) error {
	return r.queries.PurgeSessions(ctx)
}
