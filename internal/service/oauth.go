package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/github"
	"golang.org/x/oauth2/google"

	"github.com/wiz-jayyy/TeamBoard-be/internal/config"
)

// OAuthProfile is the user info we need from any provider.
type OAuthProfile struct {
	Provider       string
	ProviderUserID string
	Email          string
	EmailVerified  bool
	Name           string
	AvatarURL      string
}

type OAuthProvider struct {
	Name   string
	config *oauth2.Config
	fetch  func(ctx context.Context, c *http.Client) (OAuthProfile, error)
}

// NewOAuthProviders returns only the providers that have credentials configured.
func NewOAuthProviders(cfg config.Config) map[string]*OAuthProvider {
	providers := map[string]*OAuthProvider{}
	callback := func(name string) string { return cfg.APIURL + "/v1/auth/oauth/" + name + "/callback" }

	if cfg.GitHubClientID != "" {
		providers["github"] = &OAuthProvider{
			Name: "github",
			config: &oauth2.Config{
				ClientID: cfg.GitHubClientID, ClientSecret: cfg.GitHubClientSecret,
				Endpoint: github.Endpoint, RedirectURL: callback("github"),
				Scopes: []string{"read:user", "user:email"},
			},
			fetch: fetchGitHub,
		}
	}
	if cfg.GoogleClientID != "" {
		providers["google"] = &OAuthProvider{
			Name: "google",
			config: &oauth2.Config{
				ClientID: cfg.GoogleClientID, ClientSecret: cfg.GoogleClientSecret,
				Endpoint: google.Endpoint, RedirectURL: callback("google"),
				Scopes: []string{"openid", "email", "profile"},
			},
			fetch: fetchGoogle,
		}
	}
	return providers
}

// AuthURL is where we send the browser to log in with the provider.
// state protects against CSRF; the PKCE verifier protects the code exchange.
func (p *OAuthProvider) AuthURL(state, verifier string) string {
	return p.config.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier))
}

// Exchange trades the callback's code for a token, then loads the profile.
func (p *OAuthProvider) Exchange(ctx context.Context, code, verifier string) (OAuthProfile, error) {
	tok, err := p.config.Exchange(ctx, code, oauth2.VerifierOption(verifier))
	if err != nil {
		return OAuthProfile{}, fmt.Errorf("oauth exchange: %w", err)
	}
	profile, err := p.fetch(ctx, p.config.Client(ctx, tok))
	profile.Provider = p.Name
	return profile, err
}

func getJSON(ctx context.Context, c *http.Client, url string, dest any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	res, err := c.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: status %d", url, res.StatusCode)
	}
	return json.NewDecoder(res.Body).Decode(dest)
}

func fetchGitHub(ctx context.Context, c *http.Client) (OAuthProfile, error) {
	var u struct {
		ID        int64  `json:"id"`
		Login     string `json:"login"`
		Name      string `json:"name"`
		AvatarURL string `json:"avatar_url"`
	}
	if err := getJSON(ctx, c, "https://api.github.com/user", &u); err != nil {
		return OAuthProfile{}, err
	}
	var emails []struct {
		Email    string `json:"email"`
		Primary  bool   `json:"primary"`
		Verified bool   `json:"verified"`
	}
	if err := getJSON(ctx, c, "https://api.github.com/user/emails", &emails); err != nil {
		return OAuthProfile{}, err
	}
	p := OAuthProfile{ProviderUserID: strconv.FormatInt(u.ID, 10), Name: u.Name, AvatarURL: u.AvatarURL}
	if p.Name == "" {
		p.Name = u.Login
	}
	for _, e := range emails {
		if e.Primary {
			p.Email, p.EmailVerified = e.Email, e.Verified
		}
	}
	return p, nil
}

func fetchGoogle(ctx context.Context, c *http.Client) (OAuthProfile, error) {
	var u struct {
		Sub           string `json:"sub"`
		Email         string `json:"email"`
		EmailVerified bool   `json:"email_verified"`
		Name          string `json:"name"`
		Picture       string `json:"picture"`
	}
	if err := getJSON(ctx, c, "https://openidconnect.googleapis.com/v1/userinfo", &u); err != nil {
		return OAuthProfile{}, err
	}
	return OAuthProfile{
		ProviderUserID: u.Sub, Email: u.Email, EmailVerified: u.EmailVerified,
		Name: u.Name, AvatarURL: u.Picture,
	}, nil
}
