// Package market holds market data: candles, intervals, the local candle store,
// downloading from the API and synthetic data for demos and tests.
package market

import (
	"fmt"
	"regexp"
	"time"

	"github.com/shopspring/decimal"

	"github.com/RusinovIG/fusion-trading-bot/fusion"
)

// Candle is one OHLCV bar.
type Candle = fusion.Candle

// Intervals supported by the API, shortest first.
var Intervals = []string{"1m", "5m", "10m", "15m", "30m", "1h", "4h", "1d"}

var durations = map[string]time.Duration{
	"1m": time.Minute, "5m": 5 * time.Minute, "10m": 10 * time.Minute, "15m": 15 * time.Minute,
	"30m": 30 * time.Minute, "1h": time.Hour, "4h": 4 * time.Hour, "1d": 24 * time.Hour,
}

var pairPattern = regexp.MustCompile(`^[A-Za-z0-9]{1,10}-[A-Za-z0-9]{1,10}$`)

// Duration returns the length of an interval such as "1h".
func Duration(interval string) (time.Duration, error) {
	d, ok := durations[interval]
	if !ok {
		return 0, fmt.Errorf("unknown interval %q, use one of %v", interval, Intervals)
	}
	return d, nil
}

// ValidPair checks the BASE-QUOTE format. It also keeps pair names safe to use
// in file paths.
func ValidPair(pair string) error {
	if !pairPattern.MatchString(pair) {
		return fmt.Errorf("invalid pair %q, expected BASE-QUOTE such as BTC-EUR", pair)
	}
	return nil
}

// Meta describes a stored pair.
type Meta struct {
	fusion.Pair
	// Synthetic marks generated data, so results are never mistaken for real ones.
	Synthetic bool `json:"synthetic,omitempty"`
}

// DefaultMeta is used when a pair's real limits are not stored.
func DefaultMeta(pair string) Meta {
	return Meta{Pair: fusion.Pair{
		Pair:            pair,
		TickSize:        decimal.New(1, -2),
		SizeIncrement:   decimal.New(1, -8),
		AmountIncrement: decimal.New(1, -2),
		MinOrderAmount:  decimal.NewFromInt(10),
	}}
}

// Slice returns the candles that open in [from, to). Zero times are open ends.
func Slice(cs []Candle, from, to time.Time) []Candle {
	lo, hi := 0, len(cs)
	for !from.IsZero() && lo < hi && cs[lo].Time < from.Unix() {
		lo++
	}
	for !to.IsZero() && hi > lo && cs[hi-1].Time >= to.Unix() {
		hi--
	}
	return cs[lo:hi]
}
