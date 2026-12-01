//go:build !nopg

// Package postgres implements store.Store on PostgreSQL via pgx.
package postgres

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/bitcoinbrisbane/CollectiveShift/backend/internal/store"
)

//go:embed migrations/*.sql
var migrations embed.FS

type Store struct{ db *pgxpool.Pool }

func Open(ctx context.Context, url string) (*Store, error) {
	db, err := pgxpool.New(ctx, url)
	if err != nil {
		return nil, err
	}
	var lastErr error
	for i := 0; i < 30; i++ { // wait for postgres in docker compose
		if lastErr = db.Ping(ctx); lastErr == nil {
			break
		}
		time.Sleep(time.Second)
	}
	if lastErr != nil {
		return nil, fmt.Errorf("postgres ping: %w", lastErr)
	}
	s := &Store{db: db}
	return s, s.migrate(ctx)
}

func (s *Store) Close() { s.db.Close() }

// migrate applies each embedded migration once, in name order, recording it in schema_migrations.
// It holds one connection for the advisory lock so api and worker never migrate concurrently.
func (s *Store) migrate(ctx context.Context) error {
	files, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		return err
	}
	sort.Strings(files)
	conn, err := s.db.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock(424242)`); err != nil {
		return err
	}
	defer conn.Exec(context.Background(), `SELECT pg_advisory_unlock(424242)`)
	if _, err := conn.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		name TEXT PRIMARY KEY, applied_at TIMESTAMPTZ NOT NULL DEFAULT now())`); err != nil {
		return err
	}
	for _, f := range files {
		name := path.Base(f)
		var done bool
		if err := conn.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE name=$1)`, name).Scan(&done); err != nil {
			return err
		}
		if done {
			continue
		}
		sql, err := migrations.ReadFile(f)
		if err != nil {
			return err
		}
		tx, err := conn.Begin(ctx)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, string(sql)); err != nil {
			tx.Rollback(ctx)
			return fmt.Errorf("migrate %s: %w", name, err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO schema_migrations (name) VALUES ($1)`, name); err != nil {
			tx.Rollback(ctx)
			return err
		}
		if err := tx.Commit(ctx); err != nil {
			return err
		}
	}
	return nil
}

func notFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return store.ErrNotFound
	}
	return err
}

// ---- users ----

const userCols = `id::text, external_id, email, name, tier, cs_refresh, verified_at, disabled, created_at`

func scanUser(r pgx.Row) (*store.User, error) {
	var u store.User
	err := r.Scan(&u.ID, &u.ExternalID, &u.Email, &u.Name, &u.Tier, &u.CSRefresh, &u.VerifiedAt, &u.Disabled, &u.CreatedAt)
	return &u, notFound(err)
}

func (s *Store) UpsertUser(ctx context.Context, u *store.User) (*store.User, error) {
	return scanUser(s.db.QueryRow(ctx, `
		INSERT INTO users (external_id, email, name, tier, cs_refresh, verified_at, disabled)
		VALUES ($1,$2,$3,$4,$5,$6,$7)
		ON CONFLICT (external_id) DO UPDATE SET email=EXCLUDED.email, name=EXCLUDED.name, tier=EXCLUDED.tier,
			verified_at=EXCLUDED.verified_at, disabled=EXCLUDED.disabled,
			cs_refresh=COALESCE(EXCLUDED.cs_refresh, users.cs_refresh)
		RETURNING `+userCols, u.ExternalID, u.Email, u.Name, u.Tier, u.CSRefresh, u.VerifiedAt, u.Disabled))
}

func (s *Store) GetUser(ctx context.Context, id string) (*store.User, error) {
	return scanUser(s.db.QueryRow(ctx, `SELECT `+userCols+` FROM users WHERE id=$1`, id))
}

func (s *Store) UpdateUserVerification(ctx context.Context, id, tier string, r []byte, at time.Time, disabled bool) error {
	_, err := s.db.Exec(ctx, `UPDATE users SET tier=$2, cs_refresh=$3, verified_at=$4, disabled=$5 WHERE id=$1`, id, tier, r, at, disabled)
	return err
}

// ---- swyftx keys ----

func (s *Store) PutSwyftxKey(ctx context.Context, uid string, b []byte) error {
	_, err := s.db.Exec(ctx, `INSERT INTO swyftx_keys (user_id, sealed_key) VALUES ($1,$2)
		ON CONFLICT (user_id) DO UPDATE SET sealed_key=EXCLUDED.sealed_key, updated_at=now()`, uid, b)
	return err
}

func (s *Store) GetSwyftxKey(ctx context.Context, uid string) ([]byte, error) {
	var b []byte
	err := s.db.QueryRow(ctx, `SELECT sealed_key FROM swyftx_keys WHERE user_id=$1`, uid).Scan(&b)
	return b, notFound(err)
}

func (s *Store) DeleteSwyftxKey(ctx context.Context, uid string) error {
	_, err := s.db.Exec(ctx, `DELETE FROM swyftx_keys WHERE user_id=$1`, uid)
	return err
}

// ---- influencers ----

func (s *Store) UpsertInfluencer(ctx context.Context, i *store.Influencer) error {
	_, err := s.db.Exec(ctx, `INSERT INTO influencers (id, handle, followers, weight, active) VALUES ($1,$2,$3,$4,$5)
		ON CONFLICT (id) DO UPDATE SET handle=EXCLUDED.handle,
			followers=GREATEST(EXCLUDED.followers, influencers.followers), active=EXCLUDED.active`,
		i.ID, i.Handle, i.Followers, i.Weight, i.Active)
	return err
}

func (s *Store) ListInfluencers(ctx context.Context) ([]store.Influencer, error) {
	rows, err := s.db.Query(ctx, `SELECT id, handle, followers, weight, hits, misses, active, updated_at FROM influencers ORDER BY handle`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (store.Influencer, error) {
		var i store.Influencer
		err := r.Scan(&i.ID, &i.Handle, &i.Followers, &i.Weight, &i.Hits, &i.Misses, &i.Active, &i.UpdatedAt)
		return i, err
	})
}

func (s *Store) UpdateInfluencerWeight(ctx context.Context, id string, w float64, h, m int) error {
	_, err := s.db.Exec(ctx, `UPDATE influencers SET weight=$2, hits=$3, misses=$4, updated_at=now() WHERE id=$1`, id, w, h, m)
	return err
}

// ---- posts & mentions ----

func (s *Store) SavePosts(ctx context.Context, posts []store.Post, ms []store.Mention) error {
	if len(posts) == 0 {
		return nil
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	b := &pgx.Batch{}
	for _, p := range posts {
		b.Queue(`INSERT INTO posts (id, author_id, text, created_at, likes, reposts, replies) VALUES ($1,$2,$3,$4,$5,$6,$7)
			ON CONFLICT (id) DO UPDATE SET likes=EXCLUDED.likes, reposts=EXCLUDED.reposts, replies=EXCLUDED.replies`,
			p.ID, p.AuthorID, p.Text, p.CreatedAt, p.Likes, p.Reposts, p.Replies)
	}
	for _, m := range ms {
		b.Queue(`INSERT INTO mentions (post_id, asset, author_id, score, engagement, created_at) VALUES ($1,$2,$3,$4,$5,$6)
			ON CONFLICT (post_id, asset) DO UPDATE SET engagement=EXCLUDED.engagement`,
			m.PostID, m.Asset, m.AuthorID, m.Score, m.Engagement, m.CreatedAt)
	}
	if err := tx.SendBatch(ctx, b).Close(); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) MentionsBetween(ctx context.Context, from, to time.Time) ([]store.Mention, error) {
	rows, err := s.db.Query(ctx, `SELECT post_id, author_id, asset, score, engagement, created_at FROM mentions
		WHERE created_at >= $1 AND created_at < $2`, from, to)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (store.Mention, error) {
		var m store.Mention
		err := r.Scan(&m.PostID, &m.AuthorID, &m.Asset, &m.Score, &m.Engagement, &m.CreatedAt)
		return m, err
	})
}

// ---- prices ----

func (s *Store) SavePrices(ctx context.Context, pts []store.PricePoint) error {
	b := &pgx.Batch{}
	for _, p := range pts {
		b.Queue(`INSERT INTO prices (asset, at, price_aud) VALUES ($1,$2,$3) ON CONFLICT DO NOTHING`, p.Asset, p.At, p.PriceAUD)
	}
	return s.db.SendBatch(ctx, b).Close()
}

func (s *Store) PriceNear(ctx context.Context, asset string, t time.Time, tol time.Duration) (float64, error) {
	var p float64
	err := s.db.QueryRow(ctx, `SELECT price_aud FROM prices WHERE asset=$1 AND at >= $2 AND at <= $3 ORDER BY at LIMIT 1`,
		asset, t, t.Add(tol)).Scan(&p)
	return p, notFound(err)
}

// ---- signals ----

const signalCols = `id, asset, action, score, z_score, confidence, model_prob_up, mentions, authors, price_aud, contributors, window_start, window_end, created_at`

func scanSignal(r pgx.CollectableRow) (store.Signal, error) {
	var sg store.Signal
	var contrib []byte
	err := r.Scan(&sg.ID, &sg.Asset, &sg.Action, &sg.Score, &sg.ZScore, &sg.Confidence, &sg.ModelProbUp,
		&sg.Mentions, &sg.Authors, &sg.PriceAUD, &contrib, &sg.WindowStart, &sg.WindowEnd, &sg.CreatedAt)
	if err == nil {
		err = json.Unmarshal(contrib, &sg.Contributors)
	}
	return sg, err
}

func (s *Store) SaveSignal(ctx context.Context, sg *store.Signal) error {
	contrib, err := json.Marshal(sg.Contributors)
	if err != nil {
		return err
	}
	if sg.Contributors == nil {
		contrib = []byte("[]")
	}
	return s.db.QueryRow(ctx, `INSERT INTO signals (asset, action, score, z_score, confidence, model_prob_up, mentions, authors,
		price_aud, contributors, window_start, window_end, created_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13) RETURNING id`,
		sg.Asset, sg.Action, sg.Score, sg.ZScore, sg.Confidence, sg.ModelProbUp, sg.Mentions, sg.Authors, sg.PriceAUD,
		contrib, sg.WindowStart, sg.WindowEnd, sg.CreatedAt).Scan(&sg.ID)
}

func (s *Store) LatestSignals(ctx context.Context) ([]store.Signal, error) {
	rows, err := s.db.Query(ctx, `SELECT DISTINCT ON (asset) `+signalCols+` FROM signals ORDER BY asset, created_at DESC`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanSignal)
}

func (s *Store) SignalHistory(ctx context.Context, asset string, limit int) ([]store.Signal, error) {
	rows, err := s.db.Query(ctx, `SELECT `+signalCols+` FROM signals WHERE asset=$1 ORDER BY created_at DESC LIMIT $2`, asset, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanSignal)
}

// ---- cursors & models ----

func (s *Store) GetCursor(ctx context.Context, k string) (string, error) {
	var v string
	err := s.db.QueryRow(ctx, `SELECT value FROM cursors WHERE key=$1`, k).Scan(&v)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return v, err
}

func (s *Store) SetCursor(ctx context.Context, k, v string) error {
	_, err := s.db.Exec(ctx, `INSERT INTO cursors (key, value) VALUES ($1,$2) ON CONFLICT (key) DO UPDATE SET value=EXCLUDED.value`, k, v)
	return err
}

func (s *Store) SaveModel(ctx context.Context, n string, b []byte) error {
	_, err := s.db.Exec(ctx, `INSERT INTO models (name, blob) VALUES ($1,$2) ON CONFLICT (name) DO UPDATE SET blob=EXCLUDED.blob, updated_at=now()`, n, b)
	return err
}

func (s *Store) LoadModel(ctx context.Context, n string) ([]byte, error) {
	var b []byte
	err := s.db.QueryRow(ctx, `SELECT blob FROM models WHERE name=$1`, n).Scan(&b)
	return b, notFound(err)
}

// ---- trades ----

const tradeCols = `id::text, user_id::text, signal_id, asset, side, amount_aud::float8, order_type, limit_price, idempotency_key, status, exchange_ref, error, created_at`

func scanTrade(r pgx.Row) (*store.Trade, error) {
	var t store.Trade
	err := r.Scan(&t.ID, &t.UserID, &t.SignalID, &t.Asset, &t.Side, &t.AmountAUD, &t.OrderType, &t.LimitPrice,
		&t.IdempotencyKey, &t.Status, &t.ExchangeRef, &t.Error, &t.CreatedAt)
	return &t, notFound(err)
}

func (s *Store) CreateTrade(ctx context.Context, t *store.Trade) (*store.Trade, bool, error) {
	err := s.db.QueryRow(ctx, `INSERT INTO trades (user_id, signal_id, asset, side, amount_aud, order_type, limit_price, idempotency_key, status)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9) RETURNING id::text, created_at`,
		t.UserID, t.SignalID, t.Asset, t.Side, t.AmountAUD, t.OrderType, t.LimitPrice, t.IdempotencyKey, t.Status).Scan(&t.ID, &t.CreatedAt)
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23505" {
		existing, err := scanTrade(s.db.QueryRow(ctx, `SELECT `+tradeCols+` FROM trades WHERE user_id=$1 AND idempotency_key=$2`, t.UserID, t.IdempotencyKey))
		return existing, false, err
	}
	return t, err == nil, err
}

func (s *Store) GetTradeByKey(ctx context.Context, uid, key string) (*store.Trade, error) {
	return scanTrade(s.db.QueryRow(ctx, `SELECT `+tradeCols+` FROM trades WHERE user_id=$1 AND idempotency_key=$2`, uid, key))
}

func (s *Store) UpdateTrade(ctx context.Context, t *store.Trade) error {
	_, err := s.db.Exec(ctx, `UPDATE trades SET status=$2, exchange_ref=$3, error=$4 WHERE id=$1`, t.ID, t.Status, t.ExchangeRef, t.Error)
	return err
}

func (s *Store) ListTrades(ctx context.Context, uid string, limit int) ([]store.Trade, error) {
	rows, err := s.db.Query(ctx, `SELECT `+tradeCols+` FROM trades WHERE user_id=$1 ORDER BY created_at DESC LIMIT $2`, uid, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (store.Trade, error) {
		t, err := scanTrade(r)
		return *t, err
	})
}

func (s *Store) TradedAUDSince(ctx context.Context, uid string, since time.Time) (float64, error) {
	var sum float64
	err := s.db.QueryRow(ctx, `SELECT COALESCE(SUM(amount_aud),0)::float8 FROM trades WHERE user_id=$1 AND status <> 'FAILED' AND created_at >= $2`, uid, since).Scan(&sum)
	return sum, err
}

// ---- passkeys & challenges ----

func (s *Store) CreateChallenge(ctx context.Context, c *store.Challenge) error {
	var uid *string
	if c.UserID != "" {
		uid = &c.UserID
	}
	_, err := s.db.Exec(ctx, `INSERT INTO webauthn_challenges (id, user_id, kind, value, binding, expires_at) VALUES ($1,$2,$3,$4,$5,$6)`,
		c.ID, uid, c.Kind, c.Value, c.Binding, c.ExpiresAt)
	return err
}

func (s *Store) ConsumeChallenge(ctx context.Context, id, kind string, now time.Time) (*store.Challenge, error) {
	var c store.Challenge
	var uid *string
	err := s.db.QueryRow(ctx, `DELETE FROM webauthn_challenges WHERE id=$1 AND kind=$2 AND expires_at > $3
		RETURNING id, user_id::text, kind, value, binding, expires_at`, id, kind, now).Scan(&c.ID, &uid, &c.Kind, &c.Value, &c.Binding, &c.ExpiresAt)
	if uid != nil {
		c.UserID = *uid
	}
	return &c, notFound(err)
}

func (s *Store) PurgeChallenges(ctx context.Context, now time.Time) error {
	_, err := s.db.Exec(ctx, `DELETE FROM webauthn_challenges WHERE expires_at <= $1`, now)
	return err
}

func (s *Store) AddPasskey(ctx context.Context, p *store.Passkey) error {
	_, err := s.db.Exec(ctx, `INSERT INTO passkeys (id, user_id, public_key, sign_count, aaguid, name, backed_up) VALUES ($1,$2,$3,$4,$5,$6,$7)`,
		p.ID, p.UserID, p.PublicKey, int64(p.SignCount), p.AAGUID, p.Name, p.BackedUp)
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23505" {
		return store.ErrConflict
	}
	return err
}

const passkeyCols = `id, user_id::text, public_key, sign_count, aaguid, name, backed_up, created_at, last_used_at`

func scanPasskey(r pgx.Row) (*store.Passkey, error) {
	var p store.Passkey
	var n int64
	err := r.Scan(&p.ID, &p.UserID, &p.PublicKey, &n, &p.AAGUID, &p.Name, &p.BackedUp, &p.CreatedAt, &p.LastUsedAt)
	p.SignCount = uint32(n)
	return &p, notFound(err)
}

func (s *Store) GetPasskey(ctx context.Context, id string) (*store.Passkey, error) {
	return scanPasskey(s.db.QueryRow(ctx, `SELECT `+passkeyCols+` FROM passkeys WHERE id=$1`, id))
}

func (s *Store) ListPasskeys(ctx context.Context, userID string) ([]store.Passkey, error) {
	rows, err := s.db.Query(ctx, `SELECT `+passkeyCols+` FROM passkeys WHERE user_id=$1 ORDER BY created_at`, userID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (store.Passkey, error) {
		p, err := scanPasskey(r)
		return *p, err
	})
}

func (s *Store) TouchPasskey(ctx context.Context, id string, signCount uint32, at time.Time) error {
	_, err := s.db.Exec(ctx, `UPDATE passkeys SET sign_count=$2, last_used_at=$3 WHERE id=$1`, id, int64(signCount), at)
	return err
}

func (s *Store) DeletePasskey(ctx context.Context, userID, id string) error {
	tag, err := s.db.Exec(ctx, `DELETE FROM passkeys WHERE id=$1 AND user_id=$2`, id, userID)
	if err == nil && tag.RowsAffected() == 0 {
		return store.ErrNotFound
	}
	return err
}
