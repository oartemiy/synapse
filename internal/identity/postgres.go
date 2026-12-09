package identity

import (
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	db "github.com/oartemiy/synapse/internal/database/sqlc"
)

func New(pool *pgxpool.Pool, ttl time.Duration) *Service {
	queries := db.New(pool)
	return NewWithRepositories(&postgresUsers{queries: queries}, &postgresSessions{pool: pool, queries: queries}, ttl)
}
