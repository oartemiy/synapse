package acl

import "testing"

func TestFileRights(t *testing.T) {
	all := FileRights{Read: true, Edit: true, Manage: true, ChooseStorage: true, Move: true, Attach: true, Comment: true}
	if got := ArtifactRights(Principal{ID: "owner"}, "owner", "", Deny); got != all {
		t.Fatalf("owner: %+v", got)
	}
	read := FileRights{Read: true}
	edit := FileRights{Read: true, Edit: true}
	full := all
	full.Manage = false
	for _, tc := range []struct {
		role ProjectRole
		rule FileAccess
		want FileRights
	}{
		{Viewer, Inherit, read}, {Viewer, View, read}, {Viewer, Edit, edit}, {Viewer, Deny, FileRights{}},
		{Editor, Inherit, full}, {Editor, View, FileRights{Read: true, Attach: true, Comment: true}}, {Editor, Edit, full}, {Editor, Deny, FileRights{}},
		{"", Edit, FileRights{}}, {Editor, "invalid", FileRights{}},
	} {
		if got := ArtifactRights(Principal{ID: "member"}, "owner", tc.role, tc.rule); got != tc.want {
			t.Errorf("%s/%s: %+v, want %+v", tc.role, tc.rule, got, tc.want)
		}
	}
}
