package session

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/RusinovIG/fusion-trading-bot/engine"
	"github.com/RusinovIG/fusion-trading-bot/fusion"
	"github.com/RusinovIG/fusion-trading-bot/market"
	_ "github.com/RusinovIG/fusion-trading-bot/strategy/builtin"
)

func d(s string) decimal.Decimal { return decimal.RequireFromString(s) }

// exchange is a mock with one minute candles and a flat price.
type exchange struct {
	now     time.Time
	price   float64
	orders  []fusion.Order
	created int
	bal     map[string]string
	fillPct string

	late      map[int64]bool // candles the API doesn't return yet
	createErr error          // returned by CreateOrder
	placeIt   bool           // the order exists in spite of createErr
}

func newExchange() *exchange {
	// Tests move the clock forward by up to ten minutes.
	return &exchange{now: time.Now().Add(-10 * time.Minute).Truncate(time.Minute).Add(5 * time.Second), price: 100, fillPct: "1",
		bal: map[string]string{"EUR": "10000", "BTC": "10"}}
}

func (e *exchange) Candles(_ context.Context, _, _ string, to time.Time, limit int) ([]market.Candle, error) {
	if to.IsZero() || to.After(e.now) {
		to = e.now
	}
	var out []market.Candle
	for t := to.Truncate(time.Minute).Unix(); len(out) < min(limit, 300); t -= 60 {
		if !e.late[t] {
			out = append([]market.Candle{{Time: t, Open: e.price, High: e.price, Low: e.price, Close: e.price, Volume: 1}}, out...)
		}
	}
	return out, nil
}
func (e *exchange) ServerTime(context.Context) (time.Time, error) { return time.Now(), nil }
func (e *exchange) Pair(context.Context, string) (fusion.Pair, error) {
	p := market.DefaultMeta("BTC-EUR").Pair
	p.BaseAsset, p.QuoteAsset = "BTC", "EUR"
	return p, nil
}
func (e *exchange) Account(context.Context) (fusion.Account, error) {
	return fusion.Account{CurrentTier: fusion.FeeTier{Fee: d("0.01")}}, nil
}
func (e *exchange) OrderBook(context.Context, string, int) (fusion.OrderBook, error) {
	l := []fusion.Level{{Price: decimal.NewFromFloat(e.price), Quantity: d("1000")}}
	return fusion.OrderBook{Bids: l, Asks: l}, nil
}
func (e *exchange) Balances(context.Context) (out []fusion.Balance, _ error) {
	for k, v := range e.bal {
		out = append(out, fusion.Balance{Symbol: k, Available: d(v)})
	}
	return out, nil
}
func (e *exchange) Orders(_ context.Context, f fusion.ListFilter) (p fusion.Page[fusion.Order], _ error) {
	if f.Status != "open" {
		p.Data = e.orders
	}
	return p, nil
}
func (e *exchange) Order(_ context.Context, id string) (fusion.Order, error) {
	for _, o := range e.orders {
		if o.ID == id {
			o.Status = fusion.StatusFilled
			return o, nil
		}
	}
	return fusion.Order{}, errors.New("not found")
}
func (e *exchange) CreateOrder(_ context.Context, r fusion.OrderRequest) (fusion.Order, error) {
	e.created++
	price := decimal.NewFromFloat(e.price)
	o := fusion.Order{ID: string(rune('a' + e.created)), Side: r.Side, Type: r.Type, Status: fusion.StatusNew, CreatedAt: time.Now()}
	if r.Side == fusion.Buy {
		o.PricedIn, o.Amount, o.Quantity = "EUR", r.Amount, r.Amount.Div(price)
	} else {
		o.PricedIn, o.Quantity, o.Amount = "BTC", r.Quantity, r.Quantity.Mul(price)
	}
	o.FilledQuantity, o.FilledAmount = o.Quantity.Mul(d(e.fillPct)), o.Amount.Mul(d(e.fillPct))
	o.Fee = &fusion.OrderFee{Amount: o.FilledAmount.Mul(d("0.01")), Currency: "EUR"}
	if e.createErr == nil || e.placeIt {
		e.orders = append(e.orders, o)
	}
	return o, e.createErr
}

func config(live bool) Config {
	c := Config{Name: "Test", Pair: "BTC-EUR", Interval: "1m", Poll: 5 * time.Second, Cash: 1000,
		Strategies: []Entry{{Spec: engine.Spec{Strategy: "buy-and-hold"}}}}
	if live {
		c.Strategies[0].Mode = "live"
		c.Live = LiveLimits{MaxOrder: 5000, MaxLoss: 0.2, MaxSlippage: 0.01}
	}
	return c
}

type env struct {
	t   *testing.T
	ex  *exchange
	dir string
	cfg Config
}

func (e env) open() *Session {
	e.t.Helper()
	s, err := New(e.cfg, e.ex, e.ex, e.dir+"/state", engine.Reports{Dir: e.dir + "/runs"}, slog.New(slog.DiscardHandler))
	if err != nil {
		e.t.Fatal(err)
	}
	s.clock = func() time.Time { return e.ex.now }
	if s.live != nil {
		s.live.step, s.live.wait = time.Millisecond, 20*time.Millisecond
	}
	return s
}

func (e env) started() *Session {
	e.t.Helper()
	s := e.open()
	if err := s.start(context.Background()); err != nil {
		e.t.Fatal(err)
	}
	return s
}

// next moves to the following minute and lets the session see its close.
func (e env) next(s *Session) *member {
	e.t.Helper()
	e.ex.now = e.ex.now.Add(time.Minute)
	if err := s.tick(context.Background(), e.ex.now); err != nil {
		e.t.Fatal(err)
	}
	return s.st.Strategies[0]
}

func newEnv(t *testing.T, live bool) env { return env{t, newExchange(), t.TempDir(), config(live)} }

func TestPaperNeverCreatesOrders(t *testing.T) {
	e := newEnv(t, false)
	s := e.started()
	m := e.next(s)
	if len(m.Account.Trades) != 1 || e.ex.created != 0 {
		t.Fatalf("%d trades, %d real orders", len(m.Account.Trades), e.ex.created)
	}
	if m = e.next(s); len(m.Account.Trades) != 1 || len(m.Equity) != 2 {
		t.Fatalf("%d trades, %d equity points", len(m.Account.Trades), len(m.Equity))
	}
	if err := s.publish(true); err != nil {
		t.Fatal(err)
	}
	r, err := s.reports.Load("session-test")
	if err != nil || r.Lead != contextBars || len(r.Strategies[0].Equity) != 3 { // two closed, one forming
		t.Fatalf("%v, %+v", err, r)
	}

	// Continue after a restart, with candles missed in between.
	e.ex.now = e.ex.now.Add(-3 * time.Minute)
	s = e.started()
	if got := s.st.Strategies[0]; len(got.Account.Trades) != 1 || !got.Account.Quantity.IsPositive() {
		t.Fatal("state was not restored")
	}
	e.cfg.Strategies[0].Cash = 5
	if err := e.open().start(context.Background()); err == nil {
		t.Fatal("accepted a changed setup under the same name")
	}
}

func TestLiveBooksWhatWasExecuted(t *testing.T) {
	e := newEnv(t, true)
	e.ex.fillPct = "0.5"
	m := e.next(e.started())
	if e.ex.created != 1 || len(m.Account.Trades) != 1 || m.Pending != nil {
		t.Fatalf("%d orders, %+v", e.ex.created, m)
	}
	spent := d("1000").Sub(m.Account.Cash)
	if want := e.ex.orders[0].FilledAmount.Mul(d("1.01")); !spent.Equal(want) {
		t.Errorf("spent %s, want %s", spent, want)
	}
}

func TestTimeoutFindsTheOrder(t *testing.T) {
	e := newEnv(t, true)
	e.ex.createErr, e.ex.placeIt = errors.New("timeout"), true
	m := e.next(e.started())
	if m.Halted || len(m.Account.Trades) != 1 || e.ex.created != 1 {
		t.Fatalf("%d orders sent, %+v", e.ex.created, m)
	}
}

func TestUnknownOutcomeStopsTradingUntilSettled(t *testing.T) {
	e := newEnv(t, true)
	e.ex.createErr = errors.New("timeout")
	s := e.started()
	m := e.next(s)
	if !m.Halted || m.Pending == nil {
		t.Fatalf("still trading: %+v", m)
	}
	e.next(s)
	if e.ex.created != 1 {
		t.Fatalf("sent %d orders", e.ex.created)
	}

	// The order shows up after all: a restart must book it, not repeat it.
	e.ex.orders = []fusion.Order{{ID: "late", Side: "Buy", Type: "Market", Status: "filled", PricedIn: "EUR",
		Amount: m.Pending.Order.Amount, FilledAmount: m.Pending.Order.Amount, FilledQuantity: d("9.88"),
		Fee: &fusion.OrderFee{Amount: d("9.88"), Currency: "EUR"}, CreatedAt: time.Now()}}
	e.ex.createErr = nil
	s = e.started()
	m = s.st.Strategies[0]
	if m.Halted || m.Pending != nil || len(m.Account.Trades) != 1 || m.Account.Trades[0].OrderID != "late" {
		t.Fatalf("not settled: %+v", m)
	}
	e.next(s)
	if e.ex.created != 1 {
		t.Fatalf("sent %d orders", e.ex.created)
	}
}

func TestRejectedOrderIsNotPending(t *testing.T) {
	e := newEnv(t, true)
	e.ex.createErr = &fusion.APIError{Status: 422, Title: "Insufficient balance"}
	m := e.next(e.started())
	if m.Halted || m.Pending != nil || !strings.Contains(m.Status, "Insufficient") {
		t.Fatalf("%+v", m)
	}
}

func TestMaximumLossSellsAndStops(t *testing.T) {
	e := newEnv(t, true)
	s := e.started()
	e.next(s)
	e.ex.price, e.ex.fillPct = 70, "0.5" // sells only half at first
	m := e.next(s)
	if m.Halted || !m.Stopping {
		t.Fatalf("should still be selling: %+v", m)
	}
	e.ex.price, e.ex.fillPct = 100, "1" // a recovery must not restart it
	if m = e.next(s); !m.Halted || m.Account.Quantity.GreaterThan(d("0.0001")) {
		t.Fatalf("should have sold and stopped: %+v", m)
	}
	n := e.ex.created
	if e.next(s); e.ex.created != n {
		t.Fatal("traded after being stopped")
	}
}

func TestSlippageLimit(t *testing.T) {
	e := newEnv(t, true)
	s := e.started()
	_, err := s.live.execute(context.Background(), &Pending{Order: engine.Order{Side: "Buy", Amount: d("100")}}, 90, s.save)
	if !errors.Is(err, errSkipped) || e.ex.created != 0 {
		t.Fatalf("%v, %d orders", err, e.ex.created)
	}
}

func TestLiveChecks(t *testing.T) {
	e := newEnv(t, true)
	e.ex.bal["EUR"] = "999"
	if err := e.open().start(context.Background()); err == nil {
		t.Error("started without enough balance")
	}
	c := config(true)
	c.Live.MaxLoss = 0
	if c.Validate() == nil {
		t.Error("accepted live trading without a loss limit")
	}
	c = config(true)
	c.Strategies = append(c.Strategies, Entry{Spec: engine.Spec{Strategy: "dca"}, Mode: "live"})
	if c.Validate() == nil {
		t.Error("accepted two live strategies")
	}
}

func TestLateCandles(t *testing.T) {
	check := func(t *testing.T, s *Session, bars int) {
		t.Helper()
		m := s.st.Strategies[0]
		if len(s.st.Bars) != bars || len(m.Equity) != bars || m.Held != bars-1 { // bought at the first close
			t.Fatalf("%d candles, %d equity points, held for %d, want %d", len(s.st.Bars), len(m.Equity), m.Held, bars)
		}
		all := append(slices.Clone(s.st.Lead), s.st.Bars...)
		for _, cs := range [][]market.Candle{all, s.history} {
			for i := 1; i < len(cs); i++ {
				if cs[i].Time-cs[i-1].Time != 60 {
					t.Fatalf("hole before candle %d of %d", i, len(cs))
				}
			}
		}
		for i, e := range m.Equity[1:] {
			if math.Abs(e-m.Equity[1]) > 1e-6 {
				t.Fatalf("equity %d is %v, want %v", i+1, e, m.Equity[1])
			}
		}
	}
	closing := func(ex *exchange) int64 { return ex.now.Truncate(time.Minute).Unix() } // closes next

	t.Run("waits for them", func(t *testing.T) {
		e := newEnv(t, false)
		s := e.started()
		e.next(s)
		e.next(s)
		e.ex.late = map[int64]bool{closing(e.ex): true}
		e.next(s) // nothing new yet
		e.next(s) // a newer one is there, the one before is not
		if n := len(s.st.Bars); n != 2 {
			t.Fatalf("went on with a hole: %d candles", n)
		}
		e.ex.late = nil
		e.next(s)
		check(t, s, 5)
	})
	for _, restart := range []bool{false, true} {
		t.Run(fmt.Sprintf("fills them in later, restart %v", restart), func(t *testing.T) {
			e := newEnv(t, false)
			s := e.started()
			e.next(s)
			e.next(s)
			e.ex.late = map[int64]bool{closing(e.ex): true}
			for range 5 {
				e.next(s)
			}
			if n := len(s.st.Bars); n < 4 {
				t.Fatalf("still waiting after 5 minutes: %d candles", n)
			}
			e.ex.late = nil
			if restart {
				s = e.started()
			} else {
				e.next(s)
			}
			check(t, s, len(s.st.Bars))
		})
	}
}

func TestLock(t *testing.T) {
	e := newEnv(t, false)
	unlock, err := e.open().lock()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.open().lock(); err == nil {
		t.Fatal("started twice")
	}
	unlock()
}

func TestBookPriceWalksLevels(t *testing.T) {
	b := fusion.OrderBook{
		Asks: []fusion.Level{{Price: d("100"), Quantity: d("1")}, {Price: d("200"), Quantity: d("1")}},
		Bids: []fusion.Level{{Price: d("90"), Quantity: d("1")}, {Price: d("80"), Quantity: d("1")}},
	}
	buy, err := bookPrice(b, engine.Order{Side: "Buy", Amount: d("300")})
	if err != nil || !buy.Equal(d("150")) {
		t.Errorf("buy at %s, %v", buy, err)
	}
	sell, err := bookPrice(b, engine.Order{Side: "Sell", Quantity: d("2")})
	if err != nil || !sell.Equal(d("85")) {
		t.Errorf("sell at %s, %v", sell, err)
	}
	if _, err := bookPrice(b, engine.Order{Side: "Sell", Quantity: d("3")}); err == nil {
		t.Error("a thin book should be an error")
	}
}
