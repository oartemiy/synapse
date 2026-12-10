package projects

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"

	"github.com/oartemiy/synapse/internal/acl"
)

type ArtifactUpload struct {
	Filename  string
	StorageID string
	Key       string
	Content   io.Reader
}

func (s *Service) canUploadArtifact(ctx context.Context, actor acl.Principal, projectID string) error {
	project, err := s.repository.GetRelationship(ctx, projectID, actor.ID)
	if err != nil {
		return err
	}
	if !acl.CanAccessProject(actor, project.OwnerID, project.Role, acl.ReadArtifact) {
		return ErrNotFound
	}
	if !acl.CanAccessProject(actor, project.OwnerID, project.Role, acl.UploadArtifact) {
		return ErrForbidden
	}
	return nil
}

func (s *Service) UploadArtifact(ctx context.Context, actor acl.Principal, projectID string, upload ArtifactUpload) (Artifact, bool, error) {
	if err := s.canUploadArtifact(ctx, actor, projectID); err != nil {
		return Artifact{}, false, err
	}
	name := strings.TrimSpace(upload.Filename)
	if upload.Content == nil || !validFilename(upload.Filename) || !validFilename(name) || !compactID.MatchString(upload.Key) {
		return Artifact{}, false, ErrInvalidArtifact
	}
	target, err := s.prepareUpload(ctx, projectID, actor.ID, upload)
	if err != nil {
		return Artifact{}, false, err
	}

	source := newArtifactUploadStream(upload.Content)
	if target.store == nil {
		// A replay still reads the request so it can compare the original payload.
		_, err = io.Copy(io.Discard, source)
	} else {
		err = target.store.Put(ctx, target.key, source)
		if err == nil {
			defer target.discard(ctx, projectID)
		}
	}
	if source.failure != nil {
		// Preserve reader errors even when a storage implementation wraps them.
		return Artifact{}, false, source.failure
	}
	if err != nil {
		return Artifact{}, false, err
	}
	if !source.finished {
		return Artifact{}, false, ErrStorageOffline
	}
	if err := ctx.Err(); err != nil {
		return Artifact{}, false, err
	}

	digest := source.checksum.Sum(nil)
	fingerprint := sha256.Sum256(fmt.Appendf(nil, "%q\n%q\n%d\n%x", name, upload.StorageID, source.size, digest))
	return s.publishUpload(ctx, actor, &target, ArtifactRecord{
		Artifact:  Artifact{ProjectID: projectID, StorageID: target.connection.ID, Filename: name, SizeBytes: source.size},
		ObjectKey: target.key, CreatedBy: actor.ID, UploadKey: upload.Key, Checksum: digest, Fingerprint: fingerprint[:],
	})
}

// Every attempt writes to a separate key. Empty storage means that a previous
// publication already exists and only the request fingerprint needs checking.
type artifactUploadTarget struct {
	connection StorageConnection
	store      BlobStore
	key        string
	keep       bool
}

func (s *Service) prepareUpload(ctx context.Context, projectID, actorID string, upload ArtifactUpload) (artifactUploadTarget, error) {
	_, err := s.repository.FindUpload(ctx, projectID, actorID, upload.Key)
	if !errors.Is(err, ErrNotFound) {
		return artifactUploadTarget{}, err
	}
	connection, err := s.repository.SelectStorage(ctx, projectID, upload.StorageID)
	if err != nil {
		return artifactUploadTarget{}, err
	}
	store := s.storage[connection.BackendKey]
	if store == nil {
		return artifactUploadTarget{}, ErrStorageOffline
	}
	var entropy [16]byte
	rand.Read(entropy[:])
	return artifactUploadTarget{
		connection: connection,
		store:      store,
		key:        projectID + "/" + hex.EncodeToString(entropy[:]),
	}, nil
}

func (target *artifactUploadTarget) discard(ctx context.Context, projectID string) {
	if target.keep {
		return
	}
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := target.store.Delete(cleanup, target.key); err != nil {
		slog.WarnContext(cleanup, "artifact candidate cleanup failed", "project_id", projectID)
	}
}

func (s *Service) publishUpload(ctx context.Context, actor acl.Principal, target *artifactUploadTarget, value ArtifactRecord) (Artifact, bool, error) {
	var result Artifact
	var replay bool
	err := s.withLockedProjectAccess(ctx, actor, value.ProjectID, acl.ReadArtifact, acl.UploadArtifact, func(tx ProjectTransaction, canUpload bool) error {
		if !canUpload {
			return ErrForbidden
		}
		previous, err := tx.FindUpload(ctx, actor.ID, value.UploadKey)
		switch {
		case err == nil:
			if !bytes.Equal(previous.Fingerprint, value.Fingerprint) {
				return ErrUploadConflict
			}
			result, replay = previous.Artifact, true
			return nil
		case !errors.Is(err, ErrNotFound):
			return err
		}
		if target.store == nil {
			return ErrStorageOffline
		}
		current, err := tx.SelectStorage(ctx, value.StorageID)
		if err != nil {
			return err
		}
		if current.BackendKey != target.connection.BackendKey {
			return ErrStorageOffline
		}
		result, err = tx.CreateArtifact(ctx, value)
		// Keep the object when a successful insert is followed by an ambiguous commit.
		target.keep = err == nil
		return err
	})
	if err != nil {
		return Artifact{}, false, err
	}
	return result, replay, nil
}
