package portal

import (
	"net/http"
	"net/url"
	"time"

	"github.com/oartemiy/synapse/internal/acl"
	"github.com/oartemiy/synapse/internal/projects"
)

type activityUser struct {
	Username string `json:"username"`
}

type activityObject struct {
	Type    string  `json:"type"`
	ID      string  `json:"id"`
	Label   string  `json:"label"`
	Href    *string `json:"href"`
	Deleted bool    `json:"deleted,omitempty"`
}

type activityEntry struct {
	Type          acl.EventKind   `json:"type"`
	RecordedAt    time.Time       `json:"recorded_at"`
	Actor         activityUser    `json:"actor"`
	Object        activityObject  `json:"object"`
	Subject       *activityUser   `json:"subject,omitempty"`
	Revision      int64           `json:"revision,omitempty"`
	VersionNumber int64           `json:"version_number,omitempty"`
	RuleBefore    acl.FileAccess  `json:"rule_before,omitempty"`
	RuleAfter     acl.FileAccess  `json:"rule_after,omitempty"`
	RoleBefore    acl.ProjectRole `json:"role_before,omitempty"`
	RoleAfter     acl.ProjectRole `json:"role_after,omitempty"`
}

var activityActions = map[acl.EventKind]string{
	acl.GitLabPush: "pushed to", acl.PageCreated: "created page", acl.PageUpdated: "updated page",
	acl.ArtifactAdded: "added file", acl.ArtifactVersionAdded: "uploaded a version of",
	acl.ArtifactDetailsUpdated: "updated details of", acl.ArtifactDeleted: "deleted file",
	acl.PermissionGranted: "set access to", acl.PermissionChanged: "changed access to",
	acl.PermissionRevoked: "denied access to", acl.PermissionReset: "restored inherited access to",
	acl.MemberJoined: "joined the project", acl.MemberRoleChanged: "changed the role of", acl.MemberRevoked: "removed",
	acl.PublicationCreated: "published", acl.PublicationRevoked: "revoked",
}

func (entry *activityEntry) Action() string { return activityActions[entry.Type] }

// Keep cursor positions, current ACL inputs and internal IDs out of the response.
func presentActivity(projectID string, item *projects.ActivityItem) activityEntry {
	entry := activityEntry{
		Type: item.Kind, RecordedAt: item.RecordedAt, Actor: activityUser{Username: item.ActorName},
		Revision: item.Revision, VersionNumber: item.VersionNumber, RuleBefore: item.RuleBefore,
		RuleAfter: item.RuleAfter, RoleBefore: item.RoleBefore, RoleAfter: item.RoleAfter,
	}
	obj := activityObject{Label: item.Label, Deleted: item.Deleted}
	switch {
	case item.Kind == acl.GitLabPush:
		obj.Type, obj.ID = "repository", projectID
		path := "/projects/" + projectID + "/gitlab"
		obj.Href = &path
	case item.PageID != "":
		obj.Type, obj.ID = "page", item.PageID
		path := projectPagePath(projectID, item.PageID)
		obj.Href = &path
	case item.ArtifactID != "":
		obj.Type, obj.ID = "artifact", item.ArtifactID
		if !item.Deleted {
			path := artifactPath(projectID, item.ArtifactID) + "/versions"
			obj.Href = &path
		}
		if item.SubjectName != "" {
			entry.Subject = &activityUser{Username: item.SubjectName}
		}
	case item.PublicationID != "":
		obj.Type, obj.ID, obj.Label = "publication", item.PublicationID, "Snapshot"
	default:
		obj.Type, obj.ID = "membership", item.SubjectUserID
	}
	entry.Object = obj
	return entry
}

func (p *handler) activity(w http.ResponseWriter, r *http.Request) {
	session, ok := p.require(w, r)
	if !ok {
		return
	}
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || !validQueryValues(q, "limit", "cursor") {
		projectError(w, projects.ErrInvalid)
		return
	}
	feed, err := p.projects.ListActivity(r.Context(), session.Principal(), r.PathValue("project"), q.Get("limit"), q.Get("cursor"))
	if err != nil {
		projectError(w, err)
		return
	}
	items := make([]activityEntry, len(feed.Items))
	for i := range feed.Items {
		items[i] = presentActivity(feed.Project.ID, &feed.Items[i])
	}
	if r.Pattern == activityAPI {
		writeJSON(w, http.StatusOK, struct {
			Items      []activityEntry `json:"items"`
			NextCursor *string         `json:"next_cursor"`
		}{items, feed.NextCursor})
		return
	}
	var next string
	if feed.NextCursor != nil {
		values := url.Values{"cursor": {*feed.NextCursor}}
		if q.Has("limit") {
			values.Set("limit", q.Get("limit"))
		}
		next = "/projects/" + feed.Project.ID + "/activity?" + values.Encode()
	}
	page(w, http.StatusOK, "activity", struct {
		Project projects.Project
		Items   []activityEntry
		Next    string
		Older   bool
	}{feed.Project, items, next, q.Has("cursor")})
}
