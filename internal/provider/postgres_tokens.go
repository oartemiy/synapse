package provider

import (
	"context"

	"github.com/oartemiy/synapse/internal/acl"
	"github.com/oartemiy/synapse/internal/database"
	db "github.com/oartemiy/synapse/internal/database/sqlc"
	"github.com/oartemiy/synapse/internal/identity"
)

func (r *postgresRepository) IssueAccessToken(ctx context.Context, issuance TokenIssuance) error {
	return requireAffected(r.queries.IssueAccessToken(ctx, db.IssueAccessTokenParams{
		RequestID: issuance.RequestID, TokenID: issuance.TokenID, ClientID: issuance.ClientID,
		Scopes: issuance.Scopes, ExpiresAt: database.Timestamp(issuance.ExpiresAt), Resource: issuance.Resource,
	}))
}

func (r *postgresRepository) AccessToken(ctx context.Context, id string) (AccessToken, error) {
	row, err := r.queries.AccessToken(ctx, id)
	if err != nil {
		return AccessToken{}, lookupError(err)
	}
	return AccessToken{
		User:     identity.User{ID: database.FormatID(row.UserID), Username: row.Username, Role: acl.Role(row.Role)},
		ClientID: row.ClientID, Scopes: row.Scopes, Resource: row.Resource, ExpiresAt: row.ExpiresAt.Time,
	}, nil
}

func (r *postgresRepository) RevokeToken(ctx context.Context, id, clientID string) error {
	return r.queries.RevokeToken(ctx, db.RevokeTokenParams{ID: id, ClientID: clientID})
}
