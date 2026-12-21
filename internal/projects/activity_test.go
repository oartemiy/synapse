package projects

import (
	"testing"

	"github.com/oartemiy/synapse/internal/acl"
)

func TestPermissionChange(t *testing.T) {
	levels := []acl.FileAccess{acl.Inherit, acl.View, acl.Edit, acl.Deny}
	expected := [][]acl.EventKind{
		{"", acl.PermissionGranted, acl.PermissionGranted, acl.PermissionRevoked},
		{acl.PermissionReset, "", acl.PermissionChanged, acl.PermissionRevoked},
		{acl.PermissionReset, acl.PermissionChanged, "", acl.PermissionRevoked},
		{acl.PermissionReset, acl.PermissionGranted, acl.PermissionGranted, ""},
	}
	for i, before := range levels {
		for j, after := range levels {
			if got := permissionChange(before, after); got != expected[i][j] {
				t.Errorf("%s -> %s: %s", before, after, got)
			}
		}
	}
}
