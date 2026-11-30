// Package memory is an in-memory store for tests and local development.
package memory

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"sort"
	"sync"
	"time"

	"github.com/bitcoinbrisbane/CollectiveShift/backend/internal/store"
)

type Store struct {
	mu          sync.Mutex
	users       map[string]*store.User
	keys        map[string][]byte
	influencers map[string]*store.Influencer
	posts       map[string]store.Post
	mentions    []store.Mention
	prices      map[string][]store.PricePoint
	signals     []store.Signal
	cursors     map[string]string
	models      map[string][]byte
	trades      []*store.Trade
	nextSignal  int64
	challenges  map[string]store.Challenge
	passkeys    map[string]*store.Passkey
}

func New() *Store {
	return &Store{
		users: map[string]*store.User{}, keys: map[string][]byte{}, influencers: map[string]*store.Influencer{},
		posts: map[string]store.Post{}, prices: map[string][]store.PricePoint{}, cursors: map[string]string{},
		models: map[string][]byte{}, challenges: map[string]store.Challenge{}, passkeys: map[string]*store.Passkey{},
	}
}

func id() string { b := make([]byte, 16); rand.Read(b); return hex.EncodeToString(b) }

func (s *Store) UpsertUser(_ context.Context, u *store.User) (*store.User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.users {
		if e.ExternalID == u.ExternalID {
			e.Email, e.Name, e.Tier, e.CSRefresh, e.VerifiedAt, e.Disabled = u.Email, u.Name, u.Tier, u.CSRefresh, u.VerifiedAt, u.Disabled
			c := *e
			return &c, nil
		}
	}
	n := *u
	n.ID, n.CreatedAt = id(), time.Now()
	s.users[n.ID] = &n
	c := n
	return &c, nil
}

func (s *Store) GetUser(_ context.Context, uid string) (*store.User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.users[uid]
	if !ok {
		return nil, store.ErrNotFound
	}
	c := *u
	return &c, nil
}

func (s *Store) UpdateUserVerification(_ context.Context, uid, tier string, r []byte, at time.Time, disabled bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.users[uid]
	if !ok {
		return store.ErrNotFound
	}
	u.Tier, u.CSRefresh, u.VerifiedAt, u.Disabled = tier, r, at, disabled
	return nil
}

func (s *Store) PutSwyftxKey(_ context.Context, uid string, b []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.keys[uid] = b
	return nil
}

func (s *Store) GetSwyftxKey(_ context.Context, uid string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.keys[uid]
	if !ok {
		return nil, store.ErrNotFound
	}
	return b, nil
}

func (s *Store) DeleteSwyftxKey(_ context.Context, uid string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.keys, uid)
	return nil
}

func (s *Store) UpsertInfluencer(_ context.Context, i *store.Influencer) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e, ok := s.influencers[i.ID]; ok {
		e.Handle, e.Followers, e.Active = i.Handle, i.Followers, i.Active
		return nil
	}
	c := *i
	s.influencers[i.ID] = &c
	return nil
}

func (s *Store) ListInfluencers(context.Context) ([]store.Influencer, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]store.Influencer, 0, len(s.influencers))
	for _, i := range s.influencers {
		out = append(out, *i)
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Handle < out[b].Handle })
	return out, nil
}

func (s *Store) UpdateInfluencerWeight(_ context.Context, iid string, w float64, h, m int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i, ok := s.influencers[iid]
	if !ok {
		return store.ErrNotFound
	}
	i.Weight, i.Hits, i.Misses, i.UpdatedAt = w, h, m, time.Now()
	return nil
}

func (s *Store) SavePosts(_ context.Context, posts []store.Post, ms []store.Mention) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range posts {
		if _, dup := s.posts[p.ID]; dup {
			continue
		}
		s.posts[p.ID] = p
	}
	seen := map[string]bool{}
	for _, m := range s.mentions {
		seen[m.PostID+m.Asset] = true
	}
	for _, m := range ms {
		if !seen[m.PostID+m.Asset] {
			s.mentions = append(s.mentions, m)
		}
	}
	return nil
}

func (s *Store) MentionsBetween(_ context.Context, from, to time.Time) ([]store.Mention, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []store.Mention
	for _, m := range s.mentions {
		if !m.CreatedAt.Before(from) && m.CreatedAt.Before(to) {
			out = append(out, m)
		}
	}
	return out, nil
}

func (s *Store) SavePrices(_ context.Context, pts []store.PricePoint) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range pts {
		s.prices[p.Asset] = append(s.prices[p.Asset], p)
		sort.Slice(s.prices[p.Asset], func(a, b int) bool { return s.prices[p.Asset][a].At.Before(s.prices[p.Asset][b].At) })
	}
	return nil
}

func (s *Store) PriceNear(_ context.Context, asset string, t time.Time, tol time.Duration) (float64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range s.prices[asset] {
		if !p.At.Before(t) {
			if p.At.Sub(t) <= tol {
				return p.PriceAUD, nil
			}
			break
		}
	}
	return 0, store.ErrNotFound
}

func (s *Store) SaveSignal(_ context.Context, sig *store.Signal) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextSignal++
	sig.ID = s.nextSignal
	s.signals = append(s.signals, *sig)
	return nil
}

func (s *Store) LatestSignals(context.Context) ([]store.Signal, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	latest := map[string]store.Signal{}
	for _, sig := range s.signals {
		latest[sig.Asset] = sig
	}
	out := make([]store.Signal, 0, len(latest))
	for _, sig := range latest {
		out = append(out, sig)
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Asset < out[b].Asset })
	return out, nil
}

func (s *Store) SignalHistory(_ context.Context, asset string, limit int) ([]store.Signal, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []store.Signal
	for i := len(s.signals) - 1; i >= 0 && len(out) < limit; i-- {
		if s.signals[i].Asset == asset {
			out = append(out, s.signals[i])
		}
	}
	return out, nil
}

func (s *Store) GetCursor(_ context.Context, k string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cursors[k], nil
}

func (s *Store) SetCursor(_ context.Context, k, v string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cursors[k] = v
	return nil
}

func (s *Store) SaveModel(_ context.Context, n string, b []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.models[n] = b
	return nil
}

func (s *Store) LoadModel(_ context.Context, n string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.models[n]
	if !ok {
		return nil, store.ErrNotFound
	}
	return b, nil
}

func (s *Store) CreateTrade(_ context.Context, t *store.Trade) (*store.Trade, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.trades {
		if e.UserID == t.UserID && e.IdempotencyKey == t.IdempotencyKey {
			c := *e
			return &c, false, nil
		}
	}
	t.ID, t.CreatedAt = id(), time.Now()
	c := *t
	s.trades = append(s.trades, &c)
	return t, true, nil
}

func (s *Store) GetTradeByKey(_ context.Context, uid, key string) (*store.Trade, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.trades {
		if e.UserID == uid && e.IdempotencyKey == key {
			c := *e
			return &c, nil
		}
	}
	return nil, store.ErrNotFound
}

func (s *Store) UpdateTrade(_ context.Context, t *store.Trade) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.trades {
		if e.ID == t.ID {
			*e = *t
			return nil
		}
	}
	return store.ErrNotFound
}

func (s *Store) ListTrades(_ context.Context, uid string, limit int) ([]store.Trade, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []store.Trade
	for i := len(s.trades) - 1; i >= 0 && len(out) < limit; i-- {
		if s.trades[i].UserID == uid {
			out = append(out, *s.trades[i])
		}
	}
	return out, nil
}

func (s *Store) TradedAUDSince(_ context.Context, uid string, since time.Time) (float64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var sum float64
	for _, t := range s.trades {
		if t.UserID == uid && t.Status != store.TradeFailed && !t.CreatedAt.Before(since) {
			sum += t.AmountAUD
		}
	}
	return sum, nil
}

func (s *Store) CreateChallenge(_ context.Context, c *store.Challenge) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.challenges[c.ID] = *c
	return nil
}

func (s *Store) ConsumeChallenge(_ context.Context, cid, kind string, now time.Time) (*store.Challenge, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.challenges[cid]
	if !ok || c.Kind != kind || !now.Before(c.ExpiresAt) {
		return nil, store.ErrNotFound
	}
	delete(s.challenges, cid)
	return &c, nil
}

func (s *Store) PurgeChallenges(_ context.Context, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, c := range s.challenges {
		if !now.Before(c.ExpiresAt) {
			delete(s.challenges, k)
		}
	}
	return nil
}

func (s *Store) AddPasskey(_ context.Context, p *store.Passkey) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, dup := s.passkeys[p.ID]; dup {
		return store.ErrConflict
	}
	c := *p
	c.CreatedAt = time.Now()
	s.passkeys[p.ID] = &c
	return nil
}

func (s *Store) GetPasskey(_ context.Context, pid string) (*store.Passkey, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.passkeys[pid]
	if !ok {
		return nil, store.ErrNotFound
	}
	c := *p
	return &c, nil
}

func (s *Store) ListPasskeys(_ context.Context, uid string) ([]store.Passkey, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []store.Passkey
	for _, p := range s.passkeys {
		if p.UserID == uid {
			out = append(out, *p)
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].CreatedAt.Before(out[b].CreatedAt) })
	return out, nil
}

func (s *Store) TouchPasskey(_ context.Context, pid string, n uint32, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.passkeys[pid]
	if !ok {
		return store.ErrNotFound
	}
	p.SignCount, p.LastUsedAt = n, &at
	return nil
}

func (s *Store) DeletePasskey(_ context.Context, uid, pid string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.passkeys[pid]
	if !ok || p.UserID != uid {
		return store.ErrNotFound
	}
	delete(s.passkeys, pid)
	return nil
}
