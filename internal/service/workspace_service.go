package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/wiz-jayyy/TeamBoard-be/internal/apperr"
	"github.com/wiz-jayyy/TeamBoard-be/internal/auth"
	"github.com/wiz-jayyy/TeamBoard-be/internal/models"
	"github.com/wiz-jayyy/TeamBoard-be/internal/repository"
)

const invitationTTL = 7 * 24 * time.Hour

type WorkspaceService struct {
	workspaces repository.WorkspaceRepository
	members    repository.MemberRepository
	invites    repository.InvitationRepository
	users      repository.UserRepository
	access     *Access
	emitter    *Emitter
	emails     *Emails
}

func NewWorkspaceService(ws repository.WorkspaceRepository, m repository.MemberRepository,
	inv repository.InvitationRepository, users repository.UserRepository,
	access *Access, emitter *Emitter, emails *Emails,
) *WorkspaceService {
	return &WorkspaceService{workspaces: ws, members: m, invites: inv, users: users, access: access, emitter: emitter, emails: emails}
}

func (s *WorkspaceService) List(ctx context.Context, userID uint) ([]repository.WorkspaceWithRole, error) {
	return s.workspaces.ListForUser(ctx, userID)
}

func (s *WorkspaceService) Create(ctx context.Context, userID uint, name string) (*repository.WorkspaceWithRole, error) {
	name, err := cleanText("name", name, 1, 80)
	if err != nil {
		return nil, err
	}
	ws := &models.Workspace{Name: name, OwnerID: userID}
	if err := s.workspaces.Create(ctx, ws); err != nil {
		return nil, err
	}
	return &repository.WorkspaceWithRole{Workspace: *ws, Role: string(RoleOwner)}, nil
}

func (s *WorkspaceService) Get(ctx context.Context, userID, wsID uint) (*repository.WorkspaceWithRole, error) {
	scope, err := s.access.Workspace(ctx, userID, wsID, RoleViewer)
	if err != nil {
		return nil, err
	}
	ws, err := s.workspaces.GetByID(ctx, wsID)
	if err != nil {
		return nil, err
	}
	return &repository.WorkspaceWithRole{Workspace: *ws, Role: string(scope.Role)}, nil
}

func (s *WorkspaceService) Rename(ctx context.Context, userID, wsID uint, name string) (*repository.WorkspaceWithRole, error) {
	if _, err := s.access.Workspace(ctx, userID, wsID, RoleAdmin); err != nil {
		return nil, err
	}
	name, err := cleanText("name", name, 1, 80)
	if err != nil {
		return nil, err
	}
	if err := s.workspaces.Rename(ctx, wsID, name); err != nil {
		return nil, err
	}
	return s.Get(ctx, userID, wsID)
}

func (s *WorkspaceService) Delete(ctx context.Context, userID, wsID uint) error {
	if _, err := s.access.Workspace(ctx, userID, wsID, RoleOwner); err != nil {
		return err
	}
	return s.workspaces.Delete(ctx, wsID)
}

// ---------- Members ----------

func (s *WorkspaceService) Members(ctx context.Context, userID, wsID uint) ([]models.WorkspaceMember, error) {
	if _, err := s.access.Workspace(ctx, userID, wsID, RoleViewer); err != nil {
		return nil, err
	}
	return s.members.List(ctx, wsID)
}

func (s *WorkspaceService) ChangeRole(ctx context.Context, actorID, wsID, targetID uint, role string) error {
	scope, err := s.access.Workspace(ctx, actorID, wsID, RoleOwner)
	if err != nil {
		return err
	}
	r := Role(role)
	if r != RoleAdmin && r != RoleMember && r != RoleViewer {
		return invalid("role must be admin, member or viewer")
	}
	if targetID == actorID {
		return invalid("you cannot change your own role")
	}
	if err := s.members.UpdateRole(ctx, wsID, targetID, role); err != nil {
		return err
	}
	s.emitter.Emit(ctx, Change{Scope: scope.Scope, ActorID: actorID, Action: "member.role_changed",
		EntityType: "user", EntityID: targetID, Data: map[string]any{"role": role}})
	return nil
}

// RemoveMember removes someone, or lets a member leave (targetID == actorID).
func (s *WorkspaceService) RemoveMember(ctx context.Context, actorID, wsID, targetID uint) error {
	if targetID == actorID {
		scope, err := s.access.Workspace(ctx, actorID, wsID, RoleViewer)
		if err != nil {
			return err
		}
		if scope.Role == RoleOwner {
			return invalid("the owner cannot leave; delete the workspace instead")
		}
		return s.members.Remove(ctx, wsID, actorID)
	}

	scope, err := s.access.Workspace(ctx, actorID, wsID, RoleAdmin)
	if err != nil {
		return err
	}
	targetRole, err := s.members.GetRole(ctx, wsID, targetID)
	if err != nil {
		return err
	}
	// Admins may remove members and viewers; only the owner may remove admins.
	if Role(targetRole) == RoleOwner || (Role(targetRole) == RoleAdmin && scope.Role != RoleOwner) {
		return fmt.Errorf("%w: you cannot remove this member", apperr.ErrForbidden)
	}
	if err := s.members.Remove(ctx, wsID, targetID); err != nil {
		return err
	}
	s.emitter.Emit(ctx, Change{Scope: scope.Scope, ActorID: actorID, Action: "member.removed",
		EntityType: "user", EntityID: targetID})
	return nil
}

// ---------- Invitations ----------

func (s *WorkspaceService) Invite(ctx context.Context, actorID, wsID uint, email, role string) (*models.Invitation, error) {
	if _, err := s.access.Workspace(ctx, actorID, wsID, RoleAdmin); err != nil {
		return nil, err
	}
	email, err := normalizeEmail(email)
	if err != nil {
		return nil, err
	}
	if r := Role(role); r != RoleAdmin && r != RoleMember && r != RoleViewer {
		return nil, invalid("role must be admin, member or viewer")
	}
	if u, err := s.users.GetByEmail(ctx, email); err == nil {
		if _, err := s.members.GetRole(ctx, wsID, u.ID); err == nil {
			return nil, fmt.Errorf("%w: %s is already a member", apperr.ErrConflict, email)
		}
	}
	if pending, err := s.invites.HasPending(ctx, wsID, email); err != nil {
		return nil, err
	} else if pending {
		return nil, fmt.Errorf("%w: %s already has a pending invitation", apperr.ErrConflict, email)
	}

	raw, hash, err := auth.NewToken()
	if err != nil {
		return nil, err
	}
	inv := &models.Invitation{
		WorkspaceID: wsID, Email: email, Role: role, TokenHash: hash,
		InvitedByID: actorID, ExpiresAt: time.Now().Add(invitationTTL),
	}
	if err := s.invites.Create(ctx, inv); err != nil {
		return nil, err
	}

	ws, _ := s.workspaces.GetByID(ctx, wsID)
	inviter, _ := s.users.GetByID(ctx, actorID)
	if ws != nil && inviter != nil {
		s.emails.Invitation(ctx, email, inviter.Name, ws.Name, role, raw)
	}
	return inv, nil
}

func (s *WorkspaceService) Invitations(ctx context.Context, actorID, wsID uint) ([]models.Invitation, error) {
	if _, err := s.access.Workspace(ctx, actorID, wsID, RoleAdmin); err != nil {
		return nil, err
	}
	return s.invites.ListPending(ctx, wsID)
}

func (s *WorkspaceService) RevokeInvitation(ctx context.Context, actorID, wsID, invID uint) error {
	if _, err := s.access.Workspace(ctx, actorID, wsID, RoleAdmin); err != nil {
		return err
	}
	return s.invites.Delete(ctx, wsID, invID)
}

type InvitationPreview struct {
	WorkspaceName string    `json:"workspace_name"`
	InvitedBy     string    `json:"invited_by"`
	Email         string    `json:"email"`
	Role          string    `json:"role"`
	ExpiresAt     time.Time `json:"expires_at"`
	Expired       bool      `json:"expired"`
	Accepted      bool      `json:"accepted"`
}

// PreviewInvitation is public: it lets the invite page show what you're joining.
func (s *WorkspaceService) PreviewInvitation(ctx context.Context, rawToken string) (*InvitationPreview, error) {
	inv, err := s.invites.GetByTokenHash(ctx, auth.HashToken(rawToken))
	if err != nil {
		return nil, err
	}
	p := &InvitationPreview{
		Email: inv.Email, Role: inv.Role, ExpiresAt: inv.ExpiresAt,
		Expired: time.Now().After(inv.ExpiresAt), Accepted: inv.AcceptedAt != nil,
	}
	if inv.Workspace != nil {
		p.WorkspaceName = inv.Workspace.Name
	}
	if inv.InvitedBy != nil {
		p.InvitedBy = inv.InvitedBy.Name
	}
	return p, nil
}

func (s *WorkspaceService) AcceptInvitation(ctx context.Context, userID uint, rawToken string) (uint, error) {
	inv, err := s.invites.GetByTokenHash(ctx, auth.HashToken(rawToken))
	if err != nil {
		return 0, err
	}
	if inv.AcceptedAt != nil {
		return 0, fmt.Errorf("%w: this invitation was already used", apperr.ErrConflict)
	}
	if time.Now().After(inv.ExpiresAt) || inv.Workspace == nil {
		return 0, invalid("this invitation has expired")
	}
	u, err := s.users.GetByID(ctx, userID)
	if err != nil {
		return 0, err
	}
	// The link alone is not enough: you must be signed in as the invited email.
	if u.Email != inv.Email {
		return 0, fmt.Errorf("%w: this invitation was sent to %s; sign in with that email to accept it",
			apperr.ErrForbidden, inv.Email)
	}
	if err := s.invites.Accept(ctx, inv, userID); err != nil {
		if errors.Is(err, apperr.ErrConflict) {
			return 0, fmt.Errorf("%w: this invitation was already used", apperr.ErrConflict)
		}
		return 0, err
	}
	s.emitter.Emit(ctx, Change{
		Scope:   repository.Scope{WorkspaceID: inv.WorkspaceID},
		ActorID: userID, Action: "member.joined", EntityType: "user", EntityID: userID,
		Data: map[string]any{"role": inv.Role},
	})
	return inv.WorkspaceID, nil
}
