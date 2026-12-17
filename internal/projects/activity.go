package projects

import (
	"context"
	"errors"
	"time"

	"github.com/oartemiy/synapse/internal/acl"
)

// Event stores only the transition. Labels and access decisions are resolved at read time.
type Event struct {
	Kind                              acl.EventKind
	ActorID, SubjectUserID            string
	PageID, ArtifactID, PublicationID string
	Revision, VersionNumber           int64
	RuleBefore, RuleAfter             acl.FileAccess
	RoleBefore, RoleAfter             acl.ProjectRole
}

func permissionChange(before, after acl.FileAccess) acl.EventKind {
	switch {
	case before == after:
		return ""
	case after == acl.Inherit:
		return acl.PermissionReset
	case after == acl.Deny:
		return acl.PermissionRevoked
	case before == acl.Deny || before == acl.Inherit:
		return acl.PermissionGranted
	default:
		return acl.PermissionChanged
	}
}

type ActivityItem struct {
	Event
	Cursor                        string
	RecordedAt                    time.Time
	ActorName, SubjectName, Label string
	Rule                          acl.FileAccess
	Deleted                       bool
}

type Activity struct {
	Project    Project
	Items      []ActivityItem
	NextCursor *string
}

func (s *Service) ListActivity(ctx context.Context, actor acl.Principal, projectID, limit, cursor string) (Activity, error) {
	count, err := projectPageSize(limit)
	if err != nil || (cursor != "" && !compactID.MatchString(cursor)) {
		return Activity{}, ErrInvalid
	}
	rel, items, err := s.repository.ListProjectEvents(ctx, projectID, actor.ID, cursor, count+1)
	if err != nil {
		return Activity{}, err
	}
	if !acl.CanAccessProject(actor, rel.OwnerID, rel.Role, acl.ReadProject) {
		return Activity{}, ErrNotFound
	}
	for i := range items {
		item := &items[i]
		if !acl.CanReadEvent(actor, rel.OwnerID, rel.Role, item.Kind, item.Rule, item.Deleted) {
			return Activity{}, errors.New("activity visibility differs from ACL")
		}
	}
	result := Activity{Project: rel.Project, Items: items}
	if len(items) > int(count) {
		result.Items = items[:count]
		result.NextCursor = &items[count-1].Cursor
	}
	return result, nil
}
