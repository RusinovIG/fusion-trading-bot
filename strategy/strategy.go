// Package strategy defines what a trading strategy is, a registry to look
// strategies up by name, and common indicators.
//
// A strategy looks at closed candles and says what it wants. It never talks to
// the API, reads the clock or knows whether it runs in a backtest, on paper or
// with real money. That is why results can be compared across all three.
package strategy

import (
	"fmt"
	"maps"
	"math"
	"slices"

	"github.com/RusinovIG/fusion-trading-bot/market"
)

// Strategy decides after every closed candle.
type Strategy interface {
	// Warmup is how many candles OnCandle needs. It is never called with fewer.
	Warmup() int
	// OnCandle is called once per closed candle. Use the Context to request a
	// trade, or do nothing to keep the current position.
	OnCandle(c *Context)
}

// Position is what the strategy currently holds.
type Position struct {
	Quantity float64 // in the base asset
	AvgPrice float64 // average cost per unit, including fees
}

// Open reports whether anything is held.
func (p Position) Open() bool { return p.Quantity > 0 }

// Kind says how to read Signal.Value.
type Kind int

// Signal kinds.
const (
	None     Kind = iota
	Target        // fraction of equity to hold in the base asset, 0 to 1
	BuyQuote      // spend this much of the quote asset
	SellBase      // sell this much of the base asset
)

// Signal is what a strategy asked for.
type Signal struct {
	Kind   Kind
	Value  float64
	Reason string
}

// Context is the strategy's view of the world at the close of a candle.
type Context struct {
	// Candles holds all closed candles, oldest first. The last one just closed.
	// Do not modify it.
	Candles  []market.Candle
	Position Position
	Cash     float64 // unspent quote asset
	Equity   float64 // Cash plus the position at the last close

	signal Signal
}

// Last returns the candle that just closed.
func (c *Context) Last() market.Candle { return c.Candles[len(c.Candles)-1] }

// Target asks to hold a fraction of equity in the base asset: 1 is fully
// invested, 0 is all cash. The reason is shown in the dashboard. Small
// differences to the current position are not traded.
func (c *Context) Target(fraction float64, reason string) {
	c.signal = Signal{Target, min(1, max(0, fraction)), reason}
}

// Buy asks to spend an amount of the quote asset, fee not included.
func (c *Context) Buy(amount float64, reason string) { c.signal = Signal{BuyQuote, amount, reason} }

// Sell asks to sell a quantity of the base asset.
func (c *Context) Sell(quantity float64, reason string) {
	c.signal = Signal{SellBase, quantity, reason}
}

// Decide runs a strategy and returns its request. If it made several, the last
// one counts.
func Decide(s Strategy, c *Context) Signal {
	c.signal = Signal{}
	c.Candles = slices.Clip(c.Candles)
	s.OnCandle(c)
	if math.IsNaN(c.signal.Value) || math.IsInf(c.signal.Value, 0) {
		return Signal{}
	}
	return c.signal
}

// Param describes one tunable number. The dashboard builds its form from it.
type Param struct {
	Name        string  `json:"name"`
	Default     float64 `json:"default"`
	Min         float64 `json:"min"`
	Max         float64 `json:"max"`
	Integer     bool    `json:"integer"`
	Description string  `json:"description"`
}

// Params holds parameter values by name.
type Params map[string]float64

// Int returns a parameter as an int.
func (p Params) Int(name string) int { return int(p[name]) }

// Definition registers a strategy.
type Definition struct {
	Name        string                         `json:"name"`
	Description string                         `json:"description"`
	Params      []Param                        `json:"params"`
	New         func(Params) (Strategy, error) `json:"-"`
}

var registry = map[string]Definition{}

// Register makes a strategy available by name. Call it from init.
func Register(d Definition) {
	if _, dup := registry[d.Name]; dup || d.Name == "" || d.New == nil {
		panic("strategy: invalid or duplicate registration of " + d.Name)
	}
	if d.Params == nil {
		d.Params = []Param{}
	}
	registry[d.Name] = d
}

// Definitions returns all registered strategies by name.
func Definitions() []Definition {
	return slices.SortedFunc(maps.Values(registry), func(a, b Definition) int {
		if a.Name < b.Name {
			return -1
		}
		return 1
	})
}

// Build creates a strategy. It fills in defaults, rejects unknown or
// out-of-range parameters, and returns the complete set it used.
func Build(name string, given Params) (Strategy, Params, error) {
	d, ok := registry[name]
	if !ok {
		return nil, nil, fmt.Errorf("unknown strategy %q", name)
	}
	p := Params{}
	for _, def := range d.Params {
		v, set := given[def.Name]
		if !set {
			v = def.Default
		}
		if !(v >= def.Min && v <= def.Max) {
			return nil, nil, fmt.Errorf("%s: %s must be between %g and %g, got %g", name, def.Name, def.Min, def.Max, v)
		}
		if def.Integer && v != math.Trunc(v) {
			return nil, nil, fmt.Errorf("%s: %s must be a whole number, got %g", name, def.Name, v)
		}
		p[def.Name] = v
	}
	for k := range given {
		if _, ok := p[k]; !ok {
			return nil, nil, fmt.Errorf("%s: unknown parameter %q", name, k)
		}
	}
	s, err := d.New(p)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", name, err)
	}
	return s, p, nil
}
