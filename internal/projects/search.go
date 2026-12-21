package projects

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/oartemiy/synapse/internal/acl"
)

const (
	SearchPage     = "page"
	SearchArtifact = "artifact"
)

type SearchQuery struct {
	Text                 string
	BeforeKind, BeforeID string
	Limit                int32
}

type SearchItem struct {
	Kind     string         `json:"type"`
	ID       string         `json:"id"`
	Title    string         `json:"title"`
	Snippet  string         `json:"snippet,omitempty"`
	Filename string         `json:"filename,omitempty"`
	Rule     acl.FileAccess `json:"-"`
}

type SearchResults struct {
	Project    Project
	Items      []SearchItem
	NextCursor string
}

func parseSearch(text, limit, cursor string) (SearchQuery, error) {
	q := SearchQuery{Text: strings.TrimSpace(text), Limit: 20}
	if q.Text == "" || !utf8.ValidString(text) || utf8.RuneCountInString(q.Text) > 120 || strings.IndexFunc(text, unicode.IsControl) >= 0 {
		return SearchQuery{}, ErrInvalid
	}
	if limit != "" {
		n, err := strconv.ParseInt(limit, 10, 32)
		if err != nil || n < 1 || n > 50 {
			return SearchQuery{}, ErrInvalid
		}
		q.Limit = int32(n)
	}
	if cursor != "" {
		q.BeforeKind, q.BeforeID, _ = strings.Cut(cursor, ".")
		if (q.BeforeKind != SearchPage && q.BeforeKind != SearchArtifact) || !compactID.MatchString(q.BeforeID) {
			return SearchQuery{}, ErrInvalid
		}
	}
	return q, nil
}

func (s *Service) Search(ctx context.Context, actor acl.Principal, projectID, text, limit, cursor string) (SearchResults, error) {
	q, err := parseSearch(text, limit, cursor)
	if err != nil {
		return SearchResults{}, err
	}
	rel, items, err := s.repository.SearchMaterials(ctx, projectID, actor.ID, q)
	if err != nil {
		return SearchResults{}, err
	}
	if !acl.CanAccessProject(actor, rel.OwnerID, rel.Role, acl.ReadProject) {
		return SearchResults{}, ErrNotFound
	}
	// SQL applies visibility before LIMIT. Fail closed if a new policy diverges.
	for i := range items {
		item := &items[i]
		if item.Kind == SearchPage && acl.CanAccessProject(actor, rel.OwnerID, rel.Role, acl.ReadPage) {
			continue
		}
		if item.Kind == SearchArtifact && acl.ArtifactRights(actor, rel.OwnerID, rel.Role, item.Rule).Read {
			continue
		}
		return SearchResults{}, errors.New("search visibility differs from ACL")
	}
	result := SearchResults{Project: rel.Project, Items: items}
	if len(items) > int(q.Limit) {
		result.Items = items[:q.Limit]
		last := items[q.Limit-1]
		result.NextCursor = last.Kind + "." + last.ID
	}
	return result, nil
}
