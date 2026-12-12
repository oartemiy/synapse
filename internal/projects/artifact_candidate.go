package projects

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"time"
)

// A storage write uses a fresh key so that concurrent attempts never share bytes.
// Keep a candidate after an ambiguous database commit for offline reconciliation.
type artifactCandidate struct {
	connection StorageConnection
	store      BlobStore
	key        string
	keep       bool
}

func (s *Service) newArtifactCandidate(projectID string, connection StorageConnection) (artifactCandidate, error) {
	store := s.storage[connection.BackendKey]
	if store == nil {
		return artifactCandidate{}, ErrStorageOffline
	}
	var entropy [16]byte
	rand.Read(entropy[:])
	return artifactCandidate{
		connection: connection,
		store:      store,
		key:        projectID + "/" + hex.EncodeToString(entropy[:]),
	}, nil
}

func (candidate *artifactCandidate) checkConnection(ctx context.Context, tx ProjectTransaction) error {
	current, err := tx.SelectStorage(ctx, candidate.connection.ID)
	if err != nil {
		return err
	}
	if current.BackendKey != candidate.connection.BackendKey {
		return ErrStorageOffline
	}
	return nil
}

func (candidate *artifactCandidate) discard(ctx context.Context, projectID string) {
	if candidate.keep {
		return
	}
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := candidate.store.Delete(cleanup, candidate.key); err != nil {
		slog.WarnContext(cleanup, "artifact candidate cleanup failed", "project_id", projectID)
	}
}
