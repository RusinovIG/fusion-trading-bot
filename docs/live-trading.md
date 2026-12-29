# Live trading

**Live mode places real orders with real money.** Fusion has no sandbox, so the first live order is a real one.

## Before you start

1. Backtest the strategy, then run it in a paper session for a while.
2. Create a second API key with the **Read** and **Trade** scopes. Never give the bot the **Transfer** scope.
3. Copy [configs/live.example.yaml](../configs/live.example.yaml) to `configs/local/live.yaml`. That folder is not committed.
4. Set `cash` to an amount you can afford to lose. The live strategy never uses more than this, plus what it earns.

## Start

```bash
read -rs FUSION_API_KEY && export FUSION_API_KEY
read -rs FUSION_TRADE_API_KEY && export FUSION_TRADE_API_KEY
./fusionbot session --config configs/local/live.yaml --live
```

A real order needs all three: `mode: live` in the config, the `--live` flag and the trading key. The trading key is only used by the part that places orders.

Before trading, the bot checks that your clock is right, that no other orders are open for the pair and that the account holds what the strategy expects.

## Safety limits

| Setting | Effect |
|---|---|
| `cash` | The strategy's budget. The rest of your account is not touched |
| `live.max_order` | Largest single buy. Larger ones are cut to this size |
| `live.max_loss` | Once equity at a candle's close is down by this fraction, the bot sells everything and stops the strategy for good |
| `live.max_slippage` | An order is skipped if the order book is worse than the last close by more than this |

`max_loss` is checked when a candle closes, and only while the bot runs. With long candles or in a fast market the loss can be larger. The bot places no stop orders on the exchange.

## When something goes wrong

**Ctrl+C**, or closing the terminal, stops the bot after an order in progress is finished. It does not sell. Start the same command again to continue.

**"The outcome of an order is unknown."** The connection failed while an order was being sent, and it could not be found afterwards. The API has no order ID of your own to look for, so sending again could buy twice. The strategy stops instead. Check your orders in Fusion, then restart the session. It searches again, books the order if it exists and continues.

**"Session seems to be running already."** The bot crashed or the computer was turned off. Make sure no other copy is running, then delete the lock file named in the message.

**You traded the same pair by hand.** The bot keeps its own books and doesn't notice. If the account no longer holds what the strategy expects, the bot refuses to start.

Run at most one live session per pair and account.

## Why paper and live differ

Run the same strategy in both modes in one session, as the example config does, and compare the lines. Paper fills use the order book, which is indicative: Fusion combines several liquidity providers and the real price can be different. Paper orders also always fill completely.
