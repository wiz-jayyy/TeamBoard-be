package repository

import (
	"context"
	"time"

	"gorm.io/gorm"

	"github.com/wiz-jayyy/TeamBoard-be/internal/models"
)

type UserRepository interface {
	Create(ctx context.Context, u *models.User) error
	CreateWithOAuth(ctx context.Context, u *models.User, acc *models.OAuthAccount) error
	GetByID(ctx context.Context, id uint) (*models.User, error)
	GetByEmail(ctx context.Context, email string) (*models.User, error)
	GetByIDs(ctx context.Context, ids []uint) ([]models.User, error)
	UpdateFields(ctx context.Context, id uint, fields map[string]any) error
	FindOAuth(ctx context.Context, provider, providerUserID string) (*models.OAuthAccount, error)
	CreateOAuth(ctx context.Context, acc *models.OAuthAccount) error
}

type userRepository struct{ db *gorm.DB }

func NewUserRepository(db *gorm.DB) UserRepository { return &userRepository{db: db} }

func (r *userRepository) Create(ctx context.Context, u *models.User) error {
	return mapErr(r.db.WithContext(ctx).Create(u).Error)
}

// CreateWithOAuth creates a user and links the OAuth account in one transaction:
// either both rows exist afterwards or neither does.
func (r *userRepository) CreateWithOAuth(ctx context.Context, u *models.User, acc *models.OAuthAccount) error {
	return mapErr(r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(u).Error; err != nil {
			return err
		}
		acc.UserID = u.ID
		return tx.Create(acc).Error
	}))
}

func (r *userRepository) GetByID(ctx context.Context, id uint) (*models.User, error) {
	var u models.User
	return &u, mapErr(r.db.WithContext(ctx).First(&u, id).Error)
}

func (r *userRepository) GetByEmail(ctx context.Context, email string) (*models.User, error) {
	var u models.User
	return &u, mapErr(r.db.WithContext(ctx).Where("email = ?", email).First(&u).Error)
}

func (r *userRepository) GetByIDs(ctx context.Context, ids []uint) ([]models.User, error) {
	var users []models.User
	if len(ids) == 0 {
		return users, nil
	}
	return users, r.db.WithContext(ctx).Where("id IN ?", ids).Find(&users).Error
}

func (r *userRepository) UpdateFields(ctx context.Context, id uint, fields map[string]any) error {
	return mapErr(r.db.WithContext(ctx).Model(&models.User{ID: id}).Updates(fields).Error)
}

func (r *userRepository) FindOAuth(ctx context.Context, provider, providerUserID string) (*models.OAuthAccount, error) {
	var acc models.OAuthAccount
	err := r.db.WithContext(ctx).
		Where("provider = ? AND provider_user_id = ?", provider, providerUserID).
		First(&acc).Error
	return &acc, mapErr(err)
}

func (r *userRepository) CreateOAuth(ctx context.Context, acc *models.OAuthAccount) error {
	return mapErr(r.db.WithContext(ctx).Create(acc).Error)
}

// ---------- Tokens ----------

type TokenRepository interface {
	CreateRefresh(ctx context.Context, t *models.RefreshToken) error
	GetRefreshByHash(ctx context.Context, hash string) (*models.RefreshToken, error)
	// RotateRefresh marks a token as replaced; false if it already was.
	RotateRefresh(ctx context.Context, id uint) (bool, error)
	RevokeRefresh(ctx context.Context, id uint) error
	RevokeAllRefresh(ctx context.Context, userID uint) error
	CreateUserToken(ctx context.Context, t *models.UserToken) error
	GetUserToken(ctx context.Context, purpose, hash string) (*models.UserToken, error)
	// MarkUserTokenUsed returns false if the token was already used.
	MarkUserTokenUsed(ctx context.Context, id uint) (bool, error)
}

type tokenRepository struct{ db *gorm.DB }

func NewTokenRepository(db *gorm.DB) TokenRepository { return &tokenRepository{db: db} }

func (r *tokenRepository) CreateRefresh(ctx context.Context, t *models.RefreshToken) error {
	return mapErr(r.db.WithContext(ctx).Create(t).Error)
}

func (r *tokenRepository) GetRefreshByHash(ctx context.Context, hash string) (*models.RefreshToken, error) {
	var t models.RefreshToken
	return &t, mapErr(r.db.WithContext(ctx).Where("token_hash = ?", hash).First(&t).Error)
}

func (r *tokenRepository) RotateRefresh(ctx context.Context, id uint) (bool, error) {
	// The "rotated_at IS NULL" condition makes this safe under concurrency:
	// only one request can win the update.
	res := r.db.WithContext(ctx).Model(&models.RefreshToken{}).
		Where("id = ? AND rotated_at IS NULL AND revoked_at IS NULL", id).
		Update("rotated_at", time.Now())
	return res.RowsAffected == 1, res.Error
}

func (r *tokenRepository) RevokeRefresh(ctx context.Context, id uint) error {
	return r.db.WithContext(ctx).Model(&models.RefreshToken{}).
		Where("id = ? AND revoked_at IS NULL", id).
		Update("revoked_at", time.Now()).Error
}

func (r *tokenRepository) RevokeAllRefresh(ctx context.Context, userID uint) error {
	return r.db.WithContext(ctx).Model(&models.RefreshToken{}).
		Where("user_id = ? AND revoked_at IS NULL", userID).
		Update("revoked_at", time.Now()).Error
}

func (r *tokenRepository) CreateUserToken(ctx context.Context, t *models.UserToken) error {
	return mapErr(r.db.WithContext(ctx).Create(t).Error)
}

func (r *tokenRepository) GetUserToken(ctx context.Context, purpose, hash string) (*models.UserToken, error) {
	var t models.UserToken
	err := r.db.WithContext(ctx).Where("purpose = ? AND token_hash = ?", purpose, hash).First(&t).Error
	return &t, mapErr(err)
}

func (r *tokenRepository) MarkUserTokenUsed(ctx context.Context, id uint) (bool, error) {
	res := r.db.WithContext(ctx).Model(&models.UserToken{}).
		Where("id = ? AND used_at IS NULL", id).
		Update("used_at", time.Now())
	return res.RowsAffected == 1, res.Error
}
