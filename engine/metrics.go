package engine

import (
	"math"
	"time"

	"github.com/RusinovIG/fusion-trading-bot/fusion"
)

// Metrics sum up a strategy's result. Fractions are used throughout: 0.1 is
// 10%. Pointers are nil when there is not enough data for a meaningful value.
type Metrics struct {
	FinalEquity  float64  `json:"finalEquity"`
	Return       float64  `json:"return"`
	CAGR         *float64 `json:"cagr"`
	MaxDrawdown  float64  `json:"maxDrawdown"` // negative: the worst fall from a peak
	Sharpe       *float64 `json:"sharpe"`      // annualised, risk-free rate 0
	Exposure     float64  `json:"exposure"`    // share of candles with an open position
	Trades       int      `json:"trades"`
	Sells        int      `json:"sells"`
	WinRate      *float64 `json:"winRate"`      // share of sells with a profit
	ProfitFactor *float64 `json:"profitFactor"` // gross profit / gross loss
	Fees         float64  `json:"fees"`
}

const year = 365 * 24 * time.Hour

// Measure computes metrics from the equity at each candle's close.
func Measure(start float64, equity []float64, held int, trades []Trade, step time.Duration) Metrics {
	m := Metrics{FinalEquity: start, Trades: len(trades)}
	peak, prev := start, start
	var sum, sq float64
	for _, e := range equity {
		peak = max(peak, e)
		m.MaxDrawdown = min(m.MaxDrawdown, e/peak-1)
		r := e/prev - 1
		sum += r
		sq += r * r
		prev = e
	}
	if n := float64(len(equity)); n > 0 {
		m.FinalEquity = equity[len(equity)-1]
		m.Return = m.FinalEquity/start - 1
		m.Exposure = float64(held) / n
		span := time.Duration(len(equity)) * step
		if span >= 90*24*time.Hour && m.FinalEquity > 0 {
			m.CAGR = ptr(math.Pow(m.FinalEquity/start, float64(year)/float64(span)) - 1)
		}
		if span >= 30*24*time.Hour {
			mean := sum / n
			if sd := math.Sqrt(max(0, sq/n-mean*mean)); sd > 1e-12 {
				m.Sharpe = ptr(mean / sd * math.Sqrt(float64(year)/float64(step)))
			}
		}
	}
	var profit, loss float64
	wins := 0
	for _, t := range trades {
		m.Fees += t.Fee
		if t.Side != fusion.Sell {
			continue
		}
		m.Sells++
		if t.PnL > 0 {
			wins++
			profit += t.PnL
		} else {
			loss -= t.PnL
		}
	}
	if m.Sells > 0 {
		m.WinRate = ptr(float64(wins) / float64(m.Sells))
	}
	if loss > 0 {
		m.ProfitFactor = ptr(profit / loss)
	}
	return m
}

func ptr(v float64) *float64 { return &v }
