package session

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/shopspring/decimal"

	"github.com/RusinovIG/fusion-trading-bot/engine"
	"github.com/RusinovIG/fusion-trading-bot/fusion"
	"github.com/RusinovIG/fusion-trading-bot/market"
)

// API is what a session needs from the exchange. *fusion.Client implements it.
type API interface {
	market.Source
	ServerTime(ctx context.Context) (time.Time, error)
	Pair(ctx context.Context, pair string) (fusion.Pair, error)
	Account(ctx context.Context) (fusion.Account, error)
	OrderBook(ctx context.Context, pair string, depth int) (fusion.OrderBook, error)
}

// Trader is what live trading needs on top. Give it a key with the Trade scope.
type Trader interface {
	Balances(ctx context.Context) ([]fusion.Balance, error)
	Orders(ctx context.Context, f fusion.ListFilter) (fusion.Page[fusion.Order], error)
	Order(ctx context.Context, id string) (fusion.Order, error)
	CreateOrder(ctx context.Context, r fusion.OrderRequest) (fusion.Order, error)
}

// Pending is an order whose outcome is not booked yet. It is saved before the
// order is sent, so a crash can never make the bot forget one.
type Pending struct {
	Order   engine.Order `json:"order"`
	SentAt  time.Time    `json:"sentAt"`
	OrderID string       `json:"orderId,omitempty"`
}

var (
	// errUnknown means an order may exist on the exchange but was not found, or
	// has not finished. Trading must stop until that is settled.
	errUnknown = errors.New("outcome of an order is unknown")
	// errSkipped means the order was deliberately not sent.
	errSkipped = errors.New("order skipped")
)

// bookPrice estimates the average price an order would get.
func bookPrice(b fusion.OrderBook, o engine.Order) (decimal.Decimal, error) {
	levels, want := b.Asks, o.Amount
	if o.Side == fusion.Sell {
		levels, want = b.Bids, o.Quantity
	}
	var qty, amount decimal.Decimal
	for _, l := range levels {
		q := l.Quantity
		if o.Side == fusion.Sell {
			q = decimal.Min(q, want.Sub(qty))
		} else {
			q = decimal.Min(q, want.Sub(amount).Div(l.Price))
		}
		qty, amount = qty.Add(q), amount.Add(q.Mul(l.Price))
		done := amount
		if o.Side == fusion.Sell {
			done = qty
		}
		// Allow for rounding in the division above.
		if done.GreaterThanOrEqual(want.Mul(decimal.NewFromFloat(0.999999))) {
			return amount.Div(qty), nil
		}
	}
	return decimal.Zero, fmt.Errorf("%w: the order book is too thin", errSkipped)
}

// live places real orders.
type live struct {
	api    API
	trader Trader
	pair   fusion.Pair
	limits LiveLimits

	step time.Duration // between checks of an order; short in tests
	wait time.Duration // how long to look for an order or wait for it to finish
}

// execute sends a market order and waits until it is final. save is called
// whenever p changes; the order is not sent if it fails.
//
// Errors: errSkipped if nothing was sent, errUnknown if the order may exist,
// anything else if the exchange refused it.
func (l *live) execute(ctx context.Context, p *Pending, last float64, save func() error) (engine.Fill, error) {
	o := p.Order
	book, err := l.api.OrderBook(ctx, l.pair.Pair, 100)
	if err != nil {
		return engine.Fill{}, fmt.Errorf("%w: %w", errSkipped, err)
	}
	price, err := bookPrice(book, o)
	if err != nil {
		return engine.Fill{}, err
	}
	worse := price.InexactFloat64()/last - 1
	if o.Side == fusion.Sell {
		worse = -worse
	}
	if worse > l.limits.MaxSlippage {
		return engine.Fill{}, fmt.Errorf("%w: the book is %.2f%% worse than the last close, the limit is %.2f%%", errSkipped, worse*100, l.limits.MaxSlippage*100)
	}

	p.SentAt = time.Now().UTC()
	if err := save(); err != nil {
		return engine.Fill{}, fmt.Errorf("%w: cannot save state: %w", errSkipped, err)
	}
	placed, err := l.trader.CreateOrder(ctx, fusion.OrderRequest{
		Pair: l.pair.Pair, Side: o.Side, Type: fusion.Market, Amount: o.Amount, Quantity: o.Quantity, TimeInForce: "IOC",
	})
	if errors.Is(err, fusion.ErrNotSent) {
		return engine.Fill{}, fmt.Errorf("%w: %w", errSkipped, err)
	}
	if err != nil {
		if !fusion.OutcomeUnknown(err) {
			return engine.Fill{}, err
		}
		found, ferr := l.search(ctx, *p, nil)
		if ferr != nil {
			return engine.Fill{}, fmt.Errorf("%w after %q: %w", errUnknown, err, ferr)
		}
		if found == nil {
			return engine.Fill{}, fmt.Errorf("%w after %q", errUnknown, err)
		}
		placed = *found
	}
	p.OrderID = placed.ID
	saveErr := save()
	f, err := l.settle(ctx, placed)
	return f, errors.Join(err, saveErr)
}

// settle waits until an order is final and returns what it executed.
func (l *live) settle(ctx context.Context, o fusion.Order) (engine.Fill, error) {
	deadline := time.Now().Add(l.wait)
	for !o.Final() {
		if time.Now().After(deadline) {
			return engine.Fill{}, fmt.Errorf("%w: order %s is still %s", errUnknown, o.ID, o.Status)
		}
		if err := sleep(ctx, l.step); err != nil {
			return engine.Fill{}, fmt.Errorf("%w: order %s: %w", errUnknown, o.ID, err)
		}
		if next, err := l.trader.Order(ctx, o.ID); err == nil {
			o = next
		}
	}
	f := engine.Fill{Time: time.Now().Unix(), OrderID: o.ID, Quantity: o.FilledQuantity, Amount: o.FilledAmount}
	if !f.Quantity.IsPositive() {
		return f, nil
	}
	if !f.Amount.IsPositive() || o.Fee == nil {
		return engine.Fill{}, fmt.Errorf("%w: order %s has no amount or fee", errUnknown, o.ID)
	}
	switch o.Fee.Currency {
	case l.pair.QuoteAsset:
		f.Fee = o.Fee.Amount
	default:
		return engine.Fill{}, fmt.Errorf("%w: order %s charged its fee in %s, only fees in %s are supported", errUnknown, o.ID, o.Fee.Currency, l.pair.QuoteAsset)
	}
	return f, nil
}

// search looks for an order that was sent without getting an answer, following
// "Placing orders safely" in the API docs. known holds order ids already booked.
// It returns nil if there is no such order after the full wait.
func (l *live) search(ctx context.Context, p Pending, known map[string]bool) (*fusion.Order, error) {
	deadline := time.Now().Add(l.wait)
	var lastErr error
	for {
		page, err := l.trader.Orders(ctx, fusion.ListFilter{
			Pair: l.pair.Pair, Limit: 1000, Start: p.SentAt.Add(-30 * time.Second), End: p.SentAt.Add(2 * time.Minute),
		})
		lastErr = err
		if err == nil {
			var match []fusion.Order
			for _, o := range page.Data {
				if !known[o.ID] && matches(p, o, l.pair) {
					match = append(match, o)
				}
			}
			if len(match) == 1 {
				return &match[0], nil
			}
			if len(match) > 1 {
				return nil, fmt.Errorf("%d orders look like the one that was sent", len(match))
			}
			if page.Meta.HasNextPage {
				return nil, errors.New("too many orders to search")
			}
		}
		if time.Now().After(deadline) {
			return nil, lastErr
		}
		if err := sleep(ctx, l.step*5); err != nil {
			return nil, err
		}
	}
}

func matches(p Pending, o fusion.Order, pair fusion.Pair) bool {
	if o.Side != p.Order.Side || o.Type != fusion.Market {
		return false
	}
	if d := o.CreatedAt.Sub(p.SentAt); d < -10*time.Second || d > 90*time.Second {
		return false
	}
	if p.Order.Side == fusion.Buy {
		return o.PricedIn == pair.QuoteAsset && o.Amount.Equal(p.Order.Amount)
	}
	return o.PricedIn == pair.BaseAsset && o.Quantity.Equal(p.Order.Quantity)
}

// recover settles an order left over from an earlier run. ok is false if the
// order was never placed.
func (l *live) recover(ctx context.Context, p Pending, known map[string]bool) (f engine.Fill, ok bool, err error) {
	var o *fusion.Order
	if p.OrderID != "" {
		got, err := l.trader.Order(ctx, p.OrderID)
		if err != nil {
			return f, false, err
		}
		o = &got
	} else if o, err = l.search(ctx, p, known); err != nil || o == nil {
		return f, false, err
	}
	f, err = l.settle(ctx, *o)
	return f, err == nil, err
}

func sleep(ctx context.Context, d time.Duration) error {
	select {
	case <-time.After(d):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
