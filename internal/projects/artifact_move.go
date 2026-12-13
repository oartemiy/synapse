package projects

import (
	"bytes"
	"context"
	"fmt"

	"github.com/oartemiy/synapse/internal/acl"
)

func (s *Service) MoveArtifact(ctx context.Context, actor acl.Principal, projectID, artifactID, storageID string) (Artifact, error) {
	record, rights, err := s.artifactAccess(ctx, actor, projectID, artifactID, "")
	if err != nil {
		return Artifact{}, err
	}
	if !rights.Move {
		return Artifact{}, ErrForbidden
	}
	if !compactID.MatchString(storageID) {
		return Artifact{}, ErrInvalidArtifact
	}
	if record.StorageID == storageID {
		return record.Artifact, nil
	}

	connection, err := s.repository.SelectStorage(ctx, projectID, storageID)
	if err != nil {
		return Artifact{}, err
	}
	target, err := s.newArtifactCandidate(projectID, connection)
	if err != nil {
		return Artifact{}, err
	}
	content, err := s.openArtifactContent(ctx, record.BackendKey, record.ObjectKey, record.SizeBytes)
	if err != nil {
		return Artifact{}, err
	}
	defer func() { _ = content.Close() }()

	stream := newArtifactUploadStream(content)
	if err := target.store.Put(ctx, target.key, stream); err != nil {
		return Artifact{}, fmt.Errorf("%w: %w", ErrStorageOffline, err)
	}
	defer target.discard(ctx, projectID)
	if !stream.finished || stream.size != record.SizeBytes || !bytes.Equal(stream.checksum.Sum(nil), record.Checksum) {
		return Artifact{}, ErrStorageOffline
	}

	var moved Artifact
	err = s.withLockedArtifact(ctx, actor, projectID, artifactID, func(tx ProjectTransaction, current ArtifactRelationship, rights acl.FileRights) error {
		if !rights.Move {
			return ErrForbidden
		}
		if err := target.checkConnection(ctx, tx); err != nil {
			return err
		}
		// Compare with the source we copied, but return the metadata seen under the lock.
		if err := tx.MoveArtifact(ctx, record.ArtifactRecord, connection.ID, target.key); err != nil {
			return err
		}
		target.keep = true
		moved = current.Artifact
		moved.StorageID = connection.ID
		return nil
	})
	if err != nil {
		return Artifact{}, err
	}
	// A download admitted before the switch may still open the previous key.
	// Reconciliation removes the old copy while the portal is stopped.
	return moved, nil
}
