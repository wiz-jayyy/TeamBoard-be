package repository

import (
	"context"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wiz-jayyy/TeamBoard-be/internal/apperr"
	"github.com/wiz-jayyy/TeamBoard-be/internal/models"
)

// WorkspaceWithRole is a workspace plus the current user's role in it.
type WorkspaceWithRole struct {
	models.Workspace
	Role string `json:"role"`
}

type WorkspaceRepository interface {
	Create(ctx context.Context, ws *models.Workspace) error
	GetByID(ctx context.Context, id uint) (*models.Workspace, error)
	ListForUser(ctx context.Context, userID uint) ([]WorkspaceWithRole, error)
	Rename(ctx context.Context, id uint, name string) error
	Delete(ctx context.Context, id uint) error
}

type workspaceRepository struct{ db *gorm.DB }

func NewWorkspaceRepository(db *gorm.DB) WorkspaceRepository { return &workspaceRepository{db: db} }

// Create inserts the workspace and makes its owner a member, atomically.
func (r *workspaceRepository) Create(ctx context.Context, ws *models.Workspace) error {
	return mapErr(r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(ws).Error; err != nil {
			return err
		}
		return tx.Create(&models.WorkspaceMember{
			WorkspaceID: ws.ID, UserID: ws.OwnerID, Role: "owner",
		}).Error
	}))
}

func (r *workspaceRepository) GetByID(ctx context.Context, id uint) (*models.Workspace, error) {
	var ws models.Workspace
	return &ws, mapErr(r.db.WithContext(ctx).First(&ws, id).Error)
}

func (r *workspaceRepository) ListForUser(ctx context.Context, userID uint) ([]WorkspaceWithRole, error) {
	var out []WorkspaceWithRole
	err := r.db.WithContext(ctx).
		Model(&models.Workspace{}).
		Select("workspaces.*, workspace_members.role").
		Joins("JOIN workspace_members ON workspace_members.workspace_id = workspaces.id").
		Where("workspace_members.user_id = ?", userID).
		Order("workspaces.name").
		Scan(&out).Error
	return out, err
}

func (r *workspaceRepository) Rename(ctx context.Context, id uint, name string) error {
	return r.db.WithContext(ctx).Model(&models.Workspace{ID: id}).Update("name", name).Error
}

func (r *workspaceRepository) Delete(ctx context.Context, id uint) error {
	return r.db.WithContext(ctx).Delete(&models.Workspace{}, id).Error // soft delete
}

// ---------- Members ----------

type MemberRepository interface {
	GetRole(ctx context.Context, workspaceID, userID uint) (string, error)
	List(ctx context.Context, workspaceID uint) ([]models.WorkspaceMember, error)
	UpdateRole(ctx context.Context, workspaceID, userID uint, role string) error
	Remove(ctx context.Context, workspaceID, userID uint) error
}

type memberRepository struct{ db *gorm.DB }

func NewMemberRepository(db *gorm.DB) MemberRepository { return &memberRepository{db: db} }

func (r *memberRepository) GetRole(ctx context.Context, workspaceID, userID uint) (string, error) {
	var m models.WorkspaceMember
	err := r.db.WithContext(ctx).
		Where("workspace_id = ? AND user_id = ?", workspaceID, userID).
		First(&m).Error
	return m.Role, mapErr(err)
}

func (r *memberRepository) List(ctx context.Context, workspaceID uint) ([]models.WorkspaceMember, error) {
	var members []models.WorkspaceMember
	err := r.db.WithContext(ctx).
		Preload("User"). // one extra query for all users, not one per member (avoids N+1)
		Where("workspace_id = ?", workspaceID).
		Order("created_at").
		Find(&members).Error
	return members, err
}

func (r *memberRepository) UpdateRole(ctx context.Context, workspaceID, userID uint, role string) error {
	res := r.db.WithContext(ctx).Model(&models.WorkspaceMember{}).
		Where("workspace_id = ? AND user_id = ?", workspaceID, userID).
		Update("role", role)
	if res.Error == nil && res.RowsAffected == 0 {
		return apperr.ErrNotFound
	}
	return res.Error
}

func (r *memberRepository) Remove(ctx context.Context, workspaceID, userID uint) error {
	res := r.db.WithContext(ctx).
		Where("workspace_id = ? AND user_id = ?", workspaceID, userID).
		Delete(&models.WorkspaceMember{})
	if res.Error == nil && res.RowsAffected == 0 {
		return apperr.ErrNotFound
	}
	return res.Error
}

// ---------- Invitations ----------

type InvitationRepository interface {
	Create(ctx context.Context, inv *models.Invitation) error
	GetByTokenHash(ctx context.Context, hash string) (*models.Invitation, error)
	ListPending(ctx context.Context, workspaceID uint) ([]models.Invitation, error)
	HasPending(ctx context.Context, workspaceID uint, email string) (bool, error)
	Delete(ctx context.Context, workspaceID, id uint) error
	// Accept marks the invitation accepted and adds the member in one transaction.
	Accept(ctx context.Context, inv *models.Invitation, userID uint) error
}

type invitationRepository struct{ db *gorm.DB }

func NewInvitationRepository(db *gorm.DB) InvitationRepository {
	return &invitationRepository{db: db}
}

func (r *invitationRepository) Create(ctx context.Context, inv *models.Invitation) error {
	return mapErr(r.db.WithContext(ctx).Create(inv).Error)
}

func (r *invitationRepository) GetByTokenHash(ctx context.Context, hash string) (*models.Invitation, error) {
	var inv models.Invitation
	err := r.db.WithContext(ctx).
		Preload("Workspace").Preload("InvitedBy").
		Where("token_hash = ?", hash).
		First(&inv).Error
	return &inv, mapErr(err)
}

func (r *invitationRepository) ListPending(ctx context.Context, workspaceID uint) ([]models.Invitation, error) {
	var invs []models.Invitation
	err := r.db.WithContext(ctx).
		Preload("InvitedBy").
		Where("workspace_id = ? AND accepted_at IS NULL AND expires_at > now()", workspaceID).
		Order("created_at DESC").
		Find(&invs).Error
	return invs, err
}

func (r *invitationRepository) HasPending(ctx context.Context, workspaceID uint, email string) (bool, error) {
	var count int64
	err := r.db.WithContext(ctx).Model(&models.Invitation{}).
		Where("workspace_id = ? AND email = ? AND accepted_at IS NULL AND expires_at > now()", workspaceID, email).
		Count(&count).Error
	return count > 0, err
}

func (r *invitationRepository) Delete(ctx context.Context, workspaceID, id uint) error {
	res := r.db.WithContext(ctx).
		Where("workspace_id = ? AND id = ? AND accepted_at IS NULL", workspaceID, id).
		Delete(&models.Invitation{})
	if res.Error == nil && res.RowsAffected == 0 {
		return apperr.ErrNotFound
	}
	return res.Error
}

func (r *invitationRepository) Accept(ctx context.Context, inv *models.Invitation, userID uint) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&models.Invitation{}).
			Where("id = ? AND accepted_at IS NULL", inv.ID).
			Update("accepted_at", time.Now())
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return apperr.ErrConflict // someone already used it
		}
		// ON CONFLICT DO NOTHING: accepting while already a member is harmless.
		return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&models.WorkspaceMember{
			WorkspaceID: inv.WorkspaceID, UserID: userID, Role: inv.Role,
		}).Error
	})
}
