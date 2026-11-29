//go:build !nopg

package postgres

import (
	"context"
	"os"
	"testing"

	"github.com/bitcoinbrisbane/CollectiveShift/backend/internal/store"
	"github.com/bitcoinbrisbane/CollectiveShift/backend/internal/store/storetest"
)

// Runs against TEST_DATABASE_URL (CI provides a Postgres service). Each subtest gets empty tables.
func TestContract(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	s, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	if err := s.migrate(ctx); err != nil { // second run must be a no-op
		t.Fatalf("re-running migrations: %v", err)
	}
	storetest.Run(t, func(t *testing.T) store.Store {
		_, err := s.db.Exec(ctx, `TRUNCATE webauthn_challenges, passkeys, trades, signals, mentions, posts, prices, influencers, swyftx_keys, users, cursors, models RESTART IDENTITY CASCADE`)
		if err != nil {
			t.Fatal(err)
		}
		return s
	})
}
