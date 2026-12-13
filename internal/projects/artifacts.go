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
	ErrMoveConflict     = errors.New("artifact storage changed during the move")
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
	DisplayName      string    `json:"display_name"`
	Description      string    `json:"description"`
	CanMove          bool      `json:"-"`
	VersionID        string    `json:"version_id"`
	VersionNumber    int64     `json:"version_number"`
	VersionCreatedAt time.Time `json:"version_created_at"`
	ID               string    `json:"id"`
	ProjectID        string    `json:"project_id"`
	StorageID        string    `json:"storage_id"`
	Filename         string    `json:"filename"`
	SizeBytes        int64     `json:"size_bytes"`
	CreatedAt        time.Time `json:"created_at"`
}

func (a Artifact) Label() string {
	if a.DisplayName != "" {
		return a.DisplayName
	}
	return a.Filename
}

type ArtifactRecord struct {
	Artifact
	ObjectKey   string
	Checksum    []byte
	Fingerprint []byte
}

type Cursor struct {
	ID   string
	Time time.Time
}

type ArtifactItem struct {
	Rule acl.FileAccess
	Artifact
	Cursor Cursor
}

type ArtifactList struct {
	Items      []Artifact `json:"items"`
	NextCursor *string    `json:"next_cursor"`
	CanUpload  bool       `json:"-"`
	CanMove    bool       `json:"-"`
	CanAttach  bool       `json:"-"`
}

func artifactPageSize(limit string) (int32, error) {
	if limit == "" {
		return 50, nil
	}
	count, err := strconv.ParseInt(limit, 10, 32)
	if err != nil || count < 1 || count > 100 {
		return 0, ErrInvalidArtifact
	}
	return int32(count), nil
}

func pagination(limit, cursor string) (int32, Cursor, error) {
	count, err := artifactPageSize(limit)
	if err != nil {
		return 0, Cursor{}, err
	}
	if cursor == "" {
		return count, Cursor{}, nil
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
	return count, Cursor{ID: id, Time: time.UnixMicro(timestamp)}, nil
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
		CanMove:   acl.CanAccessProject(actor, project.OwnerID, project.Role, acl.MoveArtifact),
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
		rights := acl.ArtifactRights(actor, project.OwnerID, project.Role, rows[i].Rule)
		if !rights.Read {
			return ArtifactList{}, ErrNotFound
		}
		rows[i].CanMove = rights.Move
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
	return s.withLockedArtifact(ctx, actor, projectID, artifactID, func(tx ProjectTransaction, _ ArtifactRelationship, rights acl.FileRights) error {
		valid, err := tx.AttachmentTargetsExist(ctx, pageID, artifactID)
		if err != nil {
			return err
		}
		if !valid {
			return ErrNotFound
		}
		if !rights.Attach {
			return ErrForbidden
		}
		return tx.AttachArtifact(ctx, pageID, artifactID)
	})
}

func (s *Service) OpenArtifact(ctx context.Context, actor acl.Principal, projectID, artifactID string) (Artifact, io.ReadCloser, error) {
	return s.OpenArtifactVersion(ctx, actor, projectID, artifactID, "")
}

func (s *Service) OpenArtifactVersion(ctx context.Context, actor acl.Principal, projectID, artifactID, versionID string) (Artifact, io.ReadCloser, error) {
	record, err := s.artifactAccess(ctx, actor, projectID, artifactID, versionID)
	if err != nil {
		return Artifact{}, nil, err
	}
	content, err := s.openArtifactContent(ctx, record.BackendKey, record.ObjectKey, record.SizeBytes)
	if err != nil {
		return Artifact{}, nil, err
	}
	return record.Artifact, content, nil
}

func (s *Service) artifactAccess(ctx context.Context, actor acl.Principal, projectID, artifactID, versionID string) (ArtifactRelationship, error) {
	record, err := s.repository.ArtifactRelationship(ctx, projectID, artifactID, versionID, actor.ID)
	if err != nil {
		return ArtifactRelationship{}, err
	}
	if !record.rights(actor).Read {
		return ArtifactRelationship{}, ErrNotFound
	}
	return record, nil
}

func (s *Service) openArtifactContent(ctx context.Context, backendKey, objectKey string, expectedSize int64) (io.ReadCloser, error) {
	store := s.storage[backendKey]
	if store == nil {
		return nil, ErrStorageOffline
	}
	content, size, err := store.Open(ctx, objectKey)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrStorageOffline, err)
	}
	if size != expectedSize {
		_ = content.Close()
		return nil, ErrStorageOffline
	}
	return content, nil
}

func validFilename(name string) bool {
	return name != "" && name != "." && name != ".." && len(name) <= 255 && utf8.ValidString(name) &&
		!strings.ContainsAny(name, "/\\") &&
		strings.IndexFunc(name, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) < 0
}
