// Package influence learns how much to trust each influencer's calls.
//
// For every matured mention (older than the horizon) we compare the sign of the author's
// sentiment with the asset's forward return. Hit/miss counts give a Beta-smoothed accuracy p;
// weight = (2p-1) * n/(n+k), so new accounts start near zero, consistently right accounts
// approach +1 and consistently wrong ones go negative (usable as a contrarian indicator).
package influence

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/bitcoinbrisbane/CollectiveShift/backend/internal/store"
)

type Params struct {
	Horizon    time.Duration // how far ahead to measure the outcome
	Lookback   time.Duration // how much history to learn from
	MinMove    float64       // ignore moves smaller than this (fractional) as noise
	MinScore   float64       // ignore near-neutral posts
	PriorA     float64       // Beta prior hits
	PriorB     float64       // Beta prior misses
	Shrinkage  float64       // k in n/(n+k)
	PriceTol   time.Duration
	BaseWeight float64 // weight for authors with no history yet
}

func DefaultParams() Params {
	return Params{Horizon: 24 * time.Hour, Lookback: 90 * 24 * time.Hour, MinMove: 0.01, MinScore: 0.2,
		PriorA: 2, PriorB: 2, Shrinkage: 20, PriceTol: 2 * time.Hour, BaseWeight: 0.1}
}

// Weight computes the credibility weight from hit/miss counts.
func Weight(hits, misses int, p Params) float64 {
	n := float64(hits + misses)
	if n == 0 {
		return p.BaseWeight
	}
	acc := (float64(hits) + p.PriorA) / (n + p.PriorA + p.PriorB)
	return math.Max(-1, math.Min(1, (2*acc-1)*n/(n+p.Shrinkage)))
}

// Retrain recomputes every influencer's weight from matured mentions.
func Retrain(ctx context.Context, st store.Store, now time.Time, p Params) (int, error) {
	ms, err := st.MentionsBetween(ctx, now.Add(-p.Lookback), now.Add(-p.Horizon))
	if err != nil {
		return 0, err
	}
	type tally struct{ hits, misses int }
	t := map[string]*tally{}
	for _, m := range ms {
		if math.Abs(m.Score) < p.MinScore {
			continue
		}
		p0, err0 := st.PriceNear(ctx, m.Asset, m.CreatedAt, p.PriceTol)
		p1, err1 := st.PriceNear(ctx, m.Asset, m.CreatedAt.Add(p.Horizon), p.PriceTol)
		if errors.Join(err0, err1) != nil || p0 <= 0 {
			continue
		}
		ret := p1/p0 - 1
		if math.Abs(ret) < p.MinMove {
			continue
		}
		if t[m.AuthorID] == nil {
			t[m.AuthorID] = &tally{}
		}
		if (ret > 0) == (m.Score > 0) {
			t[m.AuthorID].hits++
		} else {
			t[m.AuthorID].misses++
		}
	}
	infl, err := st.ListInfluencers(ctx)
	if err != nil {
		return 0, err
	}
	updated := 0
	for _, i := range infl {
		c := t[i.ID]
		if c == nil {
			c = &tally{}
		}
		if err := st.UpdateInfluencerWeight(ctx, i.ID, Weight(c.hits, c.misses, p), c.hits, c.misses); err != nil {
			return updated, err
		}
		updated++
	}
	return updated, nil
}
