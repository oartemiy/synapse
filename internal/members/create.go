package members

import (
	"context"
	"errors"

	"github.com/oartemiy/synapse/internal/acl"
	"github.com/oartemiy/synapse/internal/identity"
)

var ErrForbidden = errors.New("member creation forbidden")

type AccountCreator interface {
	Create(ctx context.Context, username, password string, role acl.Role) (identity.User, error)
}

type Creator struct {
	accounts AccountCreator
}

func NewCreator(accounts AccountCreator) Creator {
	return Creator{accounts: accounts}
}

func CanCreate(actor acl.Principal) bool {
	return acl.Allowed(actor, acl.CreateUser, "")
}

func (c Creator) Create(ctx context.Context, actor acl.Principal, username, password string) (identity.User, error) {
	if !CanCreate(actor) {
		return identity.User{}, ErrForbidden
	}
	return c.accounts.Create(ctx, username, password, acl.Member)
}
