package projects

import (
	"context"

	"github.com/oartemiy/synapse/internal/acl"
)

type Page struct {
	ID        string `json:"id"`
	ProjectID string `json:"project_id"`
	Title     string `json:"title"`
	Content   string `json:"content"`
}

// GetPage checks the page's stored project and the actor's current relationship
// in one database snapshot. expectedProjectID is optional for callers with a page ID only.
func (s *Service) GetPage(ctx context.Context, actor acl.Principal, pageID, expectedProjectID string) (Page, error) {
	row, err := s.repository.GetPageRelationship(ctx, pageID, actor.ID)
	if err != nil {
		return Page{}, err
	}
	if (expectedProjectID != "" && row.ProjectID != expectedProjectID) ||
		!acl.CanAccessProject(actor, row.OwnerID, row.Role, acl.ReadPage) {
		return Page{}, ErrNotFound
	}
	return row.Page, nil
}
