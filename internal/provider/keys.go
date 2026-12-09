package provider

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"errors"

	jose "github.com/go-jose/go-jose/v4"
	"github.com/oartemiy/synapse/internal/identity"
	"github.com/zitadel/oidc/v3/pkg/op"
)

type signingKey struct {
	id  string
	key any
}

func (s signingKey) ID() string                                { return s.id }
func (signingKey) Algorithm() jose.SignatureAlgorithm          { return jose.RS256 }
func (signingKey) SignatureAlgorithm() jose.SignatureAlgorithm { return jose.RS256 }
func (signingKey) Use() string                                 { return "sig" }
func (s signingKey) Key() any                                  { return s.key }

func (s *storage) initKeys(ctx context.Context) ([32]byte, error) {
	var tokenKey [32]byte
	keys, err := s.repository.Keys(ctx)
	if errors.Is(err, ErrNotFound) {
		key, genErr := rsa.GenerateKey(rand.Reader, 2048)
		if genErr != nil {
			return tokenKey, genErr
		}
		rand.Read(tokenKey[:])
		if err := s.repository.StoreKeys(ctx, KeyMaterial{SigningKey: x509.MarshalPKCS1PrivateKey(key), TokenKey: tokenKey[:]}); err != nil {
			return tokenKey, err
		}
		keys, err = s.repository.Keys(ctx)
	}
	if err != nil {
		return tokenKey, err
	}
	key, err := x509.ParsePKCS1PrivateKey(keys.SigningKey)
	if err != nil {
		return tokenKey, err
	}
	copy(tokenKey[:], keys.TokenKey)
	id := identity.Digest(string(x509.MarshalPKCS1PublicKey(&key.PublicKey)))[:32]
	s.signing = signingKey{id: id, key: key}
	s.public = signingKey{id: id, key: &key.PublicKey}
	return tokenKey, nil
}

func (s *storage) SigningKey(context.Context) (op.SigningKey, error) { return s.signing, nil }
func (s *storage) SignatureAlgorithms(context.Context) ([]jose.SignatureAlgorithm, error) {
	return []jose.SignatureAlgorithm{jose.RS256}, nil
}
func (s *storage) KeySet(context.Context) ([]op.Key, error) { return []op.Key{s.public}, nil }
