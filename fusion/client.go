// Package fusion is a small client for the Bitpanda Fusion REST API.
//
// It has no dependency on the rest of this repository, so you can use it on its
// own. Reads are retried and rate limited. Order creation is never retried: the
// API has no idempotency key, so a resend could place a second order. See
// OutcomeUnknown.
package fusion

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DefaultBaseURL is the production API. Fusion has no sandbox.
const DefaultBaseURL = "https://api.fusion.bitpanda.com"

const (
	maxAttempts      = 4
	maxResponseBytes = 32 << 20
	genericUpstream  = "An upstream error occurred"
)

// APIError is an error response from the API.
type APIError struct {
	Status int
	Code   string
	Field  string
	Title  string

	retryAfter time.Duration
}

func (e *APIError) Error() string {
	msg := fmt.Sprintf("fusion: HTTP %d", e.Status)
	if e.Code != "" {
		msg += " " + e.Code
	}
	if e.Title != "" {
		msg += ": " + e.Title
	}
	if e.Field != "" {
		msg += " (field " + e.Field + ")"
	}
	return msg
}

// ErrNotSent wraps failures that happened before a request left this process.
var ErrNotSent = errors.New("request was not sent")

// OutcomeUnknown reports whether, after CreateOrder returned err, the order may
// exist anyway. Look for the order before sending it again.
func OutcomeUnknown(err error) bool {
	if err == nil || errors.Is(err, ErrNotSent) {
		return false
	}
	var api *APIError
	if !errors.As(err, &api) {
		return true // timeout, network error or unreadable response
	}
	if api.Status >= 500 {
		return true
	}
	return api.Status == http.StatusUnprocessableEntity && strings.HasPrefix(api.Title, genericUpstream)
}

// Client talks to the Fusion API. It is safe for concurrent use.
type Client struct {
	baseURL string
	apiKey  string
	http    *http.Client
	backoff time.Duration

	// Limits apply per account. These stay a little below the documented
	// 1000, 240 and 300 requests per minute.
	all, marketData, createOrder *limiter
}

// Option configures a Client.
type Option func(*Client)

// WithBaseURL points the client at another server, for example a mock.
func WithBaseURL(u string) Option { return func(c *Client) { c.baseURL = strings.TrimRight(u, "/") } }

// WithBackoff sets the delay before the first retry of a read. Default: 1s.
func WithBackoff(d time.Duration) Option { return func(c *Client) { c.backoff = d } }

// New creates a client. Create keys on the Fusion tab of the Bitpanda web app.
func New(apiKey string, opts ...Option) *Client {
	c := &Client{
		baseURL: DefaultBaseURL,
		apiKey:  strings.TrimSpace(apiKey),
		backoff: time.Second,
		http: &http.Client{
			Timeout: 20 * time.Second,
			// The API doesn't redirect. Following one could hand the key to another host.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		all:         newLimiter(900, 20),
		marketData:  newLimiter(220, 10),
		createOrder: newLimiter(60, 5),
	}
	for _, o := range opts {
		o(c)
	}
	return c
}

// ServerTime returns the server's clock.
func (c *Client) ServerTime(ctx context.Context) (time.Time, error) {
	var out struct {
		EpochMs int64 `json:"epochMs"`
	}
	err := c.get(ctx, "/v1/time", nil, &out, c.marketData)
	return time.UnixMilli(out.EpochMs), err
}

// Pairs returns trading pairs with their limits, all of them if none are named.
func (c *Client) Pairs(ctx context.Context, pairs ...string) ([]Pair, error) {
	var out []Pair
	return out, c.get(ctx, "/v1/pairs", listQuery("pair", pairs), &out, c.marketData)
}

// Pair returns one trading pair.
func (c *Client) Pair(ctx context.Context, pair string) (Pair, error) {
	ps, err := c.Pairs(ctx, pair)
	if err != nil {
		return Pair{}, err
	}
	for _, p := range ps {
		if p.Pair == pair {
			return p, nil
		}
	}
	return Pair{}, fmt.Errorf("fusion: unknown pair %q", pair)
}

// Tickers returns mid prices and 24h statistics.
func (c *Client) Tickers(ctx context.Context, pairs ...string) ([]Ticker, error) {
	var out []Ticker
	return out, c.get(ctx, "/v1/tickers", listQuery("pair", pairs), &out, c.marketData)
}

// OrderBook returns up to depth levels (1-100) per side.
func (c *Client) OrderBook(ctx context.Context, pair string, depth int) (OrderBook, error) {
	var out OrderBook
	q := url.Values{"depth": {strconv.Itoa(depth)}}
	return out, c.get(ctx, "/v1/orderbook/"+url.PathEscape(pair), q, &out, c.marketData)
}

// MaxCandles is the most bars one Candles call can return.
const MaxCandles = 1440

// Candles returns up to limit bars counted back from to, oldest first. The
// newest bar can still be in progress. A zero to means now.
func (c *Client) Candles(ctx context.Context, pair, interval string, to time.Time, limit int) ([]Candle, error) {
	q := url.Values{"interval": {interval}, "limit": {strconv.Itoa(limit)}}
	if !to.IsZero() {
		q.Set("to", strconv.FormatInt(to.Unix(), 10))
	}
	var raw []apiCandle
	if err := c.get(ctx, "/v1/candles/"+url.PathEscape(pair), q, &raw, c.marketData); err != nil {
		return nil, err
	}
	out := make([]Candle, len(raw))
	for i, r := range raw {
		out[i] = Candle{r.Timestamp, float64(r.Open), float64(r.High), float64(r.Low), float64(r.Close), float64(r.Volume)}
	}
	return out, nil
}

// Account returns the 30-day volume and the current fee tier.
func (c *Client) Account(ctx context.Context) (Account, error) {
	var out Account
	return out, c.get(ctx, "/v1/account", nil, &out, nil)
}

// Balances returns all non-zero balances.
func (c *Client) Balances(ctx context.Context) ([]Balance, error) {
	var out []Balance
	return out, c.get(ctx, "/v1/account/balances", nil, &out, nil)
}

// ListFilter narrows Orders and Trades. Zero fields are ignored.
type ListFilter struct {
	Pair       string
	Status     string // orders only: "open", "closed" or a single status
	OrderID    string // trades only
	Start, End time.Time
	Limit      int
	Cursor     string
}

func (f ListFilter) query() url.Values {
	q := url.Values{}
	set := func(k, v string) {
		if v != "" {
			q.Set(k, v)
		}
	}
	set("pair", f.Pair)
	set("status", f.Status)
	set("orderId", f.OrderID)
	set("cursor", f.Cursor)
	if !f.Start.IsZero() {
		set("startTime", strconv.FormatInt(f.Start.Unix(), 10))
	}
	if !f.End.IsZero() {
		set("endTime", strconv.FormatInt(f.End.Unix(), 10))
	}
	if f.Limit > 0 {
		set("limit", strconv.Itoa(f.Limit))
	}
	return q
}

// Orders returns one page of orders, most recently updated first.
func (c *Client) Orders(ctx context.Context, f ListFilter) (Page[Order], error) {
	var out Page[Order]
	return out, c.get(ctx, "/v1/account/orders", f.query(), &out, nil)
}

// Trades returns one page of trades, newest first.
func (c *Client) Trades(ctx context.Context, f ListFilter) (Page[Trade], error) {
	var out Page[Trade]
	return out, c.get(ctx, "/v1/account/trades", f.query(), &out, nil)
}

// Order returns one order.
func (c *Client) Order(ctx context.Context, id string) (Order, error) {
	var out Order
	return out, c.get(ctx, "/v1/account/orders/"+url.PathEscape(id), nil, &out, nil)
}

// CreateOrder places an order WITH REAL MONEY. It is never retried. If it
// fails, check OutcomeUnknown before doing anything else.
func (c *Client) CreateOrder(ctx context.Context, r OrderRequest) (Order, error) {
	var out Order
	if err := wait(ctx, c.all, c.createOrder); err != nil {
		return out, err
	}
	return out, c.once(ctx, http.MethodPost, "/v1/account/orders", nil, r, &out)
}

// CancelOrder cancels an open order. The returned status can still be open: get
// the order until it is final.
func (c *Client) CancelOrder(ctx context.Context, id string) (Order, error) {
	var out Order
	if err := wait(ctx, c.all); err != nil {
		return out, err
	}
	return out, c.once(ctx, http.MethodDelete, "/v1/account/orders/"+url.PathEscape(id), nil, nil, &out)
}

func listQuery(key string, values []string) url.Values {
	if len(values) == 0 {
		return nil
	}
	return url.Values{key: {strings.Join(values, ",")}}
}

// get performs a read, retrying 429, 5xx and network errors with backoff.
func (c *Client) get(ctx context.Context, path string, q url.Values, out any, extra *limiter) error {
	delay := c.backoff
	for attempt := 1; ; attempt++ {
		if err := wait(ctx, c.all, extra); err != nil {
			return err
		}
		err := c.once(ctx, http.MethodGet, path, q, nil, out)
		if err == nil || attempt == maxAttempts || ctx.Err() != nil {
			return err
		}
		pause := delay + rand.N(delay/2+1)
		var api *APIError
		if errors.As(err, &api) {
			if api.Status != http.StatusTooManyRequests && api.Status < 500 {
				return err
			}
			pause = max(pause, api.retryAfter)
		}
		delay *= 2
		select {
		case <-time.After(pause):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (c *Client) once(ctx context.Context, method, path string, q url.Values, body, out any) error {
	u := c.baseURL + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("%w: %w", ErrNotSent, err)
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrNotSent, err)
	}
	if body != nil {
		// Without GetBody, net/http can never replay the request by itself.
		req.GetBody = nil
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("x-api-key", c.apiKey)

	res, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, maxResponseBytes))
	if err != nil {
		return err
	}
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return parseError(res, data)
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("fusion: cannot read response of %s %s: %w", method, path, err)
	}
	return nil
}

func parseError(res *http.Response, data []byte) error {
	e := &APIError{Status: res.StatusCode}
	if s, err := strconv.Atoi(res.Header.Get("Retry-After")); err == nil && s > 0 {
		e.retryAfter = time.Duration(min(s, 120)) * time.Second
	}
	var body struct {
		Errors []struct{ Code, Field, Title string } `json:"errors"`
	}
	if json.Unmarshal(data, &body) == nil && len(body.Errors) > 0 {
		e.Code, e.Field, e.Title = body.Errors[0].Code, body.Errors[0].Field, body.Errors[0].Title
	}
	return e
}

// limiter is a token bucket.
type limiter struct {
	mu     sync.Mutex
	every  time.Duration
	burst  float64
	tokens float64
	last   time.Time
}

func newLimiter(perMinute, burst int) *limiter {
	return &limiter{every: time.Minute / time.Duration(perMinute), burst: float64(burst), tokens: float64(burst), last: time.Now()}
}

func (l *limiter) reserve() time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	l.tokens = min(l.burst, l.tokens+float64(now.Sub(l.last))/float64(l.every))
	l.last = now
	l.tokens--
	if l.tokens >= 0 {
		return 0
	}
	return time.Duration(-l.tokens * float64(l.every))
}

func wait(ctx context.Context, limiters ...*limiter) error {
	var d time.Duration
	for _, l := range limiters {
		if l != nil {
			d = max(d, l.reserve())
		}
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("%w: %w", ErrNotSent, err)
	}
	if d == 0 {
		return nil
	}
	select {
	case <-time.After(d):
		return nil
	case <-ctx.Done():
		return fmt.Errorf("%w: %w", ErrNotSent, ctx.Err())
	}
}
