package market

import (
	"math"
	"math/rand/v2"
	"time"
)

// Regime is a stretch of generated market behaviour.
type Regime struct {
	Bars  int
	Drift float64 // average change per bar, e.g. 0.001 for +0.1%
	Vol   float64 // standard deviation of the change per bar
	Pull  float64 // 0 to 1: how strongly price returns to where the regime began
}

// Synthetic generates candles for demos and tests. The same seed always gives
// the same candles.
func Synthetic(seed uint64, start time.Time, interval string, price float64, regimes []Regime) ([]Candle, error) {
	d, err := Duration(interval)
	if err != nil {
		return nil, err
	}
	rng := rand.New(rand.NewPCG(seed, 42))
	var out []Candle
	t := start.Unix()
	for _, r := range regimes {
		anchor := price
		for range r.Bars {
			open := price
			change := r.Drift + r.Vol*rng.NormFloat64() + r.Pull*math.Log(anchor/price)
			price = open * math.Exp(change)
			wick := func() float64 { return 1 + math.Abs(rng.NormFloat64())*r.Vol*0.4 }
			out = append(out, Candle{
				Time: t, Open: open, Close: price,
				High:   max(open, price) * wick(),
				Low:    min(open, price) / wick(),
				Volume: 500 * (1 + math.Abs(change)/r.Vol) * (0.5 + rng.Float64()),
			})
			t += int64(d / time.Second)
		}
	}
	return out, nil
}
