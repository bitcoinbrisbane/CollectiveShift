// Command api serves the iOS app and proxies all upstream calls.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/bitcoinbrisbane/CollectiveShift/backend/internal/auth"
	"github.com/bitcoinbrisbane/CollectiveShift/backend/internal/config"
	"github.com/bitcoinbrisbane/CollectiveShift/backend/internal/httpapi"
	"github.com/bitcoinbrisbane/CollectiveShift/backend/internal/secrets"
	"github.com/bitcoinbrisbane/CollectiveShift/backend/internal/storeopen"
	"github.com/bitcoinbrisbane/CollectiveShift/backend/internal/swyftx"
	"github.com/bitcoinbrisbane/CollectiveShift/backend/internal/webauthn"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	cfg, err := config.Load()
	if err != nil {
		log.Error("config", "err", err)
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	st, closeStore, err := storeopen.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Error("store", "err", err)
		os.Exit(1)
	}
	defer closeStore()

	sealer, err := secrets.NewSealer(cfg.EncryptionKey[:32])
	if err != nil {
		log.Error("sealer", "err", err)
		os.Exit(1)
	}

	sx := swyftx.New(cfg.SwyftxBaseURL)
	sx.NumericOrderTypes = cfg.SwyftxNumericOrderTypes

	srv := &httpapi.Server{
		Store:    st,
		Sessions: auth.NewSessions(cfg.SessionSecret, cfg.SessionTTL),
		Membership: &auth.CollectiveShift{
			TokenURL: cfg.CSTokenURL, UserInfoURL: cfg.CSUserInfoURL, ClientID: cfg.CSClientID,
			ClientSecret: cfg.CSClientSecret, RedirectURI: cfg.CSRedirectURI, TierClaim: cfg.CSTierClaim,
			AllowedTiers: cfg.CSAllowedTiers,
		},
		Exchange: sx,
		Sealer:   sealer,
		Limits:   httpapi.Limits{MaxOrderAUD: cfg.MaxOrderAUD, MaxDailyOrderAUD: cfg.MaxDailyOrderAUD},
		AuthClient: httpapi.AuthClientConfig{
			AuthorizeURL: cfg.CSAuthorizeURL, ClientID: cfg.CSClientID, RedirectURI: cfg.CSRedirectURI,
			Scopes: []string{"openid", "profile", "email", "membership"},
		},
		Recheck:     cfg.CSRecheckPeriod,
		Assets:      cfg.Assets,
		Log:         log,
		RP:          &webauthn.RP{ID: cfg.WebAuthnRPID, Name: cfg.WebAuthnRPName, Origins: cfg.WebAuthnOrigins},
		AppleAppIDs: cfg.AppleAppIDs,
	}

	hs := &http.Server{Addr: cfg.HTTPAddr, Handler: srv.Routes(), ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout: 30 * time.Second, WriteTimeout: 60 * time.Second}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = hs.Shutdown(sctx)
	}()
	log.Info("listening", "addr", cfg.HTTPAddr, "swyftx", cfg.SwyftxBaseURL)
	if err := hs.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Error("serve", "err", err)
		os.Exit(1)
	}
}
