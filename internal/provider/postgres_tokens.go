package provider

import (
	"context"

	"github.com/oartemiy/synapse/internal/acl"
	"github.com/oartemiy/synapse/internal/database"
	db "github.com/oartemiy/synapse/internal/database/sqlc"
)

func (r *postgresRepository) IssueAccessToken(ctx context.Context, issuance TokenIssuance) error {
	return requireAffected(r.queries.IssueAccessToken(ctx, db.IssueAccessTokenParams{
		RequestID: issuance.RequestID, TokenID: issuance.TokenID, ClientID: issuance.ClientID,
		Scopes: issuance.Scopes, ExpiresAt: database.Timestamp(issuance.ExpiresAt), Resource: issuance.Resource,
	}))
}

func (r *postgresRepository) AccessToken(ctx context.Context, id string) (AccessToken, error) {
	row, err := r.queries.AccessToken(ctx, id)
	return AccessToken{Subject: database.FormatUserID(row.UserID), ClientID: row.ClientID, Resource: row.Resource, Scopes: row.Scopes}, lookupError(err)
}

func (r *postgresRepository) ResourceToken(ctx context.Context, id, resource string) (ResourceGrant, error) {
	row, err := r.queries.ResourceToken(ctx, db.ResourceTokenParams{ID: id, Resource: resource})
	if err != nil {
		return ResourceGrant{}, lookupError(err)
	}
	return ResourceGrant{
		Actor:    acl.Principal{ID: database.FormatUserID(row.UserID), Role: acl.Role(row.Role)},
		ClientID: row.ClientID, Scopes: row.Scopes, Expiration: row.ExpiresAt.Time,
	}, nil
}

func (r *postgresRepository) RevokeToken(ctx context.Context, id, clientID string) error {
	return r.queries.RevokeToken(ctx, db.RevokeTokenParams{ID: id, ClientID: clientID})
}
