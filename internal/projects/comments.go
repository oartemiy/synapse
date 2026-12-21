package projects

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/oartemiy/synapse/internal/acl"
)

var (
	ErrMaterialChanged = errors.New("material changed")
	ErrCommentKey      = errors.New("comment request key reused")
)

type CommentTarget struct{ ProjectID, PageID, ArtifactID string }

func (t CommentTarget) valid() bool {
	return compactID.MatchString(t.ProjectID) &&
		((t.ArtifactID == "" && compactID.MatchString(t.PageID)) || (t.PageID == "" && compactID.MatchString(t.ArtifactID)))
}

type CommentDraft struct {
	Text          string `json:"text"`
	Revision      int64  `json:"revision,omitempty"`
	VersionNumber int64  `json:"version_number,omitempty"`
}

type CommentAuthor struct {
	Username string `json:"username"`
}

type Comment struct {
	ID        string        `json:"id"`
	CreatedAt time.Time     `json:"created_at"`
	Author    CommentAuthor `json:"author"`
	CommentDraft
}

type Discussion struct {
	Revision      int64     `json:"revision,omitempty"`
	VersionNumber int64     `json:"version_number,omitempty"`
	CanComment    bool      `json:"can_comment"`
	Items         []Comment `json:"items"`
	NextBefore    string    `json:"next_before,omitempty"`
}

type CommentWindow struct {
	Limit      int32
	Before, At string
}

func (s *Service) ListComments(ctx context.Context, actor acl.Principal, t CommentTarget, w CommentWindow) (Discussion, error) {
	if !t.valid() {
		return Discussion{}, ErrNotFound
	}
	if w.Limit < 1 || w.Limit > 50 || (w.Before != "" && w.At != "") {
		return Discussion{}, ErrInvalid
	}
	result, err := s.repository.ReadDiscussion(ctx, actor, t, w)
	if err != nil {
		return Discussion{}, err
	}
	if len(result.Items) > int(w.Limit) {
		result.Items = result.Items[:w.Limit]
		result.NextBefore = result.Items[w.Limit-1].ID
	}
	return result, nil
}

func normalizeComment(text string) (string, error) {
	if !utf8.ValidString(text) {
		return "", ErrInvalid
	}
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	visible := false
	for _, r := range text {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return "", ErrInvalid
		}
		if !unicode.IsSpace(r) && !unicode.Is(unicode.Cf, r) {
			visible = true
		}
	}
	text = strings.TrimSpace(text)
	if !visible || utf8.RuneCountInString(text) > 4000 {
		return "", ErrInvalid
	}
	return text, nil
}

// CreateComment returns created=false on an authorized replay, including after a new version.
func (s *Service) CreateComment(ctx context.Context, actor acl.Principal, t CommentTarget, key string, draft CommentDraft) (Comment, bool, error) {
	if !t.valid() {
		return Comment{}, false, ErrNotFound
	}
	var result Comment
	var created bool
	save := func(tx ProjectTransaction, allowed bool, revision, version int64) error {
		if !allowed {
			return ErrForbidden
		}
		text, err := normalizeComment(draft.Text)
		if err != nil || !compactID.MatchString(key) ||
			(t.PageID != "" && (draft.Revision <= 0 || draft.VersionNumber != 0)) ||
			(t.ArtifactID != "" && (draft.VersionNumber <= 0 || draft.Revision != 0)) {
			return ErrInvalid
		}
		draft.Text = text
		target, prev, err := tx.FindCommentRequest(ctx, actor.ID, key)
		if err == nil {
			if target != t || prev.CommentDraft != draft {
				return ErrCommentKey
			}
			result = prev
			return nil
		}
		if !errors.Is(err, ErrNotFound) {
			return err
		}
		if draft.Revision != revision || draft.VersionNumber != version {
			return ErrMaterialChanged
		}
		result, err = tx.InsertComment(ctx, t, actor.ID, key, draft)
		created = err == nil
		return err
	}
	var err error
	if t.PageID != "" {
		err = s.withLockedProjectAccess(ctx, actor, t.ProjectID, acl.ReadPage, acl.CommentMaterial, func(tx ProjectTransaction, allowed bool) error {
			n, err := tx.PageRevision(ctx, t.PageID)
			if err != nil {
				return err
			}
			return save(tx, allowed, n, 0)
		})
	} else {
		err = s.withLockedArtifact(ctx, actor, t.ProjectID, t.ArtifactID, func(tx ProjectTransaction, file ArtifactRelationship, _ acl.FileRights) error {
			return save(tx, acl.CanAccessProject(actor, file.OwnerID, file.Role, acl.CommentMaterial), 0, file.VersionNumber)
		})
	}
	if err != nil {
		return Comment{}, false, err
	}
	return result, created, nil
}
