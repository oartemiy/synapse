package projects

import (
	"context"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/oartemiy/synapse/internal/acl"
)

type ArtifactPermission struct {
	UserID    string          `json:"user_id"`
	Username  string          `json:"username"`
	Role      acl.ProjectRole `json:"role"`
	Access    acl.FileAccess  `json:"access"`
	Effective acl.FileAccess  `json:"effective_access"`
}

type ArtifactPatch struct {
	DisplayName *string `json:"display_name"`
	Description *string `json:"description"`
}

func (a *ArtifactRelationship) rights(actor acl.Principal) acl.FileRights {
	return acl.ArtifactRights(actor, a.OwnerID, a.Role, a.Rule)
}

// Read both membership and the file rule after locking, just like membership changes.
func (s *Service) withLockedArtifact(ctx context.Context, actor acl.Principal, projectID, artifactID string,
	run func(ProjectTransaction, ArtifactRelationship, acl.FileRights) error) error {
	err := s.repository.WithLockedProject(ctx, projectID, func(_ LockedProject, tx ProjectTransaction) error {
		file, err := tx.CurrentArtifact(ctx, artifactID, actor.ID)
		if err != nil {
			return err
		}
		rights := file.rights(actor)
		if !rights.Read {
			return ErrNotFound
		}
		return run(tx, file, rights)
	})
	if errors.Is(err, ErrProjectNotFound) {
		return ErrNotFound
	}
	return err
}

func (s *Service) ArtifactPermissions(ctx context.Context, actor acl.Principal, projectID, artifactID string) ([]ArtifactPermission, error) {
	var items []ArtifactPermission
	err := s.withLockedArtifact(ctx, actor, projectID, artifactID, func(tx ProjectTransaction, _ ArtifactRelationship, rights acl.FileRights) error {
		if !rights.Manage {
			return ErrForbidden
		}
		var err error
		items, err = tx.ListFilePermissions(ctx, artifactID)
		for i := range items {
			items[i].Effective = acl.MemberFileAccess(items[i].Role, items[i].Access)
		}
		return err
	})
	return items, err
}

func (s *Service) SetArtifactPermission(ctx context.Context, actor acl.Principal, projectID, artifactID, userID string, access acl.FileAccess) error {
	return s.withLockedArtifact(ctx, actor, projectID, artifactID, func(tx ProjectTransaction, _ ArtifactRelationship, rights acl.FileRights) error {
		if !rights.Manage {
			return ErrForbidden
		}
		switch access {
		case acl.Inherit, acl.Edit, acl.View, acl.Deny:
		default:
			return ErrInvalidArtifact
		}
		if actor.ID == userID {
			return ErrInvalidArtifact
		}
		role, err := tx.MemberRole(ctx, userID)
		if err != nil {
			return err
		}
		if !acl.ValidProjectRole(role) {
			return ErrNotFound
		}
		return tx.SetFilePermission(ctx, artifactID, userID, access)
	})
}

func (s *Service) UpdateArtifact(ctx context.Context, actor acl.Principal, projectID, artifactID string, patch ArtifactPatch) (Artifact, error) {
	var updated Artifact
	err := s.withLockedArtifact(ctx, actor, projectID, artifactID, func(tx ProjectTransaction, file ArtifactRelationship, rights acl.FileRights) error {
		if !rights.Edit {
			return ErrForbidden
		}
		if patch.DisplayName == nil && patch.Description == nil {
			return ErrInvalidArtifact
		}
		if patch.DisplayName != nil {
			file.DisplayName = strings.TrimSpace(*patch.DisplayName)
		}
		if patch.Description != nil {
			file.Description = *patch.Description
		}
		if !utf8.ValidString(file.DisplayName) || utf8.RuneCountInString(file.DisplayName) > 255 || strings.IndexFunc(file.DisplayName, unicode.IsControl) >= 0 ||
			!utf8.ValidString(file.Description) || utf8.RuneCountInString(file.Description) > 4000 || strings.ContainsRune(file.Description, 0) {
			return ErrInvalidArtifact
		}
		updated = file.Artifact
		return tx.UpdateArtifactDetails(ctx, artifactID, file.DisplayName, file.Description)
	})
	return updated, err
}
