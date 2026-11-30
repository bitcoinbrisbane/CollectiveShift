// Package storetest is a contract test suite every store.Store implementation must pass.
package storetest

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/bitcoinbrisbane/CollectiveShift/backend/internal/store"
)

// Run executes the suite. newStore must return an empty store for each call.
func Run(t *testing.T, newStore func(t *testing.T) store.Store) {
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)

	t.Run("users", func(t *testing.T) {
		s := newStore(t)
		u, err := s.UpsertUser(ctx, &store.User{ExternalID: "cs-1", Email: "a@b.c", Tier: "pro", VerifiedAt: now})
		if err != nil || u.ID == "" {
			t.Fatalf("upsert: %v %+v", err, u)
		}
		again, err := s.UpsertUser(ctx, &store.User{ExternalID: "cs-1", Email: "new@b.c", Tier: "platinum", VerifiedAt: now})
		if err != nil || again.ID != u.ID || again.Email != "new@b.c" {
			t.Fatalf("upsert same external id should update: %v %+v", err, again)
		}
		if err := s.UpdateUserVerification(ctx, u.ID, "pro", []byte("sealed"), now, true); err != nil {
			t.Fatal(err)
		}
		got, err := s.GetUser(ctx, u.ID)
		if err != nil || !got.Disabled || string(got.CSRefresh) != "sealed" {
			t.Fatalf("get: %v %+v", err, got)
		}
		if _, err := s.GetUser(ctx, "00000000-0000-0000-0000-000000000000"); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("missing user: want ErrNotFound, got %v", err)
		}
	})

	t.Run("swyftx keys", func(t *testing.T) {
		s := newStore(t)
		u, _ := s.UpsertUser(ctx, &store.User{ExternalID: "cs-2", VerifiedAt: now})
		if _, err := s.GetSwyftxKey(ctx, u.ID); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("want ErrNotFound, got %v", err)
		}
		_ = s.PutSwyftxKey(ctx, u.ID, []byte("k1"))
		_ = s.PutSwyftxKey(ctx, u.ID, []byte("k2"))
		if b, err := s.GetSwyftxKey(ctx, u.ID); err != nil || string(b) != "k2" {
			t.Fatalf("get: %v %q", err, b)
		}
		_ = s.DeleteSwyftxKey(ctx, u.ID)
		if _, err := s.GetSwyftxKey(ctx, u.ID); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("after delete: %v", err)
		}
	})

	t.Run("influencers, posts, mentions", func(t *testing.T) {
		s := newStore(t)
		_ = s.UpsertInfluencer(ctx, &store.Influencer{ID: "alice", Handle: "Alice", Active: true, Weight: 0.1})
		_ = s.UpsertInfluencer(ctx, &store.Influencer{ID: "alice", Handle: "Alice", Followers: 10, Active: true})
		if err := s.UpdateInfluencerWeight(ctx, "alice", 0.5, 3, 1); err != nil {
			t.Fatal(err)
		}
		list, _ := s.ListInfluencers(ctx)
		if len(list) != 1 || list[0].Weight != 0.5 || list[0].Hits != 3 || list[0].Followers != 10 {
			t.Fatalf("influencers: %+v", list)
		}
		posts := []store.Post{{ID: "p1", AuthorID: "alice", Text: "$BTC", CreatedAt: now}}
		ms := []store.Mention{{PostID: "p1", AuthorID: "alice", Asset: "BTC", Score: 0.6, CreatedAt: now}}
		if err := s.SavePosts(ctx, posts, ms); err != nil {
			t.Fatal(err)
		}
		if err := s.SavePosts(ctx, posts, ms); err != nil { // idempotent
			t.Fatal(err)
		}
		got, _ := s.MentionsBetween(ctx, now.Add(-time.Minute), now.Add(time.Minute))
		if len(got) != 1 || got[0].Asset != "BTC" {
			t.Fatalf("mentions: %+v", got)
		}
	})

	t.Run("prices", func(t *testing.T) {
		s := newStore(t)
		_ = s.SavePrices(ctx, []store.PricePoint{{Asset: "BTC", At: now, PriceAUD: 100}, {Asset: "BTC", At: now.Add(time.Hour), PriceAUD: 110}})
		if p, err := s.PriceNear(ctx, "BTC", now.Add(30*time.Minute), time.Hour); err != nil || p != 110 {
			t.Fatalf("price near: %v %v", p, err)
		}
		if _, err := s.PriceNear(ctx, "BTC", now.Add(3*time.Hour), time.Hour); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("want ErrNotFound, got %v", err)
		}
	})

	t.Run("signals", func(t *testing.T) {
		s := newStore(t)
		prob := 0.6
		for i, a := range []store.Action{store.Hold, store.Buy} {
			sg := &store.Signal{Asset: "BTC", Action: a, Score: 0.3, ModelProbUp: &prob,
				Contributors: []store.Contributor{{Handle: "Alice", Weight: 0.5, Score: 0.6}},
				WindowStart:  now.Add(-6 * time.Hour), WindowEnd: now, CreatedAt: now.Add(time.Duration(i) * time.Minute)}
			if err := s.SaveSignal(ctx, sg); err != nil || sg.ID == 0 {
				t.Fatalf("save: %v id=%d", err, sg.ID)
			}
		}
		latest, _ := s.LatestSignals(ctx)
		if len(latest) != 1 || latest[0].Action != store.Buy || latest[0].ModelProbUp == nil || len(latest[0].Contributors) != 1 {
			t.Fatalf("latest: %+v", latest)
		}
		hist, _ := s.SignalHistory(ctx, "BTC", 10)
		if len(hist) != 2 || hist[0].Action != store.Buy {
			t.Fatalf("history newest first: %+v", hist)
		}
	})

	t.Run("cursors and models", func(t *testing.T) {
		s := newStore(t)
		if v, err := s.GetCursor(ctx, "x"); err != nil || v != "" {
			t.Fatalf("empty cursor: %q %v", v, err)
		}
		_ = s.SetCursor(ctx, "x", "1")
		_ = s.SetCursor(ctx, "x", "2")
		if v, _ := s.GetCursor(ctx, "x"); v != "2" {
			t.Fatalf("cursor %q", v)
		}
		if _, err := s.LoadModel(ctx, "m"); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("model: %v", err)
		}
		_ = s.SaveModel(ctx, "m", []byte("{}"))
		if b, _ := s.LoadModel(ctx, "m"); string(b) != "{}" {
			t.Fatalf("model %q", b)
		}
	})

	t.Run("trades", func(t *testing.T) {
		s := newStore(t)
		u, _ := s.UpsertUser(ctx, &store.User{ExternalID: "cs-3", VerifiedAt: now})
		tr := &store.Trade{UserID: u.ID, Asset: "BTC", Side: "BUY", AmountAUD: 100, OrderType: "MARKET_BUY", IdempotencyKey: "k-1", Status: store.TradePending}
		got, created, err := s.CreateTrade(ctx, tr)
		if err != nil || !created || got.ID == "" {
			t.Fatalf("create: %v %v", err, created)
		}
		dup, created, err := s.CreateTrade(ctx, &store.Trade{UserID: u.ID, Asset: "BTC", Side: "BUY", AmountAUD: 100, OrderType: "MARKET_BUY", IdempotencyKey: "k-1", Status: store.TradePending})
		if err != nil || created || dup.ID != got.ID {
			t.Fatalf("duplicate key must return original: %v %v %+v", err, created, dup)
		}
		got.Status, got.ExchangeRef = store.TradeSubmitted, "ord-1"
		if err := s.UpdateTrade(ctx, got); err != nil {
			t.Fatal(err)
		}
		failed := &store.Trade{UserID: u.ID, Asset: "ETH", Side: "SELL", AmountAUD: 50, OrderType: "MARKET_SELL", IdempotencyKey: "k-2", Status: store.TradePending}
		_, _, _ = s.CreateTrade(ctx, failed)
		failed.Status = store.TradeFailed
		_ = s.UpdateTrade(ctx, failed)

		sum, err := s.TradedAUDSince(ctx, u.ID, now.Add(-time.Hour))
		if err != nil || sum != 100 {
			t.Fatalf("traded since excludes failed: %v %v", sum, err)
		}
		list, _ := s.ListTrades(ctx, u.ID, 10)
		if len(list) != 2 || list[0].Status == "" {
			t.Fatalf("list: %+v", list)
		}
		byKey, err := s.GetTradeByKey(ctx, u.ID, "k-1")
		if err != nil || byKey.ID != got.ID {
			t.Fatalf("get by key: %v %+v", err, byKey)
		}
		if _, err := s.GetTradeByKey(ctx, u.ID, "k-missing"); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("missing key: want ErrNotFound, got %v", err)
		}
	})

	t.Run("challenges", func(t *testing.T) {
		s := newStore(t)
		u, _ := s.UpsertUser(ctx, &store.User{ExternalID: "cs-4", VerifiedAt: now})
		_ = s.CreateChallenge(ctx, &store.Challenge{ID: "c1", UserID: u.ID, Kind: "register", Value: []byte("abc"), ExpiresAt: now.Add(time.Minute)})
		_ = s.CreateChallenge(ctx, &store.Challenge{ID: "c2", Kind: "login", Value: []byte("def"), ExpiresAt: now.Add(time.Minute)})
		_ = s.CreateChallenge(ctx, &store.Challenge{ID: "c3", Kind: "login", Value: []byte("old"), ExpiresAt: now.Add(-time.Second)})
		_ = s.CreateChallenge(ctx, &store.Challenge{ID: "c4", UserID: u.ID, Kind: "trade", Value: []byte("ghi"), Binding: []byte("bind"), ExpiresAt: now.Add(time.Minute)})

		if _, err := s.ConsumeChallenge(ctx, "c1", "login", now); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("wrong kind must not consume: %v", err)
		}
		c, err := s.ConsumeChallenge(ctx, "c1", "register", now)
		if err != nil || string(c.Value) != "abc" || c.UserID != u.ID {
			t.Fatalf("consume: %v %+v", err, c)
		}
		if _, err := s.ConsumeChallenge(ctx, "c1", "register", now); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("second consume must fail: %v", err)
		}
		if c, err := s.ConsumeChallenge(ctx, "c2", "login", now); err != nil || c.UserID != "" {
			t.Fatalf("login challenge: %v %+v", err, c)
		}
		if _, err := s.ConsumeChallenge(ctx, "c3", "login", now); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("expired must fail: %v", err)
		}
		if c, err := s.ConsumeChallenge(ctx, "c4", "trade", now); err != nil || string(c.Binding) != "bind" {
			t.Fatalf("trade challenge must keep its binding: %v %+v", err, c)
		}
		if err := s.PurgeChallenges(ctx, now); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("passkeys", func(t *testing.T) {
		s := newStore(t)
		u, _ := s.UpsertUser(ctx, &store.User{ExternalID: "cs-5", VerifiedAt: now})
		other, _ := s.UpsertUser(ctx, &store.User{ExternalID: "cs-6", VerifiedAt: now})
		p := &store.Passkey{ID: "cred-1", UserID: u.ID, PublicKey: []byte{1, 2}, Name: "iPhone", BackedUp: true}
		if err := s.AddPasskey(ctx, p); err != nil {
			t.Fatal(err)
		}
		if err := s.AddPasskey(ctx, p); !errors.Is(err, store.ErrConflict) {
			t.Fatalf("duplicate credential: %v", err)
		}
		if err := s.TouchPasskey(ctx, "cred-1", 7, now); err != nil {
			t.Fatal(err)
		}
		got, err := s.GetPasskey(ctx, "cred-1")
		if err != nil || got.UserID != u.ID || got.SignCount != 7 || got.LastUsedAt == nil || !got.BackedUp {
			t.Fatalf("get: %v %+v", err, got)
		}
		if list, _ := s.ListPasskeys(ctx, u.ID); len(list) != 1 {
			t.Fatalf("list: %+v", list)
		}
		if err := s.DeletePasskey(ctx, other.ID, "cred-1"); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("another user must not delete it: %v", err)
		}
		if err := s.DeletePasskey(ctx, u.ID, "cred-1"); err != nil {
			t.Fatal(err)
		}
		if _, err := s.GetPasskey(ctx, "cred-1"); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("after delete: %v", err)
		}
	})
}
