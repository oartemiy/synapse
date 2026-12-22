package projects

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/oartemiy/synapse/internal/acl"
)

const (
	PageTitleLimit   = 120
	PageContentLimit = 64 * 1024
)

var (
	ErrInvalidPage      = errors.New("page title must be 1–120 characters on one line and text must fit in 64 KiB")
	ErrPagePrecondition = errors.New("the current page revision is required")
	ErrPageConflict     = errors.New("the page has changed since it was opened")
)

type Page struct {
	ID        string `json:"id"`
	ProjectID string `json:"project_id"`
	Title     string `json:"title"`
	Content   string `json:"content"`
	Revision  int64  `json:"-"`
}

type PageSummary struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

type PageDraft struct {
	Title   string
	Content string
}

type PageVersion struct {
	PageID   string
	Revision int64
}

type ProjectPages struct {
	Project
	Pages                                                                     []PageSummary
	CanEdit, CanInvite, CanPublish, CanRevokePublication, CanManageGuestLinks bool
}

type PageAccess struct {
	Page
	CanEdit bool
}

func (s *Service) ListPages(ctx context.Context, actor acl.Principal, projectID string) (ProjectPages, error) {
	row, err := s.repository.ListProjectPages(ctx, projectID, actor.ID)
	if err != nil {
		return ProjectPages{}, err
	}
	if !row.can(actor, acl.ReadPage) {
		return ProjectPages{}, ErrNotFound
	}
	return ProjectPages{
		Project: row.Project, Pages: row.Pages,
		CanEdit:              row.can(actor, acl.EditPage),
		CanInvite:            row.can(actor, acl.ManageProjectMembers),
		CanManageGuestLinks:  row.can(actor, acl.ManageGuestLinks),
		CanPublish:           row.can(actor, acl.PublishProject),
		CanRevokePublication: row.can(actor, acl.RevokePublication),
	}, nil
}

// GetPage checks the stored project and the actor's relationship in one database snapshot.
// expectedProjectID is optional for callers with a page ID only.
func (s *Service) GetPage(ctx context.Context, actor acl.Principal, pageID, expectedProjectID string) (Page, error) {
	access, err := s.GetPageAccess(ctx, actor, pageID, expectedProjectID)
	return access.Page, err
}

func (s *Service) GetPageAccess(ctx context.Context, actor acl.Principal, pageID, expectedProjectID string) (PageAccess, error) {
	row, err := s.repository.GetPageRelationship(ctx, pageID, expectedProjectID, actor.ID)
	if err != nil {
		return PageAccess{}, err
	}
	if !acl.CanAccessProject(actor, row.OwnerID, row.Role, acl.ReadPage) {
		return PageAccess{}, ErrNotFound
	}
	return PageAccess{
		Page: row.Page, CanEdit: acl.CanAccessProject(actor, row.OwnerID, row.Role, acl.EditPage),
	}, nil
}

func (s *Service) GetPageForEdit(ctx context.Context, actor acl.Principal, pageID, projectID string) (Page, error) {
	access, err := s.GetPageAccess(ctx, actor, pageID, projectID)
	if err != nil {
		return Page{}, err
	}
	if !access.CanEdit {
		return Page{}, ErrForbidden
	}
	return access.Page, nil
}

func (s *Service) CreatePage(ctx context.Context, actor acl.Principal, projectID string, draft PageDraft) (Page, error) {
	value, validationErr := normalizePageDraft(draft)
	var created Page
	err := s.withLockedProjectAccess(ctx, actor, projectID, acl.ReadPage, acl.EditPage, func(tx ProjectTransaction, canEdit bool) error {
		if !canEdit {
			return ErrForbidden
		}
		if validationErr != nil {
			return validationErr
		}
		var err error
		created, err = tx.CreatePage(ctx, value)
		if err != nil {
			return err
		}
		return tx.AppendEvent(ctx, Event{Kind: acl.PageCreated, ActorID: actor.ID, PageID: created.ID, Revision: created.Revision})
	})
	if err != nil {
		return Page{}, err
	}
	return created, nil
}

func (s *Service) UpdatePage(ctx context.Context, actor acl.Principal, projectID, pageID string, draft PageDraft, expected *PageVersion) error {
	if pageID == "" {
		return ErrNotFound
	}
	value, validationErr := normalizePageDraft(draft)
	return s.withLockedProjectAccess(ctx, actor, projectID, acl.ReadPage, acl.EditPage, func(tx ProjectTransaction, canEdit bool) error {
		revision, changed, err := tx.PageEditState(ctx, pageID, value)
		if err != nil {
			return err
		}
		if !canEdit {
			return ErrForbidden
		}
		if validationErr != nil {
			return validationErr
		}
		if expected == nil {
			return ErrPagePrecondition
		}
		if expected.PageID != pageID || expected.Revision != revision {
			return ErrPageConflict
		}
		if !changed {
			return nil
		}
		next, err := tx.UpdatePage(ctx, pageID, value, revision)
		if err != nil {
			return err
		}
		return tx.AppendEvent(ctx, Event{Kind: acl.PageUpdated, ActorID: actor.ID, PageID: pageID, Revision: next})
	})
}

func normalizePageDraft(draft PageDraft) (PageDraft, error) {
	draft.Title = strings.TrimSpace(draft.Title)
	draft.Content = lineEndings.Replace(draft.Content)
	if draft.Title == "" || !utf8.ValidString(draft.Title) || utf8.RuneCountInString(draft.Title) > PageTitleLimit ||
		!utf8.ValidString(draft.Content) || len(draft.Content) > PageContentLimit ||
		strings.ContainsAny(draft.Title, "\x00\r\n") || strings.ContainsRune(draft.Content, 0) {
		return PageDraft{}, ErrInvalidPage
	}
	return draft, nil
}
