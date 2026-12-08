package identity

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/argon2"

	"github.com/oartemiy/synapse/internal/acl"
	db "github.com/oartemiy/synapse/internal/database/sqlc"
)

var (
	ErrInput        = errors.New("username must contain 3–32 lowercase letters, digits or underscores, and password must contain 12–128 bytes")
	ErrDuplicate    = errors.New("username already exists")
	ErrCredentials  = errors.New("invalid username or password")
	usernamePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{2,31}$`)
)

type User struct {
	ID       string   `json:"id"`
	Username string   `json:"username"`
	Role     acl.Role `json:"role"`
}

func (u User) Principal() acl.Principal { return acl.Principal{ID: u.ID, Role: u.Role} }

type Session struct {
	User
	ID              string
	AuthenticatedAt time.Time
}

type Service struct {
	pool *pgxpool.Pool
	q    *db.Queries
	ttl  time.Duration
}

func New(pool *pgxpool.Pool, ttl time.Duration) *Service {
	return &Service{pool: pool, q: db.New(pool), ttl: ttl}
}

func RandomToken() string {
	var b [32]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func Digest(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func Timestamp(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }

func ValidUsername(username string) bool { return usernamePattern.MatchString(username) }

func (s *Service) Register(ctx context.Context, username, password string) (User, error) {
	return s.Create(ctx, username, password, acl.Member)
}

func (s *Service) Create(ctx context.Context, username, password string, role acl.Role) (User, error) {
	if !ValidUsername(username) || len(password) < 12 || len(password) > 128 ||
		(role != acl.Admin && role != acl.Member) {
		return User{}, ErrInput
	}
	var id [16]byte
	rand.Read(id[:])
	var salt [16]byte
	rand.Read(salt[:])
	hash := "argon2id-v1:" + base64.RawStdEncoding.EncodeToString(salt[:]) + ":" +
		base64.RawStdEncoding.EncodeToString(derive(password, salt[:]))
	row, err := s.q.CreateUser(ctx, db.CreateUserParams{
		ID: hex.EncodeToString(id[:]), Username: username, PasswordHash: hash, Role: string(role),
	})
	var conflict *pgconn.PgError
	if errors.As(err, &conflict) && conflict.Code == "23505" {
		return User{}, ErrDuplicate
	}
	return User{row.ID, row.Username, acl.Role(row.Role)}, err
}

func derive(password string, salt []byte) []byte {
	return argon2.IDKey([]byte(password), salt, 3, 64*1024, 1, 32)
}

func (s *Service) Login(ctx context.Context, username, password, old string) (string, error) {
	if len(password) > 128 {
		return "", ErrCredentials
	}
	user, err := s.q.Credentials(ctx, username)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	// A missing username still incurs the same derivation cost.
	var salt, stored = make([]byte, 16), make([]byte, 32)
	if err == nil {
		parts := strings.Split(user.PasswordHash, ":")
		if len(parts) != 3 || parts[0] != "argon2id-v1" {
			return "", errors.New("invalid stored password format")
		}
		salt, err = base64.RawStdEncoding.DecodeString(parts[1])
		var decodeErr error
		stored, decodeErr = base64.RawStdEncoding.DecodeString(parts[2])
		if err != nil || decodeErr != nil || len(salt) != 16 || len(stored) != 32 {
			return "", errors.New("invalid stored password format")
		}
	}
	if subtle.ConstantTimeCompare(derive(password, salt), stored) != 1 || user.ID == "" {
		return "", ErrCredentials
	}
	raw := RandomToken()
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if old != "" {
			if err := q.DeleteSession(ctx, Digest(old)); err != nil {
				return err
			}
		}
		return q.StartSession(ctx, db.StartSessionParams{
			ID: Digest(raw), UserID: user.ID, ExpiresAt: Timestamp(time.Now().Add(s.ttl)),
		})
	})
	return raw, err
}

func (s *Service) Session(ctx context.Context, raw string) (Session, error) {
	if raw == "" {
		return Session{}, pgx.ErrNoRows
	}
	id := Digest(raw)
	row, err := s.q.Session(ctx, id)
	return Session{User: User{row.ID, row.Username, acl.Role(row.Role)}, ID: id, AuthenticatedAt: row.AuthenticatedAt.Time}, err
}

func (s *Service) Logout(ctx context.Context, raw string) error {
	return s.q.DeleteSession(ctx, Digest(raw))
}

func (s *Service) Purge(ctx context.Context) error {
	return errors.Join(s.q.PurgeSessions(ctx), s.q.PurgeRequests(ctx), s.q.PurgeTokens(ctx))
}
