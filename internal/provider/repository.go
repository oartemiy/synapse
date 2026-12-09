package provider

import (
	"context"
	"errors"
	"time"
)

var ErrNotFound = errors.New("OIDC state not found")

type KeyMaterial struct {
	SigningKey []byte
	TokenKey   []byte
}

type StoredRequest struct {
	ID              string
	BrowserID       string
	Subject         string
	Payload         []byte
	AuthenticatedAt time.Time
}

type AccessToken struct {
	Subject  string
	ClientID string
	Resource string
	Scopes   []string
}

type TokenIssuance struct {
	RequestID string
	TokenID   string
	ClientID  string
	Scopes    []string
	ExpiresAt time.Time
	Resource  string
}

type Repository interface {
	Health(ctx context.Context) error
	Keys(ctx context.Context) (KeyMaterial, error)
	StoreKeys(ctx context.Context, keys KeyMaterial) error
	CreateRequest(ctx context.Context, id, browserID string, payload []byte, expiresAt time.Time) error
	RequestByID(ctx context.Context, id string) (StoredRequest, error)
	RequestByCode(ctx context.Context, codeDigest string) (StoredRequest, error)
	CompleteRequest(ctx context.Context, id, browserID, sessionID string) error
	SaveCode(ctx context.Context, id, browserID, codeDigest string) error
	DeleteRequest(ctx context.Context, id string) error
	DeclineRequest(ctx context.Context, id, browserID string) error
	// IssueAccessToken consumes the authorization code and inserts the token atomically.
	IssueAccessToken(ctx context.Context, issuance TokenIssuance) error
	AccessToken(ctx context.Context, id string) (AccessToken, error)
	ResourceToken(ctx context.Context, id, resource string) (ResourceGrant, error)
	UsernameBySubject(ctx context.Context, subject string) (string, error)
	RevokeToken(ctx context.Context, id, clientID string) error
	Purge(ctx context.Context) error
}
