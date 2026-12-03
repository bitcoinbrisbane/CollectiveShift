// Package httpapi is the API the iOS app talks to. Every upstream call (Collective Shift,
// Swyftx, X) goes through this service; the app never holds exchange credentials in transit
// to third parties and never calls them directly.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/bitcoinbrisbane/CollectiveShift/backend/internal/auth"
	"github.com/bitcoinbrisbane/CollectiveShift/backend/internal/secrets"
	"github.com/bitcoinbrisbane/CollectiveShift/backend/internal/store"
	"github.com/bitcoinbrisbane/CollectiveShift/backend/internal/swyftx"
	"github.com/bitcoinbrisbane/CollectiveShift/backend/internal/webauthn"
)

// Membership verifies Collective Shift clients.
type Membership interface {
	Exchange(ctx context.Context, code, verifier string) (*auth.Member, string, error)
	Recheck(ctx context.Context, refreshToken string) (*auth.Member, string, error)
}

// Exchange is the subset of the Swyftx client the API uses.
type Exchange interface {
	AccessToken(ctx context.Context, userID, apiKey string) (string, error)
	Forget(userID string)
	Balances(ctx context.Context, token string) ([]swyftx.Balance, error)
	AssetPrices(ctx context.Context) ([]swyftx.AssetPrice, error)
	Rate(ctx context.Context, token, buy, sell, amount, limitAsset string) (*swyftx.Rate, error)
	PlaceOrder(ctx context.Context, token string, o swyftx.OrderRequest) (*swyftx.OrderResponse, error)
}

type Limits struct {
	MaxOrderAUD      float64
	MaxDailyOrderAUD float64
}

type AuthClientConfig struct {
	AuthorizeURL string   `json:"authorizeUrl"`
	ClientID     string   `json:"clientId"`
	RedirectURI  string   `json:"redirectUri"`
	Scopes       []string `json:"scopes"`
}

type Server struct {
	Store      store.Store
	Sessions   *auth.Sessions
	Membership Membership
	Exchange   Exchange
	Sealer     *secrets.Sealer
	Limits     Limits
	AuthClient AuthClientConfig
	Recheck    time.Duration
	Assets     []string
	Log        *slog.Logger

	RP          *webauthn.RP
	AppleAppIDs []string // "TEAMID.bundle.id" for the apple-app-site-association file

	tradeMu   sync.Mutex
	lastTrade map[string]time.Time
}

func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok")) })
	mux.HandleFunc("GET /v1/auth/config", s.authConfig)
	mux.HandleFunc("POST /v1/auth/exchange", s.authExchange)
	mux.HandleFunc("GET /.well-known/apple-app-site-association", s.appleAppSiteAssociation)
	mux.HandleFunc("POST /v1/passkeys/login/begin", s.passkeyLoginBegin)
	mux.HandleFunc("POST /v1/passkeys/login/finish", s.passkeyLoginFinish)
	mux.Handle("POST /v1/passkeys/register/begin", s.authed(s.passkeyRegisterBegin))
	mux.Handle("POST /v1/passkeys/register/finish", s.authed(s.passkeyRegisterFinish))
	mux.Handle("GET /v1/passkeys", s.authed(s.listPasskeys))
	mux.Handle("DELETE /v1/passkeys/{id}", s.authed(s.deletePasskey))

	mux.Handle("GET /v1/me", s.authed(s.me))
	mux.Handle("GET /v1/signals", s.authed(s.listSignals))
	mux.Handle("GET /v1/signals/{asset}", s.authed(s.signalHistory))
	mux.Handle("GET /v1/influencers", s.authed(s.listInfluencers))

	mux.Handle("GET /v1/swyftx/status", s.authed(s.swyftxStatus))
	mux.Handle("PUT /v1/swyftx/key", s.authed(s.putSwyftxKey))
	mux.Handle("DELETE /v1/swyftx/key", s.authed(s.deleteSwyftxKey))
	mux.Handle("GET /v1/swyftx/balances", s.authed(s.balances))
	mux.Handle("GET /v1/swyftx/portfolio", s.authed(s.portfolio))
	mux.Handle("POST /v1/swyftx/quote", s.authed(s.quote))

	mux.Handle("POST /v1/trades/challenge", s.authed(s.tradeChallenge))
	mux.Handle("POST /v1/trades", s.authed(s.createTrade))
	mux.Handle("GET /v1/trades", s.authed(s.listTrades))
	return s.logRequests(mux)
}

// ---- middleware ----

type ctxKey struct{}

func userFrom(ctx context.Context) *store.User { return ctx.Value(ctxKey{}).(*store.User) }

type authedHandler func(w http.ResponseWriter, r *http.Request, u *store.User)

func (s *Server) authed(h authedHandler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		claims, err := s.Sessions.Verify(tok)
		if err != nil {
			writeErr(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		u, err := s.Store.GetUser(r.Context(), claims.Sub)
		if err != nil || u.Disabled {
			writeErr(w, http.StatusForbidden, "membership inactive")
			return
		}
		if time.Since(u.VerifiedAt) > s.Recheck {
			if u, err = s.recheck(r.Context(), u); err != nil {
				writeErr(w, http.StatusForbidden, "membership inactive")
				return
			}
		}
		h(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, u)), u)
	})
}

// recheck re-verifies Collective Shift membership; cancelled members are disabled.
func (s *Server) recheck(ctx context.Context, u *store.User) (*store.User, error) {
	refresh, err := s.Sealer.Open(u.CSRefresh, u.ID)
	if err != nil {
		return nil, err
	}
	m, next, err := s.Membership.Recheck(ctx, string(refresh))
	if errors.Is(err, auth.ErrNotMember) {
		_ = s.Store.UpdateUserVerification(ctx, u.ID, u.Tier, u.CSRefresh, time.Now(), true)
		return nil, err
	}
	if err != nil {
		// Upstream outage: allow a short grace period rather than locking everyone out.
		if time.Since(u.VerifiedAt) < 3*s.Recheck {
			return u, nil
		}
		return nil, err
	}
	sealed, err := s.Sealer.Seal([]byte(next), u.ID)
	if err != nil {
		return nil, err
	}
	if err := s.Store.UpdateUserVerification(ctx, u.ID, m.Tier, sealed, time.Now(), false); err != nil {
		return nil, err
	}
	u.Tier, u.CSRefresh, u.VerifiedAt = m.Tier, sealed, time.Now()
	return u, nil
}

func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: 200}
		r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
		next.ServeHTTP(sw, r)
		if s.Log != nil {
			s.Log.Info("http", "method", r.Method, "path", r.URL.Path, "status", sw.status, "ms", time.Since(start).Milliseconds())
		}
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(c int) { w.status = c; w.ResponseWriter.WriteHeader(c) }

// ---- helpers ----

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func readJSON(r *http.Request, v any) error {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}
