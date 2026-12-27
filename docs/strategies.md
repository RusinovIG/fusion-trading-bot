# Writing a strategy

A strategy is called once after every closed candle. It looks at the market and either asks for a trade or does nothing. It doesn't know whether it runs in a backtest, on paper or live, so the same code is used for all three.

## 1. Write it

Add a file to [strategy/builtin/](../strategy/builtin/), for example `dip.go`:

```go
package builtin

import "github.com/RusinovIG/fusion-trading-bot/strategy"

func init() {
	strategy.Register(strategy.Definition{
		Name:        "dip-buyer",
		Description: "Buys when the price is well below its average and sells when it is back.",
		Params: []strategy.Param{
			{Name: "period", Default: 30, Min: 2, Max: 500, Integer: true, Description: "Average, in candles"},
			{Name: "dip", Default: 5, Min: 0.1, Max: 90, Description: "Buy this many percent below the average"},
		},
		New: func(p strategy.Params) (strategy.Strategy, error) {
			return dipBuyer{p.Int("period"), p["dip"] / 100}, nil
		},
	})
}

type dipBuyer struct {
	period int
	dip    float64
}

func (s dipBuyer) Warmup() int { return s.period }

func (s dipBuyer) OnCandle(c *strategy.Context) {
	average, price := strategy.SMA(c.Candles, s.period), c.Last().Close
	switch {
	case !c.Position.Open() && price < average*(1-s.dip):
		c.Target(1, "price is below its average")
	case c.Position.Open() && price > average:
		c.Target(0, "price is back at its average")
	}
}
```

If you prefer your own package, import it in [cmd/fusionbot/main.go](../cmd/fusionbot/main.go) the way `strategy/builtin` is imported.

## 2. Test it

Rebuild. The strategy is now in `fusionbot strategies` and in the dashboard's **New backtest** form, with an input for each parameter. In a config file:

```yaml
strategies:
  - strategy: buy-and-hold       # always include the benchmark
  - strategy: dip-buyer
  - strategy: dip-buyer
    label: Deep dips
    params: {dip: 15}
```

## What a strategy can see

| | |
|---|---|
| `c.Candles` | All closed candles, oldest first |
| `c.Last()` | The candle that just closed |
| `c.Position` | `Quantity` and `AvgPrice` (with fees); `Open()` is true if something is held |
| `c.Cash` | Unspent quote asset, such as EUR |
| `c.Equity` | Cash plus the position at the last close |

## What it can ask for

| | |
|---|---|
| `c.Target(0.5, reason)` | Hold this fraction of equity in the asset. Changes under 2% of equity are ignored |
| `c.Buy(100, reason)` | Spend 100 of the quote asset |
| `c.Sell(0.01, reason)` | Sell 0.01 of the base asset |

If you call several, the last one counts. The engine rounds orders to the pair's limits, never spends more than the strategy has and drops orders below the pair's minimum. The reason shows up in the dashboard.

## Indicators

`SMA`, `RSI`, `Highest` and `Lowest` are in [strategy/indicators.go](../strategy/indicators.go). When you add one, read a fixed number of candles from the end. An indicator that depends on the whole history gives different values in a backtest and in a session that just started.

## Rules that keep results honest

- **Decide from `Context` only.** Don't use `time.Now`, files or the network. Use `c.Last().Time` as the clock.
- **Avoid fields that change.** A restarted session creates the strategy again and such state is lost. Usually `c.Position` tells you what you need.
- **Compare with buy-and-hold and on several datasets.** If you tune parameters until one chart looks great, you have described the past.
- **Keep back data for a final check.** Tune with `to: 2024-12-31`, then test once with `from: 2025-01-01`.
- **Watch the fees.** Many trades on short candles rarely earn their cost.
