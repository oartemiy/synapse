package members

import (
	"context"
	"errors"
	"testing"

	"github.com/oartemiy/synapse/internal/acl"
	"github.com/oartemiy/synapse/internal/identity"
)

type accountsStub struct {
	calls    int
	username string
	password string
	role     acl.Role
	user     identity.User
	err      error
}

func (s *accountsStub) Create(_ context.Context, username, password string, role acl.Role) (identity.User, error) {
	s.calls++
	s.username, s.password, s.role = username, password, role
	return s.user, s.err
}

func TestCreatorCreatesMember(t *testing.T) {
	account := identity.User{ID: "participant-id", Username: "alice", Role: acl.Member}
	stub := &accountsStub{user: account}
	creator := NewCreator(stub)

	user, err := creator.Create(t.Context(), acl.Principal{ID: "admin-id", Role: acl.Admin}, "alice", "only-a-test-password")
	if err != nil || user != account {
		t.Fatalf("Create returned %+v, %v; expected %+v", user, err, account)
	}
	if stub.calls != 1 || stub.username != "alice" || stub.password != "only-a-test-password" || stub.role != acl.Member {
		t.Fatal("expected one participant account creation with the supplied credentials")
	}
}

func TestCreatorDeniesUnauthorizedActors(t *testing.T) {
	for _, test := range []struct {
		name  string
		actor acl.Principal
	}{
		{name: "member", actor: acl.Principal{ID: "member-id", Role: acl.Member}},
		{name: "unknown role", actor: acl.Principal{ID: "actor-id", Role: "unknown"}},
		{name: "missing principal"},
		{name: "administrator without identity", actor: acl.Principal{Role: acl.Admin}},
	} {
		t.Run(test.name, func(t *testing.T) {
			stub := &accountsStub{}
			creator := NewCreator(stub)
			_, err := creator.Create(t.Context(), test.actor, "alice", "only-a-test-password")
			if !errors.Is(err, ErrForbidden) {
				t.Fatalf("Create returned %v; expected ErrForbidden", err)
			}
			if stub.calls != 0 {
				t.Fatal("permission denied after calling account creation")
			}
		})
	}
}

func TestCreatorPreservesAccountErrors(t *testing.T) {
	unavailable := errors.New("account storage unavailable")
	for _, want := range []error{identity.ErrInput, identity.ErrDuplicate, unavailable} {
		t.Run(want.Error(), func(t *testing.T) {
			stub := &accountsStub{err: want}
			creator := NewCreator(stub)
			_, err := creator.Create(t.Context(), acl.Principal{ID: "admin-id", Role: acl.Admin}, "alice", "only-a-test-password")
			if !errors.Is(err, want) || stub.calls != 1 {
				t.Fatalf("Create returned %v after %d calls; expected %v after one call", err, stub.calls, want)
			}
		})
	}
}
