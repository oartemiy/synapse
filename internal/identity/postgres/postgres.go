package postgres

import (
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	db "github.com/oartemiy/synapse/internal/database/sqlc"
	"github.com/oartemiy/synapse/internal/identity"
)

func NewService(pool *pgxpool.Pool, ttl time.Duration) *identity.Service {
	queries := db.New(pool)
	return identity.NewWithRepositories(&postgresUsers{queries: queries}, &postgresSessions{pool: pool, queries: queries}, ttl)
}
