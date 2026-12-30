package fusion

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

// Order sides.
const (
	Buy  = "Buy"
	Sell = "Sell"
)

// Order types.
const (
	Market     = "Market"
	Limit      = "Limit"
	StopLimit  = "StopLimit"
	StopMarket = "StopMarket"
)

// Order statuses. "new" and "partially-filled" are open, the rest are final.
const (
	StatusNew               = "new"
	StatusPartiallyFilled   = "partially-filled"
	StatusFilled            = "filled"
	StatusCanceled          = "canceled"
	StatusFilledAndCanceled = "filled-and-canceled"
	StatusRejected          = "rejected"
	StatusDoneForDay        = "done-for-day"
)

// Pair describes a trading pair. A zero maximum means no limit is configured.
type Pair struct {
	Pair            string          `json:"pair"`
	BaseAsset       string          `json:"baseAsset"`
	QuoteAsset      string          `json:"quoteAsset"`
	TickSize        decimal.Decimal `json:"tickSize"`
	SizeIncrement   decimal.Decimal `json:"sizeIncrement"`
	AmountIncrement decimal.Decimal `json:"amountIncrement"`
	MaxOrderSize    decimal.Decimal `json:"maxOrderSize"`
	MinOrderAmount  decimal.Decimal `json:"minOrderAmount"`
	MaxOrderAmount  decimal.Decimal `json:"maxOrderAmount"`
}

// Candle is one OHLCV bar. Time is the bar's open time in Unix seconds (UTC).
//
// Candles describe the market and are never used as order values, so they are
// float64. Everything that is sent to the exchange is a decimal.
type Candle struct {
	Time   int64   `json:"t"`
	Open   float64 `json:"o"`
	High   float64 `json:"h"`
	Low    float64 `json:"l"`
	Close  float64 `json:"c"`
	Volume float64 `json:"v"`
}

// flexFloat accepts both 1.5 and "1.5".
type flexFloat float64

func (f *flexFloat) UnmarshalJSON(b []byte) error {
	v, err := strconv.ParseFloat(strings.Trim(string(b), `"`), 64)
	if err != nil {
		return fmt.Errorf("invalid number %s", b)
	}
	*f = flexFloat(v)
	return nil
}

type apiCandle struct {
	Timestamp int64     `json:"timestamp"`
	Open      flexFloat `json:"open"`
	High      flexFloat `json:"high"`
	Low       flexFloat `json:"low"`
	Close     flexFloat `json:"close"`
	Volume    flexFloat `json:"volume"`
}

// Ticker holds the mid price and 24h statistics of a pair.
type Ticker struct {
	Pair   string          `json:"pair"`
	Price  decimal.Decimal `json:"price"`
	High   decimal.Decimal `json:"high"`
	Low    decimal.Decimal `json:"low"`
	Volume decimal.Decimal `json:"volume"`
}

// Level is one price level of an order book.
type Level struct {
	Price    decimal.Decimal `json:"price"`
	Quantity decimal.Decimal `json:"quantity"`
}

// OrderBook is an aggregated, indicative snapshot, best price first. It can be
// crossed (best bid above best ask), which is expected.
type OrderBook struct {
	Pair      string  `json:"pair"`
	Timestamp string  `json:"timestamp"`
	Bids      []Level `json:"bids"`
	Asks      []Level `json:"asks"`
}

// Balance of one asset. Locked is reserved by open orders.
type Balance struct {
	Symbol    string          `json:"symbol"`
	Available decimal.Decimal `json:"available"`
	Locked    decimal.Decimal `json:"locked"`
}

// FeeTier is a fee level. Fee is a fraction: 0.0021 means 0.21%.
type FeeTier struct {
	Name              string          `json:"name"`
	Fee               decimal.Decimal `json:"fee"`
	FeeMode           string          `json:"feeMode"`
	RequiredVolume30d decimal.Decimal `json:"requiredVolume30d"`
}

// Account holds the 30-day volume and fee tiers.
type Account struct {
	TradedVolume30d decimal.Decimal `json:"tradedVolume30d"`
	CurrentTier     FeeTier         `json:"currentTier"`
	NextTier        *FeeTier        `json:"nextTier"`
}

// OrderRequest creates an order. Set exactly one of Quantity (base asset) and
// Amount (quote asset).
type OrderRequest struct {
	Pair         string          `json:"pair"`
	Side         string          `json:"side"`
	Type         string          `json:"type"`
	Quantity     decimal.Decimal `json:"quantity,omitzero"`
	Amount       decimal.Decimal `json:"amount,omitzero"`
	LimitPrice   decimal.Decimal `json:"limitPrice,omitzero"`
	TriggerPrice decimal.Decimal `json:"triggerPrice,omitzero"`
	TimeInForce  string          `json:"timeInForce,omitempty"`
	EndTime      string          `json:"endTime,omitempty"`
}

// OrderFee is the fee charged on an order.
type OrderFee struct {
	Amount   decimal.Decimal `json:"amount"`
	Currency string          `json:"currency"`
}

// Order as reported by the exchange.
type Order struct {
	ID                 string          `json:"id"`
	Pair               string          `json:"pair"`
	Side               string          `json:"side"`
	Type               string          `json:"type"`
	Status             string          `json:"status"`
	PricedIn           string          `json:"pricedIn"`
	Quantity           decimal.Decimal `json:"quantity"`
	Amount             decimal.Decimal `json:"amount"`
	LimitPrice         decimal.Decimal `json:"limitPrice"`
	TriggerPrice       decimal.Decimal `json:"triggerPrice"`
	FilledQuantity     decimal.Decimal `json:"filledQuantity"`
	FilledAmount       decimal.Decimal `json:"filledAmount"`
	FilledAveragePrice decimal.Decimal `json:"filledAveragePrice"`
	Fee                *OrderFee       `json:"fee"`
	TimeInForce        string          `json:"timeInForce"`
	CreatedAt          time.Time       `json:"createdAt"`
	UpdatedAt          time.Time       `json:"updatedAt"`
}

// Final reports whether the order has reached a status that never changes.
func (o Order) Final() bool {
	switch o.Status {
	case StatusFilled, StatusCanceled, StatusFilledAndCanceled, StatusRejected, StatusDoneForDay:
		return true
	}
	return false
}

// Trade is one execution of an order. Total excludes the fee.
type Trade struct {
	ID      string          `json:"id"`
	OrderID string          `json:"orderId"`
	Pair    string          `json:"pair"`
	Side    string          `json:"side"`
	Price   decimal.Decimal `json:"price"`
	Amount  decimal.Decimal `json:"amount"`
	Total   decimal.Decimal `json:"total"`
	Fee     *struct {
		Amount decimal.Decimal `json:"amount"`
		Symbol string          `json:"symbol"`
	} `json:"fee"`
	ExecutedAt time.Time `json:"executedAt"`
}

// Page is one page of a paginated list.
type Page[T any] struct {
	Data []T `json:"data"`
	Meta struct {
		Limit       int    `json:"limit"`
		HasNextPage bool   `json:"hasNextPage"`
		NextCursor  string `json:"nextCursor"`
	} `json:"meta"`
}
