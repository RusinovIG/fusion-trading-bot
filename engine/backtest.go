package engine

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	"gopkg.in/yaml.v3"

	"github.com/RusinovIG/fusion-trading-bot/market"
	"github.com/RusinovIG/fusion-trading-bot/strategy"
)

// Spec names a strategy and its parameters in a config file.
type Spec struct {
	Strategy string          `yaml:"strategy" json:"strategy"`
	Label    string          `yaml:"label,omitempty" json:"label"`
	Params   strategy.Params `yaml:"params,omitempty" json:"params"`
}

// Instance is a Spec that has been checked and built.
type Instance struct {
	Spec
	Impl strategy.Strategy
}

// BuildAll checks and builds strategies. Labels default to the name with its
// non-default parameters and must be unique.
func BuildAll(specs []Spec) ([]Instance, error) {
	if len(specs) == 0 {
		return nil, errors.New("no strategies given")
	}
	if len(specs) > MaxStrategies {
		return nil, fmt.Errorf("at most %d strategies can be compared at once, got %d", MaxStrategies, len(specs))
	}
	seen := map[string]bool{}
	out := make([]Instance, len(specs))
	for i, s := range specs {
		impl, params, err := strategy.Build(s.Strategy, s.Params)
		if err != nil {
			return nil, err
		}
		if s.Label == "" {
			s.Label = defaultLabel(s)
		}
		if seen[s.Label] {
			return nil, fmt.Errorf("two strategies are called %q, give them different labels", s.Label)
		}
		seen[s.Label] = true
		s.Params = params
		out[i] = Instance{s, impl}
	}
	return out, nil
}

func defaultLabel(s Spec) string {
	var ps []string
	for _, d := range strategy.Definitions() {
		if d.Name != s.Strategy {
			continue
		}
		for _, p := range d.Params {
			if v, ok := s.Params[p.Name]; ok && v != p.Default {
				ps = append(ps, fmt.Sprintf("%s=%g", p.Name, v))
			}
		}
	}
	if len(ps) == 0 {
		return s.Strategy
	}
	return s.Strategy + " " + strings.Join(ps, " ")
}

// Range is a dataset and the part of it to test on.
type Range struct {
	Pair     string `yaml:"pair" json:"pair"`
	Interval string `yaml:"interval" json:"interval"`
	From     Date   `yaml:"from" json:"from"`
	To       Date   `yaml:"to" json:"to"`
	Name     string `yaml:"name" json:"name"`
}

// Date is a day written as 2025-01-31, or empty.
type Date struct{ time.Time }

// UnmarshalText parses a day.
func (d *Date) UnmarshalText(b []byte) (err error) {
	if len(b) > 0 {
		d.Time, err = time.Parse(time.DateOnly, string(b))
	}
	return err
}

// UnmarshalJSON parses a day. Without it the method of time.Time would be used.
func (d *Date) UnmarshalJSON(b []byte) error {
	return d.UnmarshalText([]byte(strings.Trim(string(b), `"`)))
}

// Suite is a set of strategies to run over a set of datasets.
type Suite struct {
	Name       string  `yaml:"name" json:"name"`
	Cash       float64 `yaml:"cash" json:"cash"`
	Fee        float64 `yaml:"fee" json:"fee"`           // fraction: 0.0025 is 0.25%
	Slippage   float64 `yaml:"slippage" json:"slippage"` // fraction, applied against you
	Datasets   []Range `yaml:"datasets" json:"datasets"`
	Strategies []Spec  `yaml:"strategies" json:"strategies"`
}

// DefaultSuite holds the values used for anything a config leaves out.
func DefaultSuite() Suite { return Suite{Cash: 10000, Fee: 0.0025, Slippage: 0.0005} }

// LoadYAML reads a config file into v and rejects unknown keys.
func LoadYAML(path string, v any) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	d := yaml.NewDecoder(f)
	d.KnownFields(true)
	if err := d.Decode(v); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

// Validate checks everything that doesn't need data.
func (s Suite) Validate() error {
	switch {
	case strings.TrimSpace(s.Name) == "":
		return errors.New("the suite needs a name")
	case !(s.Cash > 0 && s.Cash <= 1e12):
		return errors.New("cash must be positive")
	case !(s.Fee >= 0 && s.Fee < 0.1) || !(s.Slippage >= 0 && s.Slippage < 0.1):
		return errors.New("fee and slippage are fractions between 0 and 0.1, for example 0.0025 for 0.25%")
	case len(s.Datasets) == 0:
		return errors.New("no datasets given")
	}
	_, err := BuildAll(s.Strategies)
	return err
}

// Run backtests every strategy on every dataset, one report per dataset.
func (s Suite) Run(ctx context.Context, st market.Store) ([]*Report, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	id := fmt.Sprintf("%s-%04x", now.Format("20060102-150405"), rand.N(1<<16))
	var out []*Report
	for i, ds := range s.Datasets {
		cs, err := st.Load(ds.Pair, ds.Interval)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("no candles stored for %s %s, download them first: fusionbot fetch --pair %s --interval %s", ds.Pair, ds.Interval, ds.Pair, ds.Interval)
		}
		if err != nil {
			return nil, err
		}
		meta, err := st.LoadMeta(ds.Pair)
		if err != nil {
			return nil, err
		}
		// Fresh instances per dataset, since strategies may keep state.
		inst, err := BuildAll(s.Strategies)
		if err != nil {
			return nil, err
		}
		var before []market.Candle
		if !ds.From.IsZero() {
			before = market.Slice(cs, time.Time{}, ds.From.Time)
		}
		to := ds.To.Time
		if !to.IsZero() {
			to = to.AddDate(0, 0, 1) // the last day counts
		}
		r, err := Backtest(ctx, before, market.Slice(cs, ds.From.Time, to), ds.Interval, meta, inst, s.Cash, s.Fee, s.Slippage)
		if err != nil {
			return nil, fmt.Errorf("%s %s: %w", ds.Pair, ds.Interval, err)
		}
		r.ID = fmt.Sprintf("%s-%02d-%s", id, i+1, Slug(ds.Pair+"-"+ds.Interval))
		r.Suite, r.Name, r.Description = id, s.Name, ds.Name
		r.CreatedAt, r.UpdatedAt = now, now
		out = append(out, r)
	}
	return out, nil
}

// Backtest runs strategies over the same candles, each with its own cash.
//
// A strategy sees a candle only once it has closed, and its order fills at the
// next candle's open, made worse by slippage. Every strategy starts at the same
// candle: the first one for which all have their warmup. Candles from before the
// period can serve as warmup.
func Backtest(ctx context.Context, before, candles []market.Candle, interval string, m market.Meta, inst []Instance, cash, fee, slippage float64) (*Report, error) {
	warmup := 1
	for _, s := range inst {
		warmup = max(warmup, s.Impl.Warmup())
	}
	all := append(before[max(0, len(before)-warmup):len(before):len(before)], candles...)
	start := max(len(all)-len(candles), warmup)
	if len(all)-start < 2 {
		return nil, fmt.Errorf("not enough candles: %d in the period plus %d before it, and the strategies need %d for warmup", len(candles), len(all)-len(candles), warmup)
	}
	feeD := decimal.NewFromFloat(fee)
	series := make([]Series, len(inst))
	for i, s := range inst {
		acc := NewAccount(decimal.NewFromFloat(cash))
		equity := make([]float64, 0, len(all)-start)
		held := 0
		order := acc.Decide(s.Impl, all[:start], m, feeD)
		for n := start; n < len(all); n++ {
			if n%4096 == 0 && ctx.Err() != nil {
				return nil, ctx.Err()
			}
			c := all[n]
			if order != nil {
				price := c.Open * (1 + slippage)
				if order.Amount.IsZero() {
					price = c.Open * (1 - slippage)
				}
				acc.Apply(*order, Simulate(*order, c.Time, decimal.NewFromFloat(price), feeD, m))
			}
			if acc.Quantity.IsPositive() {
				held++
			}
			equity = append(equity, acc.Equity(c.Close))
			order = acc.Decide(s.Impl, all[:n+1], m, feeD)
		}
		series[i] = Series{
			Result: Result{Label: s.Label, Strategy: s.Strategy, Params: s.Params, Mode: ModeBacktest, Cash: cash, Trades: acc.Trades},
			Full:   equity, Held: held,
		}
	}
	r := &Report{Kind: KindBacktest, Pair: m.Pair.Pair, Interval: interval, Synthetic: m.Synthetic, Fee: fee, Slippage: slippage}
	return r, r.Fill(nil, all[start:], series)
}
