package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/bitcoinbrisbane/CollectiveShift/backend/internal/auth"
	"github.com/bitcoinbrisbane/CollectiveShift/backend/internal/secrets"
	"github.com/bitcoinbrisbane/CollectiveShift/backend/internal/store/memory"
	"github.com/bitcoinbrisbane/CollectiveShift/backend/internal/swyftx"
	"github.com/bitcoinbrisbane/CollectiveShift/backend/internal/webauthn"
	wt "github.com/bitcoinbrisbane/CollectiveShift/backend/internal/webauthn/webauthntest"
)

type fakeCS struct{ tier string }

func (f fakeCS) Exchange(context.Context, string, string) (*auth.Member, string, error) {
	if f.tier == "" {
		return nil, "", auth.ErrNotMember
	}
	return &auth.Member{ExternalID: "cs-1", Email: "a@b.c", Name: "A", Tier: f.tier}, "refresh", nil
}
func (f fakeCS) Recheck(context.Context, string) (*auth.Member, string, error) {
	return f.Exchange(context.Background(), "", "")
}

type fakeSwyftx struct {
	orders   []swyftx.OrderRequest
	balances []swyftx.Balance
	prices   []swyftx.AssetPrice
}

func (f *fakeSwyftx) AccessToken(_ context.Context, _, key string) (string, error) {
	if strings.HasPrefix(key, "bad") {
		return "", &swyftx.APIError{Status: 401}
	}
	return "tok", nil
}
func (f *fakeSwyftx) Forget(string) {}
func (f *fakeSwyftx) Balances(context.Context, string) ([]swyftx.Balance, error) {
	return f.balances, nil
}
func (f *fakeSwyftx) AssetPrices(context.Context) ([]swyftx.AssetPrice, error) {
	return f.prices, nil
}
func (f *fakeSwyftx) Rate(context.Context, string, string, string, string, string) (*swyftx.Rate, error) {
	return &swyftx.Rate{Price: "100000"}, nil
}
func (f *fakeSwyftx) PlaceOrder(_ context.Context, _ string, o swyftx.OrderRequest) (*swyftx.OrderResponse, error) {
	f.orders = append(f.orders, o)
	return &swyftx.OrderResponse{OrderUUID: "ord-1"}, nil
}

func newTestServer(t *testing.T, tier string) (*Server, *fakeSwyftx) {
	t.Helper()
	sealer, _ := secrets.NewSealer(bytes.Repeat([]byte{7}, 32))
	fx := &fakeSwyftx{}
	return &Server{
		Store: memory.New(), Sessions: auth.NewSessions([]byte("test-secret-test-secret-test-sec"), time.Hour),
		Membership: fakeCS{tier: tier}, Exchange: fx, Sealer: sealer,
		Limits: Limits{MaxOrderAUD: 1000, MaxDailyOrderAUD: 1500}, Recheck: time.Hour,
		Assets: []string{"BTC", "ETH"}, Log: slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)),
		RP:          &webauthn.RP{ID: "signals.example.com", Name: "CS Signals", Origins: []string{"https://signals.example.com"}},
		AppleAppIDs: []string{"TEAMID.io.collectiveshift.signals"},
	}, fx
}

func do(t *testing.T, h http.Handler, method, path, token string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var b []byte
	if body != nil {
		b, _ = json.Marshal(body)
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(b))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

func login(t *testing.T, h http.Handler) string {
	rr := do(t, h, "POST", "/v1/auth/exchange", "", map[string]string{"code": "c", "codeVerifier": strings.Repeat("v", 43)})
	if rr.Code != 200 {
		t.Fatalf("login: %d %s", rr.Code, rr.Body)
	}
	var out struct{ Token string }
	json.Unmarshal(rr.Body.Bytes(), &out)
	return out.Token
}

func TestNonMemberRejected(t *testing.T) {
	s, _ := newTestServer(t, "")
	rr := do(t, s.Routes(), "POST", "/v1/auth/exchange", "", map[string]string{"code": "c", "codeVerifier": strings.Repeat("v", 43)})
	if rr.Code != http.StatusForbidden {
		t.Fatalf("want 403, got %d", rr.Code)
	}
}

func TestSignalsRequireAuth(t *testing.T) {
	s, _ := newTestServer(t, "pro")
	if rr := do(t, s.Routes(), "GET", "/v1/signals", "", nil); rr.Code != 401 {
		t.Fatalf("want 401, got %d", rr.Code)
	}
}

// registerPasskey adds a passkey for the signed-in user and returns its authenticator.
func registerPasskey(t *testing.T, h http.Handler, tok string) *wt.Authenticator {
	t.Helper()
	a := wt.New("signals.example.com", "https://signals.example.com")
	b := decode[beginResp](t, do(t, h, "POST", "/v1/passkeys/register/begin", tok, nil))
	ch, _ := webauthn.DecodeB64(b.PublicKey.Challenge)
	cd, att := a.Register(ch, uv)
	rr := do(t, h, "POST", "/v1/passkeys/register/finish", tok, map[string]string{
		"challengeId": b.ChallengeID, "credentialId": webauthn.B64.EncodeToString(a.CredID),
		"clientDataJSON": webauthn.B64.EncodeToString(cd), "attestationObject": webauthn.B64.EncodeToString(att)})
	if rr.Code != 201 {
		t.Fatalf("register passkey: %d %s", rr.Code, rr.Body)
	}
	return a
}

// confirm performs the step-up: fetches a trade challenge for the current details and
// signs it, adding the assertion fields to the trade body.
func confirm(t *testing.T, h http.Handler, tok string, a *wt.Authenticator, trade map[string]any, flags byte) {
	t.Helper()
	rr := do(t, h, "POST", "/v1/trades/challenge", tok, trade)
	if rr.Code != 200 {
		t.Fatalf("trade challenge: %d %s", rr.Code, rr.Body)
	}
	b := decode[beginResp](t, rr)
	ch, _ := webauthn.DecodeB64(b.PublicKey.Challenge)
	cd, ad, sig := a.Assert(ch, flags)
	trade["challengeId"] = b.ChallengeID
	trade["credentialId"] = webauthn.B64.EncodeToString(a.CredID)
	trade["clientDataJSON"] = webauthn.B64.EncodeToString(cd)
	trade["authenticatorData"] = webauthn.B64.EncodeToString(ad)
	trade["signature"] = webauthn.B64.EncodeToString(sig)
}

func TestTradeFlowLimitsAndIdempotency(t *testing.T) {
	s, fx := newTestServer(t, "pro")
	h := s.Routes()
	tok := login(t, h)
	a := registerPasskey(t, h, tok)

	trade := map[string]any{"asset": "BTC", "side": "BUY", "amountAud": 900, "idempotencyKey": "key-0000000000000001"}
	if rr := do(t, h, "POST", "/v1/trades", tok, trade); rr.Code != http.StatusPreconditionRequired {
		t.Fatalf("trade without key: got %d %s", rr.Code, rr.Body)
	}

	if rr := do(t, h, "PUT", "/v1/swyftx/key", tok, map[string]string{"apiKey": "bad-key-xxxxxxxxxxxxxxxx"}); rr.Code != 400 {
		t.Fatalf("bad key should be rejected, got %d", rr.Code)
	}
	if rr := do(t, h, "PUT", "/v1/swyftx/key", tok, map[string]string{"apiKey": "good-key-xxxxxxxxxxxxxxx"}); rr.Code != 200 {
		t.Fatalf("put key: %d %s", rr.Code, rr.Body)
	}

	trade["idempotencyKey"] = "key-0000000000000002"
	confirm(t, h, tok, a, trade, uv)
	if rr := do(t, h, "POST", "/v1/trades", tok, trade); rr.Code != 201 {
		t.Fatalf("trade: %d %s", rr.Code, rr.Body)
	}
	s.lastTrade = nil // skip cooldown
	if rr := do(t, h, "POST", "/v1/trades", tok, trade); rr.Code != 200 {
		t.Fatalf("replay should return original: %d %s", rr.Code, rr.Body)
	}
	if len(fx.orders) != 1 {
		t.Fatalf("replay must not resubmit; orders=%d", len(fx.orders))
	}
	if o := fx.orders[0]; o.OrderType != swyftx.MarketBuy || o.Primary != "AUD" || o.Secondary != "BTC" || o.Quantity != "900.00" {
		t.Fatalf("unexpected order %+v", o)
	}

	s.lastTrade = nil
	trade["idempotencyKey"] = "key-0000000000000003"
	confirm(t, h, tok, a, trade, uv)
	if rr := do(t, h, "POST", "/v1/trades", tok, trade); rr.Code != 400 || !strings.Contains(rr.Body.String(), "daily limit") {
		t.Fatalf("daily limit should apply: %d %s", rr.Code, rr.Body)
	}

	unconfirmed := map[string]any{"asset": "BTC", "side": "BUY", "amountAud": 900, "idempotencyKey": "key-0000000000000004"}
	if rr := do(t, h, "POST", "/v1/trades", tok, unconfirmed); rr.Code != 400 {
		t.Fatalf("trade without a passkey assertion must fail: %d %s", rr.Code, rr.Body)
	}
}

func TestLimitSellSendsInvertedTrigger(t *testing.T) {
	s, fx := newTestServer(t, "pro")
	h := s.Routes()
	tok := login(t, h)
	a := registerPasskey(t, h, tok)
	do(t, h, "PUT", "/v1/swyftx/key", tok, map[string]string{"apiKey": "good-key-xxxxxxxxxxxxxxx"})

	trade := map[string]any{"asset": "BTC", "side": "SELL", "amountAud": 100, "orderType": "LIMIT", "limitPrice": "4",
		"idempotencyKey": "key-limit-sell-000001"}
	confirm(t, h, tok, a, trade, uv)
	if rr := do(t, h, "POST", "/v1/trades", tok, trade); rr.Code != 201 {
		t.Fatalf("limit sell: %d %s", rr.Code, rr.Body)
	}
	o := fx.orders[0]
	if o.OrderType != swyftx.LimitSell || o.Trigger != "0.25" {
		t.Fatalf("want LIMIT_SELL trigger 0.25 (secondary per primary), got %s %s", o.OrderType, o.Trigger)
	}
}

func TestTradeStepUp(t *testing.T) {
	s, fx := newTestServer(t, "pro")
	h := s.Routes()
	tok := login(t, h)
	do(t, h, "PUT", "/v1/swyftx/key", tok, map[string]string{"apiKey": "good-key-xxxxxxxxxxxxxxx"})

	trade := map[string]any{"asset": "BTC", "side": "BUY", "amountAud": 100, "idempotencyKey": "key-stepup-00000001"}
	if rr := do(t, h, "POST", "/v1/trades/challenge", tok, trade); rr.Code != http.StatusPreconditionRequired {
		t.Fatalf("challenge without a passkey: %d %s", rr.Code, rr.Body)
	}
	a := registerPasskey(t, h, tok)

	// The assertion authorises the exact details it was requested for; tampering after
	// the Face ID prompt must fail.
	confirm(t, h, tok, a, trade, uv)
	trade["amountAud"] = 500
	if rr := do(t, h, "POST", "/v1/trades", tok, trade); rr.Code != 400 || !strings.Contains(rr.Body.String(), "does not match") {
		t.Fatalf("tampered amount must fail: %d %s", rr.Code, rr.Body)
	}
	trade["amountAud"] = 100

	// No Face ID (UV flag missing) must fail.
	confirm(t, h, tok, a, trade, wt.FlagUP)
	if rr := do(t, h, "POST", "/v1/trades", tok, trade); rr.Code != 401 {
		t.Fatalf("assertion without UV must fail: %d %s", rr.Code, rr.Body)
	}
	if len(fx.orders) != 0 {
		t.Fatalf("no order may be placed before a valid confirmation; orders=%d", len(fx.orders))
	}

	confirm(t, h, tok, a, trade, uv)
	if rr := do(t, h, "POST", "/v1/trades", tok, trade); rr.Code != 201 {
		t.Fatalf("confirmed trade: %d %s", rr.Code, rr.Body)
	}

	// A consumed challenge cannot authorise a second, different order.
	s.lastTrade = nil
	trade["idempotencyKey"] = "key-stepup-00000002"
	if rr := do(t, h, "POST", "/v1/trades", tok, trade); rr.Code != 400 || !strings.Contains(rr.Body.String(), "expired") {
		t.Fatalf("replayed challenge must fail: %d %s", rr.Code, rr.Body)
	}
	if len(fx.orders) != 1 {
		t.Fatalf("exactly one order should have been placed; orders=%d", len(fx.orders))
	}
}

func TestPortfolio(t *testing.T) {
	s, fx := newTestServer(t, "pro")
	h := s.Routes()
	tok := login(t, h)

	if rr := do(t, h, "GET", "/v1/swyftx/portfolio", tok, nil); rr.Code != http.StatusPreconditionRequired {
		t.Fatalf("portfolio without a key: %d %s", rr.Code, rr.Body)
	}
	do(t, h, "PUT", "/v1/swyftx/key", tok, map[string]string{"apiKey": "good-key-xxxxxxxxxxxxxxx"})

	fx.balances = []swyftx.Balance{
		{AssetID: 3, AvailableBalance: "0.5"},  // BTC
		{AssetID: 1, AvailableBalance: "1000"}, // AUD, no market entry
		{AssetID: 5, AvailableBalance: "0"},    // zero balances dropped
		{AssetID: 99, AvailableBalance: "7"},   // unlisted asset skipped
		{AssetID: 4, AvailableBalance: "not-a-number"},
	}
	fx.prices = []swyftx.AssetPrice{
		{ID: 3, Code: "BTC", Name: "Bitcoin", Buy: "90000", Sell: "88000"},
		{ID: 5, Code: "ETH", Name: "Ethereum", Buy: "2600", Sell: "2500"},
		{ID: 4, Code: "TRX", Name: "TRON", Buy: "0.45", Sell: "0.44"},
	}

	rr := do(t, h, "GET", "/v1/swyftx/portfolio", tok, nil)
	if rr.Code != 200 {
		t.Fatalf("portfolio: %d %s", rr.Code, rr.Body)
	}
	var out struct {
		TotalAud float64   `json:"totalAud"`
		Assets   []holding `json:"assets"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	// 0.5 BTC at the sell price (88000) + 1000 AUD at par.
	if out.TotalAud != 45000 {
		t.Fatalf("total: %v", out.TotalAud)
	}
	if len(out.Assets) != 2 || out.Assets[0].Code != "BTC" || out.Assets[1].Code != "AUD" {
		t.Fatalf("assets (largest first, zero/unknown dropped): %+v", out.Assets)
	}
	btc := out.Assets[0]
	if btc.ValueAUD != 44000 || btc.PriceAUD != 88000 || btc.Share != 44000.0/45000 {
		t.Fatalf("btc holding: %+v", btc)
	}
}
