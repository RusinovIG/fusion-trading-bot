# Fusion trading bot

Write a trading strategy once, test it on historical candles, compare it with others, then run it on live prices: on paper or with real orders on [Bitpanda Fusion](https://docs.fusion.bitpanda.com/).

![The dashboard comparing five strategies on synthetic data](docs/dashboard.jpg)

It is a single Go program with a local dashboard, meant as a base for your own bot.

> **This is not financial advice, and it comes without any warranty.** The included strategies are examples. Good backtest results say little about the future. Fusion has no sandbox: live mode trades with real money. This is an independent project, not a Bitpanda product.

## Try it

You need Go 1.24 or newer. No API key is needed for the demo:

```bash
go build -o fusionbot ./cmd/fusionbot
./fusionbot demo
```

Open http://127.0.0.1:8080. The demo generates three synthetic markets (long trends, sideways, rise and crash) and compares the example strategies on them.

## Use real prices

1. Create an API key on the **Fusion** tab at https://app.bitpanda.com/my-account/apikey. The **Read** scope is enough.
2. Put it in the environment. This way it doesn't end up in your shell history:

   ```bash
   read -rs FUSION_API_KEY && export FUSION_API_KEY
   ```

3. Download candles and run the comparison in [configs/baseline.yaml](configs/baseline.yaml):

   ```bash
   ./fusionbot fetch --pair BTC-EUR,ETH-EUR,SOL-EUR --interval 1d --since 2022-01-01
   ./fusionbot backtest --config configs/baseline.yaml
   ./fusionbot serve
   ```

Running `fetch` again only downloads what is missing. You can also start backtests from the dashboard with **New backtest**.

## Compare strategies on live prices

Open the dashboard and choose **New session**. It saves a config and shows the command that starts the session in a terminal. Or start from an example:

```bash
./fusionbot session --config configs/paper.yaml
```

This runs several strategies side by side on new candles as they close. Each has its own cash, and fills are simulated from the live order book. The dashboard updates while it runs.

Stop a session with Ctrl+C or by closing its terminal. To continue it, run the same command again: a stopped session shows it in the dashboard. If the session was cut off, for example by a power failure, the dashboard also shows how to remove the lock file that stays behind. Everything is saved in `state/`, so it keeps its cash, positions and trades. Candles it missed are added to the results, but the strategies don't trade on them. If you change the strategies, pair, interval or cash, give the session a new name.

One strategy per session can trade with real money while the others run on paper next to it. Read [docs/live-trading.md](docs/live-trading.md) first.

## Read the dashboard

The list on the left has your sessions and backtests.

- A backtest on one dataset opens its charts. One on several datasets opens a **Summary**, with a tab for each dataset. Look at the summary first: a strategy that shines on one dataset and fails on the rest is probably fitted to it.
- The charts start with all strategies: their trades on the price, their return and their drawdown. Select a strategy on the right to focus on it. That shows only its trades, when it was invested and its details. **All strategies** goes back.
- The list on the right is also the legend of the charts. Its values follow the crosshair, and its checkboxes hide lines. The tables below have the results of the full period and every trade.
- **vs market** is the return minus the price change over the same period, in percentage points.
- **Max drawdown** is the worst fall from a previous peak.
- Drag the charts to move them. Zoom with the buttons, a pinch, or ⌘ or Ctrl while scrolling. Double-click to see everything. Click a trade to find it on the chart.
- With the keyboard: arrow keys read values, `+` and `-` zoom, `Escape` resets.

The dashboard has no login. It only listens on your own computer, never sees API keys and can't trade.

## Write your own strategy

A strategy is a small Go type:

```go
type dipBuyer struct{ days int }

func (s dipBuyer) Warmup() int { return s.days }

func (s dipBuyer) OnCandle(c *strategy.Context) {
	average := strategy.SMA(c.Candles, s.days)
	if c.Last().Close < average*0.95 && !c.Position.Open() {
		c.Target(1, "5% below average") // invest everything
	} else if c.Last().Close > average && c.Position.Open() {
		c.Target(0, "back at average") // sell everything
	}
}
```

[docs/strategies.md](docs/strategies.md) explains how to register it and what else it can do.

## Project layout

| Folder | What it does |
|---|---|
| [fusion/](fusion/) | API client. Has no dependency on the rest, so you can use it alone |
| [market/](market/) | Candles: download, store as CSV, generate synthetic data |
| [strategy/](strategy/) | Strategy interface, registry, indicators. Examples are in [strategy/builtin/](strategy/builtin/) |
| [engine/](engine/) | Order sizing, each strategy's books, backtests, metrics, reports |
| [session/](session/) | Paper and live trading |
| [web/](web/) | Dashboard, plain JavaScript without a build step |
| [cmd/fusionbot/](cmd/fusionbot/) | Command line |

[docs/architecture.md](docs/architecture.md) explains how the parts fit together and why.

Your data stays in `data/` (candles), `runs/` (results) and `state/` (sessions). None of them is committed.

## Limits

- Strategies can hold the base asset or cash. No short selling and no leverage.
- Orders are market orders. Limit and stop orders are supported by the API client but not by the strategy engine yet.
- One pair per session.
- Fusion has no streaming API, so prices are polled. Candles of 1 minute are the shortest.

## Develop

```bash
go vet ./... && go test ./...
```

Tests use a mock exchange and never contact the real API.
