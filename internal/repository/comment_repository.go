package repository

import (
	"context"

	"gorm.io/gorm"

	"github.com/wiz-jayyy/TeamBoard-be/internal/models"
)

// ---------- Comments ----------

type CommentRepository interface {
	Create(ctx context.Context, c *models.Comment) error
	GetByID(ctx context.Context, id uint) (*models.Comment, error)
	ListByCard(ctx context.Context, cardID uint, page Page) ([]models.Comment, error)
	UpdateBody(ctx context.Context, id uint, body string) error
	Delete(ctx context.Context, id uint) error
}

type commentRepository struct{ db *gorm.DB }

func NewCommentRepository(db *gorm.DB) CommentRepository { return &commentRepository{db: db} }

func (r *commentRepository) Create(ctx context.Context, c *models.Comment) error {
	return mapErr(r.db.WithContext(ctx).Create(c).Error)
}

func (r *commentRepository) GetByID(ctx context.Context, id uint) (*models.Comment, error) {
	var c models.Comment
	return &c, mapErr(r.db.WithContext(ctx).Preload("Author").First(&c, id).Error)
}

func (r *commentRepository) ListByCard(ctx context.Context, cardID uint, page Page) ([]models.Comment, error) {
	var comments []models.Comment
	q := r.db.WithContext(ctx).Preload("Author").Where("card_id = ?", cardID)
	return comments, page.apply(q).Find(&comments).Error
}

func (r *commentRepository) UpdateBody(ctx context.Context, id uint, body string) error {
	return r.db.WithContext(ctx).Model(&models.Comment{ID: id}).Update("body", body).Error
}

func (r *commentRepository) Delete(ctx context.Context, id uint) error {
	return r.db.WithContext(ctx).Delete(&models.Comment{}, id).Error
}

// ---------- Attachments ----------

type AttachmentRepository interface {
	Create(ctx context.Context, a *models.Attachment) error
	GetByID(ctx context.Context, id uint) (*models.Attachment, error)
	Delete(ctx context.Context, id uint) error
}

type attachmentRepository struct{ db *gorm.DB }

func NewAttachmentRepository(db *gorm.DB) AttachmentRepository {
	return &attachmentRepository{db: db}
}

func (r *attachmentRepository) Create(ctx context.Context, a *models.Attachment) error {
	return mapErr(r.db.WithContext(ctx).Create(a).Error)
}

func (r *attachmentRepository) GetByID(ctx context.Context, id uint) (*models.Attachment, error) {
	var a models.Attachment
	return &a, mapErr(r.db.WithContext(ctx).Preload("Uploader").First(&a, id).Error)
}

func (r *attachmentRepository) Delete(ctx context.Context, id uint) error {
	return r.db.WithContext(ctx).Delete(&models.Attachment{}, id).Error
}

// ---------- Activity ----------

type ActivityRepository interface {
	Create(ctx context.Context, a *models.Activity) error
	ListByBoard(ctx context.Context, boardID uint, page Page) ([]models.Activity, error)
	ListByWorkspace(ctx context.Context, workspaceID uint, page Page) ([]models.Activity, error)
}

type activityRepository struct{ db *gorm.DB }

func NewActivityRepository(db *gorm.DB) ActivityRepository { return &activityRepository{db: db} }

func (r *activityRepository) Create(ctx context.Context, a *models.Activity) error {
	return r.db.WithContext(ctx).Create(a).Error
}

func (r *activityRepository) ListByBoard(ctx context.Context, boardID uint, page Page) ([]models.Activity, error) {
	var out []models.Activity
	q := r.db.WithContext(ctx).Preload("Actor").Where("board_id = ?", boardID)
	return out, page.apply(q).Find(&out).Error
}

func (r *activityRepository) ListByWorkspace(ctx context.Context, workspaceID uint, page Page) ([]models.Activity, error) {
	var out []models.Activity
	q := r.db.WithContext(ctx).Preload("Actor").Where("workspace_id = ?", workspaceID)
	return out, page.apply(q).Find(&out).Error
}

// ---------- Scopes ----------

// Scope says where a resource lives (which workspace, board, list, card).
// Every request is authorized by resolving its scope first, then checking
// the user's role in that workspace.
type Scope struct {
	WorkspaceID uint
	BoardID     uint
	ListID      uint
	CardID      uint
	OwnerID     uint // author of a comment / uploader of an attachment
}

type ScopeRepository interface {
	Workspace(ctx context.Context, workspaceID uint) (Scope, error)
	Board(ctx context.Context, boardID uint) (Scope, error)
	List(ctx context.Context, listID uint) (Scope, error)
	Card(ctx context.Context, cardID uint) (Scope, error)
	Comment(ctx context.Context, commentID uint) (Scope, error)
	Attachment(ctx context.Context, attachmentID uint) (Scope, error)
}

type scopeRepository struct{ db *gorm.DB }

func NewScopeRepository(db *gorm.DB) ScopeRepository { return &scopeRepository{db: db} }

// Each query joins up to the workspace and checks that nothing on the path
// is soft-deleted, so deleted parents hide their children too.
const scopeJoins = `
	JOIN boards b ON b.id = l.board_id AND b.deleted_at IS NULL
	JOIN workspaces w ON w.id = b.workspace_id AND w.deleted_at IS NULL`

func (r *scopeRepository) find(ctx context.Context, sql string, id uint) (Scope, error) {
	var s Scope
	if err := r.db.WithContext(ctx).Raw(sql, id).Scan(&s).Error; err != nil {
		return s, err
	}
	if s.WorkspaceID == 0 {
		return s, mapErr(gorm.ErrRecordNotFound)
	}
	return s, nil
}

func (r *scopeRepository) Workspace(ctx context.Context, id uint) (Scope, error) {
	return r.find(ctx, `SELECT id AS workspace_id FROM workspaces WHERE id = ? AND deleted_at IS NULL`, id)
}

func (r *scopeRepository) Board(ctx context.Context, id uint) (Scope, error) {
	return r.find(ctx, `
		SELECT b.workspace_id, b.id AS board_id FROM boards b
		JOIN workspaces w ON w.id = b.workspace_id AND w.deleted_at IS NULL
		WHERE b.id = ? AND b.deleted_at IS NULL`, id)
}

func (r *scopeRepository) List(ctx context.Context, id uint) (Scope, error) {
	return r.find(ctx, `
		SELECT b.workspace_id, b.id AS board_id, l.id AS list_id FROM lists l`+scopeJoins+`
		WHERE l.id = ? AND l.deleted_at IS NULL`, id)
}

func (r *scopeRepository) Card(ctx context.Context, id uint) (Scope, error) {
	return r.find(ctx, `
		SELECT b.workspace_id, b.id AS board_id, l.id AS list_id, c.id AS card_id FROM cards c
		JOIN lists l ON l.id = c.list_id AND l.deleted_at IS NULL`+scopeJoins+`
		WHERE c.id = ? AND c.deleted_at IS NULL`, id)
}

func (r *scopeRepository) Comment(ctx context.Context, id uint) (Scope, error) {
	return r.find(ctx, `
		SELECT b.workspace_id, b.id AS board_id, l.id AS list_id, c.id AS card_id, cm.author_id AS owner_id
		FROM comments cm
		JOIN cards c ON c.id = cm.card_id AND c.deleted_at IS NULL
		JOIN lists l ON l.id = c.list_id AND l.deleted_at IS NULL`+scopeJoins+`
		WHERE cm.id = ? AND cm.deleted_at IS NULL`, id)
}

func (r *scopeRepository) Attachment(ctx context.Context, id uint) (Scope, error) {
	return r.find(ctx, `
		SELECT b.workspace_id, b.id AS board_id, l.id AS list_id, c.id AS card_id, a.uploader_id AS owner_id
		FROM attachments a
		JOIN cards c ON c.id = a.card_id AND c.deleted_at IS NULL
		JOIN lists l ON l.id = c.list_id AND l.deleted_at IS NULL`+scopeJoins+`
		WHERE a.id = ?`, id)
}
