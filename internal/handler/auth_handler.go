package handler

import (
	"net/http"
	"net/url"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/oauth2"

	"github.com/wiz-jayyy/TeamBoard-be/internal/auth"
	"github.com/wiz-jayyy/TeamBoard-be/internal/config"
	"github.com/wiz-jayyy/TeamBoard-be/internal/models"
	"github.com/wiz-jayyy/TeamBoard-be/internal/service"
)

const (
	refreshCookie  = "tb_refresh"
	refreshPath    = "/v1/auth"
	oauthStateCk   = "tb_oauth_state"
	oauthVerifier  = "tb_oauth_verifier"
	oauthCookiePth = "/v1/auth/oauth"
)

type AuthHandler struct {
	svc       *service.AuthService
	providers map[string]*service.OAuthProvider
	cfg       config.Config
}

func NewAuthHandler(svc *service.AuthService, providers map[string]*service.OAuthProvider, cfg config.Config) *AuthHandler {
	return &AuthHandler{svc: svc, providers: providers, cfg: cfg}
}

type registerRequest struct {
	Email    string `json:"email" binding:"required,email" example:"ada@example.com"`
	Name     string `json:"name" binding:"required,max=80" example:"Ada Lovelace"`
	Password string `json:"password" binding:"required,min=8,max=72" example:"correct-horse-battery"`
}

type loginRequest struct {
	Email    string `json:"email" binding:"required" example:"ada@example.com"`
	Password string `json:"password" binding:"required" example:"correct-horse-battery"`
}

type authResponse struct {
	AccessToken string       `json:"access_token"`
	ExpiresAt   time.Time    `json:"expires_at"`
	User        *models.User `json:"user"`
}

type tokenRequest struct {
	Token string `json:"token" binding:"required"`
}

type emailRequest struct {
	Email string `json:"email" binding:"required"`
}

type resetPasswordRequest struct {
	Token    string `json:"token" binding:"required"`
	Password string `json:"password" binding:"required,min=8,max=72"`
}

type updateProfileRequest struct {
	Name string `json:"name" binding:"required,max=80"`
}

func clientInfo(c *gin.Context) service.ClientInfo {
	return service.ClientInfo{UserAgent: c.Request.UserAgent(), IP: c.ClientIP()}
}

// setSession puts the refresh token in an httpOnly cookie (JavaScript can't
// read it, which protects it from XSS) and returns the access token as JSON.
func (h *AuthHandler) setSession(c *gin.Context, status int, s *service.Session) {
	h.setCookie(c, refreshCookie, s.RefreshToken, refreshPath, int(time.Until(s.RefreshExpiresAt).Seconds()))
	c.JSON(status, authResponse{AccessToken: s.AccessToken, ExpiresAt: s.AccessExpiresAt, User: s.User})
}

func (h *AuthHandler) setCookie(c *gin.Context, name, value, path string, maxAge int) {
	sameSite := http.SameSiteLaxMode
	switch h.cfg.CookieSameSite {
	case "strict":
		sameSite = http.SameSiteStrictMode
	case "none": // needed when frontend and API are on different sites in production
		sameSite = http.SameSiteNoneMode
	}
	c.SetSameSite(sameSite)
	c.SetCookie(name, value, maxAge, path, "", h.cfg.CookieSecure, true)
}

// Register godoc
// @Summary  Create an account (also creates a personal workspace and sends a verification email)
// @Tags     auth
// @Accept   json
// @Produce  json
// @Param    body body registerRequest true "Account details"
// @Success  201 {object} authResponse
// @Failure  400 {object} ErrorResponse
// @Failure  409 {object} ErrorResponse
// @Router   /auth/register [post]
func (h *AuthHandler) Register(c *gin.Context) {
	var req registerRequest
	if !bindJSON(c, &req) {
		return
	}
	s, err := h.svc.Register(c.Request.Context(), req.Email, req.Name, req.Password, clientInfo(c))
	if err != nil {
		respondError(c, err)
		return
	}
	h.setSession(c, http.StatusCreated, s)
}

// Login godoc
// @Summary  Log in with email and password
// @Tags     auth
// @Accept   json
// @Produce  json
// @Param    body body loginRequest true "Credentials"
// @Success  200 {object} authResponse
// @Failure  401 {object} ErrorResponse
// @Failure  429 {object} ErrorResponse
// @Router   /auth/login [post]
func (h *AuthHandler) Login(c *gin.Context) {
	var req loginRequest
	if !bindJSON(c, &req) {
		return
	}
	s, err := h.svc.Login(c.Request.Context(), req.Email, req.Password, clientInfo(c))
	if err != nil {
		respondError(c, err)
		return
	}
	h.setSession(c, http.StatusOK, s)
}

// Refresh godoc
// @Summary  Get a new access token using the refresh-token cookie (rotates the cookie)
// @Tags     auth
// @Produce  json
// @Success  200 {object} authResponse
// @Failure  401 {object} ErrorResponse
// @Router   /auth/refresh [post]
func (h *AuthHandler) Refresh(c *gin.Context) {
	raw, _ := c.Cookie(refreshCookie)
	s, err := h.svc.Refresh(c.Request.Context(), raw, clientInfo(c))
	if err != nil {
		h.setCookie(c, refreshCookie, "", refreshPath, -1)
		respondError(c, err)
		return
	}
	h.setSession(c, http.StatusOK, s)
}

// Logout godoc
// @Summary  Log out (revokes the refresh token and clears the cookie)
// @Tags     auth
// @Success  204
// @Router   /auth/logout [post]
func (h *AuthHandler) Logout(c *gin.Context) {
	raw, _ := c.Cookie(refreshCookie)
	if err := h.svc.Logout(c.Request.Context(), raw); err != nil {
		respondError(c, err)
		return
	}
	h.setCookie(c, refreshCookie, "", refreshPath, -1)
	c.Status(http.StatusNoContent)
}

// Me godoc
// @Summary   Get the logged-in user
// @Tags      auth
// @Produce   json
// @Security  BearerAuth
// @Success   200 {object} models.User
// @Router    /auth/me [get]
func (h *AuthHandler) Me(c *gin.Context) {
	u, err := h.svc.Me(c.Request.Context(), userID(c))
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusOK, u)
}

// UpdateMe godoc
// @Summary   Update the logged-in user's profile
// @Tags      auth
// @Accept    json
// @Produce   json
// @Security  BearerAuth
// @Param     body body updateProfileRequest true "Profile"
// @Success   200 {object} models.User
// @Router    /auth/me [patch]
func (h *AuthHandler) UpdateMe(c *gin.Context) {
	var req updateProfileRequest
	if !bindJSON(c, &req) {
		return
	}
	u, err := h.svc.UpdateProfile(c.Request.Context(), userID(c), req.Name)
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusOK, u)
}

// VerifyEmail godoc
// @Summary  Confirm an email address with the token from the verification email
// @Tags     auth
// @Accept   json
// @Param    body body tokenRequest true "Token"
// @Success  204
// @Failure  400 {object} ErrorResponse
// @Router   /auth/verify-email [post]
func (h *AuthHandler) VerifyEmail(c *gin.Context) {
	var req tokenRequest
	if !bindJSON(c, &req) {
		return
	}
	if err := h.svc.VerifyEmail(c.Request.Context(), req.Token); err != nil {
		respondError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// ResendVerification godoc
// @Summary   Send the verification email again
// @Tags      auth
// @Security  BearerAuth
// @Success   204
// @Router    /auth/resend-verification [post]
func (h *AuthHandler) ResendVerification(c *gin.Context) {
	if err := h.svc.ResendVerification(c.Request.Context(), userID(c)); err != nil {
		respondError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// ForgotPassword godoc
// @Summary  Email a password-reset link (always returns 204, even for unknown emails)
// @Tags     auth
// @Accept   json
// @Param    body body emailRequest true "Email"
// @Success  204
// @Router   /auth/forgot-password [post]
func (h *AuthHandler) ForgotPassword(c *gin.Context) {
	var req emailRequest
	if !bindJSON(c, &req) {
		return
	}
	if err := h.svc.ForgotPassword(c.Request.Context(), req.Email); err != nil {
		respondError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// ResetPassword godoc
// @Summary  Set a new password with the token from the reset email (logs out all devices)
// @Tags     auth
// @Accept   json
// @Param    body body resetPasswordRequest true "Token and new password"
// @Success  204
// @Failure  400 {object} ErrorResponse
// @Router   /auth/reset-password [post]
func (h *AuthHandler) ResetPassword(c *gin.Context) {
	var req resetPasswordRequest
	if !bindJSON(c, &req) {
		return
	}
	if err := h.svc.ResetPassword(c.Request.Context(), req.Token, req.Password); err != nil {
		respondError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// Providers godoc
// @Summary  List the enabled OAuth providers
// @Tags     auth
// @Produce  json
// @Success  200 {object} map[string][]string
// @Router   /auth/providers [get]
func (h *AuthHandler) Providers(c *gin.Context) {
	names := []string{}
	for _, p := range []string{"github", "google"} {
		if _, ok := h.providers[p]; ok {
			names = append(names, p)
		}
	}
	c.JSON(http.StatusOK, gin.H{"providers": names})
}

// OAuthStart godoc
// @Summary  Start OAuth login: redirects to GitHub or Google
// @Tags     auth
// @Param    provider path string true "github or google"
// @Success  302
// @Router   /auth/oauth/{provider} [get]
func (h *AuthHandler) OAuthStart(c *gin.Context) {
	p, ok := h.providers[c.Param("provider")]
	if !ok {
		c.Redirect(http.StatusFound, h.cfg.FrontendURL+"/login?error=oauth_unavailable")
		return
	}
	state, _, err := auth.NewToken()
	if err != nil {
		respondError(c, err)
		return
	}
	verifier := oauth2.GenerateVerifier()
	h.setCookie(c, oauthStateCk, state, oauthCookiePth, 600)
	h.setCookie(c, oauthVerifier, verifier, oauthCookiePth, 600)
	c.Redirect(http.StatusFound, p.AuthURL(state, verifier))
}

// OAuthCallback godoc
// @Summary  OAuth callback: the provider redirects here; we log the user in and redirect to the app
// @Tags     auth
// @Param    provider path string true "github or google"
// @Success  302
// @Router   /auth/oauth/{provider}/callback [get]
func (h *AuthHandler) OAuthCallback(c *gin.Context) {
	fail := func(reason string) {
		c.Redirect(http.StatusFound, h.cfg.FrontendURL+"/login?error="+url.QueryEscape(reason))
	}
	p, ok := h.providers[c.Param("provider")]
	if !ok {
		fail("oauth_unavailable")
		return
	}
	state, _ := c.Cookie(oauthStateCk)
	verifier, _ := c.Cookie(oauthVerifier)
	h.setCookie(c, oauthStateCk, "", oauthCookiePth, -1)
	h.setCookie(c, oauthVerifier, "", oauthCookiePth, -1)

	// The state must match the cookie we set: this blocks CSRF login attacks.
	if state == "" || c.Query("state") != state || c.Query("code") == "" {
		fail("oauth_state")
		return
	}
	profile, err := p.Exchange(c.Request.Context(), c.Query("code"), verifier)
	if err != nil {
		fail("oauth_failed")
		return
	}
	s, err := h.svc.OAuthLogin(c.Request.Context(), profile, clientInfo(c))
	if err != nil {
		fail(err.Error())
		return
	}
	h.setCookie(c, refreshCookie, s.RefreshToken, refreshPath, int(time.Until(s.RefreshExpiresAt).Seconds()))
	c.Redirect(http.StatusFound, h.cfg.FrontendURL+"/auth/callback")
}
