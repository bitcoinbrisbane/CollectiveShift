// Package swyftx is a minimal client for the Swyftx REST API (https://docs.swyftx.com.au).
//
// Auth: a user's API key is exchanged at POST /auth/refresh/ for a short-lived JWT access
// token, sent as "Authorization: Bearer <token>". Use https://api.demo.swyftx.com.au for
// the demo (paper) environment.
//
// NOTE: endpoint shapes follow the public docs and the PySwyft wrapper; verify field names
// and orderType codes against docs.swyftx.com.au before going live.
package swyftx

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Order types as documented by Swyftx.
const (
	MarketBuy     = 1
	MarketSell    = 2
	LimitBuy      = 3
	LimitSell     = 4
	StopLimitBuy  = 5
	StopLimitSell = 6
)

type Client struct {
	BaseURL string
	HTTP    *http.Client

	mu     sync.Mutex
	tokens map[string]cachedToken // keyed by user ID
}

type cachedToken struct {
	token string
	exp   time.Time
}

func New(baseURL string) *Client {
	return &Client{
		BaseURL: strings.TrimRight(baseURL, "/"),
		HTTP:    &http.Client{Timeout: 20 * time.Second},
		tokens:  map[string]cachedToken{},
	}
}

// APIError is a non-2xx response from Swyftx.
type APIError struct {
	Status int
	Body   string
}

func (e *APIError) Error() string { return fmt.Sprintf("swyftx: status %d: %s", e.Status, e.Body) }

// AccessToken returns a cached access token for the user, refreshing it from the API key if needed.
func (c *Client) AccessToken(ctx context.Context, userID, apiKey string) (string, error) {
	c.mu.Lock()
	if t, ok := c.tokens[userID]; ok && time.Now().Before(t.exp) {
		c.mu.Unlock()
		return t.token, nil
	}
	c.mu.Unlock()

	var out struct {
		AccessToken string `json:"accessToken"`
	}
	if err := c.do(ctx, http.MethodPost, "/auth/refresh/", "", map[string]string{"apiKey": apiKey}, &out); err != nil {
		return "", err
	}
	if out.AccessToken == "" {
		return "", fmt.Errorf("swyftx: empty access token")
	}
	c.mu.Lock()
	// Swyftx tokens last longer than this; refresh conservatively.
	c.tokens[userID] = cachedToken{token: out.AccessToken, exp: time.Now().Add(6 * time.Hour)}
	c.mu.Unlock()
	return out.AccessToken, nil
}

// Forget drops a cached token (call when a user removes or rotates their key).
func (c *Client) Forget(userID string) {
	c.mu.Lock()
	delete(c.tokens, userID)
	c.mu.Unlock()
}

type Balance struct {
	AssetID          int    `json:"assetId"`
	AvailableBalance string `json:"availableBalance"`
}

func (c *Client) Balances(ctx context.Context, token string) ([]Balance, error) {
	var out []Balance
	return out, c.do(ctx, http.MethodGet, "/user/balance/", token, nil, &out)
}

// Rate is an indicative price for converting `amount` of one asset to another.
type Rate struct {
	Amount string `json:"amount"`
	Total  string `json:"total"`
	Price  string `json:"price"`
	Fee    string `json:"feePerUnit"`
}

func (c *Client) Rate(ctx context.Context, token string, buy, sell, amount, limitAsset string) (*Rate, error) {
	body := map[string]string{"buy": buy, "sell": sell, "amount": amount, "limit": limitAsset}
	var out Rate
	return &out, c.do(ctx, http.MethodPost, "/orders/rate/", token, body, &out)
}

// OrderRequest mirrors POST /orders/.
// Primary is the quote asset (e.g. "AUD"), Secondary the traded asset (e.g. "BTC").
// AssetQuantity says which asset Quantity is denominated in.
type OrderRequest struct {
	Primary       string `json:"primary"`
	Secondary     string `json:"secondary"`
	Quantity      string `json:"quantity"`
	AssetQuantity string `json:"assetQuantity"`
	OrderType     int    `json:"orderType"`
	Trigger       string `json:"trigger,omitempty"`
}

type OrderResponse struct {
	OrderUUID string          `json:"orderUuid"`
	Order     json.RawMessage `json:"order"`
	Processed bool            `json:"processed"`
}

func (c *Client) PlaceOrder(ctx context.Context, token string, o OrderRequest) (*OrderResponse, error) {
	var out OrderResponse
	return &out, c.do(ctx, http.MethodPost, "/orders/", token, o, &out)
}

func (c *Client) do(ctx context.Context, method, path, token string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("swyftx %s %s: %w", method, path, err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return &APIError{Status: res.StatusCode, Body: truncate(string(raw), 300)}
	}
	if out == nil || len(raw) == 0 {
		return nil
	}
	return json.Unmarshal(raw, out)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
