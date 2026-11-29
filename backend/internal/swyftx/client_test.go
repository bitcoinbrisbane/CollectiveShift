package swyftx

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestTrigger(t *testing.T) {
	cases := []struct {
		typ   OrderType
		price string
		want  string
	}{
		{LimitBuy, "52000", "52000.00000000"},
		{LimitSell, "52000", "1.92307692308e-05"}, // Swyftx docs: 1 BTC / 52000 USD -> 0.0000192307
		{StopLimitSell, "4", "0.25"},
	}
	for _, c := range cases {
		got, err := Trigger(c.typ, c.price)
		if err != nil || got != c.want {
			t.Errorf("Trigger(%s, %s) = %q, %v; want %q", c.typ, c.price, got, err, c.want)
		}
	}
	for _, bad := range []string{"", "0", "-1", "abc"} {
		if _, err := Trigger(LimitBuy, bad); err == nil {
			t.Errorf("Trigger(%q) should fail", bad)
		}
	}
}

// fakeSwyftx records request bodies and answers like the API.
func fakeSwyftx(t *testing.T, orderResp string) (*httptest.Server, *[]map[string]any) {
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var m map[string]any
		_ = json.Unmarshal(raw, &m)
		bodies = append(bodies, m)
		switch r.URL.Path {
		case "/auth/refresh/":
			if m["apiKey"] != "key" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Write([]byte(`{"accessToken":"jwt"}`))
		case "/orders/":
			if r.Header.Get("Authorization") != "Bearer jwt" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Write([]byte(orderResp))
		case "/orders/rate/":
			w.Write([]byte(`{"mid":"100000","price":"100500"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &bodies
}

func TestPlaceOrderContract(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name     string
		numeric  bool
		resp     string
		wantType any
		wantRef  string
	}{
		{"names, uuid response", false, `{"orderUuid":"ord-abc","processed":true}`, "LIMIT_SELL", "ord-abc"},
		{"codes, legacy id response", true, `{"orderId":12345}`, float64(4), "12345"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, bodies := fakeSwyftx(t, tc.resp)
			c := New(srv.URL)
			c.NumericOrderTypes = tc.numeric
			tok, err := c.AccessToken(ctx, "u1", "key")
			if err != nil || tok != "jwt" {
				t.Fatalf("token: %q %v", tok, err)
			}
			trig, _ := Trigger(LimitSell, "4")
			res, err := c.PlaceOrder(ctx, tok, OrderRequest{Primary: "AUD", Secondary: "BTC", Quantity: "100.00", AssetQuantity: "AUD", OrderType: LimitSell, Trigger: trig})
			if err != nil || res.Ref() != tc.wantRef {
				t.Fatalf("place: %+v %v", res, err)
			}
			body := (*bodies)[len(*bodies)-1]
			want := map[string]any{"primary": "AUD", "secondary": "BTC", "quantity": "100.00", "assetQuantity": "AUD", "orderType": tc.wantType, "trigger": "0.25"}
			for k, v := range want {
				if body[k] != v {
					t.Errorf("body[%s] = %#v, want %#v (body %v)", k, body[k], v, body)
				}
			}
		})
	}
}

func TestAccessTokenCachedAndRejected(t *testing.T) {
	ctx := context.Background()
	srv, bodies := fakeSwyftx(t, `{}`)
	c := New(srv.URL)
	c.AccessToken(ctx, "u1", "key")
	c.AccessToken(ctx, "u1", "key")
	if len(*bodies) != 1 {
		t.Fatalf("token should be cached, refresh calls = %d", len(*bodies))
	}
	if _, err := c.AccessToken(ctx, "u2", "wrong"); err == nil {
		t.Fatal("bad key should fail")
	} else if ae, ok := err.(*APIError); !ok || ae.Status != 401 {
		t.Fatalf("want APIError 401, got %v", err)
	}
}

func TestEmptyOrderResponseIsError(t *testing.T) {
	srv, _ := fakeSwyftx(t, `{}`)
	c := New(srv.URL)
	if _, err := c.PlaceOrder(context.Background(), "jwt", OrderRequest{OrderType: MarketBuy}); err == nil {
		t.Fatal("an order response without an id must be an error")
	}
}
