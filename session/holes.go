package session

import (
	"context"
	"slices"
	"time"

	"github.com/RusinovIG/fusion-trading-bot/fusion"
	"github.com/RusinovIG/fusion-trading-bot/market"
)

// The API sometimes returns candles late: a newer one is there before those in
// between. Going on without them would distort every indicator, so a session
// waits a moment, and fills the hole later if the wait was too short.
const (
	holeWait   = 2 * time.Minute // how long to wait before going on
	holeGiveUp = 24 * time.Hour  // how long to try to fill a hole
)

// hole returns the open time of the last candle before the first hole that is
// young enough to be filled.
func (s *Session) hole(now time.Time) (int64, bool) {
	step := int64(s.step / time.Second)
	bars := append(s.st.Lead[max(0, len(s.st.Lead)-1):len(s.st.Lead):len(s.st.Lead)], s.st.Bars...)
	for i := 1; i < len(bars); i++ {
		if bars[i].Time-bars[i-1].Time > step && now.Unix()-bars[i].Time < int64(holeGiveUp/time.Second) {
			return bars[i-1].Time, true
		}
	}
	return 0, false
}

// repair asks for missing candles again. Failing is fine: it is tried again
// after the next candle.
func (s *Session) repair(ctx context.Context, now time.Time) {
	from, ok := s.hole(now)
	if !ok {
		return
	}
	cs, err := s.closed(ctx, time.Unix(from, 0), now)
	if err != nil {
		s.log.Warn("cannot load missing candles, trying again later", "err", err)
		return
	}
	if n := s.fill(cs); n > 0 {
		s.log.Info("filled in candles that arrived late", "candles", n)
	}
}

// fill adds candles that are missing from the session and its history, and
// returns how many were missing from the session. Nothing newer than the last
// candle is added: that one has yet to be acted on.
func (s *Session) fill(cs []market.Candle) int {
	last, start := s.lastBar(), s.st.Lead[len(s.st.Lead)-1].Time
	byTime := func(c market.Candle, t int64) int { return int(c.Time - t) }
	added := 0
	for _, c := range cs {
		if c.Time > last {
			break
		}
		if i, found := slices.BinarySearchFunc(s.history, c.Time, byTime); !found {
			s.history = slices.Insert(s.history, i, c)
		}
		i, found := slices.BinarySearchFunc(s.st.Bars, c.Time, byTime)
		if found || c.Time <= start {
			continue
		}
		s.st.Bars = slices.Insert(s.st.Bars, i, c)
		added++
		for _, m := range s.st.Strategies {
			cash, qty := m.holding(c.Time + int64(s.step/time.Second))
			m.Equity = slices.Insert(m.Equity, i, cash+qty*c.Close)
			if qty > 0 {
				m.Held++
			}
		}
	}
	return added
}

// holding returns what a strategy had at a past time.
func (m *member) holding(t int64) (cash, quantity float64) {
	cash = m.Cash
	for _, tr := range m.Account.Trades {
		if tr.Time >= t {
			break
		}
		if tr.Side == fusion.Buy {
			cash -= tr.Amount + tr.Fee
			quantity += tr.Quantity
		} else {
			cash += tr.Amount - tr.Fee
			quantity -= tr.Quantity
		}
	}
	if quantity < 1e-9 {
		quantity = 0
	}
	return cash, quantity
}
