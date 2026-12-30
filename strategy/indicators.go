package strategy

import (
	"math"

	"github.com/RusinovIG/fusion-trading-bot/market"
)

// Indicators look at the end of the slice. Each uses a fixed number of candles,
// so a backtest over years and a session that just started agree. They return
// NaN if there are too few candles.

// SMA is the simple moving average of the last n closes.
func SMA(cs []market.Candle, n int) float64 {
	if n < 1 || len(cs) < n {
		return math.NaN()
	}
	sum := 0.0
	for _, c := range cs[len(cs)-n:] {
		sum += c.Close
	}
	return sum / float64(n)
}

// Highest is the highest high of the last n candles.
func Highest(cs []market.Candle, n int) float64 {
	if n < 1 || len(cs) < n {
		return math.NaN()
	}
	v := math.Inf(-1)
	for _, c := range cs[len(cs)-n:] {
		v = max(v, c.High)
	}
	return v
}

// Lowest is the lowest low of the last n candles.
func Lowest(cs []market.Candle, n int) float64 {
	if n < 1 || len(cs) < n {
		return math.NaN()
	}
	v := math.Inf(1)
	for _, c := range cs[len(cs)-n:] {
		v = min(v, c.Low)
	}
	return v
}

// RSIWarmup is how many candles RSI needs for period n.
func RSIWarmup(n int) int { return 10*n + 1 }

// RSI is Wilder's relative strength index, 0 to 100, smoothed over the last
// RSIWarmup(n) candles.
func RSI(cs []market.Candle, n int) float64 {
	w := RSIWarmup(n)
	if n < 1 || len(cs) < w {
		return math.NaN()
	}
	cs = cs[len(cs)-w:]
	var gain, loss float64
	for i := 1; i < len(cs); i++ {
		d := cs[i].Close - cs[i-1].Close
		up, down := max(d, 0), max(-d, 0)
		if i <= n {
			gain += up / float64(n)
			loss += down / float64(n)
			continue
		}
		gain = (gain*float64(n-1) + up) / float64(n)
		loss = (loss*float64(n-1) + down) / float64(n)
	}
	if gain+loss == 0 {
		return 50
	}
	return 100 * gain / (gain + loss)
}
