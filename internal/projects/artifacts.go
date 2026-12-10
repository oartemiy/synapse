package projects

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/oartemiy/synapse/internal/acl"
)

const MaxArtifactBytes = 100 * 1024 * 1024

var (
	ErrStorageSelection = errors.New("select a project storage or configure a default")
	ErrStorageOffline   = errors.New("artifact storage unavailable")
	ErrArtifactSize     = errors.New("file exceeds 100 MiB")
	ErrUploadConflict   = errors.New("idempotency key already used for a different upload")
	ErrInvalidArtifact  = errors.New("invalid artifact request")
	compactID           = regexp.MustCompile(`^[0-9a-f]{32}$`)
)

// BlobStore stores immutable objects under application-generated keys.
// Put consumes the entire input and only succeeds after the object is durable.
// A failed Put must never overwrite an existing object. A partial failure
// can leave an unreferenced candidate for the operator to reconcile.
type BlobStore interface {
	Put(ctx context.Context, key string, source io.Reader) error
	Open(ctx context.Context, key string) (io.ReadCloser, int64, error)
	Delete(ctx context.Context, key string) error
}

type StorageConnection struct {
	ID         string `json:"id"`
	BackendKey string `json:"-"`
	Label      string `json:"label"`
	Class      string `json:"class"`
	IsDefault  bool   `json:"is_default"`
}

type Artifact struct {
	ID        string    `json:"id"`
	ProjectID string    `json:"project_id"`
	StorageID string    `json:"storage_id"`
	Filename  string    `json:"filename"`
	SizeBytes int64     `json:"size_bytes"`
	CreatedAt time.Time `json:"created_at"`
}

type ArtifactRecord struct {
	Artifact
	ObjectKey   string
	Checksum    []byte
	CreatedBy   string
	UploadKey   string
	Fingerprint []byte
}

type Cursor struct {
	ID   string
	Time time.Time
}

type ArtifactItem struct {
	Artifact
	Cursor Cursor
}

type ArtifactList struct {
	Items      []Artifact `json:"items"`
	NextCursor *string    `json:"next_cursor"`
	CanUpload  bool       `json:"-"`
	CanAttach  bool       `json:"-"`
}

func pagination(limit, cursor string) (int32, Cursor, error) {
	n := int64(50)
	if limit != "" {
		var err error
		n, err = strconv.ParseInt(limit, 10, 32)
		if err != nil || n < 1 || n > 100 {
			return 0, Cursor{}, ErrInvalidArtifact
		}
	}
	if cursor == "" {
		return int32(n), Cursor{}, nil
	}
	if len(cursor) > 80 {
		return 0, Cursor{}, ErrInvalidArtifact
	}
	decoded, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return 0, Cursor{}, ErrInvalidArtifact
	}
	micro, id, _ := strings.Cut(string(decoded), ".")
	timestamp, err := strconv.ParseInt(micro, 10, 64)
	if err != nil || timestamp < 0 || timestamp > 253402300799999999 || !compactID.MatchString(id) {
		return 0, Cursor{}, ErrInvalidArtifact
	}
	return int32(n), Cursor{ID: id, Time: time.UnixMicro(timestamp)}, nil
}

func (s *Service) ListArtifacts(ctx context.Context, actor acl.Principal, projectID, pageID, limit, cursor string) (ArtifactList, error) {
	count, before, err := pagination(limit, cursor)
	if err != nil {
		return ArtifactList{}, err
	}
	project, rows, err := s.repository.ListArtifactRecords(ctx, projectID, pageID, actor.ID, before, count+1)
	if err != nil {
		return ArtifactList{}, err
	}
	if !acl.CanAccessProject(actor, project.OwnerID, project.Role, acl.ReadArtifact) {
		return ArtifactList{}, ErrNotFound
	}
	result := ArtifactList{
		CanUpload: acl.CanAccessProject(actor, project.OwnerID, project.Role, acl.UploadArtifact),
		CanAttach: acl.CanAccessProject(actor, project.OwnerID, project.Role, acl.AttachArtifact),
	}
	if len(rows) > int(count) {
		last := rows[count-1].Cursor
		next := base64.RawURLEncoding.EncodeToString(fmt.Appendf(nil, "%d.%s", last.Time.UnixMicro(), last.ID))
		result.NextCursor = &next
		rows = rows[:count]
	}
	result.Items = make([]Artifact, 0, len(rows))
	for i := range rows {
		result.Items = append(result.Items, rows[i].Artifact)
	}
	return result, nil
}

func (s *Service) ListStorages(ctx context.Context, actor acl.Principal, projectID string) ([]StorageConnection, error) {
	project, items, err := s.repository.StorageConnections(ctx, projectID, actor.ID)
	if err != nil {
		return nil, err
	}
	if !acl.CanAccessProject(actor, project.OwnerID, project.Role, acl.ReadArtifact) {
		return nil, ErrNotFound
	}
	if !acl.CanAccessProject(actor, project.OwnerID, project.Role, acl.UploadArtifact) {
		return nil, ErrForbidden
	}
	return items, nil
}

func (s *Service) AttachArtifact(ctx context.Context, actor acl.Principal, projectID, pageID, artifactID string) error {
	return s.withLockedProjectAccess(ctx, actor, projectID, acl.ReadArtifact, acl.AttachArtifact, func(tx ProjectTransaction, canAttach bool) error {
		valid, err := tx.AttachmentTargetsExist(ctx, pageID, artifactID)
		if err != nil {
			return err
		}
		if !valid {
			return ErrNotFound
		}
		if !canAttach {
			return ErrForbidden
		}
		return tx.AttachArtifact(ctx, pageID, artifactID)
	})
}

func (s *Service) OpenArtifact(ctx context.Context, actor acl.Principal, projectID, artifactID string) (Artifact, io.ReadCloser, error) {
	record, project, backend, err := s.repository.ArtifactRelationship(ctx, projectID, artifactID, actor.ID)
	if err != nil {
		return Artifact{}, nil, err
	}
	if !acl.CanAccessProject(actor, project.OwnerID, project.Role, acl.ReadArtifact) {
		return Artifact{}, nil, ErrNotFound
	}
	store := s.storage[backend]
	if store == nil {
		return Artifact{}, nil, ErrStorageOffline
	}
	content, size, err := store.Open(ctx, record.ObjectKey)
	if err != nil {
		return Artifact{}, nil, fmt.Errorf("%w: %w", ErrStorageOffline, err)
	}
	if size != record.SizeBytes {
		_ = content.Close()
		return Artifact{}, nil, ErrStorageOffline
	}
	return record.Artifact, content, nil
}

func validFilename(name string) bool {
	return name != "" && name != "." && name != ".." && len(name) <= 255 && utf8.ValidString(name) &&
		!strings.ContainsAny(name, "/\\") &&
		strings.IndexFunc(name, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) < 0
}
