// Package signals turns influencer-weighted sentiment into BUY / SELL / HOLD signals.
package signals

import (
	"context"
	"math"
	"sort"
	"time"

	"github.com/bitcoinbrisbane/CollectiveShift/backend/internal/ml"
	"github.com/bitcoinbrisbane/CollectiveShift/backend/internal/store"
)

type Params struct {
	Window        time.Duration
	BaselineSlots int     // number of previous windows used as the baseline
	ScoreThresh   float64 // |weighted score| needed for an action
	ZThresh       float64 // abnormality vs baseline needed for an action
	MinAuthors    int     // distinct influencers required
	ModelThresh   float64 // model P(up) must agree by this margin when a model exists
	Horizon       time.Duration
}

func DefaultParams(window time.Duration) Params {
	return Params{Window: window, BaselineSlots: 28, ScoreThresh: 0.15, ZThresh: 1.0, MinAuthors: 3,
		ModelThresh: 0.05, Horizon: 24 * time.Hour}
}

// Aggregate is the per-asset, per-window summary.
type Aggregate struct {
	Score        float64
	Mentions     int
	Authors      int
	Contributors []store.Contributor
}

// Features used by the model.
func (a Aggregate) Features(z float64) []float64 {
	return []float64{a.Score, z, math.Log1p(float64(a.Mentions)), math.Log1p(float64(a.Authors))}
}

// AggregateWindow computes weighted sentiment per asset.
// Each mention counts weight * engagement, where engagement = 1 + log10(1 + likes + 2*reposts).
// Negative-weight (contrarian) authors flip the sign of their contribution.
func AggregateWindow(ms []store.Mention, infl map[string]store.Influencer, base float64) map[string]Aggregate {
	type acc struct {
		num, den float64
		n        int
		authors  map[string]*store.Contributor
	}
	byAsset := map[string]*acc{}
	for _, m := range ms {
		w := base
		handle := m.AuthorID
		if i, ok := infl[m.AuthorID]; ok {
			if !i.Active {
				continue
			}
			w, handle = i.Weight, i.Handle
		}
		e := 1 + math.Log10(1+float64(m.Engagement))
		a := byAsset[m.Asset]
		if a == nil {
			a = &acc{authors: map[string]*store.Contributor{}}
			byAsset[m.Asset] = a
		}
		a.num += w * e * m.Score
		a.den += math.Abs(w) * e
		a.n++
		c := a.authors[m.AuthorID]
		if c == nil {
			c = &store.Contributor{Handle: handle, Weight: w}
			a.authors[m.AuthorID] = c
		}
		c.Score += m.Score
	}
	out := map[string]Aggregate{}
	for asset, a := range byAsset {
		agg := Aggregate{Mentions: a.n, Authors: len(a.authors)}
		if a.den > 0 {
			agg.Score = a.num / a.den
		}
		for _, c := range a.authors {
			agg.Contributors = append(agg.Contributors, *c)
		}
		sort.Slice(agg.Contributors, func(i, j int) bool {
			return math.Abs(agg.Contributors[i].Weight*agg.Contributors[i].Score) > math.Abs(agg.Contributors[j].Weight*agg.Contributors[j].Score)
		})
		if len(agg.Contributors) > 5 {
			agg.Contributors = agg.Contributors[:5]
		}
		out[asset] = agg
	}
	return out
}

// Decide applies thresholds (and the model, when trained) to produce an action and confidence.
func Decide(agg Aggregate, z float64, model *ml.LogReg, p Params) (store.Action, float64, *float64) {
	var prob *float64
	if model != nil {
		v := model.Predict(agg.Features(z))
		prob = &v
	}
	action := store.Hold
	if agg.Authors >= p.MinAuthors && math.Abs(z) >= p.ZThresh {
		if agg.Score >= p.ScoreThresh {
			action = store.Buy
		} else if agg.Score <= -p.ScoreThresh {
			action = store.Sell
		}
	}
	// The model can veto a sentiment call it disagrees with.
	if prob != nil {
		if action == store.Buy && *prob < 0.5+p.ModelThresh {
			action = store.Hold
		}
		if action == store.Sell && *prob > 0.5-p.ModelThresh {
			action = store.Hold
		}
	}
	conf := 0.0
	if action != store.Hold {
		strength := math.Min(1, math.Abs(agg.Score)/0.6)
		abn := math.Min(1, math.Abs(z)/3)
		breadth := math.Min(1, float64(agg.Authors)/10)
		conf = 0.45*strength + 0.35*abn + 0.2*breadth
		if prob != nil {
			conf = 0.5*conf + 0.5*math.Abs(*prob-0.5)*2
		}
	}
	return action, math.Round(conf*100) / 100, prob
}

// Engine runs one signal pass over all tracked assets.
type Engine struct {
	Store  store.Store
	Params Params
	Assets []string
	Base   float64
}

func (e *Engine) influencers(ctx context.Context) (map[string]store.Influencer, error) {
	list, err := e.Store.ListInfluencers(ctx)
	if err != nil {
		return nil, err
	}
	m := make(map[string]store.Influencer, len(list))
	for _, i := range list {
		m[i.ID] = i
	}
	return m, nil
}

func (e *Engine) window(ctx context.Context, infl map[string]store.Influencer, end time.Time) (map[string]Aggregate, error) {
	ms, err := e.Store.MentionsBetween(ctx, end.Add(-e.Params.Window), end)
	if err != nil {
		return nil, err
	}
	return AggregateWindow(ms, infl, e.Base), nil
}

// zScores computes each asset's current score vs. the previous BaselineSlots windows.
func (e *Engine) zScores(ctx context.Context, infl map[string]store.Influencer, end time.Time, cur map[string]Aggregate) (map[string]float64, error) {
	hist := map[string][]float64{}
	for k := 1; k <= e.Params.BaselineSlots; k++ {
		w, err := e.window(ctx, infl, end.Add(-time.Duration(k)*e.Params.Window))
		if err != nil {
			return nil, err
		}
		for _, a := range e.Assets {
			hist[a] = append(hist[a], w[a].Score) // missing window = neutral 0
		}
	}
	out := map[string]float64{}
	for a, agg := range cur {
		out[a] = zscore(agg.Score, hist[a])
	}
	return out, nil
}

func zscore(x float64, xs []float64) float64 {
	if len(xs) < 2 {
		return 0
	}
	var mean, v float64
	for _, s := range xs {
		mean += s
	}
	mean /= float64(len(xs))
	for _, s := range xs {
		v += (s - mean) * (s - mean)
	}
	sd := math.Sqrt(v / float64(len(xs)-1))
	if sd < 0.02 {
		sd = 0.02 // floor so quiet assets don't produce huge z on one post
	}
	return (x - mean) / sd
}

// Run computes and stores signals for the window ending at `now`.
func (e *Engine) Run(ctx context.Context, now time.Time, model *ml.LogReg) ([]store.Signal, error) {
	infl, err := e.influencers(ctx)
	if err != nil {
		return nil, err
	}
	cur, err := e.window(ctx, infl, now)
	if err != nil {
		return nil, err
	}
	zs, err := e.zScores(ctx, infl, now, cur)
	if err != nil {
		return nil, err
	}
	var out []store.Signal
	for _, asset := range e.Assets {
		agg := cur[asset]
		z := zs[asset]
		action, conf, prob := Decide(agg, z, model, e.Params)
		price, _ := e.Store.PriceNear(ctx, asset, now.Add(-30*time.Minute), time.Hour)
		s := store.Signal{
			Asset: asset, Action: action, Score: round(agg.Score), ZScore: round(z), Confidence: conf,
			ModelProbUp: prob, Mentions: agg.Mentions, Authors: agg.Authors, PriceAUD: price,
			Contributors: agg.Contributors, WindowStart: now.Add(-e.Params.Window), WindowEnd: now, CreatedAt: now,
		}
		if err := e.Store.SaveSignal(ctx, &s); err != nil {
			return out, err
		}
		out = append(out, s)
	}
	return out, nil
}

// TrainingSet builds (features, up/down) samples from past windows whose outcome has matured.
func (e *Engine) TrainingSet(ctx context.Context, now time.Time, windows int) ([]ml.Sample, error) {
	infl, err := e.influencers(ctx)
	if err != nil {
		return nil, err
	}
	var out []ml.Sample
	for k := 0; k < windows; k++ {
		end := now.Add(-e.Params.Horizon - time.Duration(k)*e.Params.Window)
		cur, err := e.window(ctx, infl, end)
		if err != nil {
			return nil, err
		}
		zs, err := e.zScores(ctx, infl, end, cur)
		if err != nil {
			return nil, err
		}
		for asset, agg := range cur {
			if agg.Authors == 0 {
				continue
			}
			p0, err0 := e.Store.PriceNear(ctx, asset, end, 2*time.Hour)
			p1, err1 := e.Store.PriceNear(ctx, asset, end.Add(e.Params.Horizon), 2*time.Hour)
			if err0 != nil || err1 != nil || p0 <= 0 {
				continue
			}
			y := 0.0
			if p1 > p0 {
				y = 1
			}
			out = append(out, ml.Sample{X: agg.Features(zs[asset]), Y: y})
		}
	}
	return out, nil
}

func round(f float64) float64 { return math.Round(f*1000) / 1000 }
