package acl

import "testing"

func TestProjectRolePolicy(t *testing.T) {
	cases := []struct {
		name  string
		actor Principal
		role  ProjectRole
		want  []ProjectAction
	}{
		{"outsider", Principal{ID: "outsider"}, "", nil},
		{"viewer", Principal{ID: "member"}, Viewer, []ProjectAction{ReadProject, ReadPage, ReadArtifact}},
		{"editor", Principal{ID: "member"}, Editor, []ProjectAction{ReadProject, ReadPage, EditPage, CommentMaterial, ReadArtifact, UploadArtifact, MoveArtifact, AttachArtifact}},
		{"owner", Principal{ID: "owner"}, "", []ProjectAction{ReadProject, ReadPage, EditPage, CommentMaterial, ReadArtifact, UploadArtifact, MoveArtifact, AttachArtifact, PublishProject, RevokePublication, ManageProjectMembers, ManageGuestLinks}},
		{"unknown project role", Principal{ID: "member"}, "unknown", nil},
		{"forged owner role", Principal{ID: "member"}, owner, nil},
		{"anonymous", Principal{}, Editor, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			expected := make(map[ProjectAction]bool, len(tc.want))
			for _, action := range tc.want {
				expected[action] = true
			}
			for _, action := range []ProjectAction{ReadProject, ReadPage, EditPage, CommentMaterial, ReadArtifact, UploadArtifact, MoveArtifact, AttachArtifact, PublishProject, RevokePublication, ManageProjectMembers, ManageGuestLinks, "unknown"} {
				if got := CanAccessProject(tc.actor, "owner", tc.role, action); got != expected[action] {
					t.Errorf("action %q: got %t, want %t", action, got, expected[action])
				}
			}
		})
	}
}
