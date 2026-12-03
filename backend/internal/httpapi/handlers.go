package httpapi

import (
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/bitcoinbrisbane/CollectiveShift/backend/internal/auth"
	"github.com/bitcoinbrisbane/CollectiveShift/backend/internal/store"
	"github.com/bitcoinbrisbane/CollectiveShift/backend/internal/swyftx"
	"github.com/bitcoinbrisbane/CollectiveShift/backend/internal/webauthn"
)

// ---- auth ----

func (s *Server) authConfig(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.AuthClient)
}

func (s *Server) authExchange(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Code         string `json:"code"`
		CodeVerifier string `json:"codeVerifier"`
	}
	if err := readJSON(r, &in); err != nil || in.Code == "" || len(in.CodeVerifier) < 43 {
		writeErr(w, http.StatusBadRequest, "code and codeVerifier required")
		return
	}
	m, refresh, err := s.Membership.Exchange(r.Context(), in.Code, in.CodeVerifier)
	if errors.Is(err, auth.ErrNotMember) {
		writeErr(w, http.StatusForbidden, "This app is for active Collective Shift members.")
		return
	}
	if err != nil {
		s.Log.Warn("cs exchange failed", "err", err)
		writeErr(w, http.StatusBadGateway, "could not verify membership")
		return
	}
	u, err := s.Store.UpsertUser(r.Context(), &store.User{
		ExternalID: m.ExternalID, Email: m.Email, Name: m.Name, Tier: m.Tier, VerifiedAt: time.Now(),
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "could not save user")
		return
	}
	sealed, err := s.Sealer.Seal([]byte(refresh), u.ID)
	if err == nil {
		err = s.Store.UpdateUserVerification(r.Context(), u.ID, m.Tier, sealed, time.Now(), false)
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "could not save user")
		return
	}
	tok, exp, err := s.Sessions.Issue(u.ID, m.Tier)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "could not issue session")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"token": tok, "expiresAt": exp, "user": publicUser(u, m.Tier)})
}

func publicUser(u *store.User, tier string) map[string]any {
	return map[string]any{"id": u.ID, "name": u.Name, "email": u.Email, "tier": tier}
}

func (s *Server) me(w http.ResponseWriter, _ *http.Request, u *store.User) {
	writeJSON(w, http.StatusOK, publicUser(u, u.Tier))
}

// ---- signals ----

func (s *Server) listSignals(w http.ResponseWriter, r *http.Request, _ *store.User) {
	sigs, err := s.Store.LatestSignals(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "could not load signals")
		return
	}
	// Actionable first, then by confidence.
	sort.SliceStable(sigs, func(i, j int) bool {
		ai, aj := sigs[i].Action != store.Hold, sigs[j].Action != store.Hold
		if ai != aj {
			return ai
		}
		return sigs[i].Confidence > sigs[j].Confidence
	})
	writeJSON(w, http.StatusOK, map[string]any{"signals": sigs, "disclaimer": disclaimer})
}

const disclaimer = "Signals are generated automatically from public social media sentiment. They are general information only, not financial advice. Crypto is volatile; only trade what you can afford to lose."

func (s *Server) signalHistory(w http.ResponseWriter, r *http.Request, _ *store.User) {
	asset := strings.ToUpper(r.PathValue("asset"))
	if !slices.Contains(s.Assets, asset) {
		writeErr(w, http.StatusNotFound, "unknown asset")
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	sigs, err := s.Store.SignalHistory(r.Context(), asset, limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "could not load history")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"asset": asset, "signals": sigs})
}

func (s *Server) listInfluencers(w http.ResponseWriter, r *http.Request, _ *store.User) {
	list, err := s.Store.ListInfluencers(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "could not load influencers")
		return
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Weight > list[j].Weight })
	type out struct {
		Handle    string  `json:"handle"`
		Weight    float64 `json:"weight"`
		Hits      int     `json:"hits"`
		Misses    int     `json:"misses"`
		Followers int     `json:"followers"`
	}
	res := make([]out, 0, len(list))
	for _, i := range list {
		if i.Active {
			res = append(res, out{i.Handle, i.Weight, i.Hits, i.Misses, i.Followers})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"influencers": res})
}

// ---- swyftx ----

func (s *Server) swyftxToken(r *http.Request, u *store.User) (string, error) {
	sealed, err := s.Store.GetSwyftxKey(r.Context(), u.ID)
	if err != nil {
		return "", err
	}
	key, err := s.Sealer.Open(sealed, u.ID)
	if err != nil {
		return "", err
	}
	return s.Exchange.AccessToken(r.Context(), u.ID, string(key))
}

func (s *Server) swyftxStatus(w http.ResponseWriter, r *http.Request, u *store.User) {
	_, err := s.Store.GetSwyftxKey(r.Context(), u.ID)
	writeJSON(w, http.StatusOK, map[string]bool{"connected": err == nil})
}

func (s *Server) putSwyftxKey(w http.ResponseWriter, r *http.Request, u *store.User) {
	var in struct {
		APIKey string `json:"apiKey"`
	}
	if err := readJSON(r, &in); err != nil || len(strings.TrimSpace(in.APIKey)) < 20 {
		writeErr(w, http.StatusBadRequest, "apiKey required")
		return
	}
	s.Exchange.Forget(u.ID)
	// Validate the key against Swyftx before storing it.
	if _, err := s.Exchange.AccessToken(r.Context(), u.ID, strings.TrimSpace(in.APIKey)); err != nil {
		writeErr(w, http.StatusBadRequest, "Swyftx rejected this API key")
		return
	}
	sealed, err := s.Sealer.Seal([]byte(strings.TrimSpace(in.APIKey)), u.ID)
	if err == nil {
		err = s.Store.PutSwyftxKey(r.Context(), u.ID, sealed)
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "could not store key")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"connected": true})
}

func (s *Server) deleteSwyftxKey(w http.ResponseWriter, r *http.Request, u *store.User) {
	s.Exchange.Forget(u.ID)
	if err := s.Store.DeleteSwyftxKey(r.Context(), u.ID); err != nil {
		writeErr(w, http.StatusInternalServerError, "could not remove key")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"connected": false})
}

func (s *Server) balances(w http.ResponseWriter, r *http.Request, u *store.User) {
	tok, err := s.swyftxToken(r, u)
	if err != nil {
		s.swyftxErr(w, err)
		return
	}
	b, err := s.Exchange.Balances(r.Context(), tok)
	if err != nil {
		s.swyftxErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"balances": b})
}

type holding struct {
	Code     string  `json:"code"`
	Name     string  `json:"name"`
	Balance  float64 `json:"balance"`
	PriceAUD float64 `json:"priceAud"`
	ValueAUD float64 `json:"valueAud"`
	Share    float64 `json:"share"` // of total, 0..1
}

// portfolio values the user's Swyftx balances in AUD for the wallet view: every holding
// at the indicative sell price (what it would fetch), AUD itself at 1.
func (s *Server) portfolio(w http.ResponseWriter, r *http.Request, u *store.User) {
	tok, err := s.swyftxToken(r, u)
	if err != nil {
		s.swyftxErr(w, err)
		return
	}
	balances, err := s.Exchange.Balances(r.Context(), tok)
	if err != nil {
		s.swyftxErr(w, err)
		return
	}
	prices, err := s.Exchange.AssetPrices(r.Context())
	if err != nil {
		s.swyftxErr(w, err)
		return
	}
	byID := make(map[int]swyftx.AssetPrice, len(prices))
	for _, p := range prices {
		byID[p.ID] = p
	}

	var total float64
	holdings := make([]holding, 0, len(balances))
	for _, b := range balances {
		qty, err := strconv.ParseFloat(b.AvailableBalance, 64)
		if err != nil || qty <= 0 {
			continue
		}
		h := holding{Balance: qty}
		if b.AssetID == audAssetID {
			h.Code, h.Name, h.PriceAUD = "AUD", "Australian Dollars", 1
		} else if p, ok := byID[b.AssetID]; ok {
			h.Code, h.Name = p.Code, p.Name
			if h.PriceAUD, err = strconv.ParseFloat(p.Sell, 64); err != nil {
				s.Log.Warn("portfolio: bad price", "asset", p.Code, "sell", p.Sell)
				continue
			}
		} else {
			s.Log.Warn("portfolio: unknown asset", "assetId", b.AssetID)
			continue
		}
		h.ValueAUD = qty * h.PriceAUD
		total += h.ValueAUD
		holdings = append(holdings, h)
	}
	if total > 0 {
		for i := range holdings {
			holdings[i].Share = holdings[i].ValueAUD / total
		}
	}
	sort.Slice(holdings, func(i, j int) bool { return holdings[i].ValueAUD > holdings[j].ValueAUD })
	writeJSON(w, http.StatusOK, map[string]any{"totalAud": total, "assets": holdings, "asOf": time.Now().UTC()})
}

// audAssetID is Swyftx's fixed id for AUD, the base asset; it has no market entry.
const audAssetID = 1

type tradeInput struct {
	Asset          string  `json:"asset"`
	Side           string  `json:"side"` // BUY | SELL
	AmountAUD      float64 `json:"amountAud"`
	OrderType      string  `json:"orderType,omitempty"` // MARKET (default) | LIMIT
	LimitPrice     string  `json:"limitPrice,omitempty"`
	SignalID       *int64  `json:"signalId,omitempty"`
	IdempotencyKey string  `json:"idempotencyKey,omitempty"`

	// Step-up (#5): the passkey assertion over the trade challenge. The server, not the
	// app, decides whether the user confirmed this exact order.
	ChallengeID       string `json:"challengeId,omitempty"`
	CredentialID      string `json:"credentialId,omitempty"`
	ClientDataJSON    string `json:"clientDataJSON,omitempty"`
	AuthenticatorData string `json:"authenticatorData,omitempty"`
	Signature         string `json:"signature,omitempty"`
}

// tradeBinding ties a challenge to the exact order it authorises; any change to the
// details between /v1/trades/challenge and /v1/trades invalidates the confirmation.
// Call after validate, which uppercases fields and defaults the order type.
func tradeBinding(userID string, in *tradeInput) []byte {
	h := sha256.Sum256([]byte(strings.Join([]string{
		userID, in.Asset, in.Side, strconv.FormatFloat(in.AmountAUD, 'f', 2, 64),
		in.OrderType, in.LimitPrice, in.IdempotencyKey,
	}, "\n")))
	return h[:]
}

func (s *Server) validate(in *tradeInput) error {
	in.Asset, in.Side, in.OrderType = strings.ToUpper(in.Asset), strings.ToUpper(in.Side), strings.ToUpper(in.OrderType)
	if in.OrderType == "" {
		in.OrderType = "MARKET"
	}
	switch {
	case !slices.Contains(s.Assets, in.Asset):
		return errors.New("unsupported asset")
	case in.Side != "BUY" && in.Side != "SELL":
		return errors.New("side must be BUY or SELL")
	case in.AmountAUD < 5:
		return errors.New("minimum order is $5 AUD")
	case in.AmountAUD > s.Limits.MaxOrderAUD:
		return fmt.Errorf("maximum order is $%.0f AUD", s.Limits.MaxOrderAUD)
	case in.OrderType != "MARKET" && in.OrderType != "LIMIT":
		return errors.New("orderType must be MARKET or LIMIT")
	case in.OrderType == "LIMIT":
		if p, err := strconv.ParseFloat(in.LimitPrice, 64); err != nil || p <= 0 {
			return errors.New("limitPrice required for LIMIT orders")
		}
	}
	return nil
}

func (s *Server) quote(w http.ResponseWriter, r *http.Request, u *store.User) {
	var in tradeInput
	if err := readJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid body")
		return
	}
	if err := s.validate(&in); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	tok, err := s.swyftxToken(r, u)
	if err != nil {
		s.swyftxErr(w, err)
		return
	}
	buy, sell := in.Asset, "AUD"
	if in.Side == "SELL" {
		buy, sell = "AUD", in.Asset
	}
	rate, err := s.Exchange.Rate(r.Context(), tok, buy, sell, strconv.FormatFloat(in.AmountAUD, 'f', 2, 64), "AUD")
	if err != nil {
		s.swyftxErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"quote": rate, "disclaimer": disclaimer})
}

// tradeChallengeTTL is deliberately short: the Face ID prompt happens right away,
// and a stale confirmation should never authorise an order.
const tradeChallengeTTL = 60 * time.Second

// tradeChallenge issues the WebAuthn challenge the app must have the user sign (Face ID)
// before POST /v1/trades will place this exact order.
func (s *Server) tradeChallenge(w http.ResponseWriter, r *http.Request, u *store.User) {
	var in tradeInput
	if err := readJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid body")
		return
	}
	if err := s.validate(&in); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(in.IdempotencyKey) < 16 {
		writeErr(w, http.StatusBadRequest, "idempotencyKey required")
		return
	}
	pks, err := s.Store.ListPasskeys(r.Context(), u.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "could not load passkeys")
		return
	}
	if len(pks) == 0 {
		writeErr(w, http.StatusPreconditionRequired, "add a passkey before trading")
		return
	}
	v, err := webauthn.NewChallenge()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "could not create challenge")
		return
	}
	id := newID()
	err = s.Store.CreateChallenge(r.Context(), &store.Challenge{
		ID: id, UserID: u.ID, Kind: "trade", Value: v,
		Binding: tradeBinding(u.ID, &in), ExpiresAt: time.Now().Add(tradeChallengeTTL),
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "could not create challenge")
		return
	}
	allow := make([]map[string]string, 0, len(pks))
	for _, p := range pks {
		allow = append(allow, map[string]string{"type": "public-key", "id": p.ID})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"challengeId": id,
		"publicKey": map[string]any{
			"rpId": s.RP.ID, "challenge": webauthn.B64.EncodeToString(v),
			"timeout": tradeChallengeTTL.Milliseconds(), "userVerification": "required",
			"allowCredentials": allow,
		},
	})
}

// verifyTradeStepUp consumes the challenge and verifies the passkey assertion over it.
// ok=false means a response has been written. A replayed request whose challenge was
// already consumed returns the originally recorded trade (handled here, not in the
// idempotency lookup, because the lookup would otherwise insert an unauthorised row).
func (s *Server) verifyTradeStepUp(w http.ResponseWriter, r *http.Request, u *store.User, in *tradeInput) (ok bool) {
	ch, err := s.Store.ConsumeChallenge(r.Context(), in.ChallengeID, "trade", time.Now())
	if err != nil {
		if existing, terr := s.Store.GetTradeByKey(r.Context(), u.ID, in.IdempotencyKey); terr == nil {
			writeJSON(w, http.StatusOK, map[string]any{"trade": existing})
			return false
		}
		writeErr(w, http.StatusBadRequest, "confirmation expired; try again")
		return false
	}
	if ch.UserID != u.ID || subtle.ConstantTimeCompare(ch.Binding, tradeBinding(u.ID, in)) != 1 {
		s.Log.Warn("trade step-up binding mismatch", "user", u.ID)
		writeErr(w, http.StatusBadRequest, "confirmation does not match this order")
		return false
	}
	fail := func() { writeErr(w, http.StatusUnauthorized, "order confirmation failed") }
	pk, err := s.Store.GetPasskey(r.Context(), strings.TrimRight(in.CredentialID, "="))
	if err != nil || pk.UserID != u.ID {
		fail()
		return false
	}
	cd, e1 := webauthn.DecodeB64(in.ClientDataJSON)
	ad, e2 := webauthn.DecodeB64(in.AuthenticatorData)
	sig, e3 := webauthn.DecodeB64(in.Signature)
	if errors.Join(e1, e2, e3) != nil {
		fail()
		return false
	}
	n, err := s.RP.VerifyAssertion(ch.Value, &webauthn.Credential{PublicKey: pk.PublicKey, SignCount: pk.SignCount}, cd, ad, sig)
	if err != nil {
		s.Log.Warn("trade step-up rejected", "user", u.ID, "passkey", pk.ID, "err", err)
		fail()
		return false
	}
	if err := s.Store.TouchPasskey(r.Context(), pk.ID, n, time.Now()); err != nil {
		s.Log.Error("touch passkey", "err", err)
	}
	return true
}

func (s *Server) createTrade(w http.ResponseWriter, r *http.Request, u *store.User) {
	var in tradeInput
	if err := readJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid body")
		return
	}
	if err := s.validate(&in); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(in.IdempotencyKey) < 16 {
		writeErr(w, http.StatusBadRequest, "idempotencyKey required")
		return
	}
	if _, err := s.Store.GetSwyftxKey(r.Context(), u.ID); err != nil {
		s.swyftxErr(w, err)
		return
	}
	if !s.verifyTradeStepUp(w, r, u, &in) {
		return
	}

	order := swyftx.OrderRequest{
		Primary: "AUD", Secondary: in.Asset, AssetQuantity: "AUD",
		Quantity: strconv.FormatFloat(in.AmountAUD, 'f', 2, 64),
	}
	switch {
	case in.OrderType == "MARKET" && in.Side == "BUY":
		order.OrderType = swyftx.MarketBuy
	case in.OrderType == "MARKET":
		order.OrderType = swyftx.MarketSell
	case in.Side == "BUY":
		order.OrderType = swyftx.LimitBuy
	default:
		order.OrderType = swyftx.LimitSell
	}
	if in.OrderType == "LIMIT" {
		trig, err := swyftx.Trigger(order.OrderType, in.LimitPrice)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		order.Trigger = trig
	}

	t := &store.Trade{
		UserID: u.ID, SignalID: in.SignalID, Asset: in.Asset, Side: in.Side, AmountAUD: in.AmountAUD,
		OrderType: string(order.OrderType), LimitPrice: in.LimitPrice, IdempotencyKey: in.IdempotencyKey, Status: store.TradePending,
	}
	existing, created, err := s.Store.CreateTrade(r.Context(), t)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "could not record trade")
		return
	}
	if !created { // replayed request: return the original result, never re-submit
		writeJSON(w, http.StatusOK, map[string]any{"trade": existing})
		return
	}

	// Limits are checked after the idempotency lookup so a replay returns the original
	// result. Rejected attempts are recorded as FAILED (the app uses a fresh key per tap).
	reject := func(status int, msg string) {
		t.Status, t.Error = store.TradeFailed, msg
		_ = s.Store.UpdateTrade(r.Context(), t)
		writeErr(w, status, msg)
	}
	if !s.allowTrade(u.ID) {
		reject(http.StatusTooManyRequests, "please wait a few seconds between trades")
		return
	}
	spent, err := s.Store.TradedAUDSince(r.Context(), u.ID, time.Now().Add(-24*time.Hour))
	if err != nil {
		reject(http.StatusInternalServerError, "could not check limits")
		return
	}
	if spent > s.Limits.MaxDailyOrderAUD { // spent already includes this pending trade
		reject(http.StatusBadRequest, fmt.Sprintf("daily limit of $%.0f AUD reached", s.Limits.MaxDailyOrderAUD))
		return
	}

	tok, err := s.swyftxToken(r, u)
	if err == nil {
		var res *swyftx.OrderResponse
		if res, err = s.Exchange.PlaceOrder(r.Context(), tok, order); err == nil {
			t.Status, t.ExchangeRef = store.TradeSubmitted, res.Ref()
		}
	}
	if err != nil {
		t.Status, t.Error = store.TradeFailed, userFacing(err)
	}
	if uerr := s.Store.UpdateTrade(r.Context(), t); uerr != nil {
		s.Log.Error("update trade", "trade", t.ID, "err", uerr)
	}
	s.Log.Info("trade", "user", u.ID, "trade", t.ID, "asset", t.Asset, "side", t.Side, "aud", t.AmountAUD, "status", t.Status)
	status := http.StatusCreated
	if t.Status == store.TradeFailed {
		status = http.StatusBadGateway
	}
	writeJSON(w, status, map[string]any{"trade": t})
}

func (s *Server) listTrades(w http.ResponseWriter, r *http.Request, u *store.User) {
	ts, err := s.Store.ListTrades(r.Context(), u.ID, 100)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "could not load trades")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"trades": ts})
}

func (s *Server) allowTrade(userID string) bool {
	s.tradeMu.Lock()
	defer s.tradeMu.Unlock()
	if s.lastTrade == nil {
		s.lastTrade = map[string]time.Time{}
	}
	if time.Since(s.lastTrade[userID]) < 5*time.Second {
		return false
	}
	s.lastTrade[userID] = time.Now()
	return true
}

func userFacing(err error) string {
	var ae *swyftx.APIError
	if errors.As(err, &ae) {
		return fmt.Sprintf("Swyftx returned %d", ae.Status)
	}
	if errors.Is(err, store.ErrNotFound) {
		return "Swyftx account not connected"
	}
	return "could not reach Swyftx"
}

func (s *Server) swyftxErr(w http.ResponseWriter, err error) {
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusPreconditionRequired, "connect your Swyftx account first")
		return
	}
	s.Log.Warn("swyftx", "err", err)
	writeErr(w, http.StatusBadGateway, userFacing(err))
}
