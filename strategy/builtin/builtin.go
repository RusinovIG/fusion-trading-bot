// Package builtin registers the example strategies. Import it for its side
// effects. They show how to use the API and are not recommendations.
package builtin

import (
	"errors"
	"fmt"

	"github.com/RusinovIG/fusion-trading-bot/strategy"
)

func init() {
	strategy.Register(strategy.Definition{
		Name:        "buy-and-hold",
		Description: "Buys once and never sells. The benchmark every other strategy has to beat.",
		New:         func(strategy.Params) (strategy.Strategy, error) { return buyAndHold{}, nil },
	})
	strategy.Register(strategy.Definition{
		Name:        "sma-cross",
		Description: "Trend following: invested while the fast moving average is above the slow one.",
		Params: []strategy.Param{
			{Name: "fast", Default: 20, Min: 1, Max: 500, Integer: true, Description: "Fast average, in candles"},
			{Name: "slow", Default: 50, Min: 2, Max: 1000, Integer: true, Description: "Slow average, in candles"},
		},
		New: func(p strategy.Params) (strategy.Strategy, error) {
			s := smaCross{p.Int("fast"), p.Int("slow")}
			if s.fast >= s.slow {
				return nil, errors.New("fast must be smaller than slow")
			}
			return s, nil
		},
	})
	strategy.Register(strategy.Definition{
		Name:        "rsi-reversion",
		Description: "Mean reversion: buys when RSI says oversold and sells once it has recovered.",
		Params: []strategy.Param{
			{Name: "period", Default: 14, Min: 2, Max: 100, Integer: true, Description: "RSI period, in candles"},
			{Name: "buy_below", Default: 30, Min: 1, Max: 99, Description: "Buy when RSI falls below this"},
			{Name: "sell_above", Default: 55, Min: 1, Max: 99, Description: "Sell when RSI rises above this"},
		},
		New: func(p strategy.Params) (strategy.Strategy, error) {
			s := rsiReversion{p.Int("period"), p["buy_below"], p["sell_above"]}
			if s.buy >= s.sell {
				return nil, errors.New("buy_below must be smaller than sell_above")
			}
			return s, nil
		},
	})
	strategy.Register(strategy.Definition{
		Name:        "breakout",
		Description: "Donchian channel: buys a new high and sells a new low.",
		Params: []strategy.Param{
			{Name: "entry", Default: 20, Min: 2, Max: 500, Integer: true, Description: "Buy above the high of this many candles"},
			{Name: "exit", Default: 10, Min: 2, Max: 500, Integer: true, Description: "Sell below the low of this many candles"},
		},
		New: func(p strategy.Params) (strategy.Strategy, error) {
			return breakout{p.Int("entry"), p.Int("exit")}, nil
		},
	})
	strategy.Register(strategy.Definition{
		Name:        "dca",
		Description: "Dollar cost averaging: spends a fixed share of the starting cash at regular intervals.",
		Params: []strategy.Param{
			{Name: "every", Default: 7, Min: 1, Max: 10000, Integer: true, Description: "Buy every this many candles"},
			{Name: "percent", Default: 2, Min: 0.1, Max: 100, Description: "Percent of the starting cash per buy"},
		},
		New: func(p strategy.Params) (strategy.Strategy, error) {
			return &dca{every: int64(p.Int("every")), percent: p["percent"]}, nil
		},
	})
}

type buyAndHold struct{}

func (buyAndHold) Warmup() int { return 1 }
func (buyAndHold) OnCandle(c *strategy.Context) {
	if !c.Position.Open() {
		c.Target(1, "buy and hold")
	}
}

type smaCross struct{ fast, slow int }

func (s smaCross) Warmup() int { return s.slow }
func (s smaCross) OnCandle(c *strategy.Context) {
	fast, slow := strategy.SMA(c.Candles, s.fast), strategy.SMA(c.Candles, s.slow)
	switch {
	case fast > slow && !c.Position.Open():
		c.Target(1, fmt.Sprintf("SMA %d above SMA %d", s.fast, s.slow))
	case fast < slow && c.Position.Open():
		c.Target(0, fmt.Sprintf("SMA %d below SMA %d", s.fast, s.slow))
	}
}

type rsiReversion struct {
	period    int
	buy, sell float64
}

func (s rsiReversion) Warmup() int { return strategy.RSIWarmup(s.period) }
func (s rsiReversion) OnCandle(c *strategy.Context) {
	rsi := strategy.RSI(c.Candles, s.period)
	switch {
	case rsi < s.buy && !c.Position.Open():
		c.Target(1, fmt.Sprintf("RSI %.0f is oversold", rsi))
	case rsi > s.sell && c.Position.Open():
		c.Target(0, fmt.Sprintf("RSI %.0f has recovered", rsi))
	}
}

type breakout struct{ entry, exit int }

func (s breakout) Warmup() int { return max(s.entry, s.exit) + 1 }
func (s breakout) OnCandle(c *strategy.Context) {
	before, last := c.Candles[:len(c.Candles)-1], c.Last()
	switch {
	case !c.Position.Open() && last.Close > strategy.Highest(before, s.entry):
		c.Target(1, fmt.Sprintf("new %d-candle high", s.entry))
	case c.Position.Open() && last.Close < strategy.Lowest(before, s.exit):
		c.Target(0, fmt.Sprintf("new %d-candle low", s.exit))
	}
}

// dca derives its schedule from candle times rather than counting calls, so it
// keeps its rhythm when a session is restarted.
type dca struct {
	every   int64
	percent float64
	budget  float64
}

func (s *dca) Warmup() int { return 2 }
func (s *dca) OnCandle(c *strategy.Context) {
	n := len(c.Candles)
	step := c.Candles[n-1].Time - c.Candles[n-2].Time
	if s.budget == 0 {
		s.budget = c.Cash + c.Position.Quantity*c.Position.AvgPrice // what it started with
	}
	if c.Last().Time/step%s.every == 0 {
		c.Buy(s.budget*s.percent/100, "scheduled buy")
	}
}
