package provider

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/oartemiy/synapse/internal/database"
	db "github.com/oartemiy/synapse/internal/database/sqlc"
)

func (r *postgresRepository) CreateRequest(ctx context.Context, id, browserID string, payload []byte, expiresAt time.Time) error {
	return r.queries.CreateRequest(ctx, db.CreateRequestParams{
		ID: id, BrowserID: browserID, Request: payload, ExpiresAt: database.Timestamp(expiresAt),
	})
}

func (r *postgresRepository) RequestByID(ctx context.Context, id string) (StoredRequest, error) {
	row, err := r.queries.RequestByID(ctx, id)
	return StoredRequest{
		ID: row.ID, BrowserID: row.BrowserID, Subject: database.FormatUserID(row.UserID), Payload: row.Request,
		AuthenticatedAt: row.AuthenticatedAt.Time,
	}, lookupError(err)
}

func (r *postgresRepository) RequestByCode(ctx context.Context, codeDigest string) (StoredRequest, error) {
	row, err := r.queries.RequestByCode(ctx, pgtype.Text{String: codeDigest, Valid: true})
	return StoredRequest{
		ID: row.ID, BrowserID: row.BrowserID, Subject: database.FormatUserID(row.UserID), Payload: row.Request,
		AuthenticatedAt: row.AuthenticatedAt.Time,
	}, lookupError(err)
}

func (r *postgresRepository) CompleteRequest(ctx context.Context, id, browserID, sessionID string) error {
	return requireAffected(r.queries.CompleteRequest(ctx, db.CompleteRequestParams{
		BrowserID: browserID, RequestID: id, SessionID: sessionID,
	}))
}

func (r *postgresRepository) SaveCode(ctx context.Context, id, browserID, codeDigest string) error {
	return requireAffected(r.queries.SaveCode(ctx, db.SaveCodeParams{
		ID: id, BrowserID: browserID, CodeHash: pgtype.Text{String: codeDigest, Valid: true},
	}))
}

func (r *postgresRepository) DeleteRequest(ctx context.Context, id string) error {
	return r.queries.DeleteRequest(ctx, id)
}

func (r *postgresRepository) DeclineRequest(ctx context.Context, id, browserID string) error {
	return requireAffected(r.queries.DeclineRequest(ctx, db.DeclineRequestParams{ID: id, BrowserID: browserID}))
}
