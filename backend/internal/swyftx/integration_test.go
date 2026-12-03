package swyftx

import (
	"context"
	"os"
	"testing"
)

// Opt-in check against the Swyftx DEMO API (#3):
//
//	SWYFTX_DEMO_KEY=... go test ./internal/swyftx -run Demo -v
//	SWYFTX_DEMO_KEY=... SWYFTX_DEMO_PLACE=1 go test ./internal/swyftx -run Demo -v   # also places a $10 market buy
//
// Add SWYFTX_NUMERIC_ORDER_TYPES=1 to try numeric codes if names are rejected.
func TestDemoContract(t *testing.T) {
	key := os.Getenv("SWYFTX_DEMO_KEY")
	if key == "" {
		t.Skip("SWYFTX_DEMO_KEY not set")
	}
	ctx := context.Background()
	c := New("https://api.demo.swyftx.com.au")
	c.NumericOrderTypes = os.Getenv("SWYFTX_NUMERIC_ORDER_TYPES") != ""

	tok, err := c.AccessToken(ctx, "demo", key)
	if err != nil {
		t.Fatalf("auth/refresh: %v", err)
	}
	bal, err := c.Balances(ctx, tok)
	if err != nil {
		t.Fatalf("balances: %v", err)
	}
	t.Logf("balances: %+v", bal)

	prices, err := c.AssetPrices(ctx)
	if err != nil {
		t.Fatalf("asset prices: %v", err)
	}
	if len(prices) == 0 || prices[0].Code == "" || prices[0].Sell == "" {
		t.Fatalf("asset prices look wrong: %+v", prices[:min(len(prices), 3)])
	}
	t.Logf("asset prices: %d assets, first %+v", len(prices), prices[0])

	rate, err := c.Rate(ctx, tok, "BTC", "AUD", "10", "AUD")
	if err != nil {
		t.Fatalf("rate: %v", err)
	}
	t.Logf("rate: %+v", rate)

	if os.Getenv("SWYFTX_DEMO_PLACE") == "" {
		t.Log("skipping order placement (set SWYFTX_DEMO_PLACE=1)")
		return
	}
	res, err := c.PlaceOrder(ctx, tok, OrderRequest{Primary: "AUD", Secondary: "BTC", Quantity: "10", AssetQuantity: "AUD", OrderType: MarketBuy})
	if err != nil {
		t.Fatalf("place order: %v", err)
	}
	t.Logf("order ref %s processed=%v", res.Ref(), res.Processed)
}
