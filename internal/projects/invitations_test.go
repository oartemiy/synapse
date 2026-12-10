package projects

import (
	"errors"
	"testing"

	"github.com/oartemiy/synapse/internal/acl"
)

func TestInvitationAccessRejectsUnsupportedPortalRole(t *testing.T) {
	// A malformed principal must be rejected before reading the repository.
	service := NewWithRepository(nil)
	actor := acl.Principal{ID: "00000000000000000000000000000001", Role: "external"}

	if _, err := service.ListInvitations(t.Context(), actor); !errors.Is(err, ErrForbidden) {
		t.Fatalf("list invitations: got %v, want forbidden", err)
	}
	if _, err := service.AcceptInvitation(t.Context(), actor, "00000000000000000000000000000002"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("accept invitation: got %v, want not found", err)
	}
}
