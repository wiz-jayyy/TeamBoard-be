// Package service holds business logic and permission checks.
// It knows nothing about HTTP or Gin.
package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/wiz-jayyy/TeamBoard-be/internal/apperr"
	"github.com/wiz-jayyy/TeamBoard-be/internal/repository"
)

// Role is a user's role inside one workspace.
type Role string

const (
	RoleViewer Role = "viewer" // read only
	RoleMember Role = "member" // + create and edit lists, cards, comments
	RoleAdmin  Role = "admin"  // + delete boards, invite and remove members
	RoleOwner  Role = "owner"  // + change roles, delete the workspace
)

var roleRank = map[Role]int{RoleViewer: 1, RoleMember: 2, RoleAdmin: 3, RoleOwner: 4}

func (r Role) AtLeast(min Role) bool { return roleRank[r] >= roleRank[min] }

// Scope is where a resource lives, plus the current user's role there.
type Scope struct {
	repository.Scope
	Role Role
}

// Access answers "may this user do this to that resource?".
//
// Every check resolves the resource's workspace first (from the database,
// never from the request), so a user cannot reach another workspace's data
// by changing IDs in the URL (an IDOR attack). Non-members get "not found"
// rather than "forbidden", so they cannot even learn that the ID exists.
type Access struct {
	members repository.MemberRepository
	scopes  repository.ScopeRepository
}

func NewAccess(members repository.MemberRepository, scopes repository.ScopeRepository) *Access {
	return &Access{members: members, scopes: scopes}
}

func (a *Access) check(ctx context.Context, s repository.Scope, err error, userID uint, min Role) (Scope, error) {
	if err != nil {
		return Scope{}, err
	}
	role, err := a.members.GetRole(ctx, s.WorkspaceID, userID)
	if errors.Is(err, apperr.ErrNotFound) {
		return Scope{}, apperr.ErrNotFound
	}
	if err != nil {
		return Scope{}, err
	}
	if !Role(role).AtLeast(min) {
		return Scope{}, fmt.Errorf("%w: requires the %s role or higher", apperr.ErrForbidden, min)
	}
	return Scope{Scope: s, Role: Role(role)}, nil
}

func (a *Access) Workspace(ctx context.Context, userID, id uint, min Role) (Scope, error) {
	s, err := a.scopes.Workspace(ctx, id)
	return a.check(ctx, s, err, userID, min)
}

func (a *Access) Board(ctx context.Context, userID, id uint, min Role) (Scope, error) {
	s, err := a.scopes.Board(ctx, id)
	return a.check(ctx, s, err, userID, min)
}

func (a *Access) List(ctx context.Context, userID, id uint, min Role) (Scope, error) {
	s, err := a.scopes.List(ctx, id)
	return a.check(ctx, s, err, userID, min)
}

func (a *Access) Card(ctx context.Context, userID, id uint, min Role) (Scope, error) {
	s, err := a.scopes.Card(ctx, id)
	return a.check(ctx, s, err, userID, min)
}

func (a *Access) Comment(ctx context.Context, userID, id uint, min Role) (Scope, error) {
	s, err := a.scopes.Comment(ctx, id)
	return a.check(ctx, s, err, userID, min)
}

func (a *Access) Attachment(ctx context.Context, userID, id uint, min Role) (Scope, error) {
	s, err := a.scopes.Attachment(ctx, id)
	return a.check(ctx, s, err, userID, min)
}
