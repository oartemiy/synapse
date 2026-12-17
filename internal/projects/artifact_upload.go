package projects

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"strings"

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
	return s.saveArtifactUpload(ctx, actor, projectID, "", upload)
}

func (s *Service) AppendArtifactVersion(ctx context.Context, actor acl.Principal, projectID, artifactID string, upload ArtifactUpload) (Artifact, bool, error) {
	current, rights, err := s.artifactAccess(ctx, actor, projectID, artifactID, "")
	if err != nil {
		return Artifact{}, false, err
	}
	if !rights.CanUploadVersion(upload.StorageID != "") {
		return Artifact{}, false, ErrForbidden
	}
	return s.saveArtifactUpload(ctx, actor, projectID, current.ID, upload)
}

func (s *Service) saveArtifactUpload(ctx context.Context, actor acl.Principal, projectID, artifactID string, upload ArtifactUpload) (Artifact, bool, error) {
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
	draft := ArtifactVersionDraft{
		ArtifactID: artifactID, StorageID: target.connection.ID, ObjectKey: target.key,
		Filename: name, SizeBytes: source.size, Checksum: digest, CreatedBy: actor.ID,
		UploadKey: upload.Key, Fingerprint: fingerprint[:],
	}
	return s.publishUpload(ctx, actor, projectID, &target, draft, upload.StorageID != "")
}

func (s *Service) prepareUpload(ctx context.Context, projectID, actorID string, upload ArtifactUpload) (artifactCandidate, error) {
	_, err := s.repository.FindUpload(ctx, projectID, actorID, upload.Key)
	if !errors.Is(err, ErrNotFound) {
		return artifactCandidate{}, err
	}
	connection, err := s.repository.SelectStorage(ctx, projectID, upload.StorageID)
	if err != nil {
		return artifactCandidate{}, err
	}
	return s.newArtifactCandidate(projectID, connection)
}

func (s *Service) publishUpload(ctx context.Context, actor acl.Principal, projectID string, target *artifactCandidate, draft ArtifactVersionDraft, explicitStorage bool) (Artifact, bool, error) {
	var result Artifact
	var replay bool
	err := s.withLockedProjectAccess(ctx, actor, projectID, acl.ReadArtifact, acl.UploadArtifact, func(tx ProjectTransaction, canUpload bool) error {
		if draft.ArtifactID != "" {
			if err := checkVersionWrite(ctx, tx, actor, draft.ArtifactID, explicitStorage); err != nil {
				return err
			}
		} else if !canUpload {
			return ErrForbidden
		}
		previous, err := tx.FindUpload(ctx, actor.ID, draft.UploadKey)
		switch {
		case err == nil:
			// The first upload has no artifact ID in its URL. Its replay must honor later restrictions.
			if previous.ID != draft.ArtifactID {
				if err := checkVersionWrite(ctx, tx, actor, previous.ID, explicitStorage); err != nil {
					return err
				}
			}
			if !draft.matches(previous) {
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
		if err := target.checkConnection(ctx, tx); err != nil {
			return err
		}
		if !canUpload {
			current, err := tx.SelectStorage(ctx, "")
			if err != nil {
				return err
			}
			if current.ID != draft.StorageID {
				return ErrStorageSelection
			}
		}
		result, err = tx.PublishArtifactVersion(ctx, draft)
		if err != nil {
			return err
		}
		kind := acl.ArtifactVersionAdded
		if result.VersionNumber == 1 {
			kind = acl.ArtifactAdded
		}
		if err := tx.AppendEvent(ctx, Event{Kind: kind, ActorID: actor.ID, ArtifactID: result.ID, VersionNumber: result.VersionNumber}); err != nil {
			return err
		}
		// A failed event insert rolls back the version. Only a subsequent COMMIT can be ambiguous.
		target.keep = true
		return nil
	})
	if err != nil {
		return Artifact{}, false, err
	}
	return result, replay, nil
}

func (draft *ArtifactVersionDraft) matches(previous ArtifactRecord) bool {
	if !bytes.Equal(previous.Fingerprint, draft.Fingerprint) {
		return false
	}
	if draft.ArtifactID == "" {
		return previous.VersionNumber == 1
	}
	return previous.ID == draft.ArtifactID && previous.VersionNumber > 1
}

func checkVersionWrite(ctx context.Context, tx ProjectTransaction, actor acl.Principal, artifactID string, explicitStorage bool) error {
	file, err := tx.CurrentArtifact(ctx, artifactID, actor.ID)
	if err != nil {
		return err
	}
	rights := file.rights(actor)
	if !rights.Read {
		return ErrNotFound
	}
	if !rights.CanUploadVersion(explicitStorage) {
		return ErrForbidden
	}
	return nil
}
