// Package models holds the GORM models (one struct = one table).
// The schema itself is defined by the SQL files in migrations/.
package models

import (
	"time"

	"gorm.io/datatypes"
	"gorm.io/gorm"
)

type User struct {
	ID              uint       `gorm:"primaryKey" json:"id"`
	Email           string     `json:"email"`
	Name            string     `json:"name"`
	PasswordHash    *string    `json:"-"`
	AvatarURL       string     `json:"avatar_url"`
	EmailVerifiedAt *time.Time `json:"email_verified_at"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

type OAuthAccount struct {
	ID             uint `gorm:"primaryKey"`
	UserID         uint
	Provider       string
	ProviderUserID string
	CreatedAt      time.Time
}

func (OAuthAccount) TableName() string { return "oauth_accounts" }

type RefreshToken struct {
	ID        uint `gorm:"primaryKey"`
	UserID    uint
	TokenHash string
	ExpiresAt time.Time
	RotatedAt *time.Time // replaced by a newer token (normal refresh)
	RevokedAt *time.Time // logged out / password reset / theft detected
	UserAgent string
	IP        string
	CreatedAt time.Time
}

const (
	TokenPurposeVerifyEmail   = "verify_email"
	TokenPurposeResetPassword = "reset_password"
)

type UserToken struct {
	ID        uint `gorm:"primaryKey"`
	UserID    uint
	Purpose   string
	TokenHash string
	ExpiresAt time.Time
	UsedAt    *time.Time
	CreatedAt time.Time
}

type Workspace struct {
	ID        uint           `gorm:"primaryKey" json:"id"`
	Name      string         `json:"name"`
	OwnerID   uint           `json:"owner_id"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"-" swaggerignore:"true"`
}

type WorkspaceMember struct {
	WorkspaceID uint      `gorm:"primaryKey" json:"workspace_id"`
	UserID      uint      `gorm:"primaryKey" json:"user_id"`
	Role        string    `json:"role"`
	CreatedAt   time.Time `json:"joined_at"`
	User        *User     `json:"user,omitempty"`
}

type Invitation struct {
	ID          uint       `gorm:"primaryKey" json:"id"`
	WorkspaceID uint       `json:"workspace_id"`
	Email       string     `json:"email"`
	Role        string     `json:"role"`
	TokenHash   string     `json:"-"`
	InvitedByID uint       `json:"invited_by_id"`
	ExpiresAt   time.Time  `json:"expires_at"`
	AcceptedAt  *time.Time `json:"accepted_at"`
	CreatedAt   time.Time  `json:"created_at"`
	InvitedBy   *User      `json:"invited_by,omitempty"`
	Workspace   *Workspace `json:"workspace,omitempty"`
}

type Board struct {
	ID          uint           `gorm:"primaryKey" json:"id"`
	WorkspaceID uint           `json:"workspace_id"`
	Name        string         `json:"name"`
	Description string         `json:"description"`
	CreatedAt   time.Time      `json:"created_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
	DeletedAt   gorm.DeletedAt `json:"-" swaggerignore:"true"`
	Lists       []List         `json:"lists"`
}

type List struct {
	ID        uint           `gorm:"primaryKey" json:"id"`
	BoardID   uint           `json:"board_id"`
	Name      string         `json:"name"`
	Position  float64        `json:"position"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"-" swaggerignore:"true"`
	Cards     []Card         `json:"cards"`
}

type Card struct {
	ID             uint           `gorm:"primaryKey" json:"id"`
	BoardID        uint           `json:"board_id"`
	ListID         uint           `json:"list_id"`
	Title          string         `json:"title"`
	Description    string         `json:"description"`
	Position       float64        `json:"position"`
	DueDate        *time.Time     `json:"due_date"`
	AssigneeID     *uint          `json:"assignee_id"`
	CreatedByID    uint           `json:"created_by_id"`
	Version        int            `json:"version"`
	ReminderSentAt *time.Time     `json:"-"`
	CreatedAt      time.Time      `json:"created_at"`
	UpdatedAt      time.Time      `json:"updated_at"`
	DeletedAt      gorm.DeletedAt `json:"-" swaggerignore:"true"`

	Assignee    *User        `json:"assignee,omitempty"`
	Comments    []Comment    `json:"comments,omitempty"`
	Attachments []Attachment `json:"attachments,omitempty"`

	// Filled by a subquery on board reads, not a real column.
	CommentCount    int `gorm:"->;-:migration" json:"comment_count"`
	AttachmentCount int `gorm:"->;-:migration" json:"attachment_count"`
}

type Comment struct {
	ID        uint           `gorm:"primaryKey" json:"id"`
	CardID    uint           `json:"card_id"`
	AuthorID  uint           `json:"author_id"`
	Body      string         `json:"body"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"-" swaggerignore:"true"`
	Author    *User          `json:"author,omitempty"`
}

type Attachment struct {
	ID          uint      `gorm:"primaryKey" json:"id"`
	CardID      uint      `json:"card_id"`
	UploaderID  uint      `json:"uploader_id"`
	FileName    string    `json:"file_name"`
	ContentType string    `json:"content_type"`
	SizeBytes   int64     `json:"size_bytes"`
	ObjectKey   string    `json:"-"`
	CreatedAt   time.Time `json:"created_at"`
	Uploader    *User     `json:"uploader,omitempty"`
}

type Activity struct {
	ID          uint           `gorm:"primaryKey" json:"id"`
	WorkspaceID uint           `json:"workspace_id"`
	BoardID     *uint          `json:"board_id"`
	ActorID     uint           `json:"actor_id"`
	Action      string         `json:"action"`
	EntityType  string         `json:"entity_type"`
	EntityID    uint           `json:"entity_id"`
	Data        datatypes.JSON `json:"data" swaggertype:"object"`
	CreatedAt   time.Time      `json:"created_at"`
	Actor       *User          `json:"actor,omitempty"`
}
