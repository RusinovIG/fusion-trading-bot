// Package engine turns strategy signals into orders, keeps each strategy's
// books, runs backtests and produces the reports the dashboard shows.
package engine

import (
	"github.com/shopspring/decimal"

	"github.com/RusinovIG/fusion-trading-bot/fusion"
	"github.com/RusinovIG/fusion-trading-bot/market"
	"github.com/RusinovIG/fusion-trading-bot/strategy"
)

const (
	// rebalanceBand is the smallest change, as a fraction of equity, that a
	// Target signal trades. It stops fractional targets from trading each candle.
	rebalanceBand = 0.02
	// cashMargin is kept back when buying with everything, for fee rounding.
	cashMargin = 0.002
)

// Order is a market order: buys are sized by Amount in the quote asset, sells
// by Quantity in the base asset.
type Order struct {
	Side     string          `json:"side"`
	Amount   decimal.Decimal `json:"amount,omitzero"`
	Quantity decimal.Decimal `json:"quantity,omitzero"`
	Reason   string          `json:"reason"`
}

// Fill is what an order executed. Quantity and Amount are net of fees that
// were charged in the respective asset; Fee is in the quote asset.
type Fill struct {
	Time     int64
	OrderID  string
	Quantity decimal.Decimal
	Amount   decimal.Decimal // quote asset, without the fee
	Fee      decimal.Decimal
}

// Trade is a fill as shown in reports.
type Trade struct {
	Time     int64   `json:"t"`
	Side     string  `json:"side"`
	Price    float64 `json:"price"`
	Quantity float64 `json:"qty"`
	Amount   float64 `json:"amount"`
	Fee      float64 `json:"fee"`
	PnL      float64 `json:"pnl"` // sells only: profit after both fees
	Reason   string  `json:"reason"`
	OrderID  string  `json:"orderId,omitempty"`
}

// Account is one strategy's own books. Several strategies can share an exchange
// account because each only ever touches what is in its own Account.
type Account struct {
	Cash     decimal.Decimal `json:"cash"`
	Quantity decimal.Decimal `json:"quantity"`
	Cost     decimal.Decimal `json:"cost"` // what the position cost, with fees
	Trades   []Trade         `json:"trades"`
}

// NewAccount starts with cash and no position.
func NewAccount(cash decimal.Decimal) *Account { return &Account{Cash: cash, Trades: []Trade{}} }

// Equity values the account at a price.
func (a *Account) Equity(price float64) float64 {
	return a.Cash.InexactFloat64() + a.Quantity.InexactFloat64()*price
}

// Position returns the holding in the form strategies see.
func (a *Account) Position() strategy.Position {
	if !a.Quantity.IsPositive() {
		return strategy.Position{}
	}
	return strategy.Position{Quantity: a.Quantity.InexactFloat64(), AvgPrice: a.Cost.Div(a.Quantity).InexactFloat64()}
}

// Decide asks the strategy what to do and returns the order, or nil.
func (a *Account) Decide(s strategy.Strategy, candles []market.Candle, m market.Meta, fee decimal.Decimal) *Order {
	price := candles[len(candles)-1].Close
	pos := a.Position()
	if a.belowMinimum(m, price) {
		pos = strategy.Position{} // too small to sell: the strategy is out
	}
	return a.Size(strategy.Decide(s, &strategy.Context{
		Candles: candles, Position: pos, Cash: a.Cash.InexactFloat64(), Equity: a.Equity(price),
	}), price, m, fee)
}

func (a *Account) belowMinimum(m market.Meta, price float64) bool {
	return roundDown(a.Quantity, m.SizeIncrement).Mul(decimal.NewFromFloat(price)).LessThan(m.MinOrderAmount)
}

// Size turns a signal into an order that respects the cash, the holding and the
// pair's limits. It returns nil if there is nothing worth trading.
func (a *Account) Size(sig strategy.Signal, price float64, m market.Meta, fee decimal.Decimal) *Order {
	p := decimal.NewFromFloat(price)
	switch sig.Kind {
	case strategy.BuyQuote:
		return a.buy(decimal.NewFromFloat(sig.Value), sig.Reason, m, fee)
	case strategy.SellBase:
		return a.sell(decimal.NewFromFloat(sig.Value), sig.Reason, p, m)
	case strategy.Target:
		if sig.Value == 0 {
			return a.sell(a.Quantity, sig.Reason, p, m)
		}
		equity := a.Cash.Add(a.Quantity.Mul(p))
		diff := equity.Mul(decimal.NewFromFloat(sig.Value)).Sub(a.Quantity.Mul(p))
		if diff.Abs().LessThan(equity.Mul(decimal.NewFromFloat(rebalanceBand))) {
			return nil
		}
		if diff.IsPositive() {
			return a.buy(diff, sig.Reason, m, fee)
		}
		return a.sell(diff.Abs().Div(p), sig.Reason, p, m)
	}
	return nil
}

func (a *Account) buy(amount decimal.Decimal, reason string, m market.Meta, fee decimal.Decimal) *Order {
	one := decimal.NewFromInt(1)
	affordable := a.Cash.Mul(decimal.NewFromFloat(1 - cashMargin)).Div(one.Add(fee))
	amount = decimal.Min(amount, affordable)
	if m.MaxOrderAmount.IsPositive() {
		amount = decimal.Min(amount, m.MaxOrderAmount)
	}
	amount = roundDown(amount, m.AmountIncrement)
	if !amount.IsPositive() || amount.LessThan(m.MinOrderAmount) {
		return nil
	}
	return &Order{Side: fusion.Buy, Amount: amount, Reason: reason}
}

func (a *Account) sell(qty decimal.Decimal, reason string, price decimal.Decimal, m market.Meta) *Order {
	qty = decimal.Min(qty, a.Quantity)
	if m.MaxOrderSize.IsPositive() {
		qty = decimal.Min(qty, m.MaxOrderSize)
	}
	qty = roundDown(qty, m.SizeIncrement)
	if !qty.IsPositive() || qty.Mul(price).LessThan(m.MinOrderAmount) {
		return nil
	}
	return &Order{Side: fusion.Sell, Quantity: qty, Reason: reason}
}

// Apply books a fill.
func (a *Account) Apply(o Order, f Fill) {
	if !f.Quantity.IsPositive() {
		return
	}
	t := Trade{
		Time: f.Time, Side: o.Side, Reason: o.Reason, OrderID: f.OrderID,
		Price: f.Amount.Div(f.Quantity).InexactFloat64(), Quantity: f.Quantity.InexactFloat64(),
		Amount: f.Amount.InexactFloat64(), Fee: f.Fee.InexactFloat64(),
	}
	if o.Side == fusion.Buy {
		spent := f.Amount.Add(f.Fee)
		a.Cash = a.Cash.Sub(spent)
		a.Quantity = a.Quantity.Add(f.Quantity)
		a.Cost = a.Cost.Add(spent)
	} else {
		received := f.Amount.Sub(f.Fee)
		cost := a.Cost
		if f.Quantity.LessThan(a.Quantity) {
			cost = a.Cost.Mul(f.Quantity).Div(a.Quantity)
		}
		a.Cash = a.Cash.Add(received)
		a.Quantity = decimal.Max(decimal.Zero, a.Quantity.Sub(f.Quantity))
		a.Cost = a.Cost.Sub(cost)
		t.PnL = received.Sub(cost).InexactFloat64()
	}
	a.Trades = append(a.Trades, t)
}

// Simulate fills an order completely at the given average price.
func Simulate(o Order, t int64, price, fee decimal.Decimal, m market.Meta) Fill {
	f := Fill{Time: t, Amount: o.Amount, Quantity: o.Quantity}
	if o.Side == fusion.Buy {
		f.Quantity = roundDown(o.Amount.Div(price), m.SizeIncrement)
	} else {
		f.Amount = o.Quantity.Mul(price)
	}
	f.Amount = f.Amount.RoundBank(places(m.AmountIncrement))
	f.Fee = f.Amount.Mul(fee).RoundBank(places(m.AmountIncrement))
	return f
}

func places(increment decimal.Decimal) int32 {
	if !increment.IsPositive() {
		return 8
	}
	return max(0, -increment.Exponent())
}

func roundDown(v, increment decimal.Decimal) decimal.Decimal {
	if !increment.IsPositive() {
		return v
	}
	return v.Div(increment).Floor().Mul(increment)
}
