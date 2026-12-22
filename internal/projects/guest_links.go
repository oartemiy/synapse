package projects

import (
	"context"
	"errors"
	"io"
	"regexp"
	"time"

	"github.com/oartemiy/synapse/internal/acl"
	"github.com/oartemiy/synapse/internal/identity"
)

const (
	DefaultGuestDays = 7
	MaxGuestDays     = 30
	MaxGuestFiles    = 100
	GuestHistorySize = 50
)

var (
	guestSecret        = regexp.MustCompile("^[0-9a-f]{64}$")
	ErrGuestLinkExists = errors.New("guest link already issued")
)

type GuestSelection struct {
	PageID     string
	Revision   int64
	VersionIDs []string
	TTLDays    int32
}

type IssuedGuestLink struct {
	ID        string    `json:"id"`
	ExpiresAt time.Time `json:"expires_at"`
	Secret    string    `json:"-"`
}

type GuestLinkOption struct {
	Title, Content string
	Revision       int64
	Files          []PublishedFile
}

type GuestFileInfo struct {
	Filename      string `json:"filename"`
	VersionNumber int64  `json:"version_number"`
	Deleted       bool   `json:"deleted,omitempty"`
}

type ManagedGuestLink struct {
	ID        string          `json:"id"`
	Title     string          `json:"title"`
	Revision  int64           `json:"revision"`
	CreatedAt time.Time       `json:"created_at"`
	ExpiresAt time.Time       `json:"expires_at"`
	RevokedAt *time.Time      `json:"revoked_at"`
	Status    string          `json:"status"`
	Files     []GuestFileInfo `json:"files"`
}

type GuestHistory struct {
	Items      []ManagedGuestLink `json:"items"`
	NextBefore string             `json:"next_before,omitempty"`
}

// The first query in the read snapshot supplies the database clock.
func GuestLinkActive(checkedAt, expiresAt time.Time, revoked bool) bool {
	return !revoked && checkedAt.Before(expiresAt)
}

func (s *Service) GuestOptions(ctx context.Context, actor acl.Principal, projectID, pageID string) (GuestLinkOption, error) {
	if !compactID.MatchString(pageID) {
		return GuestLinkOption{}, ErrInvalid
	}
	return s.repository.GuestOptions(ctx, actor, projectID, pageID)
}

func (s *Service) GuestLinks(ctx context.Context, actor acl.Principal, projectID, before string) (GuestHistory, error) {
	if before != "" && !compactID.MatchString(before) {
		return GuestHistory{}, ErrInvalid
	}
	return s.repository.GuestLinks(ctx, actor, projectID, before)
}

func (g GuestSelection) valid() bool {
	if g.TTLDays < 1 || g.TTLDays > MaxGuestDays || g.VersionIDs == nil || len(g.VersionIDs) > MaxGuestFiles {
		return false
	}
	return validSnapshotSelection(g.PageID, g.Revision, g.VersionIDs)
}

func (s *Service) IssueGuestLink(ctx context.Context, actor acl.Principal, projectID, key string, selection GuestSelection) (IssuedGuestLink, error) {
	var result IssuedGuestLink
	secret := identity.RandomToken()
	err := s.withLockedProjectAccess(ctx, actor, projectID, acl.ReadProject, acl.ManageGuestLinks, func(tx ProjectTransaction, allowed bool) error {
		if !allowed {
			return ErrForbidden
		}
		if !compactID.MatchString(key) || !selection.valid() {
			return ErrInvalid
		}
		var err error
		result, err = tx.CreateGuestLink(ctx, actor.ID, key, identity.Digest(secret), selection)
		return err
	})
	if errors.Is(err, ErrGuestLinkExists) {
		return IssuedGuestLink{ID: result.ID}, err
	}
	if err != nil {
		return IssuedGuestLink{}, err
	}
	result.Secret = secret
	return result, nil
}

func (s *Service) RevokeGuestLink(ctx context.Context, actor acl.Principal, projectID, linkID string) error {
	return s.withLockedProjectAccess(ctx, actor, projectID, acl.ReadProject, acl.ManageGuestLinks, func(tx ProjectTransaction, allowed bool) error {
		if !allowed {
			return ErrForbidden
		}
		return tx.RevokeGuestLink(ctx, linkID)
	})
}

func (s *Service) GuestPage(ctx context.Context, secret string) (PublishedPage, error) {
	if !guestSecret.MatchString(secret) {
		return PublishedPage{}, ErrNotFound
	}
	return s.repository.GuestPage(ctx, identity.Digest(secret))
}

func (s *Service) OpenGuestFile(ctx context.Context, secret, versionID string) (PublishedFile, io.ReadCloser, error) {
	if !guestSecret.MatchString(secret) || !compactID.MatchString(versionID) {
		return PublishedFile{}, nil, ErrNotFound
	}
	location, err := s.repository.GuestFile(ctx, identity.Digest(secret), versionID)
	if err != nil {
		return PublishedFile{}, nil, err
	}
	return s.openSnapshotFile(ctx, location)
}
