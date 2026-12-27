# Architecture

```
 historical candles ─┐                      ┌─ backtest: next open ± slippage
                     ├─► strategy ─► order ─┼─ paper: live order book
 live candles ───────┘    signal     sizing └─ live: Fusion API
                                                      │
                 dashboard ◄── report ◄── books ◄─ fill
```

Everything between the candles and the fill is shared by all three modes. That is what makes a backtest comparable with a paper or live run.

## Decisions

**Strategies return what they want, not API calls.** The engine turns signals into orders, so sizing, rounding and limits are written and tested once.

**Every strategy has its own books.** `engine.Account` tracks cash, position and trades per strategy. Several can share one Fusion account because each only uses what is in its own books.

**No looking ahead.** A strategy only gets closed candles, as a slice that ends at the current one. Its order fills at the next candle's open.

**Same start for all.** In a backtest, all strategies start at the first candle for which every one has its warmup.

**Decimals for money, floats for signals.** Orders, cash and fees use `decimal.Decimal` and are sent as strings. Candles, indicators and metrics are `float64`.

**Reports are files.** A backtest or session writes one JSON file to `runs/`, and the dashboard only reads those. Sessions and the dashboard can therefore run as separate processes. Runs with more than 3,000 candles are grouped into wider ones for display; metrics always use all of them.

**Few dependencies.** One module for decimals and one for YAML. The dashboard is plain JavaScript and is embedded in the binary.

## How the API shapes the code

| Fusion API | What the bot does |
|---|---|
| No client order ID or idempotency key | Order creation is never retried. An order is saved to disk before it is sent. After a timeout, a 5xx or a generic upstream error it is searched for; if it can't be found, the strategy stops |
| One order in flight per pair is advised | At most one live strategy per session, and one pair |
| Limits per minute: 1,000 requests, 240 for market data, 300 for orders | The client stays below them. A session with the default 15s polling uses about 4 requests a minute |
| 1,440 candles per request, and `from` is ignored if `limit` is set | Downloads walk back from the newest candle |
| The newest candle is still changing | It is shown in the dashboard but never given to a strategy |
| Candles can arrive late, after newer ones | A session waits up to 2 minutes for a missing candle, then goes on and fills it in for the next 24 hours |
| The order book is indicative and can be crossed | Used to estimate prices, never as a promise |
| Pair limits can change | A session reads them at every start |

## Ideas for next steps

- Limit and stop orders in the engine. Backtests need a careful fill model: a candle touching a price doesn't mean an order would have filled.
- Parameter sweeps with a separate test period.
- Several pairs per session, with shared cash.
- Strategies in other languages, for example as a separate process.
- A [CCXT](https://github.com/ccxt/ccxt) adapter for Fusion, to reach users of tools such as Freqtrade.
