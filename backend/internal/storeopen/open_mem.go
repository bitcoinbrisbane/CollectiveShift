//go:build nopg

package storeopen

import (
	"context"
	"errors"

	"github.com/bitcoinbrisbane/CollectiveShift/backend/internal/store"
	"github.com/bitcoinbrisbane/CollectiveShift/backend/internal/store/memory"
)

func Open(_ context.Context, url string) (store.Store, func(), error) {
	if url != "memory" {
		return nil, nil, errors.New("built with -tags nopg: only DATABASE_URL=memory is supported")
	}
	return memory.New(), func() {}, nil
}
