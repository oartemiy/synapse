package projects

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/oartemiy/synapse/internal/acl"
)

const (
	MaxPublicationPages = 25
	MaxPublicationFiles = 100
	publicationPageSize = 50
)

var ErrPublicationSelection = errors.New("select 1–25 distinct pages and at most 100 file links using valid page revisions and version IDs")

type Publication struct {
	ID          string    `json:"id"`
	Title       string    `json:"title"`
	PublishedAt time.Time `json:"published_at"`
}

type PublicationSelection struct {
	PageID     string   `json:"page_id"`
	Revision   int64    `json:"revision"`
	VersionIDs []string `json:"version_ids"`
}

type PublicationOption struct {
	PageSummary
	Revision int64
	Files    []PublishedFile
}

type PublishedFile struct {
	VersionID     string
	VersionNumber int64
	Filename      string
	SizeBytes     int64
}

type PublishedFileLocation struct {
	PublishedFile
	BackendKey string
	ObjectKey  string
}

type PublishedPage struct {
	PageSummary
	Content string
	Files   []PublishedFile
}

type PublicationSnapshot struct {
	Publication
	Pages []PublishedPage
}

type PublicationCatalog struct {
	Items      []Publication
	NextBefore string
}

type ManagedPublication struct {
	Publication
	RevokedAt *time.Time
}

type ProjectPublicationHistory struct {
	Project
	Items      []ManagedPublication
	NextBefore string
}

func (s *Service) projectForPublicationAction(ctx context.Context, actor acl.Principal, projectID string, action acl.ProjectAction) (Project, error) {
	row, err := s.repository.GetRelationship(ctx, projectID, actor.ID)
	if err != nil {
		return Project{}, err
	}
	if !acl.CanAccessProject(actor, row.OwnerID, row.Role, acl.ReadProject) {
		return Project{}, ErrNotFound
	}
	if !acl.CanAccessProject(actor, row.OwnerID, row.Role, action) {
		return Project{}, ErrForbidden
	}
	return row.Project, nil
}

func (s *Service) PublicationOptions(ctx context.Context, actor acl.Principal, projectID string) (Project, []PublicationOption, error) {
	project, err := s.projectForPublicationAction(ctx, actor, projectID, acl.PublishProject)
	if err != nil {
		return Project{}, nil, err
	}
	pages, err := s.repository.ListPublicationOptions(ctx, projectID)
	return project, pages, err
}

func (s *Service) ProjectPublicationHistory(ctx context.Context, actor acl.Principal, projectID, beforeID string) (ProjectPublicationHistory, error) {
	project, err := s.projectForPublicationAction(ctx, actor, projectID, acl.RevokePublication)
	if err != nil {
		return ProjectPublicationHistory{}, err
	}
	if beforeID != "" && !compactID.MatchString(beforeID) {
		return ProjectPublicationHistory{}, ErrInvalid
	}
	items, err := s.repository.ListProjectPublications(ctx, projectID, beforeID, publicationPageSize+1)
	if err != nil {
		return ProjectPublicationHistory{}, err
	}
	history := ProjectPublicationHistory{Project: project, Items: items}
	if len(items) > publicationPageSize {
		history.Items = items[:publicationPageSize]
		history.NextBefore = history.Items[publicationPageSize-1].ID
	}
	return history, nil
}

func (s *Service) RevokePublication(ctx context.Context, actor acl.Principal, projectID, publicationID string) error {
	return s.withLockedProjectAccess(ctx, actor, projectID, acl.ReadProject, acl.RevokePublication, func(tx ProjectTransaction, canRevoke bool) error {
		if !canRevoke {
			return ErrForbidden
		}
		changed, err := tx.RevokePublication(ctx, publicationID)
		if err != nil || !changed {
			return err
		}
		return tx.AppendEvent(ctx, Event{Kind: acl.PublicationRevoked, ActorID: actor.ID, PublicationID: publicationID})
	})
}

func (s *Service) PublishProject(ctx context.Context, actor acl.Principal, projectID string, pages []PublicationSelection) (Publication, error) {
	validationErr := validatePublicationSelection(pages)
	var publication Publication
	err := s.withLockedProjectAccess(ctx, actor, projectID, acl.ReadProject, acl.PublishProject, func(tx ProjectTransaction, canPublish bool) error {
		if !canPublish {
			return ErrForbidden
		}
		if validationErr != nil {
			return validationErr
		}
		var err error
		publication, err = tx.CreatePublication(ctx, actor.ID, pages)
		if err != nil {
			return err
		}
		return tx.AppendEvent(ctx, Event{Kind: acl.PublicationCreated, ActorID: actor.ID, PublicationID: publication.ID})
	})
	if err != nil {
		return Publication{}, err
	}
	return publication, nil
}

func validatePublicationSelection(pages []PublicationSelection) error {
	if len(pages) == 0 || len(pages) > MaxPublicationPages {
		return ErrPublicationSelection
	}
	pageIDs := make(map[string]bool, len(pages))
	files := 0
	for _, p := range pages {
		if !compactID.MatchString(p.PageID) || p.Revision <= 0 || pageIDs[p.PageID] {
			return ErrPublicationSelection
		}
		pageIDs[p.PageID] = true
		files += len(p.VersionIDs)
		if files > MaxPublicationFiles {
			return ErrPublicationSelection
		}
		versionIDs := make(map[string]bool, len(p.VersionIDs))
		for _, id := range p.VersionIDs {
			if !compactID.MatchString(id) || versionIDs[id] {
				return ErrPublicationSelection
			}
			versionIDs[id] = true
		}
	}
	return nil
}

func (s *Service) ListPublications(ctx context.Context, beforeID string) (PublicationCatalog, error) {
	if beforeID != "" && !compactID.MatchString(beforeID) {
		return PublicationCatalog{}, ErrInvalid
	}
	items, err := s.repository.ListPublications(ctx, beforeID, publicationPageSize+1)
	if err != nil {
		return PublicationCatalog{}, err
	}
	catalog := PublicationCatalog{Items: items}
	if len(items) > publicationPageSize {
		catalog.Items = items[:publicationPageSize]
		catalog.NextBefore = catalog.Items[publicationPageSize-1].ID
	}
	return catalog, nil
}

func (s *Service) GetPublication(ctx context.Context, publicationID string) (PublicationSnapshot, error) {
	return s.repository.GetPublication(ctx, publicationID)
}

func (s *Service) OpenPublishedFile(ctx context.Context, publicationID, pageID, versionID string) (PublishedFile, io.ReadCloser, error) {
	location, err := s.repository.GetPublishedFile(ctx, publicationID, pageID, versionID)
	if err != nil {
		return PublishedFile{}, nil, err
	}
	body, err := s.openArtifactContent(ctx, location.BackendKey, location.ObjectKey, location.SizeBytes)
	return location.PublishedFile, body, err
}
