// Package swyftx is a minimal client for the Swyftx REST API (https://docs.swyftx.com.au).
//
// Auth: a user's API key is exchanged at POST /auth/refresh/ for a short-lived JWT access
// token, sent as "Authorization: Bearer <token>". Use https://api.demo.swyftx.com.au for
// the demo (paper) environment.
//
// Contract notes (issue #3), from the Swyftx Apiary docs and two community wrappers:
//   - orderType is sent by name (MARKET_BUY, LIMIT_SELL, ...). Some docs versions show numeric
//     codes 1-6; set Client.NumericOrderTypes (SWYFTX_NUMERIC_ORDER_TYPES=true) if demo rejects names.
//   - Limit/stop BUY trigger is primary per secondary (e.g. 52000 AUD/BTC).
//     Limit/stop SELL trigger is secondary per primary (e.g. 1/52000 BTC per AUD). See Trigger.
//   - POST /orders/ has returned both {"orderUuid": "..."} and {"orderId": n} across versions.
//
// The opt-in integration test (integration_test.go) checks all of this against the demo API.
package swyftx

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// OrderType is a Swyftx order type, named as in the Swyftx docs.
type OrderType string

const (
	MarketBuy     OrderType = "MARKET_BUY"
	MarketSell    OrderType = "MARKET_SELL"
	LimitBuy      OrderType = "LIMIT_BUY"
	LimitSell     OrderType = "LIMIT_SELL"
	StopLimitBuy  OrderType = "STOP_LIMIT_BUY"
	StopLimitSell OrderType = "STOP_LIMIT_SELL"
)

var orderTypeCodes = map[OrderType]int{
	MarketBuy: 1, MarketSell: 2, LimitBuy: 3, LimitSell: 4, StopLimitBuy: 5, StopLimitSell: 6,
}

// IsSell reports whether the order sells the secondary asset.
func (t OrderType) IsSell() bool { return strings.HasSuffix(string(t), "_SELL") }

// Trigger converts a user-facing limit price (primary per secondary, e.g. AUD per BTC) into the
// trigger Swyftx expects: unchanged for buys, inverted (secondary per primary) for sells.
func Trigger(t OrderType, pricePrimaryPerSecondary string) (string, error) {
	p, ok := new(big.Rat).SetString(strings.TrimSpace(pricePrimaryPerSecondary))
	if !ok || p.Sign() <= 0 {
		return "", errors.New("limit price must be a positive number")
	}
	if !t.IsSell() {
		return p.FloatString(8), nil
	}
	inv := new(big.Rat).Inv(p)
	f, _ := inv.Float64()
	return strconv.FormatFloat(f, 'g', 12, 64), nil
}

type Client struct {
	BaseURL string
	HTTP    *http.Client
	// NumericOrderTypes sends orderType as 1-6 instead of its name.
	NumericOrderTypes bool

	mu     sync.Mutex
	tokens map[string]cachedToken // keyed by user ID

	pricesMu sync.Mutex
	prices   []AssetPrice
	pricesAt time.Time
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

// AssetPrice is one entry from the public GET /markets/info/basic/: asset identity plus
// indicative AUD buy/sell prices as decimal strings. AUD itself is not listed (it is the
// base asset); callers must value it at 1.
type AssetPrice struct {
	ID   int    `json:"id"`
	Code string `json:"code"`
	Name string `json:"name"`
	Buy  string `json:"buy"`  // AUD per unit, what you'd pay
	Sell string `json:"sell"` // AUD per unit, what you'd receive
}

const priceCacheTTL = 30 * time.Second

// AssetPrices returns AUD prices for every listed asset, cached briefly: the full list is
// a single public call and portfolio views refresh often.
func (c *Client) AssetPrices(ctx context.Context) ([]AssetPrice, error) {
	c.pricesMu.Lock()
	defer c.pricesMu.Unlock()
	if time.Since(c.pricesAt) < priceCacheTTL && c.prices != nil {
		return c.prices, nil
	}
	var out []AssetPrice
	if err := c.do(ctx, http.MethodGet, "/markets/info/basic/", "", nil, &out); err != nil {
		return nil, err
	}
	c.prices, c.pricesAt = out, time.Now()
	return out, nil
}

// Rate is an indicative price for converting `amount` of one asset to another.
type Rate struct {
	Mid    string `json:"mid,omitempty"`
	Price  string `json:"price"`
	Amount string `json:"amount,omitempty"`
	Total  string `json:"total,omitempty"`
	Fee    string `json:"feePerUnit,omitempty"`
}

func (c *Client) Rate(ctx context.Context, token string, buy, sell, amount, limitAsset string) (*Rate, error) {
	body := map[string]string{"buy": buy, "sell": sell, "amount": amount, "limit": limitAsset}
	var out Rate
	return &out, c.do(ctx, http.MethodPost, "/orders/rate/", token, body, &out)
}

// OrderRequest mirrors POST /orders/.
// Primary is the quote asset (e.g. "AUD"), Secondary the traded asset (e.g. "BTC").
// AssetQuantity says which asset Quantity is denominated in.
// Trigger, when set, must already be in Swyftx's convention (use Trigger()).
type OrderRequest struct {
	Primary       string    `json:"primary"`
	Secondary     string    `json:"secondary"`
	Quantity      string    `json:"quantity"`
	AssetQuantity string    `json:"assetQuantity"`
	OrderType     OrderType `json:"orderType"`
	Trigger       string    `json:"trigger,omitempty"`
}

type OrderResponse struct {
	OrderUUID string          `json:"orderUuid"`
	OrderID   json.RawMessage `json:"orderId"`
	Order     json.RawMessage `json:"order"`
	Processed bool            `json:"processed"`
}

// Ref returns the exchange's order reference, whichever field the API used.
func (r *OrderResponse) Ref() string {
	if r.OrderUUID != "" {
		return r.OrderUUID
	}
	return strings.Trim(string(r.OrderID), `"`)
}

func (c *Client) PlaceOrder(ctx context.Context, token string, o OrderRequest) (*OrderResponse, error) {
	var body any = o
	if c.NumericOrderTypes {
		code, ok := orderTypeCodes[o.OrderType]
		if !ok {
			return nil, fmt.Errorf("swyftx: unknown order type %q", o.OrderType)
		}
		body = struct {
			OrderRequest
			OrderType int `json:"orderType"`
		}{o, code}
	}
	var out OrderResponse
	if err := c.do(ctx, http.MethodPost, "/orders/", token, body, &out); err != nil {
		return nil, err
	}
	if out.Ref() == "" {
		return nil, errors.New("swyftx: order response had no order id")
	}
	return &out, nil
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
