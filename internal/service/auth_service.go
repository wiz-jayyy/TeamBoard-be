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

// Session is what a successful login produces.
//   - AccessToken: short-lived JWT, sent as "Authorization: Bearer ..."
//   - RefreshToken: long-lived random token, kept in an httpOnly cookie and
//     exchanged for a new access token when the old one expires.
type Session struct {
	User             *models.User
	AccessToken      string
	AccessExpiresAt  time.Time
	RefreshToken     string
	RefreshExpiresAt time.Time
}

type ClientInfo struct {
	UserAgent string
	IP        string
}

var errBadCredentials = fmt.Errorf("%w: invalid email or password", apperr.ErrUnauthorized)

// refreshGrace allows a just-rotated refresh token to be used again for a few
// seconds. Two tabs (or React StrictMode) refreshing at the same moment would
// otherwise look like token theft and log the user out.
const refreshGrace = 30 * time.Second

type AuthService struct {
	users      repository.UserRepository
	tokens     repository.TokenRepository
	workspaces repository.WorkspaceRepository
	tm         *auth.TokenManager
	emails     *Emails
	refreshTTL time.Duration
}

func NewAuthService(users repository.UserRepository, tokens repository.TokenRepository,
	workspaces repository.WorkspaceRepository, tm *auth.TokenManager, emails *Emails, refreshTTL time.Duration,
) *AuthService {
	return &AuthService{users: users, tokens: tokens, workspaces: workspaces, tm: tm, emails: emails, refreshTTL: refreshTTL}
}

func (s *AuthService) Register(ctx context.Context, email, name, password string, ci ClientInfo) (*Session, error) {
	email, err := normalizeEmail(email)
	if err != nil {
		return nil, err
	}
	if name, err = cleanText("name", name, 1, 80); err != nil {
		return nil, err
	}
	if err := validatePassword(password); err != nil {
		return nil, err
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return nil, err
	}

	u := &models.User{Email: email, Name: name, PasswordHash: &hash}
	if err := s.users.Create(ctx, u); err != nil {
		if errors.Is(err, apperr.ErrConflict) {
			return nil, fmt.Errorf("%w: this email is already registered", apperr.ErrConflict)
		}
		return nil, err
	}
	s.createPersonalWorkspace(ctx, u)
	s.sendVerification(ctx, u)
	return s.issueSession(ctx, u, ci)
}

func (s *AuthService) Login(ctx context.Context, email, password string, ci ClientInfo) (*Session, error) {
	email, err := normalizeEmail(email)
	if err != nil {
		return nil, errBadCredentials
	}
	u, err := s.users.GetByEmail(ctx, email)
	if errors.Is(err, apperr.ErrNotFound) || (err == nil && u.PasswordHash == nil) {
		auth.CompareDummy(password) // same timing as a real check
		return nil, errBadCredentials
	}
	if err != nil {
		return nil, err
	}
	if !auth.CheckPassword(*u.PasswordHash, password) {
		return nil, errBadCredentials
	}
	return s.issueSession(ctx, u, ci)
}

// Refresh rotates the refresh token: the old one is revoked and a new one is
// issued. If a token that was revoked long ago is presented again, it was
// probably stolen, so every session of that user is revoked.
func (s *AuthService) Refresh(ctx context.Context, rawToken string, ci ClientInfo) (*Session, error) {
	expired := fmt.Errorf("%w: session expired, please log in again", apperr.ErrUnauthorized)
	if rawToken == "" {
		return nil, expired
	}
	t, err := s.tokens.GetRefreshByHash(ctx, auth.HashToken(rawToken))
	if errors.Is(err, apperr.ErrNotFound) {
		return nil, expired
	}
	if err != nil {
		return nil, err
	}
	if t.RevokedAt != nil || time.Now().After(t.ExpiresAt) {
		return nil, expired
	}
	if t.RotatedAt != nil && time.Since(*t.RotatedAt) > refreshGrace {
		// An old, already-replaced token came back: it was probably stolen.
		_ = s.tokens.RevokeAllRefresh(ctx, t.UserID)
		return nil, expired
	}
	if t.RotatedAt == nil {
		if _, err := s.tokens.RotateRefresh(ctx, t.ID); err != nil {
			return nil, err
		}
	}
	u, err := s.users.GetByID(ctx, t.UserID)
	if err != nil {
		return nil, expired
	}
	return s.issueSession(ctx, u, ci)
}

func (s *AuthService) Logout(ctx context.Context, rawToken string) error {
	if rawToken == "" {
		return nil
	}
	t, err := s.tokens.GetRefreshByHash(ctx, auth.HashToken(rawToken))
	if errors.Is(err, apperr.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return s.tokens.RevokeRefresh(ctx, t.ID)
}

func (s *AuthService) Me(ctx context.Context, userID uint) (*models.User, error) {
	return s.users.GetByID(ctx, userID)
}

func (s *AuthService) UpdateProfile(ctx context.Context, userID uint, name string) (*models.User, error) {
	name, err := cleanText("name", name, 1, 80)
	if err != nil {
		return nil, err
	}
	if err := s.users.UpdateFields(ctx, userID, map[string]any{"name": name}); err != nil {
		return nil, err
	}
	return s.users.GetByID(ctx, userID)
}

func (s *AuthService) VerifyEmail(ctx context.Context, rawToken string) error {
	t, err := s.useToken(ctx, models.TokenPurposeVerifyEmail, rawToken)
	if err != nil {
		return err
	}
	return s.users.UpdateFields(ctx, t.UserID, map[string]any{"email_verified_at": time.Now()})
}

func (s *AuthService) ResendVerification(ctx context.Context, userID uint) error {
	u, err := s.users.GetByID(ctx, userID)
	if err != nil {
		return err
	}
	if u.EmailVerifiedAt != nil {
		return fmt.Errorf("%w: email is already verified", apperr.ErrConflict)
	}
	s.sendVerification(ctx, u)
	return nil
}

// ForgotPassword always succeeds, so the response does not reveal whether
// an account exists for the email.
func (s *AuthService) ForgotPassword(ctx context.Context, email string) error {
	email, err := normalizeEmail(email)
	if err != nil {
		return err
	}
	u, err := s.users.GetByEmail(ctx, email)
	if errors.Is(err, apperr.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	token, err := s.newUserToken(ctx, u.ID, models.TokenPurposeResetPassword, time.Hour)
	if err != nil {
		return err
	}
	s.emails.ResetPassword(ctx, u, token)
	return nil
}

func (s *AuthService) ResetPassword(ctx context.Context, rawToken, newPassword string) error {
	if err := validatePassword(newPassword); err != nil {
		return err
	}
	t, err := s.useToken(ctx, models.TokenPurposeResetPassword, rawToken)
	if err != nil {
		return err
	}
	hash, err := auth.HashPassword(newPassword)
	if err != nil {
		return err
	}
	// Opening the email proved they own the inbox, so mark it verified too.
	if err := s.users.UpdateFields(ctx, t.UserID, map[string]any{
		"password_hash": hash, "email_verified_at": time.Now(),
	}); err != nil {
		return err
	}
	// Log out every device: whoever knew the old password loses access.
	return s.tokens.RevokeAllRefresh(ctx, t.UserID)
}

// OAuthLogin signs in (or signs up) a user who authenticated with GitHub/Google.
func (s *AuthService) OAuthLogin(ctx context.Context, p OAuthProfile, ci ClientInfo) (*Session, error) {
	acc, err := s.users.FindOAuth(ctx, p.Provider, p.ProviderUserID)
	if err == nil {
		u, err := s.users.GetByID(ctx, acc.UserID)
		if err != nil {
			return nil, err
		}
		return s.issueSession(ctx, u, ci)
	}
	if !errors.Is(err, apperr.ErrNotFound) {
		return nil, err
	}

	// Only trust the email for account linking if the provider verified it;
	// otherwise someone could take over an account by claiming its email.
	if !p.EmailVerified || p.Email == "" {
		return nil, invalid("your %s account has no verified email address", p.Provider)
	}
	email, err := normalizeEmail(p.Email)
	if err != nil {
		return nil, err
	}
	link := &models.OAuthAccount{Provider: p.Provider, ProviderUserID: p.ProviderUserID}

	u, err := s.users.GetByEmail(ctx, email)
	switch {
	case err == nil: // existing account with that email: link it
		link.UserID = u.ID
		if err := s.users.CreateOAuth(ctx, link); err != nil {
			return nil, err
		}
		if u.EmailVerifiedAt == nil {
			_ = s.users.UpdateFields(ctx, u.ID, map[string]any{"email_verified_at": time.Now()})
		}
	case errors.Is(err, apperr.ErrNotFound): // brand new user
		now := time.Now()
		name := p.Name
		if name == "" {
			name = email
		}
		u = &models.User{Email: email, Name: name, AvatarURL: p.AvatarURL, EmailVerifiedAt: &now}
		if err := s.users.CreateWithOAuth(ctx, u, link); err != nil {
			return nil, err
		}
		s.createPersonalWorkspace(ctx, u)
	default:
		return nil, err
	}
	return s.issueSession(ctx, u, ci)
}

// ---------- helpers ----------

func (s *AuthService) issueSession(ctx context.Context, u *models.User, ci ClientInfo) (*Session, error) {
	access, accessExp, err := s.tm.Issue(u.ID)
	if err != nil {
		return nil, err
	}
	raw, hash, err := auth.NewToken()
	if err != nil {
		return nil, err
	}
	refreshExp := time.Now().Add(s.refreshTTL)
	if err := s.tokens.CreateRefresh(ctx, &models.RefreshToken{
		UserID: u.ID, TokenHash: hash, ExpiresAt: refreshExp,
		UserAgent: truncate(ci.UserAgent, 255), IP: ci.IP,
	}); err != nil {
		return nil, err
	}
	return &Session{
		User: u, AccessToken: access, AccessExpiresAt: accessExp,
		RefreshToken: raw, RefreshExpiresAt: refreshExp,
	}, nil
}

func (s *AuthService) createPersonalWorkspace(ctx context.Context, u *models.User) {
	ws := &models.Workspace{Name: truncate(u.Name, 60) + "'s workspace", OwnerID: u.ID}
	_ = s.workspaces.Create(ctx, ws)
}

func (s *AuthService) sendVerification(ctx context.Context, u *models.User) {
	token, err := s.newUserToken(ctx, u.ID, models.TokenPurposeVerifyEmail, 24*time.Hour)
	if err == nil {
		s.emails.VerifyEmail(ctx, u, token)
	}
}

func (s *AuthService) newUserToken(ctx context.Context, userID uint, purpose string, ttl time.Duration) (string, error) {
	raw, hash, err := auth.NewToken()
	if err != nil {
		return "", err
	}
	return raw, s.tokens.CreateUserToken(ctx, &models.UserToken{
		UserID: userID, Purpose: purpose, TokenHash: hash, ExpiresAt: time.Now().Add(ttl),
	})
}

// useToken validates a one-time token and marks it used.
func (s *AuthService) useToken(ctx context.Context, purpose, raw string) (*models.UserToken, error) {
	bad := invalid("this link is invalid or has expired")
	t, err := s.tokens.GetUserToken(ctx, purpose, auth.HashToken(raw))
	if errors.Is(err, apperr.ErrNotFound) {
		return nil, bad
	}
	if err != nil {
		return nil, err
	}
	if t.UsedAt != nil || time.Now().After(t.ExpiresAt) {
		return nil, bad
	}
	if ok, err := s.tokens.MarkUserTokenUsed(ctx, t.ID); err != nil || !ok {
		return nil, bad
	}
	return t, nil
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
