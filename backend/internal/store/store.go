// Package store defines the persistence model and interface. Implementations:
// store/postgres (production) and store/memory (tests, local dev).
package store

import (
	"context"
	"errors"
	"time"
)

var (
	ErrNotFound = errors.New("not found")
	ErrConflict = errors.New("already exists")
)

type User struct {
	ID         string
	ExternalID string // Collective Shift user ID
	Email      string
	Name       string
	Tier       string
	CSRefresh  []byte // sealed Collective Shift refresh token
	VerifiedAt time.Time
	Disabled   bool
	CreatedAt  time.Time
}

type Influencer struct {
	ID        string // X author ID (or "handle:<name>" until resolved)
	Handle    string
	Followers int
	Weight    float64 // learned credibility in [-1,1]; negative = reliable contrarian
	Hits      int
	Misses    int
	Active    bool
	UpdatedAt time.Time
}

type Post struct {
	ID        string
	AuthorID  string
	Text      string
	CreatedAt time.Time
	Likes     int
	Reposts   int
	Replies   int
}

type Mention struct {
	PostID     string
	AuthorID   string
	Asset      string
	Score      float64
	Engagement int
	CreatedAt  time.Time
}

type PricePoint struct {
	Asset    string
	At       time.Time
	PriceAUD float64
}

type Action string

const (
	Buy  Action = "BUY"
	Sell Action = "SELL"
	Hold Action = "HOLD"
)

type Contributor struct {
	Handle string  `json:"handle"`
	Weight float64 `json:"weight"`
	Score  float64 `json:"score"`
}

type Signal struct {
	ID           int64         `json:"id"`
	Asset        string        `json:"asset"`
	Action       Action        `json:"action"`
	Score        float64       `json:"score"`  // weighted sentiment [-1,1]
	ZScore       float64       `json:"zScore"` // vs. recent baseline
	Confidence   float64       `json:"confidence"`
	ModelProbUp  *float64      `json:"modelProbUp,omitempty"`
	Mentions     int           `json:"mentions"`
	Authors      int           `json:"authors"`
	PriceAUD     float64       `json:"priceAud"`
	Contributors []Contributor `json:"contributors"`
	WindowStart  time.Time     `json:"windowStart"`
	WindowEnd    time.Time     `json:"windowEnd"`
	CreatedAt    time.Time     `json:"createdAt"`
}

type TradeStatus string

const (
	TradePending   TradeStatus = "PENDING"
	TradeSubmitted TradeStatus = "SUBMITTED"
	TradeFailed    TradeStatus = "FAILED"
)

type Trade struct {
	ID             string      `json:"id"`
	UserID         string      `json:"-"`
	SignalID       *int64      `json:"signalId,omitempty"`
	Asset          string      `json:"asset"`
	Side           string      `json:"side"` // BUY or SELL
	AmountAUD      float64     `json:"amountAud"`
	OrderType      string      `json:"orderType"` // Swyftx order type name, e.g. MARKET_BUY
	LimitPrice     string      `json:"limitPrice,omitempty"`
	IdempotencyKey string      `json:"idempotencyKey"`
	Status         TradeStatus `json:"status"`
	ExchangeRef    string      `json:"exchangeRef,omitempty"`
	Error          string      `json:"error,omitempty"`
	CreatedAt      time.Time   `json:"createdAt"`
}

// Passkey is a registered WebAuthn credential.
type Passkey struct {
	ID         string     `json:"id"` // base64url credential ID
	UserID     string     `json:"-"`
	PublicKey  []byte     `json:"-"` // COSE key
	SignCount  uint32     `json:"-"`
	AAGUID     []byte     `json:"-"`
	Name       string     `json:"name"`
	BackedUp   bool       `json:"backedUp"`
	CreatedAt  time.Time  `json:"createdAt"`
	LastUsedAt *time.Time `json:"lastUsedAt,omitempty"`
}

// Challenge is a single-use WebAuthn challenge.
type Challenge struct {
	ID        string
	UserID    string // empty for login (discoverable credentials)
	Kind      string // "register" | "login" | "trade"
	Value     []byte
	Binding   []byte // for "trade": hash of the exact order details being authorised
	ExpiresAt time.Time
}

type Store interface {
	// CreateChallenge stores a challenge; ConsumeChallenge returns and deletes it, or
	// ErrNotFound if it is missing, expired or of another kind (so it can be used only once).
	CreateChallenge(ctx context.Context, c *Challenge) error
	ConsumeChallenge(ctx context.Context, id, kind string, now time.Time) (*Challenge, error)
	PurgeChallenges(ctx context.Context, now time.Time) error

	AddPasskey(ctx context.Context, p *Passkey) error
	GetPasskey(ctx context.Context, id string) (*Passkey, error)
	ListPasskeys(ctx context.Context, userID string) ([]Passkey, error)
	TouchPasskey(ctx context.Context, id string, signCount uint32, at time.Time) error
	DeletePasskey(ctx context.Context, userID, id string) error

	UpsertUser(ctx context.Context, u *User) (*User, error) // keyed on ExternalID
	GetUser(ctx context.Context, id string) (*User, error)
	UpdateUserVerification(ctx context.Context, id, tier string, csRefresh []byte, verifiedAt time.Time, disabled bool) error

	PutSwyftxKey(ctx context.Context, userID string, sealed []byte) error
	GetSwyftxKey(ctx context.Context, userID string) ([]byte, error)
	DeleteSwyftxKey(ctx context.Context, userID string) error

	UpsertInfluencer(ctx context.Context, i *Influencer) error
	ListInfluencers(ctx context.Context) ([]Influencer, error)
	UpdateInfluencerWeight(ctx context.Context, id string, weight float64, hits, misses int) error

	SavePosts(ctx context.Context, posts []Post, mentions []Mention) error
	MentionsBetween(ctx context.Context, from, to time.Time) ([]Mention, error)

	SavePrices(ctx context.Context, pts []PricePoint) error
	// PriceNear returns the first price at or after t, within tol.
	PriceNear(ctx context.Context, asset string, t time.Time, tol time.Duration) (float64, error)

	SaveSignal(ctx context.Context, s *Signal) error
	LatestSignals(ctx context.Context) ([]Signal, error)
	SignalHistory(ctx context.Context, asset string, limit int) ([]Signal, error)

	GetCursor(ctx context.Context, key string) (string, error)
	SetCursor(ctx context.Context, key, value string) error

	SaveModel(ctx context.Context, name string, blob []byte) error
	LoadModel(ctx context.Context, name string) ([]byte, error)

	// CreateTrade inserts a trade; if (UserID, IdempotencyKey) exists it returns the existing one and created=false.
	CreateTrade(ctx context.Context, t *Trade) (existing *Trade, created bool, err error)
	GetTradeByKey(ctx context.Context, userID, idempotencyKey string) (*Trade, error)
	UpdateTrade(ctx context.Context, t *Trade) error
	ListTrades(ctx context.Context, userID string, limit int) ([]Trade, error)
	TradedAUDSince(ctx context.Context, userID string, since time.Time) (float64, error)
}
