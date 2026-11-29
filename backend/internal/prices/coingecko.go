// Package prices snapshots AUD spot prices used to label sentiment outcomes.
package prices

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/bitcoinbrisbane/CollectiveShift/backend/internal/store"
)

var coinGeckoIDs = map[string]string{
	"BTC": "bitcoin", "ETH": "ethereum", "SOL": "solana", "XRP": "ripple",
	"ADA": "cardano", "DOGE": "dogecoin", "LINK": "chainlink",
}

type CoinGecko struct {
	BaseURL string
	APIKey  string
	HTTP    *http.Client
}

func (c *CoinGecko) Snapshot(ctx context.Context, assets []string, at time.Time) ([]store.PricePoint, error) {
	var ids []string
	back := map[string]string{}
	for _, a := range assets {
		if id, ok := coinGeckoIDs[a]; ok {
			ids = append(ids, id)
			back[id] = a
		}
	}
	q := url.Values{"ids": {strings.Join(ids, ",")}, "vs_currencies": {"aud"}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/simple/price?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	if c.APIKey != "" {
		req.Header.Set("x-cg-demo-api-key", c.APIKey)
	}
	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 15 * time.Second}
	}
	res, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("coingecko: status %d", res.StatusCode)
	}
	var body map[string]map[string]float64
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		return nil, err
	}
	var out []store.PricePoint
	for id, v := range body {
		if p, ok := v["aud"]; ok {
			out = append(out, store.PricePoint{Asset: back[id], At: at, PriceAUD: p})
		}
	}
	return out, nil
}
