package identity

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"strings"

	"golang.org/x/crypto/argon2"
)

const passwordHashVersion = "argon2id-v1"

var ErrCredentials = errors.New("invalid username or password")

func hashPassword(password string) string {
	var salt [16]byte
	rand.Read(salt[:])
	return passwordHashVersion + ":" + base64.RawStdEncoding.EncodeToString(salt[:]) + ":" +
		base64.RawStdEncoding.EncodeToString(derive(password, salt[:]))
}

func derive(password string, salt []byte) []byte {
	return argon2.IDKey([]byte(password), salt, 3, 64*1024, 1, 32)
}

func (s *Service) verifyCredentials(ctx context.Context, username, password string) (string, error) {
	if len(password) > 128 {
		return "", ErrCredentials
	}
	user, err := s.users.Credentials(ctx, username)
	if err != nil && !errors.Is(err, ErrUserNotFound) {
		return "", err
	}
	// A missing username still incurs the same derivation cost.
	var salt, stored = make([]byte, 16), make([]byte, 32)
	if err == nil {
		parts := strings.Split(user.PasswordHash, ":")
		if len(parts) != 3 || parts[0] != passwordHashVersion {
			return "", errors.New("invalid stored password format")
		}
		salt, err = base64.RawStdEncoding.DecodeString(parts[1])
		var decodeErr error
		stored, decodeErr = base64.RawStdEncoding.DecodeString(parts[2])
		if err != nil || decodeErr != nil || len(salt) != 16 || len(stored) != 32 {
			return "", errors.New("invalid stored password format")
		}
	}
	if subtle.ConstantTimeCompare(derive(password, salt), stored) != 1 || user.UserID == "" {
		return "", ErrCredentials
	}
	return user.UserID, nil
}
