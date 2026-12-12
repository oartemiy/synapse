package acl

import "testing"

func TestProjectRolePolicy(t *testing.T) {
	cases := []struct {
		name  string
		actor Principal
		role  ProjectRole
		want  []ProjectAction
	}{
		{"viewer", Principal{ID: "member", Role: Member}, Viewer, []ProjectAction{ReadProject, ReadPage}},
		{"editor", Principal{ID: "member", Role: Member}, Editor, []ProjectAction{ReadProject, ReadPage, EditPage}},
		{"owner", Principal{ID: "owner", Role: Member}, "", []ProjectAction{ReadProject, ReadPage, EditPage, PublishProject, RevokePublication, ManageProjectMembers, RevokeProjectMember}},
		{"administrator", Principal{ID: "admin", Role: Admin}, "", []ProjectAction{RevokeProjectMember}},
		{"administrator with membership", Principal{ID: "admin", Role: Admin}, Viewer, []ProjectAction{ReadProject, ReadPage, RevokeProjectMember}},
		{"unknown global role", Principal{ID: "owner", Role: "unknown"}, Editor, nil},
		{"unknown project role", Principal{ID: "member", Role: Member}, "unknown", nil},
		{"forged owner role", Principal{ID: "member", Role: Member}, owner, nil},
		{"anonymous", Principal{}, Editor, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			expected := make(map[ProjectAction]bool, len(tc.want))
			for _, action := range tc.want {
				expected[action] = true
			}
			for _, action := range []ProjectAction{ReadProject, ReadPage, EditPage, PublishProject, RevokePublication, ManageProjectMembers, RevokeProjectMember, "unknown"} {
				if got := CanAccessProject(tc.actor, "owner", tc.role, action); got != expected[action] {
					t.Errorf("action %q: got %t, want %t", action, got, expected[action])
				}
			}
		})
	}
}
