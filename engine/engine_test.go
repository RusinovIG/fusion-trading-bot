package engine_test

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/RusinovIG/fusion-trading-bot/engine"
	"github.com/RusinovIG/fusion-trading-bot/market"
	"github.com/RusinovIG/fusion-trading-bot/strategy"
	_ "github.com/RusinovIG/fusion-trading-bot/strategy/builtin"
)

func candles(prices ...float64) []market.Candle {
	out := make([]market.Candle, len(prices))
	for i, p := range prices {
		out[i] = market.Candle{Time: int64(i) * 86400, Open: p, High: p, Low: p, Close: p}
	}
	return out
}

func near(t *testing.T, what string, got, want, tol float64) {
	t.Helper()
	if math.Abs(got-want) > tol {
		t.Errorf("%s: got %v, want %v", what, got, want)
	}
}

type script struct {
	warmup int
	f      func(*strategy.Context)
}

func (s script) Warmup() int                  { return s.warmup }
func (s script) OnCandle(c *strategy.Context) { s.f(c) }

func run(t *testing.T, s strategy.Strategy, cs []market.Candle, fee, slip float64) engine.Result {
	t.Helper()
	r, err := engine.Backtest(context.Background(), nil, cs, "1d", market.DefaultMeta("BTC-EUR"),
		[]engine.Instance{{Spec: engine.Spec{Label: "x"}, Impl: s}}, 1000, fee, slip)
	if err != nil {
		t.Fatal(err)
	}
	return r.Strategies[0]
}

func TestFillsAtNextOpenWithCosts(t *testing.T) {
	cs := candles(100, 100, 100, 100)
	cs[1].Open, cs[1].High = 110, 110 // decided on candle 0, so this is the price paid
	s := script{1, func(c *strategy.Context) {
		switch len(c.Candles) {
		case 1:
			c.Buy(500, "in")
		case 3:
			c.Target(0, "out")
		}
	}}
	r := run(t, s, cs, 0.01, 0.1)
	if len(r.Trades) != 2 {
		t.Fatalf("trades: %+v", r.Trades)
	}
	buy, sell := r.Trades[0], r.Trades[1]
	near(t, "buy price", buy.Price, 121, 1e-3)
	near(t, "buy fee", buy.Fee, 5, 1e-9)
	near(t, "sell price", sell.Price, 90, 1e-2)
	proceeds := 500.0 / 121 * 90
	near(t, "profit", sell.PnL, proceeds*0.99-505, 0.02)
	near(t, "final equity", r.Metrics.FinalEquity, 1000+sell.PnL, 1e-6)
}

func TestNoLookahead(t *testing.T) {
	cs := candles(1, 2, 3, 4, 5, 6)
	n := 2
	run(t, script{2, func(c *strategy.Context) {
		if len(c.Candles) != n || c.Last().Close != float64(n) || cap(c.Candles) != n {
			t.Errorf("call %d saw %d candles, capacity %d", n, len(c.Candles), cap(c.Candles))
		}
		n++
	}}, cs, 0, 0)
	if n != 7 {
		t.Errorf("strategy was called %d times", n-2)
	}
}

func TestNeverSpendsMoreThanItHas(t *testing.T) {
	cs, err := market.Synthetic(7, time.Unix(0, 0), "1h", 100, []market.Regime{{Bars: 3000, Vol: 0.03}})
	if err != nil {
		t.Fatal(err)
	}
	i := 0
	r := run(t, script{1, func(c *strategy.Context) {
		if c.Cash < 0 || c.Position.Quantity < 0 {
			t.Fatalf("overdrawn: %+v", c)
		}
		i++
		c.Target(float64(i%4)/3, "")
	}}, cs, 0.0025, 0.001)
	if len(r.Trades) < 1000 {
		t.Errorf("only %d trades", len(r.Trades))
	}
	for _, tr := range r.Trades {
		if tr.Amount < 9.9 {
			t.Fatalf("trade below the minimum: %+v", tr)
		}
	}
}

func TestMetrics(t *testing.T) {
	m := engine.Measure(100, []float64{120, 90, 99, 110}, 2, []engine.Trade{
		{Side: "Buy", Fee: 1}, {Side: "Sell", PnL: 30, Fee: 1}, {Side: "Sell", PnL: -10, Fee: 1},
	}, 24*time.Hour)
	near(t, "return", m.Return, 0.10, 1e-9)
	near(t, "drawdown", m.MaxDrawdown, -0.25, 1e-9)
	near(t, "exposure", m.Exposure, 0.5, 1e-9)
	near(t, "win rate", *m.WinRate, 0.5, 1e-9)
	near(t, "profit factor", *m.ProfitFactor, 3, 1e-9)
	near(t, "fees", m.Fees, 3, 1e-9)
	if m.CAGR != nil || m.Sharpe != nil {
		t.Error("four days are not enough for CAGR and Sharpe")
	}
}

func TestLongRunsAreGrouped(t *testing.T) {
	cs, _ := market.Synthetic(1, time.Unix(0, 0), "1m", 100, []market.Regime{{Bars: 10000, Vol: 0.01}})
	inst, err := engine.BuildAll([]engine.Spec{{Strategy: "buy-and-hold"}, {Strategy: "sma-cross"}, {Strategy: "rsi-reversion"}, {Strategy: "breakout"}, {Strategy: "dca"}})
	if err != nil {
		t.Fatal(err)
	}
	r, err := engine.Backtest(context.Background(), nil, cs, "1m", market.DefaultMeta("BTC-EUR"), inst, 1000, 0.001, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Bars) > 3000 || r.BarCount != 10000-141 { // RSI needs 141 candles
		t.Errorf("%d bars from %d", len(r.Bars), r.BarCount)
	}
	for _, s := range r.Strategies {
		worst := 0.0
		for _, d := range s.Drawdown {
			worst = min(worst, d)
		}
		if len(s.Equity) != len(r.Bars) || len(s.Drawdown) != len(r.Bars) {
			t.Fatalf("%s: series don't line up", s.Label)
		}
		near(t, s.Label+" drawdown", worst, s.Metrics.MaxDrawdown, 1e-6)
		near(t, s.Label+" equity", s.Equity[len(s.Equity)-1], s.Metrics.FinalEquity, 1e-3)
	}
}

func TestSizeRespectsLimits(t *testing.T) {
	m := market.DefaultMeta("BTC-EUR")
	m.MaxOrderAmount = decimal.NewFromInt(300)
	a := engine.NewAccount(decimal.NewFromInt(1000))
	if o := a.Size(strategy.Signal{Kind: strategy.Target, Value: 1}, 100, m, decimal.Zero); o == nil || !o.Amount.Equal(decimal.NewFromInt(300)) {
		t.Errorf("maximum ignored: %+v", o)
	}
	if o := a.Size(strategy.Signal{Kind: strategy.BuyQuote, Value: 9}, 100, m, decimal.Zero); o != nil {
		t.Errorf("minimum ignored: %+v", o)
	}
	if o := a.Size(strategy.Signal{Kind: strategy.SellBase, Value: 5}, 100, m, decimal.Zero); o != nil {
		t.Errorf("sold what it doesn't have: %+v", o)
	}
}

func TestBuildAllRejects(t *testing.T) {
	bad := [][]engine.Spec{
		nil,
		{{Strategy: "nope"}},
		{{Strategy: "sma-cross", Params: strategy.Params{"fats": 1}}},
		{{Strategy: "sma-cross", Params: strategy.Params{"fast": 60}}},
		{{Strategy: "sma-cross", Params: strategy.Params{"fast": 1.5}}},
		{{Strategy: "dca"}, {Strategy: "dca"}},
	}
	for _, specs := range bad {
		if _, err := engine.BuildAll(specs); err == nil {
			t.Errorf("accepted %+v", specs)
		}
	}
}
