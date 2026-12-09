package provider

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/oartemiy/synapse/internal/config"
	"github.com/oartemiy/synapse/internal/database"
	db "github.com/oartemiy/synapse/internal/database/sqlc"
)

func New(ctx context.Context, pool *pgxpool.Pool, cfg config.Config) (*Provider, error) {
	return NewWithRepository(ctx, &postgresRepository{pool: pool, queries: db.New(pool)}, cfg)
}

type postgresRepository struct {
	pool    *pgxpool.Pool
	queries *db.Queries
}

var _ Repository = (*postgresRepository)(nil)

func (r *postgresRepository) Health(ctx context.Context) error {
	return r.pool.Ping(ctx)
}

func (r *postgresRepository) Keys(ctx context.Context) (KeyMaterial, error) {
	keys, err := r.queries.Keys(ctx)
	return KeyMaterial{SigningKey: keys.SigningKey, TokenKey: keys.TokenKey}, lookupError(err)
}

func (r *postgresRepository) StoreKeys(ctx context.Context, keys KeyMaterial) error {
	return r.queries.StoreKeys(ctx, db.StoreKeysParams{SigningKey: keys.SigningKey, TokenKey: keys.TokenKey})
}

func (r *postgresRepository) UsernameBySubject(ctx context.Context, subject string) (string, error) {
	username, err := r.queries.UsernameByID(ctx, database.ParseUserID(subject))
	return username, lookupError(err)
}

func (r *postgresRepository) Purge(ctx context.Context) error {
	return errors.Join(r.queries.PurgeRequests(ctx), r.queries.PurgeTokens(ctx))
}

func lookupError(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func requireAffected(count int64, err error) error {
	if err == nil && count != 1 {
		return ErrNotFound
	}
	return err
}
