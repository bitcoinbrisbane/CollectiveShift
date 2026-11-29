//go:build !nopg

// Package storeopen picks the store implementation from DATABASE_URL.
// Build with -tags nopg to compile without the Postgres driver (memory store only).
package storeopen

import (
	"context"

	"github.com/bitcoinbrisbane/CollectiveShift/backend/internal/store"
	"github.com/bitcoinbrisbane/CollectiveShift/backend/internal/store/memory"
	"github.com/bitcoinbrisbane/CollectiveShift/backend/internal/store/postgres"
)

// Open returns a store. DATABASE_URL=memory gives a throwaway in-memory store for local dev.
func Open(ctx context.Context, url string) (store.Store, func(), error) {
	if url == "memory" {
		return memory.New(), func() {}, nil
	}
	pg, err := postgres.Open(ctx, url)
	if err != nil {
		return nil, nil, err
	}
	return pg, pg.Close, nil
}
