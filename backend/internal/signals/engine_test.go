package signals

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/bitcoinbrisbane/CollectiveShift/backend/internal/influence"
	"github.com/bitcoinbrisbane/CollectiveShift/backend/internal/sentiment"
	"github.com/bitcoinbrisbane/CollectiveShift/backend/internal/store"
	"github.com/bitcoinbrisbane/CollectiveShift/backend/internal/store/memory"
)

func TestSentiment(t *testing.T) {
	s := sentiment.Lexicon{}
	if v := s.Score("$BTC breakout, very bullish 🚀"); v <= 0.5 {
		t.Fatalf("bullish scored %v", v)
	}
	if v := s.Score("ETH is dumping hard, looks like a rug"); v >= -0.5 {
		t.Fatalf("bearish scored %v", v)
	}
	if v := s.Score("not bullish on sol here"); v >= 0 {
		t.Fatalf("negation scored %v", v)
	}
	got := sentiment.Assets("Long $sol and bitcoin, ignore $XYZ", map[string]bool{"SOL": true, "BTC": true})
	if len(got) != 2 {
		t.Fatalf("assets %v", got)
	}
}

func TestInfluenceWeight(t *testing.T) {
	p := influence.DefaultParams()
	if w := influence.Weight(0, 0, p); w != p.BaseWeight {
		t.Fatalf("new author weight %v", w)
	}
	good, bad := influence.Weight(40, 10, p), influence.Weight(10, 40, p)
	if good <= 0.3 || bad >= -0.3 {
		t.Fatalf("good=%v bad=%v", good, bad)
	}
}

func TestEngineBuySignalAndContrarianFlip(t *testing.T) {
	ctx := context.Background()
	st := memory.New()
	now := time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 5; i++ {
		st.UpsertInfluencer(ctx, &store.Influencer{ID: fmt.Sprint("a", i), Handle: fmt.Sprint("a", i), Active: true})
		st.UpdateInfluencerWeight(ctx, fmt.Sprint("a", i), 0.6, 30, 10)
	}
	var ms []store.Mention
	for i := 0; i < 5; i++ {
		ms = append(ms, store.Mention{PostID: fmt.Sprint("p", i), AuthorID: fmt.Sprint("a", i), Asset: "BTC", Score: 0.7, CreatedAt: now.Add(-time.Hour)})
	}
	st.SavePosts(ctx, nil, ms)

	e := &Engine{Store: st, Params: DefaultParams(6 * time.Hour), Assets: []string{"BTC", "ETH"}, Base: 0.1}
	sigs, err := e.Run(ctx, now, nil)
	if err != nil {
		t.Fatal(err)
	}
	if sigs[0].Asset != "BTC" || sigs[0].Action != store.Buy || sigs[0].Confidence <= 0 {
		t.Fatalf("want BTC BUY, got %+v", sigs[0])
	}
	if sigs[1].Action != store.Hold {
		t.Fatalf("ETH should HOLD, got %v", sigs[1].Action)
	}

	// The same bullish posts from reliably-wrong authors should read as bearish.
	for i := 0; i < 5; i++ {
		st.UpdateInfluencerWeight(ctx, fmt.Sprint("a", i), -0.6, 10, 30)
	}
	sigs, _ = e.Run(ctx, now, nil)
	if sigs[0].Action != store.Sell {
		t.Fatalf("contrarian authors should flip to SELL, got %v (score %v)", sigs[0].Action, sigs[0].Score)
	}
}
