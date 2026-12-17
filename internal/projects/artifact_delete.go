package projects

import (
	"context"

	"github.com/oartemiy/synapse/internal/acl"
)

func (s *Service) DeleteArtifact(ctx context.Context, actor acl.Principal, projectID, artifactID string) error {
	return s.withLockedArtifact(ctx, actor, projectID, artifactID, func(tx ProjectTransaction, _ ArtifactRelationship, rights acl.FileRights) error {
		if !rights.Manage {
			return ErrForbidden
		}
		if err := tx.MarkArtifactDeleted(ctx, artifactID); err != nil {
			return err
		}
		return tx.AppendEvent(ctx, Event{Kind: acl.ArtifactDeleted, ActorID: actor.ID, ArtifactID: artifactID})
	})
}
