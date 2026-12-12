package projects

import (
	"context"
	"strconv"

	"github.com/oartemiy/synapse/internal/acl"
)

type ArtifactHistory struct {
	Current    Artifact
	Items      []Artifact
	NextBefore string
	CanUpload  bool
}

func (s *Service) ListArtifactVersions(ctx context.Context, actor acl.Principal, projectID, artifactID, limit, before string) (ArtifactHistory, error) {
	count, err := artifactPageSize(limit)
	if err != nil {
		return ArtifactHistory{}, err
	}
	var version int64
	if before != "" {
		version, err = strconv.ParseInt(before, 10, 64)
		if err != nil || version < 1 {
			return ArtifactHistory{}, ErrInvalidArtifact
		}
	}
	current, items, err := s.repository.ListArtifactVersions(ctx, projectID, artifactID, actor.ID, version, count+1)
	if err != nil {
		return ArtifactHistory{}, err
	}
	if !acl.CanAccessProject(actor, current.OwnerID, current.Role, acl.ReadArtifact) {
		return ArtifactHistory{}, ErrNotFound
	}
	history := ArtifactHistory{
		Current: current.Artifact, Items: items,
		CanUpload: acl.CanAccessProject(actor, current.OwnerID, current.Role, acl.UploadArtifact),
	}
	if len(items) > int(count) {
		history.Items = items[:count]
		history.NextBefore = strconv.FormatInt(history.Items[count-1].VersionNumber, 10)
	}
	return history, nil
}
