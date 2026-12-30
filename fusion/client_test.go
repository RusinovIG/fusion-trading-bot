package fusion

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shopspring/decimal"
)

func serve(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return New("test-key", WithBaseURL(srv.URL), WithBackoff(time.Millisecond))
}

func TestReadsAreRetried(t *testing.T) {
	var calls atomic.Int32
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") != "test-key" {
			t.Error("missing API key header")
		}
		switch calls.Add(1) {
		case 1:
			w.WriteHeader(http.StatusTooManyRequests)
		case 2:
			w.WriteHeader(http.StatusBadGateway)
		default:
			io.WriteString(w, `[{"timestamp":60,"open":1.5,"high":"2","low":1,"close":1.7,"volume":3}]`)
		}
	})
	cs, err := c.Candles(context.Background(), "BTC-EUR", "1m", time.Time{}, 1)
	if err != nil || len(cs) != 1 || cs[0].High != 2 || cs[0].Open != 1.5 {
		t.Fatalf("got %v, %v", cs, err)
	}
}

func TestBadRequestIsNotRetried(t *testing.T) {
	var calls atomic.Int32
	c := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(400)
		io.WriteString(w, `{"errors":[{"code":"VALIDATION_ERROR","status":400,"field":"limit","title":"Invalid"}]}`)
	})
	_, err := c.Balances(context.Background())
	if err == nil || !strings.Contains(err.Error(), "VALIDATION_ERROR") || calls.Load() != 1 {
		t.Fatalf("err %v after %d calls", err, calls.Load())
	}
}

func TestCreateOrder(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		body    string
		unknown bool
	}{
		{"server error", 503, ``, true},
		{"upstream error", 422, `{"errors":[{"code":"ORDER_CREATION_ERROR","title":"An upstream error occurred. Please try again."}]}`, true},
		{"unreadable response", 202, `{`, true},
		{"insufficient balance", 422, `{"errors":[{"code":"ORDER_CREATION_ERROR","title":"Insufficient balance"}]}`, false},
		{"validation", 400, `{"errors":[{"code":"ORDER_VALIDATION_ERROR","title":"x"}]}`, false},
		{"rate limit", 429, ``, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var calls atomic.Int32
			var sent string
			c := serve(t, func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				b, _ := io.ReadAll(r.Body)
				sent = string(b)
				w.WriteHeader(tt.status)
				io.WriteString(w, tt.body)
			})
			_, err := c.CreateOrder(context.Background(), OrderRequest{Pair: "BTC-EUR", Side: Buy, Type: Market, Amount: decimal.RequireFromString("0.00000001")})
			if err == nil || OutcomeUnknown(err) != tt.unknown {
				t.Errorf("OutcomeUnknown(%v) should be %v", err, tt.unknown)
			}
			if calls.Load() != 1 {
				t.Errorf("order was sent %d times", calls.Load())
			}
			// Decimal strings, no scientific notation, no empty fields.
			if want := `{"pair":"BTC-EUR","side":"Buy","type":"Market","amount":"0.00000001"}`; sent != want {
				t.Errorf("sent %s, want %s", sent, want)
			}
		})
	}
}

func TestNotSentIsKnown(t *testing.T) {
	c := New("k")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.CreateOrder(ctx, OrderRequest{}); err == nil || OutcomeUnknown(err) {
		t.Fatalf("a cancelled context must not leave the outcome unknown: %v", err)
	}
}

func TestRedirectIsNotFollowed(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("key sent to another host") }))
	defer other.Close()
	c := serve(t, func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, other.URL, http.StatusFound) })
	if _, err := c.Account(context.Background()); err == nil {
		t.Fatal("expected an error")
	}
}
