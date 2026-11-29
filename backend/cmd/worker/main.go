// Command worker ingests X posts, snapshots prices, scores signals and retrains weights/model.
package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/bitcoinbrisbane/CollectiveShift/backend/internal/config"
	"github.com/bitcoinbrisbane/CollectiveShift/backend/internal/influence"
	"github.com/bitcoinbrisbane/CollectiveShift/backend/internal/ingest"
	"github.com/bitcoinbrisbane/CollectiveShift/backend/internal/ml"
	"github.com/bitcoinbrisbane/CollectiveShift/backend/internal/prices"
	"github.com/bitcoinbrisbane/CollectiveShift/backend/internal/sentiment"
	"github.com/bitcoinbrisbane/CollectiveShift/backend/internal/signals"
	"github.com/bitcoinbrisbane/CollectiveShift/backend/internal/store"
	"github.com/bitcoinbrisbane/CollectiveShift/backend/internal/storeopen"
	"github.com/bitcoinbrisbane/CollectiveShift/backend/internal/xapi"
)

const modelName = "signal-logreg-v1"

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

	ing := &ingest.Ingestor{Store: st, X: xapi.New(cfg.XBearerToken), Scorer: sentiment.Lexicon{},
		Assets: cfg.Assets, MaxReads: cfg.XMaxReadsPerRun}
	if err := ing.SeedInfluencers(ctx, cfg.InfluencerSeed); err != nil {
		log.Error("seed influencers", "err", err)
	}
	px := &prices.CoinGecko{BaseURL: cfg.CoinGeckoBaseURL, APIKey: cfg.CoinGeckoKey}
	eng := &signals.Engine{Store: st, Params: signals.DefaultParams(cfg.SignalWindow), Assets: cfg.Assets, Base: 0.1}

	var lastTrain time.Time
	tick := func() {
		now := time.Now().UTC()
		if pts, err := px.Snapshot(ctx, cfg.Assets, now); err != nil {
			log.Warn("prices", "err", err)
		} else if err := st.SavePrices(ctx, pts); err != nil {
			log.Warn("save prices", "err", err)
		}

		if err := st.PurgeChallenges(ctx, now); err != nil {
			log.Warn("purge challenges", "err", err)
		}

		if cfg.XBearerToken != "" {
			n, m, err := ing.Run(ctx)
			log.Info("ingest", "posts", n, "mentions", m, "err", err)
		}

		if now.Sub(lastTrain) > 6*time.Hour {
			lastTrain = now
			n, err := influence.Retrain(ctx, st, now, influence.DefaultParams())
			log.Info("retrain influencers", "updated", n, "err", err)
			if samples, err := eng.TrainingSet(ctx, now, 120); err == nil && len(samples) >= 200 {
				if blob, err := ml.Train(samples, 500, 0.1, 0.01).Marshal(); err == nil {
					_ = st.SaveModel(ctx, modelName, blob)
					log.Info("retrain model", "samples", len(samples))
				}
			} else {
				log.Info("model not retrained", "samples", len(samples), "err", err)
			}
		}

		var model *ml.LogReg
		if blob, err := st.LoadModel(ctx, modelName); err == nil {
			model, _ = ml.Unmarshal(blob)
		} else if !errors.Is(err, store.ErrNotFound) {
			log.Warn("load model", "err", err)
		}
		sigs, err := eng.Run(ctx, now, model)
		for _, s := range sigs {
			if s.Action != store.Hold {
				log.Info("signal", "asset", s.Asset, "action", s.Action, "confidence", s.Confidence, "score", s.Score, "z", s.ZScore)
			}
		}
		if err != nil {
			log.Error("signals", "err", err)
		}
	}

	tick()
	t := time.NewTicker(cfg.WorkerInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			tick()
		}
	}
}
