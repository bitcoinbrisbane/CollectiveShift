package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// Member is a verified Collective Shift client.
type Member struct {
	ExternalID string // Collective Shift user ID
	Email      string
	Name       string
	Tier       string
}

var ErrNotMember = errors.New("account is not an active Collective Shift member")

// CollectiveShift verifies that a user is an active Collective Shift client.
//
// Collective Shift's member platform runs on WordPress, which has no public member API.
// This verifier expects them to expose a standard OAuth2 authorization-code endpoint
// (e.g. via a WordPress OAuth/OIDC server plugin) plus a userinfo endpoint that returns
// the member's tier. The iOS app runs the browser sign-in with PKCE, then hands the
// one-time code to this API; the client secret never leaves the server.
type CollectiveShift struct {
	TokenURL     string
	UserInfoURL  string
	ClientID     string
	ClientSecret string
	RedirectURI  string
	TierClaim    string
	AllowedTiers []string
	HTTP         *http.Client
}

type csTokens struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"`
}

// Exchange swaps an authorization code (+ PKCE verifier) for tokens and verifies membership.
// It returns the member and the upstream refresh token, which the API stores (encrypted)
// to re-check membership periodically.
func (c *CollectiveShift) Exchange(ctx context.Context, code, verifier string) (*Member, string, error) {
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {c.RedirectURI},
		"client_id":     {c.ClientID},
		"client_secret": {c.ClientSecret},
		"code_verifier": {verifier},
	}
	tok, err := c.token(ctx, form)
	if err != nil {
		return nil, "", err
	}
	m, err := c.userInfo(ctx, tok.AccessToken)
	return m, tok.RefreshToken, err
}

// Recheck refreshes the upstream token and re-verifies membership (cancelled members lose access).
func (c *CollectiveShift) Recheck(ctx context.Context, refreshToken string) (*Member, string, error) {
	form := url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {refreshToken},
		"client_id":     {c.ClientID},
		"client_secret": {c.ClientSecret},
	}
	tok, err := c.token(ctx, form)
	if err != nil {
		return nil, "", err
	}
	next := tok.RefreshToken
	if next == "" {
		next = refreshToken
	}
	m, err := c.userInfo(ctx, tok.AccessToken)
	return m, next, err
}

func (c *CollectiveShift) token(ctx context.Context, form url.Values) (*csTokens, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	res, err := c.client().Do(req)
	if err != nil {
		return nil, fmt.Errorf("collective shift token: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("collective shift token: status %d", res.StatusCode)
	}
	var t csTokens
	if err := json.NewDecoder(res.Body).Decode(&t); err != nil || t.AccessToken == "" {
		return nil, errors.New("collective shift token: bad response")
	}
	return &t, nil
}

func (c *CollectiveShift) userInfo(ctx context.Context, accessToken string) (*Member, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.UserInfoURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/json")
	res, err := c.client().Do(req)
	if err != nil {
		return nil, fmt.Errorf("collective shift userinfo: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("collective shift userinfo: status %d", res.StatusCode)
	}
	var info map[string]any
	if err := json.NewDecoder(res.Body).Decode(&info); err != nil {
		return nil, err
	}
	return c.memberFrom(info)
}

func (c *CollectiveShift) memberFrom(info map[string]any) (*Member, error) {
	str := func(keys ...string) string {
		for _, k := range keys {
			if v, ok := info[k]; ok && v != nil {
				return strings.TrimSpace(fmt.Sprint(v))
			}
		}
		return ""
	}
	m := &Member{
		ExternalID: str("sub", "ID", "id", "user_id"),
		Email:      strings.ToLower(str("email", "user_email")),
		Name:       str("name", "display_name"),
		Tier:       strings.ToLower(str(c.TierClaim)),
	}
	if m.ExternalID == "" {
		return nil, errors.New("collective shift userinfo: missing user id")
	}
	if active, ok := info["membership_active"].(bool); ok && !active {
		return nil, ErrNotMember
	}
	if !slices.Contains(c.AllowedTiers, m.Tier) {
		return nil, ErrNotMember
	}
	return m, nil
}

func (c *CollectiveShift) client() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 15 * time.Second}
}
