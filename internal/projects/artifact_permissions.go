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
	_, rights, err := s.artifactAccess(ctx, actor, projectID, artifactID, "")
	if err != nil {
		return nil, err
	}
	if !rights.Manage {
		return nil, ErrForbidden
	}
	items, err := s.repository.ListFilePermissions(ctx, projectID, artifactID)
	if err != nil {
		return nil, err
	}
	for i := range items {
		items[i].Effective = acl.MemberFileAccess(items[i].Role, items[i].Access)
	}
	return items, nil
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
		role, before, err := tx.MemberFileRule(ctx, artifactID, userID)
		if err != nil {
			return err
		}
		if !acl.ValidProjectRole(role) {
			return ErrNotFound
		}
		kind := permissionChange(before, access)
		if kind == "" {
			return nil
		}
		if err := tx.SetFilePermission(ctx, artifactID, userID, access); err != nil {
			return err
		}
		return tx.AppendEvent(ctx, Event{Kind: kind, ActorID: actor.ID, ArtifactID: artifactID, SubjectUserID: userID, RoleBefore: role, RuleBefore: before, RuleAfter: access})
	})
}

func (s *Service) UpdateArtifact(ctx context.Context, actor acl.Principal, projectID, artifactID string, patch ArtifactPatch) (Artifact, error) {
	var updated Artifact
	err := s.withLockedArtifact(ctx, actor, projectID, artifactID, func(tx ProjectTransaction, file ArtifactRelationship, rights acl.FileRights) error {
		if !rights.Edit {
			return ErrForbidden
		}
		var err error
		updated, err = patch.apply(file.Artifact)
		if err != nil {
			return err
		}
		if updated.DisplayName == file.DisplayName && updated.Description == file.Description {
			return nil
		}
		if err := tx.UpdateArtifactDetails(ctx, artifactID, updated.DisplayName, updated.Description); err != nil {
			return err
		}
		return tx.AppendEvent(ctx, Event{Kind: acl.ArtifactDetailsUpdated, ActorID: actor.ID, ArtifactID: artifactID})
	})
	if err != nil {
		return Artifact{}, err
	}
	return updated, nil
}

// Omitted fields keep the value read under the project lock. Empty strings clear it.
func (patch ArtifactPatch) apply(file Artifact) (Artifact, error) {
	if patch.DisplayName == nil && patch.Description == nil {
		return Artifact{}, ErrInvalidArtifact
	}
	if patch.DisplayName != nil {
		name := strings.TrimSpace(*patch.DisplayName)
		if !utf8.ValidString(name) || utf8.RuneCountInString(name) > 255 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
			return Artifact{}, ErrInvalidArtifact
		}
		file.DisplayName = name
	}
	if patch.Description != nil {
		text := *patch.Description
		if !utf8.ValidString(text) || utf8.RuneCountInString(text) > 4000 || strings.ContainsRune(text, 0) {
			return Artifact{}, ErrInvalidArtifact
		}
		file.Description = text
	}
	return file, nil
}
