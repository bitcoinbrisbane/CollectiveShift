// Package config loads service configuration from environment variables.
package config

import (
	"encoding/base64"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	HTTPAddr    string
	DatabaseURL string

	// Session tokens issued by this API to the iOS app.
	SessionSecret []byte
	SessionTTL    time.Duration

	// Master key (32 bytes, base64) used to encrypt each user's Swyftx API key at rest.
	EncryptionKey []byte

	// Collective Shift membership verification (OAuth2 / OIDC against their member platform).
	CSAuthorizeURL  string
	CSTokenURL      string
	CSUserInfoURL   string
	CSClientID      string
	CSClientSecret  string
	CSRedirectURI   string
	CSTierClaim     string   // userinfo field holding the membership tier
	CSAllowedTiers  []string // tiers allowed to use the app, e.g. pro,platinum
	CSRecheckPeriod time.Duration

	// Swyftx.
	SwyftxBaseURL           string // https://api.demo.swyftx.com.au (demo) or https://api.swyftx.com.au (live)
	SwyftxNumericOrderTypes bool   // SWYFTX_NUMERIC_ORDER_TYPES=true sends orderType as 1-6 (see #3)
	MaxOrderAUD             float64
	MaxDailyOrderAUD        float64

	// X (Twitter) API.
	XBearerToken    string
	XMaxReadsPerRun int
	InfluencerSeed  []string // X handles to seed the influencer table with

	// Prices (for labelling outcomes).
	CoinGeckoBaseURL string
	CoinGeckoKey     string

	// Passkeys (WebAuthn). RP ID is the API's domain, also the iOS associated domain.
	WebAuthnRPID    string
	WebAuthnRPName  string
	WebAuthnOrigins []string
	AppleAppIDs     []string

	WorkerInterval time.Duration
	SignalWindow   time.Duration
	Assets         []string
}

func Load() (*Config, error) {
	c := &Config{
		HTTPAddr:                env("HTTP_ADDR", ":8080"),
		DatabaseURL:             env("DATABASE_URL", "postgres://cs:cs@localhost:5432/cs_signals?sslmode=disable"),
		SessionTTL:              dur("SESSION_TTL", 24*time.Hour),
		CSAuthorizeURL:          os.Getenv("CS_AUTHORIZE_URL"),
		CSTokenURL:              os.Getenv("CS_TOKEN_URL"),
		CSUserInfoURL:           os.Getenv("CS_USERINFO_URL"),
		CSClientID:              os.Getenv("CS_CLIENT_ID"),
		CSClientSecret:          os.Getenv("CS_CLIENT_SECRET"),
		CSRedirectURI:           env("CS_REDIRECT_URI", "csignals://oauth/callback"),
		CSTierClaim:             env("CS_TIER_CLAIM", "membership_tier"),
		CSAllowedTiers:          list("CS_ALLOWED_TIERS", "starter,pro,platinum"),
		CSRecheckPeriod:         dur("CS_RECHECK_PERIOD", 24*time.Hour),
		SwyftxBaseURL:           env("SWYFTX_BASE_URL", "https://api.demo.swyftx.com.au"),
		SwyftxNumericOrderTypes: os.Getenv("SWYFTX_NUMERIC_ORDER_TYPES") == "true",
		MaxOrderAUD:             flt("MAX_ORDER_AUD", 1000),
		MaxDailyOrderAUD:        flt("MAX_DAILY_ORDER_AUD", 5000),
		XBearerToken:            os.Getenv("X_BEARER_TOKEN"),
		XMaxReadsPerRun:         num("X_MAX_READS_PER_RUN", 200),
		InfluencerSeed:          list("INFLUENCER_SEED", ""),
		CoinGeckoBaseURL:        env("COINGECKO_BASE_URL", "https://api.coingecko.com/api/v3"),
		CoinGeckoKey:            os.Getenv("COINGECKO_API_KEY"),
		WebAuthnRPID:            env("WEBAUTHN_RP_ID", "localhost"),
		WebAuthnRPName:          env("WEBAUTHN_RP_NAME", "Collective Shift Signals"),
		WebAuthnOrigins:         list("WEBAUTHN_ORIGINS", ""),
		AppleAppIDs:             list("APPLE_APP_IDS", ""),
		WorkerInterval:          dur("WORKER_INTERVAL", 15*time.Minute),
		SignalWindow:            dur("SIGNAL_WINDOW", 6*time.Hour),
		Assets:                  list("ASSETS", "BTC,ETH,SOL,XRP,ADA,DOGE,LINK"),
	}

	if len(c.WebAuthnOrigins) == 0 {
		c.WebAuthnOrigins = []string{"https://" + c.WebAuthnRPID}
	}
	var err error
	if c.SessionSecret, err = b64("SESSION_SECRET", 32); err != nil {
		return nil, err
	}
	if c.EncryptionKey, err = b64("ENCRYPTION_KEY", 32); err != nil {
		return nil, err
	}
	return c, nil
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func list(k, def string) []string {
	raw := env(k, def)
	var out []string
	for _, p := range strings.Split(raw, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func dur(k string, def time.Duration) time.Duration {
	if d, err := time.ParseDuration(os.Getenv(k)); err == nil {
		return d
	}
	return def
}

func num(k string, def int) int {
	if n, err := strconv.Atoi(os.Getenv(k)); err == nil {
		return n
	}
	return def
}

func flt(k string, def float64) float64 {
	if f, err := strconv.ParseFloat(os.Getenv(k), 64); err == nil {
		return f
	}
	return def
}

func b64(k string, minLen int) ([]byte, error) {
	v := os.Getenv(k)
	if v == "" {
		return nil, fmt.Errorf("%s is required (base64, %d+ bytes; generate with: openssl rand -base64 32)", k, minLen)
	}
	b, err := base64.StdEncoding.DecodeString(v)
	if err != nil {
		return nil, fmt.Errorf("%s: invalid base64: %w", k, err)
	}
	if len(b) < minLen {
		return nil, fmt.Errorf("%s must decode to at least %d bytes", k, minLen)
	}
	return b, nil
}
