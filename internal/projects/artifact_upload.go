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
	if !validFilename(upload.Filename) || !validFilename(name) || !compactID.MatchString(upload.Key) {
		return Artifact{}, false, ErrInvalidArtifact
	}
	_, err := s.repository.FindUpload(ctx, projectID, actor.ID, upload.Key)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return Artifact{}, false, err
	}
	var store BlobStore
	var destination StorageConnection
	var key string
	if errors.Is(err, ErrNotFound) {
		destination, err = s.repository.SelectStorage(ctx, projectID, upload.StorageID)
		if err != nil {
			return Artifact{}, false, err
		}
		store = s.storage[destination.BackendKey]
		if store == nil {
			return Artifact{}, false, ErrStorageOffline
		}
		var entropy [16]byte
		rand.Read(entropy[:])
		key = projectID + "/" + hex.EncodeToString(entropy[:])
	}
	bounded := &io.LimitedReader{R: upload.Content, N: MaxArtifactBytes + 1}
	checksum := sha256.New()
	source := io.TeeReader(bounded, checksum)
	written := false
	preserve := false
	defer func() {
		if written && !preserve {
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer cancel()
			if err := store.Delete(cleanup, key); err != nil {
				slog.WarnContext(cleanup, "artifact candidate cleanup failed", "project_id", projectID)
			}
		}
	}()

	if store == nil {
		_, err = io.Copy(io.Discard, source)
	} else {
		err = store.Put(ctx, key, source)
		written = err == nil
	}
	if bounded.N == 0 {
		return Artifact{}, false, ErrArtifactSize
	}
	if err != nil {
		return Artifact{}, false, err
	}
	if err := ctx.Err(); err != nil {
		return Artifact{}, false, err
	}

	digest := checksum.Sum(nil)
	size := MaxArtifactBytes + 1 - bounded.N
	fingerprint := sha256.Sum256(fmt.Appendf(nil, "%q\n%q\n%d\n%x", name, upload.StorageID, size, digest))
	value := ArtifactRecord{
		Artifact:  Artifact{ProjectID: projectID, StorageID: destination.ID, Filename: name, SizeBytes: size},
		ObjectKey: key, CreatedBy: actor.ID, UploadKey: upload.Key, Checksum: digest, Fingerprint: fingerprint[:],
	}
	var result Artifact
	var replay bool
	err = s.withLockedProjectAccess(ctx, actor, projectID, acl.ReadArtifact, acl.UploadArtifact, func(tx ProjectTransaction, canUpload bool) error {
		if !canUpload {
			return ErrForbidden
		}
		previous, err := tx.FindUpload(ctx, actor.ID, upload.Key)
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
		if !written {
			return ErrStorageOffline
		}
		current, err := tx.SelectStorage(ctx, destination.ID)
		if err != nil {
			return err
		}
		if current.BackendKey != destination.BackendKey {
			return ErrStorageOffline
		}
		result, err = tx.CreateArtifact(ctx, value)
		// Only an error returned after a successful insert can mean an ambiguous commit.
		preserve = err == nil
		return err
	})
	if err != nil {
		return Artifact{}, false, err
	}
	return result, replay, nil
}
